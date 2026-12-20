package server

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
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
}
