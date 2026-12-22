package server

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

type reviewFixture struct {
	env   *kanbantest.Env
	board *db.Board
	slug  string
}

func setupReviewFixture(t *testing.T, slug string) reviewFixture {
	t.Helper()
	env := kanbantest.New(t)
	b := &db.Board{
		Name:         "Review Board",
		Slug:         "review-board",
		RepoPath:     env.RepoPath,
		WorktreeRoot: filepath.Join(env.Dir, "worktrees"),
		BaseBranch:   "main",
	}
	if err := env.Store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	cols, err := env.Store.ListColumns(context.Background(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[2].ID, Title: "Fix login", Slug: slug}
	if err := env.Store.CreateTicket(context.Background(), tk); err != nil {
		t.Fatal(err)
	}

	baseFile := filepath.Join(env.RepoPath, "app.txt")
	if err := os.WriteFile(baseFile, []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kanbantest.MustGit(t, env.RepoPath, "add", "app.txt")
	kanbantest.MustGit(t, env.RepoPath, "commit", "-q", "-m", "Add app")

	branch := "kanban/" + b.Slug + "/" + slug
	kanbantest.MustGit(t, env.RepoPath, "checkout", "-q", "-b", branch)
	if err := os.WriteFile(baseFile, []byte("base\nlogin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kanbantest.MustGit(t, env.RepoPath, "commit", "-q", "-am", "Add login")
	if err := os.WriteFile(baseFile, []byte("base\nlogin\nlogout\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kanbantest.MustGit(t, env.RepoPath, "commit", "-q", "-am", "Add logout")
	kanbantest.MustGit(t, env.RepoPath, "checkout", "-q", "main")

	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.Name
	}
	fs, err := board.Init(env.RepoPath, board.Board{Name: b.Name, Columns: names})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(-time.Hour)
	if _, err := fs.Put(slug, "worker", func(ft *board.Ticket, _ bool) error {
		ft.Title = "Fix login"
		ft.Column = "Doing"
		ft.Created = now
		ft.Notes = []board.Note{
			{At: now, Author: "director", Text: "Please keep it small"},
			{At: now.Add(time.Minute), Author: "worker", Text: "Review: login works, tests pass"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return reviewFixture{env: env, board: b, slug: slug}
}

func TestTicketReviewAgainstInMemoryServer(t *testing.T) {
	f := setupReviewFixture(t, "fix-login")
	var out bytes.Buffer
	c := client.New(f.env.Server.URL, nil)
	if err := runTicketReview(t.Context(), c, &out, f.board.ID, f.slug, true); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	var rev ticketReview
	if err := json.Unmarshal(out.Bytes(), &rev); err != nil {
		t.Fatalf("review JSON = %q: %v", out.String(), err)
	}
	if rev.Ticket.Slug != "fix-login" || rev.Ticket.Title != "Fix login" || rev.Ticket.Column != "Doing" || rev.Ticket.ID == 0 {
		t.Fatalf("ticket = %+v", rev.Ticket)
	}
	if rev.Branch != "kanban/review-board/fix-login" || rev.BaseBranch != "main" {
		t.Fatalf("branch/base = %q/%q", rev.Branch, rev.BaseBranch)
	}
	if len(rev.Commits) != 2 || !strings.Contains(rev.Commits[0], "Add logout") || !strings.Contains(rev.Commits[1], "Add login") {
		t.Fatalf("commits = %v", rev.Commits)
	}
	if !strings.Contains(rev.Diffstat, "app.txt") || !strings.Contains(rev.Diffstat, "2 ++") {
		t.Fatalf("diffstat = %q", rev.Diffstat)
	}
	if !rev.RebaseClean || rev.RebaseError != "" {
		t.Fatalf("rebase clean = %v err = %q", rev.RebaseClean, rev.RebaseError)
	}
	if rev.ActiveSession != nil {
		t.Fatalf("active session = %+v, want none", rev.ActiveSession)
	}
	if rev.LastWorkerNote == nil || rev.LastWorkerNote.Author != "worker" || rev.LastWorkerNote.Text != "Review: login works, tests pass" {
		t.Fatalf("last worker note = %+v", rev.LastWorkerNote)
	}

	out.Reset()
	if err := runTicketReview(t.Context(), c, &out, f.board.ID, f.slug, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"Fix login", "Doing", "kanban/review-board/fix-login", "Add login", "app.txt", "rebase: clean", "last worker note:", "Review: login works", "tokens: unknown"} {
		if !strings.Contains(text, want) {
			t.Errorf("review text missing %q:\n%s", want, text)
		}
	}
}

func TestTicketReviewShowsTokensByModel(t *testing.T) {
	f := setupReviewFixture(t, "fix-login")
	tickets, err := f.env.Store.ListTickets(t.Context(), f.board.ID)
	if err != nil || len(tickets) != 1 {
		t.Fatalf("tickets = %v, %v", tickets, err)
	}
	id, start := tickets[0].ID, time.Now().Add(-2*time.Hour)
	for _, run := range []string{"a", "b"} {
		if err := f.env.Store.OpenAttempt(t.Context(), id, db.Attempt{RunID: run, Harness: "claude", StartedAt: start}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.env.Store.CloseAttempt(t.Context(), run, db.AttemptFinished, start.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.env.Store.ReplaceTicketUsage(t.Context(), id, []db.TokenUsage{
		{Role: db.UsageWorker, Harness: "claude", Conversation: "s", RunID: "a", Model: "claude-opus-5-6", Day: 20808, Calls: 2, Input: 1_000_000, CacheRead: 5_000_000, Output: 100_000, FirstAt: start, LastAt: start},
		{Role: db.UsageReview, Harness: "opencode", Conversation: "r", Model: "space-bunny", Day: 20808, Calls: 1, Input: 1500, Output: 20, FirstAt: start, LastAt: start},
	}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runTicketReview(t.Context(), client.New(f.env.Server.URL, nil), &out, f.board.ID, f.slug, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"cost: at least $7.00\nwork: $7.00\n  claude-opus-5-6: $7.00; 1.00M new in, 5.00M cache read, 0 cache written, 100.0K out\n",
		"automatic reviews: no list price\n  space-bunny: no list price; 1.5K new in",
		"estimates at public API list prices",
		"Partly known, so the real figures are higher. No tokens on record for 1 of 2 attempts.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("review text missing %q:\n%s", want, out.String())
		}
	}
}

func TestTicketReviewReportsRebaseConflicts(t *testing.T) {
	f := setupReviewFixture(t, "conflict-ticket")
	if err := os.WriteFile(filepath.Join(f.env.RepoPath, "app.txt"), []byte("main moved on\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kanbantest.MustGit(t, f.env.RepoPath, "commit", "-q", "-am", "Main side change")

	var out bytes.Buffer
	c := client.New(f.env.Server.URL, nil)
	if err := runTicketReview(t.Context(), c, &out, f.board.ID, f.slug, true); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	var rev ticketReview
	if err := json.Unmarshal(out.Bytes(), &rev); err != nil {
		t.Fatal(err)
	}
	if rev.RebaseClean {
		t.Fatalf("rebase_clean = true, want conflict: %+v", rev)
	}
	if !strings.Contains(rev.RebaseError, "conflict") {
		t.Fatalf("rebase_error = %q", rev.RebaseError)
	}
	if len(rev.Commits) != 2 || !strings.Contains(rev.Diffstat, "app.txt") {
		t.Fatalf("summary missing despite conflict: %+v", rev)
	}
}
