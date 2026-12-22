package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/testenv"
)

func runFilesWithInput(t *testing.T, root, actor, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := filesCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	if stdin != "" {
		cmd.SetIn(strings.NewReader(stdin))
	}
	cmdArgs := append([]string{"--root", root}, args...)
	if actor != "" {
		cmdArgs = append([]string{"--as", actor}, cmdArgs...)
	}
	cmd.SetArgs(cmdArgs)
	err := cmd.Execute()
	return out.String(), err
}

func TestFilesEdit(t *testing.T) {
	t.Setenv("KANBAN_DATA_DIR", t.TempDir())
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_ACTOR", "")
	root := t.TempDir()
	shot := filepath.Join(root, "shot.png")
	if err := os.WriteFile(shot, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustFiles(t, root, "init", "--name", "Demo", "--lanes", "Core,Polish")
	mustFiles(t, root, "new", "Initial title", "--body", "Original body", "--lane", "Core", "--difficulty", "s")
	mustFiles(t, root, "note", "initial-title", "kept note")
	mustFiles(t, root, "attach", "initial-title", shot, "--caption", "before")

	// Title only keeps slug, body, lane, notes, attachments and difficulty.
	out, err := runFilesWithInput(t, root, "director", "", "edit", "initial-title", "--title", "Corrected title", "--json")
	if err != nil {
		t.Fatalf("edit title: %v\n%s", err, out)
	}
	var got ticketJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("edit output %q: %v", out, err)
	}
	if got.Slug != "initial-title" || got.Title != "Corrected title" || got.Body != "Original body" || got.Lane != "Core" || got.Difficulty != "S" {
		t.Fatalf("after title edit = %+v", got)
	}
	if len(got.Notes) != 1 || got.Notes[0].Text != "kept note" {
		t.Fatalf("notes after title edit = %+v", got.Notes)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Caption != "before" {
		t.Fatalf("attachments after title edit = %+v", got.Attachments)
	}
	last := got.History[len(got.History)-1]
	if last.Kind != board.EventEdited || last.Actor != "director" || last.To != "title" {
		t.Fatalf("history tail = %+v, want edited(title) by director", last)
	}

	// Body from stdin preserves multi-line text and keeps slug/notes/attachments.
	newBody := "Updated why.\n\n- bullet one\n- bullet two\n"
	out, err = runFilesWithInput(t, root, "alice", newBody, "edit", "initial-title", "--body-stdin", "--json")
	if err != nil {
		t.Fatalf("edit body-stdin: %v\n%s", err, out)
	}
	var gotBody ticketJSON
	if err := json.Unmarshal([]byte(out), &gotBody); err != nil {
		t.Fatalf("edit body-stdin output %q: %v", out, err)
	}
	got = gotBody
	if got.Slug != "initial-title" || got.Title != "Corrected title" || got.Body != newBody || got.Lane != "Core" {
		t.Fatalf("after body-stdin = %+v", got)
	}
	if len(got.Notes) != 1 || len(got.Attachments) != 1 {
		t.Fatalf("notes/attachments lost: notes=%+v attachments=%+v", got.Notes, got.Attachments)
	}
	last = got.History[len(got.History)-1]
	if last.Kind != board.EventEdited || last.Actor != "alice" || last.To != "body" {
		t.Fatalf("history tail = %+v, want edited(body) by alice", last)
	}

	// Lane and difficulty reuse the existing validation and estimate history path.
	out, err = runFilesWithInput(t, root, "director", "", "edit", "initial-title", "--lane", "Polish", "--difficulty", "l", "--json")
	if err != nil {
		t.Fatalf("edit lane+difficulty: %v\n%s", err, out)
	}
	var gotLane ticketJSON
	if err := json.Unmarshal([]byte(out), &gotLane); err != nil {
		t.Fatalf("edit lane+difficulty output %q: %v", out, err)
	}
	got = gotLane
	if got.Lane != "Polish" || got.Difficulty != "L" {
		t.Fatalf("after lane+difficulty = %+v", got)
	}
	hasEditedLane := slices.ContainsFunc(got.History, func(ev board.Event) bool {
		return ev.Kind == board.EventEdited && ev.Actor == "director" && ev.To == "lane"
	})
	hasEstimatedL := slices.ContainsFunc(got.History, func(ev board.Event) bool {
		return ev.Kind == board.EventEstimated && ev.Actor == "director" && ev.From == "S" && ev.To == "L"
	})
	if !hasEditedLane || !hasEstimatedL {
		t.Fatalf("history = %+v, want edited(lane) and estimated(S->L)", got.History)
	}

	// Clearing lane with --lane "" works; no-op edit adds no extra edited event.
	histLen := len(got.History)
	out, err = runFilesWithInput(t, root, "director", "", "edit", "initial-title", "--title", "Corrected title", "--json")
	if err != nil {
		t.Fatalf("no-op edit: %v\n%s", err, out)
	}
	var gotNoop ticketJSON
	if err := json.Unmarshal([]byte(out), &gotNoop); err != nil {
		t.Fatal(err)
	}
	got = gotNoop
	if len(got.History) != histLen {
		t.Fatalf("no-op edit appended history: %+v", got.History[histLen:])
	}

	out, err = runFilesWithInput(t, root, "director", "", "edit", "initial-title", "--lane", "", "--json")
	if err != nil {
		t.Fatalf("clear lane: %v\n%s", err, out)
	}
	var gotCleared ticketJSON
	if err := json.Unmarshal([]byte(out), &gotCleared); err != nil {
		t.Fatal(err)
	}
	if gotCleared.Lane != "" {
		t.Fatalf("lane = %q, want empty", gotCleared.Lane)
	}

	// Bad inputs and unknown slugs fail cleanly without printing usage.
	for _, tc := range []struct {
		name  string
		actor string
		args  []string
	}{
		{"unknown slug", "director", []string{"edit", "missing", "--title", "x"}},
		{"no fields", "director", []string{"edit", "initial-title"}},
		{"body and body-stdin", "director", []string{"edit", "initial-title", "--body", "a", "--body-stdin"}},
		{"empty title", "director", []string{"edit", "initial-title", "--title", "   "}},
		{"unknown lane", "director", []string{"edit", "initial-title", "--lane", "Nowhere"}},
		{"bad difficulty", "director", []string{"edit", "initial-title", "--difficulty", "XL"}},
		{"worker actor", "worker", []string{"edit", "initial-title", "--title", "nope"}},
	} {
		out, err := runFilesWithInput(t, root, tc.actor, "ignored", tc.args...)
		if err == nil {
			t.Errorf("%s succeeded, want error:\n%s", tc.name, out)
		}
		if strings.Contains(out, "Usage:") {
			t.Errorf("%s printed usage:\n%s", tc.name, out)
		}
		if tc.name == "worker actor" && !errors.Is(err, board.ErrEditForbidden) {
			t.Errorf("worker actor err = %v, want ErrEditForbidden", err)
		}
	}

	// A worker session is refused even when it passes --as director and has no .board/.
	t.Setenv("KANBAN_SESSION_ID", "42")
	emptyDir := t.TempDir()
	_, err = runFilesWithInput(t, emptyDir, "director", "", "edit", "initial-title", "--title", "spoof")
	if !errors.Is(err, board.ErrEditForbidden) {
		t.Fatalf("worker session err = %v, want ErrEditForbidden", err)
	}
}

func TestFilesEditConcurrent(t *testing.T) {
	root := t.TempDir()
	s, err := board.Init(root, board.Board{Name: "Demo", Columns: []string{"Backlog"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(board.Ticket{Title: "Original", Body: "start"}, "director"); err != nil {
		t.Fatal(err)
	}

	const rounds = 20
	var wg sync.WaitGroup
	errs := make(chan error, rounds*3)
	for i := range rounds {
		wg.Add(3)
		go func(i int) {
			defer wg.Done()
			title := "Title " + strconv.Itoa(i)
			_, err := s.Edit("original", board.TicketEdit{Title: &title}, "director")
			errs <- err
		}(i)
		go func(i int) {
			defer wg.Done()
			body := "Body " + strconv.Itoa(i)
			_, err := s.Edit("original", board.TicketEdit{Body: &body}, "user")
			errs <- err
		}(i)
		go func(i int) {
			defer wg.Done()
			_, err := s.AddNote("original", board.Note{Author: "worker", Text: "note " + strconv.Itoa(i)})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent op failed: %v", err)
		}
	}

	got, err := s.Get("original")
	if err != nil {
		t.Fatalf("ticket unreadable after concurrent edits: %v", err)
	}
	if len(got.Notes) != rounds {
		t.Fatalf("notes = %d, want %d (concurrent write lost)", len(got.Notes), rounds)
	}
	if !strings.HasPrefix(got.Title, "Title ") || !strings.HasPrefix(got.Body, "Body ") {
		t.Fatalf("final ticket = %+v, want updated title and body", got)
	}
	var directorEdits, userEdits int
	for _, ev := range got.History {
		if ev.Kind == board.EventEdited {
			switch ev.Actor {
			case "director":
				directorEdits++
			case "user":
				userEdits++
			}
		}
	}
	if directorEdits != rounds || userEdits != rounds {
		t.Fatalf("edited history counts director=%d user=%d, want %d each", directorEdits, userEdits, rounds)
	}
}

func TestFilesEditReadOnlyServerFallback(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through file modes")
	}
	env := kanbantest.New(t)
	ctx := context.Background()
	b := &db.Board{
		Name: "Fallback", Slug: "fallback", RepoPath: env.RepoPath,
		WorktreeRoot: filepath.Join(env.Dir, "wt-fallback"), BaseBranch: "main",
	}
	if err := env.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	s, err := board.Init(env.RepoPath, board.Board{Name: "Fallback", Columns: []string{"Backlog"}, Lanes: []string{"Infra"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(board.Ticket{Title: "Old title", Body: "old body"}, "director"); err != nil {
		t.Fatal(err)
	}

	setBoardWritable(t, false, env.RepoPath)
	t.Cleanup(func() { setBoardWritable(t, true, env.RepoPath) })
	inner := env.Server.Config.Handler
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setBoardWritable(t, true, env.RepoPath)
		defer setBoardWritable(t, false, env.RepoPath)
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_API_URL", srv.URL)
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_BOARD_ID", strconv.FormatInt(b.ID, 10))
	t.Setenv("KANBAN_PROJECT_BOARDS", "")
	t.Chdir(env.RepoPath)

	out, err := runFilesWithInput(t, env.RepoPath, "director", "new line 1\nnew line 2\n",
		"edit", "old-title", "--title", "New title", "--body-stdin", "--lane", "Infra", "--difficulty", "m", "--json")
	if err != nil {
		t.Fatalf("read-only edit fallback: %v\n%s", err, out)
	}
	var tk ticketJSON
	if err := json.Unmarshal([]byte(out), &tk); err != nil {
		t.Fatalf("fallback output %q: %v", out, err)
	}
	if tk.Slug != "old-title" || tk.Title != "New title" || tk.Body != "new line 1\nnew line 2\n" || tk.Lane != "Infra" || tk.Difficulty != "M" {
		t.Fatalf("fallback ticket = %+v", tk)
	}
	saved, err := s.Get("old-title")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Title != "New title" || saved.Body != "new line 1\nnew line 2\n" || saved.Lane != "Infra" || saved.Difficulty != "M" {
		t.Fatalf("saved ticket = %+v", saved)
	}
}
