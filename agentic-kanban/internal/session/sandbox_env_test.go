package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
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
	for _, dir := range []string{wantTools, wantCache, filepath.Join(home, "go", "pkg", "sumdb")} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Errorf("cache dir %q not created: %v", dir, err)
		}
	}
	if got, want := spec.Env["GOPATH"], filepath.Join(home, "go"); got != want {
		t.Errorf("GOPATH = %q, want %q", got, want)
	}
	// The dirs must be inside a writable bind, never under read-only
	// ~/.local/share or ~/.go.
	if cache := filepath.Join(home, ".cache"); !slices.Contains(spec.Binds, cache) {
		t.Errorf("session Binds = %v; missing writable ~/.cache for uv", spec.Binds)
	}
	for _, bind := range spec.Binds {
		if filepath.Clean(bind) == filepath.Join(home, ".local", "share") {
			t.Errorf("session made ~/.local/share writable: %v", spec.Binds)
		}
		if filepath.Clean(bind) == filepath.Join(home, ".go") {
			t.Errorf("session made ~/.go writable: %v", spec.Binds)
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

func TestEveryHarnessLaunchEnvIncludesKanbanOnPath(t *testing.T) {
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localBin, "kanban"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	agentBin := filepath.Join(t.TempDir(), "agents-bin")
	if err := os.MkdirAll(agentBin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, h := range harness.Registry {
		if err := os.WriteFile(filepath.Join(agentBin, h.PTYCommand[0]), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(harness.AgentsBinEnv, agentBin)
	// Minimal systemd-style PATH without ~/.local/bin.
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("__NIXOS_SET_ENVIRONMENT_DONE", "")

	worktree := t.TempDir()
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	board := &db.Board{Name: "Harnesses", Slug: "harnesses", RepoPath: worktree, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), board); err != nil {
		t.Fatal(err)
	}

	// Write a repo config that sets __NIXOS_SET_ENVIRONMENT_DONE="" to verify
	// ApplyCLIEnv still guards NixOS login shells from wiping PATH, and
	// ro-binds agentBin (which lives under /tmp in tests; bwrap mounts an
	// empty tmpfs over /tmp).
	tomlCfg := "[sandbox]\nro_binds = [" + `"` + filepath.ToSlash(agentBin) + `"` + "]\nenv = { __NIXOS_SET_ENVIRONMENT_DONE = \"\" }\n"
	if err := os.WriteFile(filepath.Join(worktree, ".kanban.toml"), []byte(tomlCfg), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, direct := range []bool{false, true} {
		mode := "bwrap"
		if direct {
			mode = "direct"
		}
		m := &Manager{store: store, stateDir: t.TempDir(), direct: direct, sandboxes: map[int64]*sandbox.Sandbox{}}
		sess := &db.Session{ID: 19, WorktreePath: worktree}
		baseSpec, err := m.sandboxSpec(context.Background(), board, sess, ResolvedPaths{RepoPath: worktree, HasRepo: true}, worktree)
		if err != nil {
			t.Fatalf("%s sandboxSpec: %v", mode, err)
		}
		sbID := "sbx-harness-test"
		sess.ContainerID = &sbID
		m.sandboxes[sess.ID] = &sandbox.Sandbox{ID: sbID, Spec: baseSpec}

		for _, h := range harness.Registry {
			t.Run(mode+"/"+h.ID, func(t *testing.T) {
				cmd, err := harness.ResolveCommand(h.PTYCommand)
				if err != nil {
					t.Fatal(err)
				}
				agentSB, agentCmd, err := m.workerAgentContext(context.Background(), sess, h.ID, cmd, worktree)
				if err != nil {
					t.Fatalf("workerAgentContext: %v", err)
				}
				cmdArgv, _, cmdEnv, err := agentSB.PTYCommand(agentCmd, worktree, nil)
				if err != nil {
					t.Fatalf("PTYCommand: %v", err)
				}
				env := map[string]string{}
				for _, kv := range cmdEnv {
					if k, v, ok := strings.Cut(kv, "="); ok {
						env[k] = v
					}
				}
				found := false
				for _, p := range filepath.SplitList(env["PATH"]) {
					if filepath.Clean(p) == filepath.Clean(localBin) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("PATH = %q, missing %q", env["PATH"], localBin)
				}
				if env["__NIXOS_SET_ENVIRONMENT_DONE"] != "1" {
					t.Errorf("__NIXOS_SET_ENVIRONMENT_DONE = %q, want 1", env["__NIXOS_SET_ENVIRONMENT_DONE"])
				}
				if env["PREK_ALLOW_NO_CONFIG"] != "1" {
					t.Errorf("PREK_ALLOW_NO_CONFIG = %q, want 1", env["PREK_ALLOW_NO_CONFIG"])
				}
				if h.ID == "codex" {
					if !slices.Contains(cmdArgv, `shell_environment_policy.inherit="all"`) {
						t.Errorf("codex argv = %q, missing shell_environment_policy.inherit=all", cmdArgv)
					}
					for k, v := range sandbox.CacheEnv(home) {
						want := `shell_environment_policy.set.` + k + `="` + v + `"`
						if !slices.Contains(cmdArgv, want) {
							t.Errorf("codex argv = %q, missing %q", cmdArgv, want)
						}
					}
				}
			})
		}
	}
}

func TestAgentsBinDirROBoundInDefaultProfileOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	agentsBin := filepath.Join(home, ".local", "share", "kanban", "agents", "bin")
	if err := os.MkdirAll(agentsBin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(harness.AgentsBinEnv, agentsBin)

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	board := &db.Board{Name: "Agents", Slug: "agents", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), board); err != nil {
		t.Fatal(err)
	}
	m := &Manager{store: store, stateDir: t.TempDir()}
	sess := &db.Session{ID: 21, WorktreePath: repo}
	paths := ResolvedPaths{RepoPath: repo, HasRepo: true}

	worker, err := m.sandboxSpec(context.Background(), board, sess, paths, repo)
	if err != nil {
		t.Fatal(err)
	}
	standalone, err := m.StandaloneSpec(context.Background(), board, repo, nil, nil, "director-1")
	if err != nil {
		t.Fatal(err)
	}
	reviewer, err := m.ReviewerSpec(board, repo, "auto-review-21")
	if err != nil {
		t.Fatal(err)
	}
	for label, spec := range map[string]sandbox.Spec{"worker": worker, "standalone": standalone, "reviewer": reviewer} {
		if !slices.Contains(spec.ROBinds, agentsBin) {
			t.Errorf("%s default profile ROBinds = %v, missing %q", label, spec.ROBinds, agentsBin)
		}
		if slices.Contains(spec.Binds, agentsBin) {
			t.Errorf("%s default profile mounted %q read-write", label, agentsBin)
		}
	}

	// Restricted profile must continue hiding host paths under $HOME.
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte("[sandbox]\nprofile = \"restricted\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rWorker, err := m.sandboxSpec(context.Background(), board, sess, paths, repo)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(rWorker.ROBinds, agentsBin) {
		t.Errorf("restricted worker ROBinds = %v, unexpectedly added %q", rWorker.ROBinds, agentsBin)
	}
}

func TestStandaloneSpecKeepsCheckoutReadOnlyUnderMaskedHome(t *testing.T) {
	// Place home outside /tmp when possible so bwrap's private /tmp does not
	// hide the test checkout.
	var base string
	for _, candidate := range []string{"/var/tmp", "/dev/shm"} {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			//nolint:usetesting // bwrap mounts a private /tmp, so fixtures must live outside it.
			if d, err := os.MkdirTemp(candidate, "kanban-standalone-ro-*"); err == nil {
				base = d
				t.Cleanup(func() { _ = os.RemoveAll(d) })
				break
			}
		}
	}
	if base == "" {
		base = t.TempDir()
	}
	home := filepath.Join(base, "home")
	repo := filepath.Join(home, "code", "project")
	boardDir := filepath.Join(repo, ".board")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatal(err)
	}
	readme := filepath.Join(repo, "README.md")
	if err := os.WriteFile(readme, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", "/tmp")
	t.Setenv("KANBAN_CONFIG", filepath.Join(base, "missing.toml"))

	store, err := db.Open(filepath.Join(base, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	board := &db.Board{Name: "Proj", Slug: "proj", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), board); err != nil {
		t.Fatal(err)
	}
	m := &Manager{store: store, stateDir: filepath.Join(base, "state")}

	spec, err := m.StandaloneSpec(context.Background(), board, repo, []string{boardDir}, nil, "director-1")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spec.PreROBinds, repo) {
		t.Fatalf("StandaloneSpec PreROBinds = %v, missing read-only checkout %q", spec.PreROBinds, repo)
	}
	if slices.Contains(spec.Binds, repo) {
		t.Fatalf("StandaloneSpec Binds = %v, unexpectedly mounted checkout %q read-write", spec.Binds, repo)
	}
	if !slices.Contains(spec.Binds, boardDir) {
		t.Fatalf("StandaloneSpec Binds = %v, missing writable board dir %q", spec.Binds, boardDir)
	}

	// Director-shell style passes repo in binds: it must stay writable.
	shellSpec, err := m.StandaloneSpec(context.Background(), board, repo, []string{repo}, nil, "director-shell-1")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(shellSpec.PreROBinds, repo) {
		t.Fatalf("director-shell PreROBinds = %v, should not downgrade writable checkout %q", shellSpec.PreROBinds, repo)
	}

	if err := sandbox.Available(); err != nil {
		t.Skipf("bwrap not available: %v", err)
	}
	if out, err := exec.Command("bwrap", "--unshare-pid", "--ro-bind", "/", "/", "true").CombinedOutput(); err != nil {
		t.Skipf("bwrap cannot run in this environment: %v: %s", err, strings.TrimSpace(string(out)))
	}
	sb := &sandbox.Sandbox{ID: "standalone-ro-test", Spec: spec}
	script := `set -e; test "$(cat "$1")" = "hello"; ! sh -c 'echo x >> "$1"' _ "$1" 2>/dev/null; touch "$2/note.md"; echo ok`
	out, err := sb.Run(context.Background(), []string{"sh", "-c", script, "sh", readme, boardDir}, repo)
	if err != nil {
		t.Fatalf("director/staff standalone sandbox checkout check failed: %v\nout: %s", err, out)
	}
	if strings.TrimSpace(out) != "ok" {
		t.Fatalf("unexpected output: %q", out)
	}
}
