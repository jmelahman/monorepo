package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/testenv"
)

// runFiles runs `kanban files ARGS...` against root and returns its output.
func runFiles(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	cmd := filesCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--root", root, "--as", "tester"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func mustFiles(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := runFiles(t, root, args...)
	if err != nil {
		t.Fatalf("files %v: %v\n%s", args, err, out)
	}
	return out
}

// TestFilesCLIRoundTrip drives a ticket through the commands an agent uses
// and checks the JSON they print.
func TestFilesCLIRoundTrip(t *testing.T) {
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Demo", "--lanes", "Life")
	mustFiles(t, root, "new", "Guardrail lab", "--lane", "Life")
	mustFiles(t, root, "new", "Gulls", "--lane", "Life")
	mustFiles(t, root, "move", "gulls", "Backlog", "--before", "guardrail-lab")
	mustFiles(t, root, "note", "guardrail-lab", "posts too close", "--on", "a.png", "--at", "0.25,0.75")
	mustFiles(t, root, "ask", "guardrail-lab", "Galvanised or wood?", "--option", "galvanised", "--option", "wood")

	var inbox struct {
		Tickets []ticketJSON `json:"tickets"`
	}
	if err := json.Unmarshal([]byte(mustFiles(t, root, "list", "--inbox", "--json")), &inbox); err != nil {
		t.Fatal(err)
	}
	if len(inbox.Tickets) != 1 || inbox.Tickets[0].Slug != "guardrail-lab" {
		t.Fatalf("inbox = %+v, want guardrail-lab only", inbox.Tickets)
	}

	mustFiles(t, root, "answer", "guardrail-lab", "wood")
	var got ticketJSON
	if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "guardrail-lab", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if got.NeedsUser == nil || got.NeedsUser.Answer != "wood" {
		t.Fatalf("question = %+v, want answered wood", got.NeedsUser)
	}
	if got.ID != 0 {
		t.Fatalf("offline files show --json id = %d, want omitted (id is response-only)", got.ID)
	}
	if n := got.Notes; len(n) != 1 || n[0].X == nil || *n[0].X != 0.25 || *n[0].Y != 0.75 || n[0].Author != "tester" {
		t.Fatalf("notes = %+v, want one pinned at 0.25,0.75 by tester", n)
	}

	var all struct {
		Tickets  []ticketJSON `json:"tickets"`
		Problems []any        `json:"problems"`
	}
	if err := json.Unmarshal([]byte(mustFiles(t, root, "list", "--json")), &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Tickets) != 2 || all.Tickets[0].Slug != "gulls" || all.Problems == nil {
		t.Fatalf("list = %+v problems=%v, want gulls first and an empty problems list", all.Tickets, all.Problems)
	}
}

// TestFilesCLIListFilters checks the column and label filters on files list.
func TestFilesCLIListFilters(t *testing.T) {
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Demo")
	mustFiles(t, root, "new", "Ready bug", "--column", "Ready", "--label", "bug,performance")
	mustFiles(t, root, "new", "Ready feature", "--column", "Ready", "--label", "feature")
	mustFiles(t, root, "new", "Backlog bug", "--label", "bug")

	list := func(args ...string) []ticketJSON {
		t.Helper()
		var got struct {
			Tickets  []ticketJSON    `json:"tickets"`
			Problems []board.Problem `json:"problems"`
		}
		out := mustFiles(t, root, append([]string{"list", "--json"}, args...)...)
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("list %v: %v\n%s", args, err, out)
		}
		return got.Tickets
	}
	slugs := func(ts []ticketJSON) []string {
		out := make([]string, len(ts))
		for i := range ts {
			out[i] = ts[i].Slug
		}
		return out
	}
	if got := slugs(list("--column", "ready")); len(got) != 2 {
		t.Fatalf("--column ready = %v, want 2 Ready tickets", got)
	}
	if got := slugs(list("--column", "Ready", "--label", "bug")); len(got) != 1 || got[0] != "ready-bug" {
		t.Fatalf("--column Ready --label bug = %v, want ready-bug", got)
	}
	if got := slugs(list("--label", "bug,performance")); len(got) != 1 || got[0] != "ready-bug" {
		t.Fatalf("--label bug,performance = %v, want ready-bug", got)
	}
	if got := slugs(list("--label", "BUG")); len(got) != 2 {
		t.Fatalf("--label BUG = %v, want both bug tickets", got)
	}
	if got := list("--column", "Doing"); len(got) != 0 {
		t.Fatalf("--column Doing = %v, want none", got)
	}
}

