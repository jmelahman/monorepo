//go:build unix

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/testenv"
)

func runJob(t *testing.T, server string, args ...string) (string, error) {
	t.Helper()
	cmd := jobCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--server", server}, args...))
	err := cmd.Execute()
	return out.String(), err
}

// TestJobCLI submits jobs through the CLI to a session's sandbox and checks
// the queue, the log, the exit codes and the refusal for a stopped session.
func TestJobCLI(t *testing.T) {
	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_API_URL", "")
	// A session running these tests would pick the session and board.
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_BOARD_ID", "")
	env := kanbantest.New(t)
	ctx := context.Background()
	board := &db.Board{Name: "Jobs", Slug: "jobs", RepoPath: env.RepoPath,
		WorktreeRoot: filepath.Join(env.Dir, "wt"), BaseBranch: "main"}
	if err := env.Store.CreateBoard(ctx, board); err != nil {
		t.Fatal(err)
	}
	cols, _ := env.Store.ListColumns(ctx, board.ID)
	tk := &db.Ticket{BoardID: board.ID, ColumnID: cols[0].ID, Title: "Build", Slug: "build"}
	if err := env.Store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, WorktreePath: filepath.Join(env.Dir, "wt", "build"),
		BranchName: "kanban/test/build", Status: db.SessionStatusStopped}
	if err := env.Store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sess.WorktreePath, 0o755); err != nil {
		t.Fatal(err)
	}
	srv := env.Server.URL
	sid := strconv.FormatInt(sess.ID, 10)

	if _, err := runJob(t, srv, "submit", "--session", sid, "--", "true"); err == nil || !strings.Contains(err.Error(), "isn't running") {
		t.Fatalf("submit to a stopped session: %v, want a refusal", err)
	}

	resp, err := http.Post(fmt.Sprintf("%s/api/sessions/%d/start", srv, sess.ID), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start session: %s", resp.Status)
	}

	out, err := runJob(t, srv, "submit", "--session", sid, "--resource", "gpu", "--wait",
		"--artifact", "*.txt", "--", "echo hello; echo made > made.txt")
	if err != nil {
		t.Fatalf("submit --wait: %v\n%s", err, out)
	}
	if !strings.Contains(out, "hello\n") || !strings.Contains(out, "succeeded") ||
		!strings.Contains(out, filepath.Join(sess.WorktreePath, "made.txt")) {
		t.Fatalf("submit --wait output:\n%s", out)
	}

	out, err = runJob(t, srv, "submit", "--session", sid, "--json", "--", "echo bad; exit 7")
	if err != nil {
		t.Fatalf("submit: %v\n%s", err, out)
	}
	var j struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("submit --json: %v\n%s", err, out)
	}
	_, err = runJob(t, srv, "wait", strconv.FormatInt(j.ID, 10))
	var coded interface{ ExitCode() int }
	if !errors.As(err, &coded) || coded.ExitCode() != 7 {
		t.Fatalf("wait on a failing job: %v, want exit code 7", err)
	}
	if out, _ := runJob(t, srv, "log", strconv.FormatInt(j.ID, 10)); out != "bad\n" {
		t.Fatalf("log = %q", out)
	}

	out, err = runJob(t, srv, "list", "--all", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var listed []struct {
		State    string `json:"state"`
		Resource string `json:"resource"`
		TicketID int64  `json:"ticket_id"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 || listed[0].State != "failed" || listed[1].Resource != "gpu" || listed[1].TicketID != tk.ID {
		t.Fatalf("list = %+v", listed)
	}
	if out, _ := runJob(t, srv, "list"); strings.Contains(out, "failed") {
		t.Fatalf("list without --all shows finished jobs:\n%s", out)
	}

	// Exercise both the runner's sh -c and an explicit nested shell. Neither
	// should interpret operators or substitutions in the positional arguments.
	literals := []string{"two words", "", `it's "quoted"`, `$HOME`, `$(printf expanded)`, "*", ";", "&&", "|", ">", "line1\nline2", ""}
	for _, tc := range []struct {
		name string
		argv []string
	}{
		{"direct", []string{"printf", `<%s>\n`}},
		{"nested", []string{"bash", "-c", `printf '<%s>\n' "$@"; exit 0`, "fixture"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"submit", "--session", sid, "--wait", "--"}, tc.argv...)
			out, err := runJob(t, srv, append(args, literals...)...)
			want := "<" + strings.Join(literals, ">\n<") + ">\n"
			if err != nil || !strings.Contains(out, want) {
				t.Fatalf("submit --wait: %v, output %q, want log containing %q", err, out, want)
			}
		})
	}

	// "job first" moves a queued job; a worker session is refused.
	t.Setenv("KANBAN_ACTOR", "")
	hold := filepath.Join(sess.WorktreePath, "finish-hold")
	moving := make([]client.Job, 0, 2)
	for _, command := range []string{testenv.WaitForFileShell(hold), "true"} {
		j, err := client.New(srv, nil).SubmitJob(ctx, client.SubmitJobArgs{SessionID: sess.ID, Resource: "gpu", Command: command})
		if err != nil {
			t.Fatal(err)
		}
		moving = append(moving, j)
	}
	nextID := strconv.FormatInt(moving[1].ID, 10)
	t.Setenv("KANBAN_SESSION_ID", sid)
	if _, err := runJob(t, srv, "first", nextID); err == nil || !strings.Contains(err.Error(), "director or the user") {
		t.Fatalf("first from a worker: %v, want a refusal", err)
	}
	t.Setenv("KANBAN_SESSION_ID", "")
	if out, err := runJob(t, srv, "first", nextID); err != nil || !strings.Contains(out, "moved to front by user") {
		t.Fatalf("first: %v\n%s", err, out)
	}
	if out, _ := runJob(t, srv, "list"); !strings.Contains(out, "queued (moved to front by user, 1 ahead)") {
		t.Fatalf("list doesn't show the move:\n%s", out)
	}
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, j := range moving {
		if out, err := runJob(t, srv, "wait", strconv.FormatInt(j.ID, 10), "--timeout", "30s"); err != nil {
			t.Fatalf("wait: %v\n%s", err, out)
		}
	}

	// Run a real prompt in the submitting session and capture what the job
	// completion observer types into it.
	promptOut := filepath.Join(env.Dir, "notice")
	fresh, err := env.Store.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	started, err := env.Sessions.StartAgent(ctx, fresh, "", []string{"sh", "-c", `
printf 'Ask anything\n'
IFS= read -r line
printf '%s\n' "$line" > "$1"
sleep 30
`, "prompt", promptOut}, sess.WorktreePath)
	if err != nil || !started {
		t.Fatalf("start agent = %v, %v", started, err)
	}
	t.Cleanup(func() { env.Sessions.StopAgent(t.Context(), sess.ID) })
	deadline := time.Now().Add(5 * time.Second)
	for {
		screen, _ := env.Sessions.AgentScreen(sess.ID)
		if strings.Contains(string(screen), "Ask anything") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("agent prompt didn't appear")
		}
		time.Sleep(10 * time.Millisecond)
	}

	c := client.New(srv, nil)
	release := filepath.Join(sess.WorktreePath, "finish-render")
	queued, err := c.SubmitJob(ctx, client.SubmitJobArgs{SessionID: sess.ID, Name: "render",
		Command: testenv.WaitForFileShell(release)})
	if err != nil {
		t.Fatal(err)
	}
	jobID := strconv.FormatInt(queued.ID, 10)
	if _, err := runJob(t, srv, "wait", jobID, "--timeout", "50ms"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("job wait --timeout = %v, want deadline exceeded", err)
	} else if !errors.As(err, &coded) || coded.ExitCode() != jobWaitTimeoutExitCode || !strings.Contains(err.Error(), "still ") {
		t.Fatalf("job wait --timeout = %v, want exit code %d and job state", err, jobWaitTimeoutExitCode)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runJob(t, srv, "wait", jobID, "--timeout", "5s"); err != nil {
		t.Fatalf("timed-out wait should not cancel the job: %v", err)
	}
	wantNotice := fmt.Sprintf("[kanban] job %d (render) finished: succeeded; continue your task", queued.ID)
	deadline = time.Now().Add(5 * time.Second)
	for {
		got, _ := os.ReadFile(promptOut)
		if strings.Contains(string(got), wantNotice) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent received %q, want %q", got, wantNotice)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
