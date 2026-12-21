package api

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/session"
)

func runArchiveCleanupGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func TestArchivedCleanupRechecksArchivedState(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	repo := filepath.Join(t.TempDir(), "repo")
	runArchiveCleanupGit(t, "", "init", "-q", "-b", "main", repo)
	runArchiveCleanupGit(t, repo, "config", "user.email", "test@example.com")
	runArchiveCleanupGit(t, repo, "config", "user.name", "Test")
	runArchiveCleanupGit(t, repo, "commit", "--allow-empty", "-qm", "init")

	b := &db.Board{
		Name:         "Archive Race",
		Slug:         "archive-race",
		RepoPath:     repo,
		WorktreeRoot: filepath.Join(t.TempDir(), "worktrees"),
		BaseBranch:   "main",
	}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "One", Slug: "one"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(b.WorktreeRoot, "one")
	branch := "kanban/archive-race/one"
	runArchiveCleanupGit(t, repo, "worktree", "add", "-q", "-b", branch, wt, "main")
	sess := &db.Session{
		TicketID:     tk.ID,
		WorktreePath: wt,
		BranchName:   branch,
		Status:       db.SessionStatusStopped,
	}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}

	h := &handlers{
		store:    store,
		sessions: session.NewManager(store, hooks.NewRunner(store)),
		bus:      NewEventBus(),
	}

	// The archive write landed, but an unarchive won before cleanup ran.
	if err := store.ArchiveTicket(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.UnarchiveTicket(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	h.cleanupArchivedSessionForTicket(ctx, tk.ID)

	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("cleanup removed worktree of unarchived ticket: %v", err)
	}
	if out, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).CombinedOutput(); err != nil {
		t.Fatalf("cleanup deleted branch of unarchived ticket: %v: %s", err, out)
	}
	got, err := store.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WorktreeCleanedAt != nil {
		t.Fatalf("cleanup marked unarchived session cleaned up: %v", got.WorktreeCleanedAt)
	}

	// With no unarchive, the same cleanup removes the clean merged worktree.
	if err := store.ArchiveTicket(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	h.cleanupArchivedSessionForTicket(ctx, tk.ID)
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("archived clean merged worktree still exists: %v", err)
	}
	if out, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).CombinedOutput(); err == nil {
		t.Fatalf("archived merged branch still exists: %s", strings.TrimSpace(string(out)))
	}
}