// TestFilesCLIListSummaryCompatibility checks files list --json still prints
// the full ticket by default and --summary omits body, notes and history.
func TestFilesCLIListSummaryCompatibility(t *testing.T) {
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Demo")
	mustFiles(t, root, "new", "One", "--body", "the body")
	mustFiles(t, root, "note", "one", "a note")
	check := func(args []string) map[string]any {
		t.Helper()
		var got struct {
			Tickets []map[string]any `json:"tickets"`
		}
		if err := json.Unmarshal([]byte(mustFiles(t, root, append([]string{"list", "--json"}, args...)...)), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Tickets) != 1 || got.Tickets[0]["slug"] != "one" {
			t.Fatalf("list %v = %+v", args, got.Tickets)
		}
		return got.Tickets[0]
	}
	full := check(nil)
	if full["body"] != "the body" {
		t.Fatalf("default list body = %v, want the body", full["body"])
	}
	if notes, _ := full["notes"].([]any); len(notes) != 1 {
		t.Fatalf("default list notes = %v, want one", full["notes"])
	}
	if hist, _ := full["history"].([]any); len(hist) == 0 {
		t.Fatalf("default list history = %v, want non-empty", full["history"])
	}
	lean := check([]string{"--summary"})
	if lean["title"] != "One" || lean["column"] != "Backlog" {
		t.Fatalf("summary ticket = %+v", lean)
	}
	for _, field := range []string{"body", "notes", "history"} {
		if _, ok := lean[field]; ok {
			t.Errorf("summary ticket has %q: %+v", field, lean)
		}
	}
}

// TestFilesCLIRefusesBadInput checks that bad input fails without a usage dump.
func TestFilesCLIRefusesBadInput(t *testing.T) {
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Demo")
	mustFiles(t, root, "new", "One")
	for _, args := range [][]string{
		{"note", "missing", "text"},
		{"note", "one", "x", "--on", "a.png", "--at", "2,0.5"},
		{"note", "one", "x", "--at", "half"},
		{"move", "one", "Nowhere"},
		{"answer", "one", "yes"},
		{"attach", "one", filepath.Join(root, "absent.png")},
	} {
		out, err := runFiles(t, root, args...)
		if err == nil {
			t.Errorf("files %v succeeded, want an error", args)
		}
		if strings.Contains(out, "Usage:") {
			t.Errorf("files %v printed usage:\n%s", args, out)
		}
	}
}

