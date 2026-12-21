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

func TestSessionDiffHidesKanbanWrittenHookFiles(t *testing.T) {
	type diffResp struct {
		Base  string `json:"base"`
		Patch string `json:"patch"`
	}

	t.Run("hides kanban-written untracked files and keeps other untracked files", func(t *testing.T) {
		redirectUserConfig(t)
		env := newEnv(t)
		board := env.seedBoard("diff-hooks")
		ticket := env.seedTicket(board, "Hooks Ticket")

		resp := env.post(fmt.Sprintf("/api/tickets/%d/session", ticket.ID), nil)
		assertStatus(t, resp, 201)
		sess := decodeJSON[db.Session](t, resp)

		// Session creation wrote .claude/settings.local.json and .agents/hooks.json;
		// neither should appear in the review diff.
		diffURL := fmt.Sprintf("/api/sessions/%d/diff", sess.ID)
		resp = env.get(diffURL)
		assertStatus(t, resp, 200)
		clean := decodeJSON[diffResp](t, resp)
		if clean.Patch != "" {
			t.Fatalf("expected empty patch for fresh session worktree, got:\n%s", clean.Patch)
		}

		// Another untracked file must still appear while the kanban-written files stay hidden.
		writeFile(t, sess.WorktreePath, "added.txt", "real change\n")
		resp = env.get(diffURL)
		assertStatus(t, resp, 200)
		dirty := decodeJSON[diffResp](t, resp)
		if !strings.Contains(dirty.Patch, "added.txt") || !strings.Contains(dirty.Patch, "+real change") {
			t.Fatalf("expected added.txt in patch, got:\n%s", dirty.Patch)
		}
		for _, hidden := range []string{".claude/settings.local.json", ".agents/hooks.json"} {
			if strings.Contains(dirty.Patch, hidden) {
				t.Fatalf("expected kanban-written %s to stay hidden, got:\n%s", hidden, dirty.Patch)
			}
		}

		// Committing a kanban-written file makes it part of the branch diff, so it must show.
		mustGit(t, sess.WorktreePath, "add", "--", ".agents/hooks.json")
		mustGit(t, sess.WorktreePath, "commit", "-q", "-m", "track hooks")
		resp = env.get(diffURL)
		assertStatus(t, resp, 200)
		committed := decodeJSON[diffResp](t, resp)
		if !strings.Contains(committed.Patch, ".agents/hooks.json") {
			t.Fatalf("expected committed .agents/hooks.json in patch, got:\n%s", committed.Patch)
		}
		if strings.Contains(committed.Patch, ".claude/settings.local.json") {
			t.Fatalf("expected untracked .claude/settings.local.json to stay hidden, got:\n%s", committed.Patch)
		}
	})

	t.Run("shows user untracked file at same path", func(t *testing.T) {
		redirectUserConfig(t)
		env := newEnv(t)
		board := env.seedBoard("diff-user-hooks")
		ticket := env.seedTicket(board, "User Hooks Ticket")

		resp := env.post(fmt.Sprintf("/api/tickets/%d/session", ticket.ID), nil)
		assertStatus(t, resp, 201)
		sess := decodeJSON[db.Session](t, resp)

		// Replace the settings file with user content (different from kanban's template).
		writeFile(t, sess.WorktreePath, ".claude/settings.local.json", `{"permissions":{"allow":["Bash"]}}`+"\n")

		diffURL := fmt.Sprintf("/api/sessions/%d/diff", sess.ID)
		resp = env.get(diffURL)
		assertStatus(t, resp, 200)
		got := decodeJSON[diffResp](t, resp)
		if !strings.Contains(got.Patch, ".claude/settings.local.json") || !strings.Contains(got.Patch, "permissions") {
			t.Fatalf("expected user-owned .claude/settings.local.json in patch, got:\n%s", got.Patch)
		}
		if strings.Contains(got.Patch, ".agents/hooks.json") {
			t.Fatalf("expected kanban-written .agents/hooks.json to stay hidden, got:\n%s", got.Patch)
		}
	})

	t.Run("shows tracked settings file with changes", func(t *testing.T) {
		redirectUserConfig(t)
		env := newEnv(t)
		// Modify the tracked settings file in the repo before creating the session.
		if err := os.MkdirAll(filepath.Join(env.repoPath, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		commitFile(t, env.repoPath, ".claude/settings.local.json", `{"tracked":true}`+"\n", "track claude settings")
		board := env.seedBoard("diff-tracked-settings")
		ticket := env.seedTicket(board, "Tracked Settings Ticket")

		resp := env.post(fmt.Sprintf("/api/tickets/%d/session", ticket.ID), nil)
		assertStatus(t, resp, 201)
		sess := decodeJSON[db.Session](t, resp)

		// Modify the tracked settings file in the worktree.
		writeFile(t, sess.WorktreePath, ".claude/settings.local.json", `{"tracked":false}`+"\n")

		diffURL := fmt.Sprintf("/api/sessions/%d/diff", sess.ID)
		resp = env.get(diffURL)
		assertStatus(t, resp, 200)
		got := decodeJSON[diffResp](t, resp)
		if !strings.Contains(got.Patch, ".claude/settings.local.json") || !strings.Contains(got.Patch, `+{"tracked":false}`) {
			t.Fatalf("expected tracked .claude/settings.local.json change in patch, got:\n%s", got.Patch)
		}
		if strings.Contains(got.Patch, ".agents/hooks.json") {
			t.Fatalf("expected kanban-written .agents/hooks.json to stay hidden, got:\n%s", got.Patch)
		}
	})

	t.Run("hides kanban-written files under project_dir", func(t *testing.T) {
		redirectUserConfig(t)
		env := newEnv(t)
		if err := os.MkdirAll(filepath.Join(env.repoPath, "services", "api"), 0o755); err != nil {
			t.Fatal(err)
		}
		commitFile(t, env.repoPath, "services/api/main.go", "package api\n", "add subproject")
		board := &db.Board{
			Name:         "diff-monorepo",
			Slug:         "diff-monorepo",
			RepoPath:     env.repoPath,
			WorktreeRoot: filepath.Join(env.dir, "worktrees", "diff-monorepo"),
			BaseBranch:   "main",
			ProjectDir:   "services/api",
		}
		if err := env.store.CreateBoard(t.Context(), board); err != nil {
			t.Fatal(err)
		}
		ticket := env.seedTicket(board, "Monorepo Hooks Ticket")

		resp := env.post(fmt.Sprintf("/api/tickets/%d/session", ticket.ID), nil)
		assertStatus(t, resp, 201)
		sess := decodeJSON[db.Session](t, resp)

		diffURL := fmt.Sprintf("/api/sessions/%d/diff", sess.ID)
		resp = env.get(diffURL)
		assertStatus(t, resp, 200)
		clean := decodeJSON[diffResp](t, resp)
		if clean.Patch != "" {
			t.Fatalf("expected empty patch for monorepo session worktree, got:\n%s", clean.Patch)
		}
	})
}
