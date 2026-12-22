package session

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
)

func TestReviewerSpecReadOnlyAndCleanEnv(t *testing.T) {
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	repo := t.TempDir()
	worktree := filepath.Join(t.TempDir(), "worktree")
	m := &Manager{}
	b := &db.Board{RepoPath: repo, BaseBranch: "main"}
	spec, err := m.ReviewerSpec(b, worktree)
	if err != nil {
		t.Fatal(err)
	}
	if cfg := spec.Env["OPENCODE_CONFIG_CONTENT"]; !strings.Contains(cfg, `"auto-review"`) || !strings.Contains(cfg, `"action":"read"`) {
		t.Fatalf("reviewer config lacks read-only auto-review agent: %s", cfg)
	}
	if spec.Direct {
		t.Fatal("reviewer sandbox should use bwrap by default")
	}
	if slices.Contains(spec.Binds, repo) || slices.Contains(spec.Binds, worktree) {
		t.Fatalf("reviewer binds %v must not mount repo/worktree read-write", spec.Binds)
	}
	if !slices.Contains(spec.ROBinds, repo) || !slices.Contains(spec.ROBinds, worktree) {
		t.Fatalf("reviewer ro binds %v must include repo and worktree", spec.ROBinds)
	}
	if !slices.Contains(spec.UnsetPrefixes, "KANBAN_") {
		t.Fatalf("reviewer unset prefixes = %v, want KANBAN_", spec.UnsetPrefixes)
	}
	if _, ok := spec.Env["KANBAN_SESSION_ID"]; ok {
		t.Fatalf("reviewer env should not carry KANBAN_SESSION_ID: %v", spec.Env)
	}
}

func TestReviewerSpecForModelIsolatesModelState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	repo := t.TempDir()
	worktree := filepath.Join(t.TempDir(), "worktree")
	m := &Manager{}
	b := &db.Board{RepoPath: repo, BaseBranch: "main"}
	spec, err := m.ReviewerSpecForModel(b, worktree, "opencode-go/gpt-6-luna#xhigh", "auto-review-42")
	if err != nil {
		t.Fatal(err)
	}
	if cfg := spec.Env["OPENCODE_CONFIG_CONTENT"]; !strings.Contains(cfg, `"model":"opencode-go/gpt-6-luna#xhigh"`) || !strings.Contains(cfg, `"auto-review"`) {
		t.Fatalf("reviewer config mismatch: %s", cfg)
	}
	stateHome := spec.Env["XDG_STATE_HOME"]
	if !strings.HasPrefix(stateHome, filepath.Join(home, ".cache", "kanban", "opencode-state")) {
		t.Fatalf("XDG_STATE_HOME = %q, want under ~/.cache/kanban/opencode-state", stateHome)
	}
}