// With the .board/ mirror gone, list and show read the server's database and
// restore the mirror instead of failing with "no board: run init first". init
// refuses to replace an existing database board with an empty one.
func TestFilesCLIRecoversMissingMirrorFromServerDatabase(t *testing.T) {
	env := kanbantest.New(t)
	ctx := context.Background()
	b := &db.Board{Name: "Demo", Slug: "demo", RepoPath: env.RepoPath, BaseBranch: "main"}
	if err := env.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := env.Store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns = %v, %v", cols, err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Durable ticket", Slug: "durable-ticket"}
	if err := env.Store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_API_URL", env.Server.URL)
	t.Setenv("KANBAN_BOARD_ID", strconv.FormatInt(b.ID, 10))
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_PROJECT_BOARDS", "")

	// list restores the mirror and reports the database ticket.
	var listed struct {
		Tickets []ticketJSON `json:"tickets"`
	}
	out := mustFiles(t, env.RepoPath, "list", "--json")
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatalf("list printed %q: %v", out, err)
	}
	if len(listed.Tickets) != 1 || listed.Tickets[0].Slug != "durable-ticket" {
		t.Fatalf("list = %+v, want durable-ticket", listed.Tickets)
	}
	if _, err := board.Open(env.RepoPath); err != nil {
		t.Fatalf("list did not restore .board: %v", err)
	}

	// show works on a deleted mirror too.
	if err := os.RemoveAll(filepath.Join(env.RepoPath, board.Dir)); err != nil {
		t.Fatal(err)
	}
	var shown ticketJSON
	if err := json.Unmarshal([]byte(mustFiles(t, env.RepoPath, "show", "durable-ticket", "--json")), &shown); err != nil {
		t.Fatal(err)
	}
	if shown.Slug != "durable-ticket" || shown.Title != "Durable ticket" {
		t.Fatalf("show = %+v", shown)
	}

	// init must not create an empty board over the database one, with session
	// env or with only the server URL configured for a standalone invocation.
	for _, boardID := range []string{strconv.FormatInt(b.ID, 10), ""} {
		t.Setenv("KANBAN_BOARD_ID", boardID)
		if err := os.RemoveAll(filepath.Join(env.RepoPath, board.Dir)); err != nil {
			t.Fatal(err)
		}
		if out, err := runFiles(t, env.RepoPath, "init", "--name", "Empty"); err == nil {
			t.Fatalf("init over a database board succeeded (KANBAN_BOARD_ID=%q):\n%s", boardID, out)
		}
		active, err := env.Store.ListTickets(ctx, b.ID)
		if err != nil || len(active) != 1 || active[0].Slug != "durable-ticket" {
			t.Fatalf("database tickets after init = %+v, %v; want durable-ticket", active, err)
		}
		restored, err := board.Open(env.RepoPath)
		if err != nil {
			t.Fatalf("mirror not restored after refused init: %v", err)
		}
		if got, err := restored.Get("durable-ticket"); err != nil || got.Title != "Durable ticket" {
			t.Fatalf("restored ticket = %+v, %v", got, err)
		}
	}
}

// A worker's worktree has no .board/ mirror. With the session's environment it
// still reads and notes its ticket through the server instead of failing with
// "no board: run init first".
func TestFilesCLISessionWithoutBoard(t *testing.T) {
	env := kanbantest.New(t)
	ctx := context.Background()
	b := &db.Board{Name: "Demo", Slug: "demo", RepoPath: env.RepoPath, BaseBranch: "main"}
	if err := env.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := env.Store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns = %v, %v", cols, err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Durable ticket", Slug: "durable-ticket"}
	if err := env.Store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_API_URL", env.Server.URL)
	t.Setenv("KANBAN_BOARD_ID", strconv.FormatInt(b.ID, 10))
	t.Setenv("KANBAN_SESSION_ID", "42")
	t.Setenv("KANBAN_PROJECT_BOARDS", "")
	worktree := t.TempDir()
	t.Chdir(worktree)

	run := func(args ...string) (string, error) {
		cmd := filesCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--json"}, args...))
		err := cmd.Execute()
		return out.String(), err
	}

	showOut, err := run("show", "durable-ticket")
	if err != nil {
		t.Fatalf("files show: %v\n%s", err, showOut)
	}
	var shown ticketJSON
	if err := json.Unmarshal([]byte(showOut), &shown); err != nil {
		t.Fatalf("show printed %q: %v", showOut, err)
	}
	if shown.Slug != "durable-ticket" || shown.Title != "Durable ticket" {
		t.Fatalf("show = %+v, want durable-ticket", shown)
	}

	// note works with the mirror gone too, restoring it on the server.
	if err := os.RemoveAll(filepath.Join(env.RepoPath, board.Dir)); err != nil {
		t.Fatal(err)
	}
	noteOut, err := run("note", "durable-ticket", "working on it")
	if err != nil {
		t.Fatalf("files note: %v\n%s", err, noteOut)
	}
	var noted ticketJSON
	if err := json.Unmarshal([]byte(noteOut), &noted); err != nil {
		t.Fatalf("note printed %q: %v", noteOut, err)
	}
	if len(noted.Notes) != 1 || noted.Notes[0].Author != "worker" || noted.Notes[0].Text != "working on it" {
		t.Fatalf("notes = %+v, want one from worker", noted.Notes)
	}
	s, err := board.Open(env.RepoPath)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Get("durable-ticket")
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Notes) != 1 || saved.Notes[0].Text != "working on it" {
		t.Fatalf("saved notes = %+v, want working on it", saved.Notes)
	}

	// A missing mirror at an explicit --root that is the session's board also
	// falls back through the server.
	if err := os.RemoveAll(filepath.Join(env.RepoPath, board.Dir)); err != nil {
		t.Fatal(err)
	}
	rootOut, err := run("--root", env.RepoPath, "note", "durable-ticket", "from the board root")
	if err != nil {
		t.Fatalf("files note --root: %v\n%s", err, rootOut)
	}
	var rooted ticketJSON
	if err := json.Unmarshal([]byte(rootOut), &rooted); err != nil {
		t.Fatalf("note --root printed %q: %v", rootOut, err)
	}
	if len(rooted.Notes) != 1 || rooted.Notes[0].Text != "from the board root" {
		t.Fatalf("notes = %+v, want the --root note", rooted.Notes)
	}
}

