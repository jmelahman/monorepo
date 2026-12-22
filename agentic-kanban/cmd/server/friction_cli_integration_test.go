package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"unicode"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/friction"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func runFriction(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := frictionCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

// TestFrictionCLI reports friction from a worker's environment, the way a
// sandboxed session calls it (only KANBAN_API_URL, KANBAN_SESSION_ID and
// KANBAN_BOARD_ID set), and lists it back as a table and as JSON.
func TestFrictionCLI(t *testing.T) {
	env := kanbantest.New(t)
	ctx := context.Background()
	newBoard := func(slug string) *db.Board {
		b := &db.Board{Name: slug, Slug: slug, RepoPath: env.RepoPath,
			WorktreeRoot: filepath.Join(env.Dir, "wt", slug), BaseBranch: "main"}
		if err := env.Store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	board, other := newBoard("work"), newBoard("other")
	cols, _ := env.Store.ListColumns(ctx, board.ID)
	tk := &db.Ticket{BoardID: board.ID, ColumnID: cols[0].ID, Title: "Fix it", Slug: "fix-it"}
	if err := env.Store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, WorktreePath: filepath.Join(env.Dir, "wt", "fix-it"),
		BranchName: "kanban/test/fix-it", Status: db.SessionStatusWorking}
	if err := env.Store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := env.Store.UpdateSessionHarness(ctx, sess.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := env.Store.UpdateSessionModel(ctx, sess.ID, "gpt-5.5"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Store.AddFrictionReport(ctx, db.FrictionReport{BoardID: other.ID, Category: "other", Text: "elsewhere"}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_ACTOR", "")
	t.Setenv("KANBAN_API_URL", env.Server.URL)
	t.Setenv("KANBAN_SESSION_ID", strconv.FormatInt(sess.ID, 10))
	t.Setenv("KANBAN_BOARD_ID", strconv.FormatInt(board.ID, 10))

	if _, err := runFriction(t, "report", "--category", "vibes", "nope"); err == nil || !strings.Contains(err.Error(), "--category must be one of") {
		t.Fatalf("bad category: %v, want a refusal", err)
	}
	out, err := runFriction(t, "report", "--category", "Tooling", "--minutes", "12", "go build wanted", "GOFLAGS=-mod=mod")
	if err != nil {
		t.Fatalf("report: %v\n%s", err, out)
	}
	if !strings.HasPrefix(out, "recorded friction #") || !strings.Contains(out, "(tooling)") {
		t.Fatalf("report output = %q", out)
	}
	if _, err := runFriction(t, "report", "--category", "tests", "--json", "flaky sigterm test"); err != nil {
		t.Fatal(err)
	}

	got, err := env.Store.ListFrictionReports(ctx, board.ID, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("board reports = %+v, want 2", got)
	}
	r := got[1]
	if r.SessionID != sess.ID || r.BoardID != board.ID || r.TicketSlug != "fix-it" ||
		r.Harness != "codex" || r.Model != "gpt-5.5" || r.Category != "tooling" ||
		r.Minutes != 12 || r.Text != "go build wanted GOFLAGS=-mod=mod" {
		t.Fatalf("stored report = %+v", r)
	}

	out, err = runFriction(t, "list", "--board", "work")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "CATEGORY") ||
		!strings.Contains(lines[1], "tests") || !strings.Contains(lines[2], "codex/gpt-5.5") ||
		!strings.Contains(lines[2], "fix-it") || strings.Contains(out, "elsewhere") {
		t.Fatalf("list --board work =\n%s", out)
	}

	out, err = runFriction(t, "list", "--json", "--since", "1d")
	if err != nil {
		t.Fatal(err)
	}
	var all []db.FrictionReport
	if err := json.Unmarshal([]byte(out), &all); err != nil {
		t.Fatalf("list --json: %v\n%s", err, out)
	}
	if len(all) != 3 {
		t.Fatalf("list --json = %d reports, want 3 across boards", len(all))
	}
	if _, err := runFriction(t, "list", "--since", "soon"); err == nil {
		t.Fatal("list --since soon: want an error")
	}

	// Link, list (showing ID and FIX), relink, unlink, and error on missing ticket.
	id0 := strconv.FormatInt(got[0].ID, 10)
	id1 := strconv.FormatInt(got[1].ID, 10)
	if _, err := runFriction(t, "link", id0, "--ticket", "does-not-exist"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("link missing ticket: %v", err)
	}
	out, err = runFriction(t, "link", id0, id1, "--ticket", "fix-it")
	if err != nil || !strings.Contains(out, "linked 2 friction report(s) to fix-it") {
		t.Fatalf("link: %v\n%s", err, out)
	}
	out, err = runFriction(t, "list", "--board", "work")
	if err != nil || !strings.Contains(out, "ID") || !strings.Contains(out, "FIX") || !strings.Contains(out, "fix-it") {
		t.Fatalf("list after link: %v\n%s", err, out)
	}
	out, err = runFriction(t, "link", id0, "--unlink")
	if err != nil || !strings.Contains(out, "unlinked 1 friction report(s)") {
		t.Fatalf("unlink: %v\n%s", err, out)
	}
}

// TestTraceCLI runs the stop callback, backfill and listing against a real
// server with an isolated rollout directory.
func TestTraceCLI(t *testing.T) {
	env := kanbantest.New(t)
	t.Setenv("KANBAN_API_URL", env.Server.URL)
	t.Setenv("KANBAN_URL", env.Server.URL)
	t.Setenv("CODEX_HOME", env.Dir)
	ctx := t.Context()
	b := &db.Board{Name: "trace", Slug: "trace", RepoPath: env.RepoPath, BaseBranch: "main"}
	if err := env.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := env.Store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Slug: "loop", Title: "Loop"}
	if err := env.Store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Hour).Unix()
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusWorking, StartedAt: &start, WorktreePath: filepath.Join(env.Dir, "wt"), BranchName: "test"}
	if err := env.Store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := env.Store.UpdateSessionHarness(ctx, sess.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(env.Dir, "sessions", time.Unix(start, 0).UTC().Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	log := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"abc","cwd":%q}}`+"\n", sess.WorktreePath) + strings.Repeat(`{"type":"event_msg","payload":{"type":"exec_command_end","command":"go test ./...","exit_code":1}}`+"\n", 12) + `{"type":"compacted"}`
	if err := os.WriteFile(filepath.Join(dir, "rollout-test.jsonl"), []byte(log), 0400); err != nil {
		t.Fatal(err)
	}
	if err := env.Sessions.Stop(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		row, err := env.Store.GetSessionFriction(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row != nil {
			if !row.Flagged || row.Score != 41 {
				t.Fatalf("stop result: %+v", row)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no analysis after stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
	id := strconv.FormatInt(sess.ID, 10)
	if _, err := runFriction(t, "analyze", "--session", id, "--since", "30d"); err == nil {
		t.Fatal("accepted both selectors")
	}
	for _, args := range [][]string{{"analyze", "--session", id}, {"analyze", "--since", "30d"}, {"sessions", "--flagged"}} {
		out, err := runFriction(t, args...)
		if err != nil || !strings.Contains(out, "loop") {
			t.Fatalf("%v: %s %v", args, out, err)
		}
	}
	out, err := runFriction(t, "sessions", "--flagged", "--json")
	var rows []db.SessionFriction
	if err != nil || json.Unmarshal([]byte(out), &rows) != nil || len(rows) != 1 || rows[0].SessionID != sess.ID || rows[0].Score != 41 {
		t.Fatalf("list: %s %v", out, err)
	}

	// A later backfill includes landed notes, usage retained in worker_turns,
	// and only earlier sessions with the same category.
	if err := os.WriteFile(filepath.Join(env.RepoPath, "change"), []byte("one\ntwo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	kanbantest.MustGit(t, env.RepoPath, "add", "change")
	kanbantest.MustGit(t, env.RepoPath, "commit", "-qm", "change")
	sha, err := gitReviewOutput(env.RepoPath, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(env.RepoPath, board.Board{Name: "trace", Columns: []string{"Ready", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: "Loop"}, "director"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.AddNote("loop", board.Note{Author: "director", Text: "Landed branch onto main (abcdef12):\n- " + sha[:10] + " change"}); err != nil {
		t.Fatal(err)
	}
	total := int64(500)
	if err := env.Store.UpsertWorkerTurns(ctx, []db.WorkerTurn{{SessionID: sess.ID, BoardID: b.ID, TicketID: &tk.ID, TurnID: "t1", Status: "completed", TotalTokens: &total}}); err != nil {
		t.Fatal(err)
	}
	if err := env.Store.UpdateSessionTaskCategory(ctx, sess.ID, "bug"); err != nil {
		t.Fatal(err)
	}
	for i, d := range []int64{20, 100, 200, 10} {
		category := "bug"
		if i == 3 {
			category = "docs"
		}
		slug := fmt.Sprintf("peer-%d", i)
		peer := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Slug: slug, Title: slug}
		if err := env.Store.CreateTicket(ctx, peer); err != nil {
			t.Fatal(err)
		}
		a, z := start-500, start-500+d
		run := &db.Session{TicketID: peer.ID, StartedAt: &a, StoppedAt: &z, Status: db.SessionStatusStopped, WorktreePath: slug, BranchName: slug}
		if err := env.Store.UpsertSession(ctx, run); err != nil {
			t.Fatal(err)
		}
		if err := env.Store.UpdateSessionTaskCategory(ctx, run.ID, category); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runFriction(t, "analyze", "--session", id); err != nil {
		t.Fatal(err)
	}
	updated, err := env.Store.GetSessionFriction(ctx, sess.ID)
	if err != nil || updated == nil {
		t.Fatalf("updated: %v %v", updated, err)
	}
	var r friction.Result
	if err := json.Unmarshal(updated.Signals, &r); err != nil {
		t.Fatal(err)
	}
	if r.MedianWallSeconds != 100 || r.TokensPerDiffLine != 250 || r.DiffRef != "note:1" || r.TokenRef != "turn:t1" {
		t.Fatalf("backfill: %+v", r)
	}
}

// TestMetaReviewCLI drives the dry-run, opt-in review and sessions
// presentation through the real CLI and server with a stub model.
func TestMetaReviewCLI(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	evidenceRef := ""
	runner := func(ctx context.Context, req friction.ModelRequest) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return fmt.Sprintf("{\"category\":\"environment\",\"root_cause\":\"\\u001b[31mgo test loops because the vendor directory is missing\\u001b[0m\\u0007\",\"evidence\":[%q],\"cause\":\"environment\",\"suggested_fix\":\"Point GOFLAGS at module mode\\u009b2J\",\"confidence\":0.87}", evidenceRef), nil
	}
	env := kanbantest.NewWithOptions(t, kanbantest.Options{MetaReviewRunner: runner})
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("KANBAN_API_URL", env.Server.URL)
	t.Setenv("KANBAN_URL", env.Server.URL)
	t.Setenv("KANBAN_SESSION_ID", "")
	ctx := context.Background()
	if _, err := board.Init(env.RepoPath, board.Board{
		Name: "meta", Columns: []string{"Ready", "Done"},
		Director: &board.Director{MetaReview: &board.MetaReview{Enabled: true, Harness: "claude", Model: "small", MaxPerDay: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	b := &db.Board{Name: "meta", Slug: "meta", RepoPath: env.RepoPath, BaseBranch: "main"}
	if err := env.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := env.Store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Slug: "loop", Title: "Loop"}
	if err := env.Store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	start := now.Add(-2 * time.Hour).Unix()
	stop := now.Add(-time.Hour).Unix()
	wt := filepath.Join(env.Dir, "wt", "loop")
	sess := &db.Session{
		TicketID: tk.ID, WorktreePath: wt, BranchName: "kanban/test/loop",
		Status: db.SessionStatusStopped, StartedAt: &start, StoppedAt: &stop,
	}
	if err := env.Store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := env.Store.UpdateSessionHarness(ctx, sess.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	day := filepath.Join(codexHome, "sessions", time.Unix(start, 0).UTC().Format("2006/01/02"))
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := "go test ./... API_KEY=supersecret123"
	line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"exec_command_end","command":%q,"exit_code":1,"aggregated_output":"failure at /home/alice/project"}}`,
		time.Unix(start, 0).UTC().Format(time.RFC3339), cmd)
	header := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"loop","cwd":%q}}`, wt)
	log := header + "\n" + strings.Repeat(line+"\n", 12) + `{"type":"compacted"}` + "\n"
	if err := os.WriteFile(filepath.Join(day, "rollout-cli-loop.jsonl"), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(sess.ID, 10)

	out, err := runFriction(t, "meta-review", "--session", id, "--dry-run")
	if err != nil {
		t.Fatalf("meta-review --dry-run: %v\n%s", err, out)
	}
	if strings.Contains(out, "supersecret123") || strings.Contains(out, "/home/alice") {
		t.Fatalf("dry-run leaked secrets/home: %s", out)
	}
	var condensed friction.CondensedTrace
	if err := json.Unmarshal([]byte(out), &condensed); err != nil {
		t.Fatalf("dry-run output is not a condensed trace: %v\n%s", err, out)
	}
	if condensed.SessionID != sess.ID || !condensed.Flagged || condensed.Score < friction.FlagScore || len(condensed.Events) == 0 {
		t.Fatalf("condensed trace = %+v", condensed)
	}
	mu.Lock()
	if calls != 0 {
		mu.Unlock()
		t.Fatalf("dry-run called the model %d times", calls)
	}
	evidenceRef = condensed.Events[len(condensed.Events)-1].Ref
	mu.Unlock()

	out, err = runFriction(t, "meta-review", "--session", id)
	if err != nil {
		t.Fatalf("meta-review: %v\n%s", err, out)
	}
	for _, want := range []string{
		"meta-review session " + id,
		"environment/environment confidence 0.87",
		"root cause: go test loops because the vendor directory is missing",
		"suggested fix: Point GOFLAGS at module mode",
		"evidence: " + evidenceRef,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("meta-review output missing %q:\n%s", want, out)
		}
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.ContainsFunc(line, func(r rune) bool { return unicode.IsControl(r) || (r >= 0x80 && r <= 0x9f) }) {
			t.Fatalf("meta-review output carried control characters: %q", out)
		}
	}
	mu.Lock()
	if calls != 1 {
		mu.Unlock()
		t.Fatalf("meta-review called the model %d times; want 1", calls)
	}
	mu.Unlock()

	// Analyzer backfill stores the session row; the daily cap keeps it from
	// invoking the model a second time and it keeps the stored verdict.
	out, err = runFriction(t, "analyze", "--session", id)
	if err != nil {
		t.Fatalf("analyze: %v\n%s", err, out)
	}
	if !strings.Contains(out, "META-REVIEW") || !strings.Contains(out, "environment/environment 0.87") {
		t.Fatalf("analyze output missing verdict:\n%s", out)
	}
	mu.Lock()
	if calls != 1 {
		mu.Unlock()
		t.Fatalf("analyze called the model again: %d calls", calls)
	}
	mu.Unlock()

	out, err = runFriction(t, "sessions", "--flagged")
	if err != nil {
		t.Fatalf("sessions: %v\n%s", err, out)
	}
	for _, want := range []string{
		"META-REVIEW", "environment/environment 0.87", "loop",
		"root cause: go test loops because the vendor directory is missing",
		"suggested fix: Point GOFLAGS at module mode",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("sessions output missing %q:\n%s", want, out)
		}
	}
	out, err = runFriction(t, "sessions", "--flagged", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []db.SessionFriction
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("sessions --json: %v\n%s", err, out)
	}
	if len(rows) != 1 || rows[0].SessionID != sess.ID || rows[0].MetaReview == nil ||
		rows[0].MetaReview.Category != "environment" || rows[0].MetaReview.Evidence[0] != evidenceRef ||
		rows[0].MetaReview.RootCause != "go test loops because the vendor directory is missing" ||
		rows[0].MetaReview.SuggestedFix != "Point GOFLAGS at module mode" {
		t.Fatalf("sessions --json = %+v", rows)
	}
}
