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

func TestWorkerAndStandaloneSpecsIncludeCLIBinDirWithoutDuplication(t *testing.T) {
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	cliDir := filepath.Join(t.TempDir(), "cli-bin")
	if err := os.MkdirAll(cliDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliDir, "kanban"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	otherBin := filepath.Join(t.TempDir(), "other-bin")
	if err := os.MkdirAll(otherBin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", cliDir+string(os.PathListSeparator)+otherBin+string(os.PathListSeparator)+cliDir)

	worktree := t.TempDir()
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	board := &db.Board{Name: "CLI", Slug: "cli", RepoPath: worktree, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), board); err != nil {
		t.Fatal(err)
	}
	m := &Manager{store: store, stateDir: t.TempDir()}
	sess := &db.Session{ID: 11, WorktreePath: worktree}

	workerSpec, err := m.sandboxSpec(context.Background(), board, sess, ResolvedPaths{RepoPath: worktree, HasRepo: true}, worktree)
	if err != nil {
		t.Fatal(err)
	}
	standaloneSpec, err := m.StandaloneSpec(context.Background(), board, worktree, nil, nil, "director-1")
	if err != nil {
		t.Fatal(err)
	}
	for label, spec := range map[string]sandbox.Spec{"worker": workerSpec, "standalone": standaloneSpec} {
		count := 0
		for _, p := range filepath.SplitList(spec.Env["PATH"]) {
			if filepath.Clean(p) == filepath.Clean(cliDir) {
				count++
			}
		}
		if count != 1 {
			t.Errorf("%s PATH contains %q %d times, want 1: %q", label, cliDir, count, spec.Env["PATH"])
		}
		if spec.Env["__NIXOS_SET_ENVIRONMENT_DONE"] != "1" {
			t.Errorf("%s __NIXOS_SET_ENVIRONMENT_DONE = %q, want 1", label, spec.Env["__NIXOS_SET_ENVIRONMENT_DONE"])
		}
		if spec.Env["PREK_ALLOW_NO_CONFIG"] != "1" {
			t.Errorf("%s PREK_ALLOW_NO_CONFIG = %q, want 1", label, spec.Env["PREK_ALLOW_NO_CONFIG"])
		}
	}
}