// With a server configured but unreachable, files init fails closed instead of
// creating an empty mirror over a database board.
func TestFilesCLIInitFailsClosedWhenServerUnreachable(t *testing.T) {
	srv := testenv.NewServer(t, http.NotFoundHandler())
	srv.Close() // connection refused from now on
	root := t.TempDir()
	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_API_URL", srv.URL)
	t.Setenv("KANBAN_BOARD_ID", "7")
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_PROJECT_BOARDS", "")
	if out, err := runFiles(t, root, "init", "--name", "Empty"); err == nil {
		t.Fatalf("init succeeded with unreachable server:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, board.Dir)); err == nil {
		t.Fatal("init created .board despite an unreachable configured server")
	}
}

func TestFilesDirectorReviewTip(t *testing.T) {
	root := t.TempDir()
	mustGit(t, root, "init", "-q")
	mustGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "initial")
	mustGit(t, root, "branch", "kanban/demo/example")
	mustFiles(t, root, "init", "--name", "Demo")
	mustFiles(t, root, "new", "Example")
	mustFiles(t, root, "note", "example", "Review: works", "--as", "director")
	var got ticketJSON
	if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "example", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	tip, err := gitReviewOutput(root, "rev-parse", "HEAD")
	if err != nil || !got.HasReview(strings.TrimSpace(tip)) {
		t.Fatalf("notes = %+v, err = %v", got.Notes, err)
	}
}

