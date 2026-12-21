package session

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestWorkerSpecSetsWritableUVCacheEnvironment(t *testing.T) {
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	worktree := t.TempDir()
	m := &Manager{stateDir: t.TempDir()}
	paths := ResolvedPaths{MountPath: worktree}
	sess := &db.Session{ID: 7, WorktreePath: worktree}

	spec, err := m.sandboxSpec(context.Background(), nil, sess, paths, worktree)
	if err != nil {
		t.Fatal(err)
	}
	wantTools := filepath.Join(home, filepath.FromSlash(sandbox.UVToolDir))
	wantCache := filepath.Join(home, filepath.FromSlash(sandbox.UVCacheDir))
	if got := spec.Env["UV_TOOL_DIR"]; got != wantTools {
		t.Errorf("UV_TOOL_DIR = %q, want %q", got, wantTools)
	}
	if got := spec.Env["UV_CACHE_DIR"]; got != wantCache {
		t.Errorf("UV_CACHE_DIR = %q, want %q", got, wantCache)
	}
	for _, dir := range []string{wantTools, wantCache} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Errorf("uv cache dir %q not created: %v", dir, err)
		}
	}
	// The dirs must be inside a writable bind, never under read-only
	// ~/.local/share.
	if cache := filepath.Join(home, ".cache"); !slices.Contains(spec.Binds, cache) {
		t.Errorf("session Binds = %v; missing writable ~/.cache for uv", spec.Binds)
	}
	for _, bind := range spec.Binds {
		if filepath.Clean(bind) == filepath.Join(home, ".local", "share") {
			t.Errorf("session made ~/.local/share writable: %v", spec.Binds)
		}
	}
}
