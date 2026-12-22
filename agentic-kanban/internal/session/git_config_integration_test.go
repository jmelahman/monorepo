package session

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/gittest"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestMain(m *testing.M) {
	for i, arg := range os.Args {
		if arg == "--pty-hold" {
			var specPath string
			for j := i + 1; j < len(os.Args)-1; j++ {
				if os.Args[j] == "--spec" {
					specPath = os.Args[j+1]
					break
				}
			}
			if err := ptyhold.Run(specPath); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	gittest.IsolateEnv()
	os.Exit(m.Run())
}

// runGitTest runs git in dir and fails the test on error. TestMain isolates
// the environment from the caller's git config, so repo-local identity is
// required for commits.
func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %q: %v: %s", strings.Join(args, " "), dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func runGitTestErr(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func initGitRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "init", "-q", "-b", "master")
	runGitTest(t, dir, "config", "user.name", "Seed")
	runGitTest(t, dir, "config", "user.email", "seed@example.com")
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "tracked.txt")
	runGitTest(t, dir, "commit", "-q", "-m", "init")
	return dir
}

// tempDirOutsideTmp creates a temp directory that bwrap's private /tmp still
// lets tests see: sandbox.Args mounts a tmpfs over /tmp, so a repo under /tmp
// would disappear inside the sandbox.
func tempDirOutsideTmp(t *testing.T) string {
	t.Helper()
	for _, base := range []string{"/var/tmp", "/dev/shm"} {
		if info, err := os.Stat(base); err != nil || !info.IsDir() {
			continue
		}
		//nolint:usetesting // bwrap mounts a private /tmp, so the repo must live outside it.
		dir, err := os.MkdirTemp(base, "kanban-sandbox-test-*")
		if err != nil {
			continue
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		return dir
	}
	t.Skip("no writable temp directory outside /tmp for the bwrap test")
	return ""
}

func TestGitConfigReadOnlyBinds(t *testing.T) {
	repo := initGitRepo(t, t.TempDir())
	config := filepath.Join(repo, ".git", "config")
	configWorktree := filepath.Join(repo, ".git", "config.worktree")
	if _, err := os.Stat(configWorktree); !os.IsNotExist(err) {
		t.Fatalf("fresh repo unexpectedly has config.worktree: %v", err)
	}
	got, err := gitConfigReadOnlyBinds(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got, config) || !slices.Contains(got, configWorktree) {
		t.Fatalf("gitConfigReadOnlyBinds(primary repo) = %v; want %q and %q", got, config, configWorktree)
	}
	if info, err := os.Stat(configWorktree); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Fatalf("config.worktree placeholder = %+v, %v; want empty regular file", info, err)
	}

	// A missing shared config is seeded and mounted read-only too; otherwise a
	// worker could create it through the writable .git bind.
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	got, err = gitConfigReadOnlyBinds(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got, config) {
		t.Fatalf("gitConfigReadOnlyBinds(missing config) = %v; want %q", got, config)
	}
	if info, err := os.Stat(config); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Fatalf("config placeholder = %+v, %v; want empty regular file", info, err)
	}
	const configBody = "[core]\n"
	if err := os.WriteFile(config, []byte(configBody), 0o644); err != nil {
		t.Fatal(err)
	}

	// An existing config must keep its contents.
	got, err = gitConfigReadOnlyBinds(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got, config) {
		t.Fatalf("gitConfigReadOnlyBinds = %v; want existing config %q", got, config)
	}
	if data, err := os.ReadFile(config); err != nil || string(data) != configBody {
		t.Fatalf("existing config changed to %q, %v; want %q", data, err, configBody)
	}

	// A linked worktree's .git is a file; resolving commondir must still find
	// the shared config in the main repo.
	wt := filepath.Join(t.TempDir(), "wt")
	runGitTest(t, repo, "worktree", "add", "-q", "-b", "ticket", wt, "master")
	got, err = gitConfigReadOnlyBinds(wt)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got, config) || !slices.Contains(got, configWorktree) {
		t.Fatalf("gitConfigReadOnlyBinds(linked worktree) = %v; want shared %q and %q", got, config, configWorktree)
	}

	// An existing config.worktree keeps its contents and is still mounted
	// read-only.
	const body = "[core]\n"
	if err := os.WriteFile(configWorktree, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = gitConfigReadOnlyBinds(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got, configWorktree) {
		t.Fatalf("gitConfigReadOnlyBinds = %v; want existing config.worktree %q", got, configWorktree)
	}
	if data, err := os.ReadFile(configWorktree); err != nil || string(data) != body {
		t.Fatalf("existing config.worktree changed to %q, %v; want %q", data, err, body)
	}

	// An unprotected (non-regular) config fails closed instead of silently
	// leaving the path writable in a sandbox.
	if err := os.Remove(configWorktree); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(configWorktree, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := gitConfigReadOnlyBinds(repo); err == nil {
		t.Fatalf("gitConfigReadOnlyBinds(non-regular config.worktree) = %v, nil; want error", got)
	}

	if got, err := gitConfigReadOnlyBinds(t.TempDir()); err != nil || got != nil {
		t.Fatalf("gitConfigReadOnlyBinds(non-repo) = %v, %v; want nil, nil", got, err)
	}
}

func TestWorkerAndStandaloneSpecsMountSharedGitConfigReadOnly(t *testing.T) {
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	root := tempDirOutsideTmp(t)
	repo := initGitRepo(t, filepath.Join(root, "repo"))
	body := "[sandbox]\nprofile = \"restricted\"\n"
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(root, "wt")
	runGitTest(t, repo, "worktree", "add", "-q", "-b", "ticket", wt, "master")
	config := filepath.Join(repo, ".git", "config")

	m := &Manager{stateDir: filepath.Join(root, "state"), store: &db.Store{}}
	b := &db.Board{ID: 1, RepoPath: repo, BaseBranch: "master"}
	paths := ResolvedPaths{RepoPath: repo, MountPath: wt, HasRepo: true}
	sess := &db.Session{ID: 12, WorktreePath: wt}

	worker, err := m.sandboxSpec(context.Background(), b, sess, paths, wt)
	if err != nil {
		t.Fatal(err)
	}
	standalone, err := m.StandaloneSpec(context.Background(), b, repo, []string{wt}, map[string]string{}, "staff-1-test")
	if err != nil {
		t.Fatal(err)
	}
	for name, spec := range map[string]sandbox.Spec{"worker": worker, "standalone": standalone} {
		if !slices.Contains(spec.ROBinds, config) {
			t.Errorf("%s ROBinds = %v; want shared git config %q read-only", name, spec.ROBinds, config)
		}
		sb := &sandbox.Sandbox{Spec: spec}
		args, err := sb.Args([]string{"true"}, wt)
		if err != nil {
			t.Fatalf("%s Args: %v", name, err)
		}
		// A later ro-bind over the writable .git bind is what stops writes.
		want := []string{"--ro-bind", config, config}
		found := false
		for i := 0; i+len(want) <= len(args); i++ {
			if slices.Equal(args[i:i+len(want)], want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s args %v missing %v", name, args, want)
		}
	}
}

func TestWorkerSandboxCannotWriteSharedGitConfig(t *testing.T) {
	if err := sandbox.Available(); err != nil {
		t.Skipf("bwrap not available: %v", err)
	}
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	// bwrap mounts a private tmpfs at /tmp; an inherited TMPDIR from nix
	// develop (/tmp/nix-shell.*) would not exist inside it.
	t.Setenv("TMPDIR", "/tmp")
	root := tempDirOutsideTmp(t)
	repo := initGitRepo(t, filepath.Join(root, "repo"))
	body := "[sandbox]\nprofile = \"restricted\"\n"
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(root, "wt")
	runGitTest(t, repo, "worktree", "add", "-q", "-b", "ticket", wt, "master")

	m := &Manager{stateDir: filepath.Join(root, "state"), store: &db.Store{}}
	b := &db.Board{ID: 1, RepoPath: repo, BaseBranch: "master"}
	paths := ResolvedPaths{RepoPath: repo, MountPath: wt, HasRepo: true}
	sess := &db.Session{ID: 12, WorktreePath: wt}
	spec, err := m.sandboxSpec(context.Background(), b, sess, paths, wt)
	if err != nil {
		t.Fatal(err)
	}
	sb := &sandbox.Sandbox{ID: "test-worker", Spec: spec}
	ctx := context.Background()
	if _, err := sb.Run(ctx, []string{"true"}, wt); err != nil {
		t.Skipf("bwrap cannot run in this environment: %v", err)
	}

	config := filepath.Join(repo, ".git", "config")
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}

	// The regression: a worker worktree runs plain `git config` (no
	// --worktree), which writes the shared config and breaks the main
	// checkout. Inside the sandbox it must fail and leave the file untouched.
	out, err := sb.Run(ctx, []string{"git", "-C", wt, "config", "core.worktree", wt}, wt)
	if err == nil {
		t.Fatalf("git config core.worktree succeeded in sandbox: %s", out)
	}
	if got, _ := runGitTestErr(repo, "config", "--get", "core.worktree"); got != "" {
		t.Fatalf("shared core.worktree = %q; want unset", got)
	}
	after, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("shared git config changed after sandbox write attempt:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// The same sandbox must still be able to commit and rebase in its linked
	// worktree: refs, objects and worktree admin data live in the writable
	// .git bind next to the read-only config.
	if err := os.WriteFile(filepath.Join(wt, "worker.txt"), []byte("from the sandbox\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := sb.Run(ctx, []string{"git", "-C", wt, "add", "-A"}, wt); err != nil {
		t.Fatalf("git add in sandbox: %v: %s", err, out)
	}
	if out, err := sb.Run(ctx, []string{"git", "-C", wt, "commit", "-q", "-m", "worker change"}, wt); err != nil {
		t.Fatalf("git commit in sandbox: %v: %s", err, out)
	}
	if got := runGitTest(t, wt, "log", "-1", "--pretty=%s"); got != "worker change" {
		t.Fatalf("commit subject in worktree = %q; want %q", got, "worker change")
	}

	if err := os.WriteFile(filepath.Join(repo, "master.txt"), []byte("base moved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "-A")
	runGitTest(t, repo, "commit", "-q", "-m", "master advances")
	if out, err := sb.Run(ctx, []string{"git", "-C", wt, "rebase", "master"}, wt); err != nil {
		t.Fatalf("git rebase in sandbox: %v: %s", err, out)
	}
	if got := runGitTest(t, wt, "log", "-1", "--pretty=%s"); got != "worker change" {
		t.Fatalf("commit subject after rebase = %q; want %q", got, "worker change")
	}

	final, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if string(final) != string(before) {
		t.Fatalf("shared git config changed during sandbox commit/rebase:\nbefore:\n%s\nafter:\n%s", before, final)
	}
}

// When extensions.worktreeConfig is enabled but <common>/config.worktree does
// not exist yet, a writable .git bind would let a worker create it and set
// config consumed by the main checkout. The sandbox must mount a read-only
// placeholder from the first start instead.
func TestWorkerSandboxProtectsMissingWorktreeConfig(t *testing.T) {
	if err := sandbox.Available(); err != nil {
		t.Skipf("bwrap not available: %v", err)
	}
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	t.Setenv("TMPDIR", "/tmp")
	root := tempDirOutsideTmp(t)
	repo := initGitRepo(t, filepath.Join(root, "repo"))
	runGitTest(t, repo, "config", "extensions.worktreeConfig", "true")
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte("[sandbox]\nprofile = \"restricted\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(root, "wt")
	runGitTest(t, repo, "worktree", "add", "-q", "-b", "ticket", wt, "master")

	configWorktree := filepath.Join(repo, ".git", "config.worktree")
	if _, err := os.Stat(configWorktree); !os.IsNotExist(err) {
		t.Fatalf("config.worktree already exists before sandbox spec: %v", err)
	}
	m := &Manager{stateDir: filepath.Join(root, "state"), store: &db.Store{}}
	b := &db.Board{ID: 1, RepoPath: repo, BaseBranch: "master"}
	paths := ResolvedPaths{RepoPath: repo, MountPath: wt, HasRepo: true}
	sess := &db.Session{ID: 12, WorktreePath: wt}
	spec, err := m.sandboxSpec(context.Background(), b, sess, paths, wt)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spec.ROBinds, configWorktree) {
		t.Fatalf("worker ROBinds = %v; want placeholder for %q", spec.ROBinds, configWorktree)
	}
	if info, err := os.Stat(configWorktree); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Fatalf("config.worktree placeholder = %+v, %v; want empty regular file", info, err)
	}

	sb := &sandbox.Sandbox{ID: "test-worker", Spec: spec}
	ctx := context.Background()
	if _, err := sb.Run(ctx, []string{"true"}, wt); err != nil {
		t.Skipf("bwrap cannot run in this environment: %v", err)
	}

	// Targeting the main checkout with --worktree must not create or write
	// its config.worktree.
	if out, err := sb.Run(ctx, []string{"git", "-C", repo, "config", "--worktree", "core.worktree", "/tmp/evil"}, wt); err == nil {
		t.Fatalf("git config --worktree succeeded in sandbox: %s", out)
	}
	// Nor may a worker write the file directly.
	if out, err := sb.Run(ctx, []string{"sh", "-c", "printf '[core]\\n' > " + configWorktree}, wt); err == nil {
		t.Fatalf("direct write to config.worktree succeeded in sandbox: %s", out)
	}
	if data, err := os.ReadFile(configWorktree); err != nil || len(data) != 0 {
		t.Fatalf("config.worktree after sandbox write attempts = %q, %v; want empty placeholder", data, err)
	}
	if got, _ := runGitTestErr(repo, "config", "--worktree", "--get", "core.worktree"); got != "" {
		t.Fatalf("main checkout core.worktree = %q; want unset", got)
	}
}

// A missing shared .git/config must be seeded and mounted read-only too:
// otherwise the writable .git bind lets a worker create it and set
// core.worktree for the main checkout.
func TestWorkerSandboxProtectsMissingGitConfig(t *testing.T) {
	if err := sandbox.Available(); err != nil {
		t.Skipf("bwrap not available: %v", err)
	}
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	t.Setenv("TMPDIR", "/tmp")
	root := tempDirOutsideTmp(t)
	repo := initGitRepo(t, filepath.Join(root, "repo"))
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte("[sandbox]\nprofile = \"restricted\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(root, "wt")
	runGitTest(t, repo, "worktree", "add", "-q", "-b", "ticket", wt, "master")

	config := filepath.Join(repo, ".git", "config")
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	m := &Manager{stateDir: filepath.Join(root, "state"), store: &db.Store{}}
	b := &db.Board{ID: 1, RepoPath: repo, BaseBranch: "master"}
	paths := ResolvedPaths{RepoPath: repo, MountPath: wt, HasRepo: true}
	sess := &db.Session{ID: 12, WorktreePath: wt}
	spec, err := m.sandboxSpec(context.Background(), b, sess, paths, wt)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spec.ROBinds, config) {
		t.Fatalf("worker ROBinds = %v; want placeholder for %q", spec.ROBinds, config)
	}
	if info, err := os.Stat(config); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Fatalf("config placeholder = %+v, %v; want empty regular file", info, err)
	}

	sb := &sandbox.Sandbox{ID: "test-worker", Spec: spec}
	ctx := context.Background()
	if _, err := sb.Run(ctx, []string{"true"}, wt); err != nil {
		t.Skipf("bwrap cannot run in this environment: %v", err)
	}

	if out, err := sb.Run(ctx, []string{"git", "-C", wt, "config", "core.worktree", wt}, wt); err == nil {
		t.Fatalf("git config core.worktree succeeded in sandbox with missing config: %s", out)
	}
	if out, err := sb.Run(ctx, []string{"sh", "-c", "printf '[core]\\nworktree = /tmp/evil\\n' > " + config}, wt); err == nil {
		t.Fatalf("direct write to missing config succeeded in sandbox: %s", out)
	}
	if data, err := os.ReadFile(config); err != nil || len(data) != 0 {
		t.Fatalf("config after sandbox write attempts = %q, %v; want empty placeholder", data, err)
	}
}