func TestFilesCLIRootFromLinkedWorktree(t *testing.T) {
	t.Run("offline root and project boards", func(t *testing.T) {
		data := t.TempDir()
		for k, v := range map[string]string{
			"KANBAN_DATA_DIR": data, "KANBAN_URL": "", "KANBAN_API_URL": "",
			"KANBAN_BOARD_ID": "", "KANBAN_SESSION_ID": "", "KANBAN_PROJECT_BOARDS": "", "KANBAN_ACTOR": "",
		} {
			t.Setenv(k, v)
		}
		mainRepo := t.TempDir()
		mustGit(t, mainRepo, "init", "-q")
		mustGit(t, mainRepo, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "initial")

		projectMain := filepath.Join(mainRepo, "sub")
		if err := os.MkdirAll(projectMain, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(projectMain, "README.md"), []byte("sub\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, mainRepo, "add", "sub/README.md")
		mustGit(t, mainRepo, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "add sub")

		wt := filepath.Join(t.TempDir(), "wt")
		mustGit(t, mainRepo, "worktree", "add", "-q", "-b", "wt-branch", wt)

		// Init root and project boards in the main checkout only (absent in wt).
		mustFiles(t, mainRepo, "init", "--name", "Root")
		mustFiles(t, mainRepo, "new", "Root ticket")
		mustFiles(t, projectMain, "init", "--name", "Sub")
		mustFiles(t, projectMain, "new", "Sub ticket")

		for _, tc := range []struct {
			name     string
			mainRoot string
			wtRoot   string
			slug     string
		}{
			{"root board", mainRepo, wt, "root-ticket"},
			{"project board", projectMain, filepath.Join(wt, "sub"), "sub-ticket"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Chdir(tc.wtRoot)
				// Relative path inside the linked worktree for attach.
				if err := os.WriteFile("evidence.log", []byte("ok\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				var shown ticketJSON
				if err := json.Unmarshal([]byte(mustFiles(t, tc.wtRoot, "show", tc.slug, "--json")), &shown); err != nil {
					t.Fatal(err)
				}
				if shown.Slug != tc.slug {
					t.Fatalf("show slug = %q, want %q", shown.Slug, tc.slug)
				}
				mustFiles(t, tc.wtRoot, "note", tc.slug, "from linked worktree")
				mustFiles(t, tc.wtRoot, "attach", tc.slug, "evidence.log", "--kind", "log")

				s, err := board.Open(tc.mainRoot)
				if err != nil {
					t.Fatal(err)
				}
				got, err := s.Get(tc.slug)
				if err != nil {
					t.Fatal(err)
				}
				if len(got.Notes) != 1 || got.Notes[0].Text != "from linked worktree" {
					t.Fatalf("main checkout notes = %+v, want note from linked worktree", got.Notes)
				}
				if len(got.Attachments) != 1 || got.Attachments[0].Kind != "log" {
					t.Fatalf("main checkout attachments = %+v, want evidence.log", got.Attachments)
				}
				if _, err := os.Stat(filepath.Join(tc.wtRoot, board.Dir)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("worktree unexpectedly got %s", board.Dir)
				}
			})
		}

		// When neither worktree nor main checkout has a board, fail with ErrNoBoard
		// and a message saying what to run.
		noBoardSub := filepath.Join(wt, "empty")
		if err := os.MkdirAll(noBoardSub, 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := runFiles(t, noBoardSub, "show", "missing")
		if err == nil || !errors.Is(err, board.ErrNoBoard) {
			t.Fatalf("missing worktree board err = %v, want wrapped ErrNoBoard", err)
		}
		if !strings.Contains(err.Error(), "kanban files init") || !strings.Contains(err.Error(), filepath.Join(mainRepo, "empty")) {
			t.Fatalf("missing worktree board err = %q, want exact command and main checkout path", err.Error())
		}
		t.Setenv("KANBAN_SESSION_ID", "99")
		_, err = runFiles(t, noBoardSub, "note", "missing", "hi")
		if err == nil || !errors.Is(err, board.ErrNoBoard) {
			t.Fatalf("session missing worktree board err = %v, want wrapped ErrNoBoard", err)
		}
		if !strings.Contains(err.Error(), "omit --root") {
			t.Fatalf("session missing worktree board err = %q, want guidance to omit --root", err.Error())
		}
	})

	t.Run("server fallback for root and project boards including stale worktree mirror", func(t *testing.T) {
		env := kanbantest.New(t)
		ctx := context.Background()
		projectMain := filepath.Join(env.RepoPath, "game")
		if err := os.MkdirAll(projectMain, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(projectMain, "README.md"), []byte("game\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, env.RepoPath, "add", "game/README.md")
		mustGit(t, env.RepoPath, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "add game")

		mk := func(name, projectDir, slug string) *db.Board {
			b := &db.Board{Name: name, Slug: name, RepoPath: env.RepoPath, ProjectDir: projectDir,
				WorktreeRoot: filepath.Join(env.Dir, "wt-"+name), BaseBranch: "main"}
			if err := env.Store.CreateBoard(ctx, b); err != nil {
				t.Fatal(err)
			}
			cols, err := env.Store.ListColumns(ctx, b.ID)
			if err != nil || len(cols) == 0 {
				t.Fatalf("columns = %v, %v", cols, err)
			}
			tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: name + " ticket", Slug: slug}
			if err := env.Store.CreateTicket(ctx, tk); err != nil {
				t.Fatal(err)
			}
			return b
		}
		rootBoard := mk("root", "", "root-srv-ticket")
		projBoard := mk("game", "game", "game-srv-ticket")

		wt := filepath.Join(env.Dir, "worktrees", "linked-wt")
		mustGit(t, env.RepoPath, "worktree", "add", "-q", "-b", "wt-srv", wt)
		// Plant a stale .board/ in the linked worktree for the root board;
		// session edits with --root wt must still go through the server.
		if _, err := board.Init(wt, board.Board{Name: "Stale", Columns: []string{"Backlog"}}); err != nil {
			t.Fatal(err)
		}
		staleStore, err := board.Open(wt)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := staleStore.Create(board.Ticket{Title: "Root srv ticket", Column: "Backlog"}, "stale"); err != nil {
			t.Fatal(err)
		}

		// Another repo's linked worktree must not get server fallback for edits.
		otherRepo := t.TempDir()
		mustGit(t, otherRepo, "init", "-q")
		mustGit(t, otherRepo, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "initial")
		otherWt := filepath.Join(t.TempDir(), "other-wt")
		mustGit(t, otherRepo, "worktree", "add", "-q", "-b", "other-br", otherWt)

		t.Setenv("KANBAN_DATA_DIR", env.Dir)
		t.Setenv("KANBAN_URL", "")
		t.Setenv("KANBAN_API_URL", env.Server.URL)
		t.Setenv("KANBAN_SESSION_ID", "77")
		t.Setenv("KANBAN_BOARD_ID", strconv.FormatInt(rootBoard.ID, 10))
		t.Setenv("KANBAN_PROJECT_BOARDS", strconv.FormatInt(projBoard.ID, 10))
		t.Setenv("KANBAN_ACTOR", "worker")

		for _, tc := range []struct {
			name     string
			mainRoot string
			wtRoot   string
			slug     string
			stale    bool
		}{
			{"root board with stale worktree board", env.RepoPath, wt, "root-srv-ticket", true},
			{"project board without mirror", projectMain, filepath.Join(wt, "game"), "game-srv-ticket", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if err := os.RemoveAll(filepath.Join(tc.mainRoot, board.Dir)); err != nil {
					t.Fatal(err)
				}
				t.Chdir(tc.wtRoot)
				logPath := filepath.Join(tc.wtRoot, "run.log")
				if err := os.WriteFile(logPath, []byte("ok\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				var shown ticketJSON
				if err := json.Unmarshal([]byte(mustFiles(t, tc.wtRoot, "show", tc.slug, "--json")), &shown); err != nil {
					t.Fatal(err)
				}
				if shown.Slug != tc.slug {
					t.Fatalf("show slug = %q, want %q", shown.Slug, tc.slug)
				}
				mustFiles(t, tc.wtRoot, "note", tc.slug, "via server from wt")
				mustFiles(t, tc.wtRoot, "attach", tc.slug, logPath, "--kind", "log")

				s, err := board.Open(tc.mainRoot)
				if err != nil {
					t.Fatal(err)
				}
				got, err := s.Get(tc.slug)
				if err != nil {
					t.Fatal(err)
				}
				if len(got.Notes) != 1 || got.Notes[0].Text != "via server from wt" {
					t.Fatalf("server board notes = %+v, want note via server from wt", got.Notes)
				}
				if len(got.Attachments) != 1 || got.Attachments[0].Kind != "log" {
					t.Fatalf("server board attachments = %+v, want run.log", got.Attachments)
				}
				if tc.stale {
					staleTk, err := staleStore.Get(tc.slug)
					if err != nil {
						t.Fatal(err)
					}
					if len(staleTk.Notes) != 0 || len(staleTk.Attachments) != 0 {
						t.Fatalf("stale worktree copy was mutated: %+v", staleTk)
					}
				}
			})
		}

		// Another repo's worktree must fail rather than writing to the session board.
		if out, err := runFiles(t, otherWt, "note", "root-srv-ticket", "wrong board"); err == nil {
			t.Fatalf("note on unrelated worktree succeeded: %s", out)
		}
	})
}
