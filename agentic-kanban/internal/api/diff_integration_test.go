package api_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
)

func TestSessionDiffIntegration(t *testing.T) {
	env := newEnv(t)
	board := env.seedBoard("diff-board")
	ticket := env.seedTicket(board, "Diff Ticket")

	wt := filepath.Join(env.dir, "wt", "diff-ticket")
	cmd := exec.Command("git", "-C", env.repoPath, "worktree", "add", "-b", "kanban/diff-board/diff-ticket", wt, "main")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	sess := &db.Session{
		TicketID:     ticket.ID,
		WorktreePath: wt,
		BranchName:   "kanban/diff-board/diff-ticket",
		Status:       db.SessionStatusStopped,
	}
	if err := env.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}

	type diffResp struct {
		Base  string `json:"base"`
		Patch string `json:"patch"`
	}
	diffURL := fmt.Sprintf("/api/sessions/%d/diff", sess.ID)

	// Clean worktree returns an empty patch against the base branch.
	resp := env.get(diffURL)
	assertStatus(t, resp, 200)
	clean := decodeJSON[diffResp](t, resp)
	if clean.Base != "main" {
		t.Fatalf("base = %q, want %q", clean.Base, "main")
	}
	if clean.Patch != "" {
		t.Fatalf("expected empty patch on clean worktree, got:\n%s", clean.Patch)
	}

	// Modify an existing file and add a new file in the worktree.
	if err := os.WriteFile(filepath.Join(wt, "README.md"), []byte("# Updated\nline two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "added.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	resp = env.get(diffURL)
	assertStatus(t, resp, 200)
	dirty := decodeJSON[diffResp](t, resp)
	if !strings.Contains(dirty.Patch, "README.md") || !strings.Contains(dirty.Patch, "+# Updated") {
		t.Fatalf("expected README.md diff in patch, got:\n%s", dirty.Patch)
	}
	if !strings.Contains(dirty.Patch, "added.txt") || !strings.Contains(dirty.Patch, "+hello world") {
		t.Fatalf("expected added.txt diff in patch, got:\n%s", dirty.Patch)
	}

	// Removed worktree (e.g. after landing) returns an empty patch instead of 500.
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	resp = env.get(diffURL)
	assertStatus(t, resp, 200)
	gone := decodeJSON[diffResp](t, resp)
	if gone.Patch != "" {
		t.Fatalf("expected empty patch when worktree is gone, got:\n%s", gone.Patch)
	}
}
