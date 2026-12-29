package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestClaudeConfigDir(t *testing.T) {
	read := func(t *testing.T, p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	t.Run("seeds_from_home_once", func(t *testing.T) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"v":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		dir, err := ClaudeConfigDir(home)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(home, ".claude"); dir != want {
			t.Fatalf("dir = %q, want %q", dir, want)
		}
		seeded := filepath.Join(dir, ".claude.json")
		if got := read(t, seeded); got != `{"v":1}` {
			t.Fatalf("seeded = %q", got)
		}

		// A session's own writes survive later calls.
		if err := os.WriteFile(seeded, []byte(`{"v":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ClaudeConfigDir(home); err != nil {
			t.Fatal(err)
		}
		if got := read(t, seeded); got != `{"v":2}` {
			t.Fatalf("after second call = %q, want the session's copy", got)
		}
		leftovers, _ := filepath.Glob(filepath.Join(dir, ".claude.json.seed-*"))
		if len(leftovers) != 0 {
			t.Fatalf("temp files left: %v", leftovers)
		}
	})

	t.Run("no_home_config", func(t *testing.T) {
		home := t.TempDir()
		dir, err := ClaudeConfigDir(home)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".claude.json")); !os.IsNotExist(err) {
			t.Fatalf("expected no config file, stat err = %v", err)
		}
	})
}

func TestCodexBindsInDefaultHome(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "home")
	want := filepath.Join(dir, ".codex")
	var found bool
	if slices.Contains(HomeBinds(dir), want) {
		found = true
	}
	if !found {
		t.Errorf("HomeBinds(%q) = %v; missing %q for Codex auth, config and session rollouts", dir, HomeBinds(dir), want)
	}
}

func TestSharedCachesKeepCargoConfigAndToolchainsReadOnly(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".rustup", "toolchains"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".cargo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".cargo", "config.toml"), []byte("[build]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".cargo", "credentials.toml"), []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	binds := HomeBinds(home)
	for _, forbidden := range []string{".cargo", ".rustup"} {
		if slices.Contains(binds, filepath.Join(home, forbidden)) {
			t.Errorf("HomeBinds mounted %s read-write: %v", forbidden, binds)
		}
	}
	for _, want := range []string{".cargo/registry", ".cargo/git"} {
		if !slices.Contains(binds, filepath.Join(home, filepath.FromSlash(want))) {
			t.Errorf("HomeBinds missing writable cache %s: %v", want, binds)
		}
	}
	if err := EnsureSharedCaches(home); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{".cargo/registry", ".cargo/git", "go/pkg/sumdb", CargoHomeDir, UVToolDir, UVCacheDir} {
		if info, err := os.Stat(filepath.Join(home, filepath.FromSlash(rel))); err != nil || !info.IsDir() {
			t.Errorf("shared cache %s not created: %v", rel, err)
		}
	}
	cargoHome := filepath.Join(home, filepath.FromSlash(CargoHomeDir))
	for _, name := range []string{"registry", "git", "config.toml", "credentials.toml"} {
		link := filepath.Join(cargoHome, name)
		target := filepath.Join(home, ".cargo", name)
		got, err := os.Readlink(link)
		if err != nil {
			t.Fatalf("%s not a symlink: %v", link, err)
		}
		if got != target {
			t.Errorf("%s -> %q, want %q", link, got, target)
		}
	}
	if _, set := CacheEnv(home)["CARGO_TARGET_DIR"]; set {
		t.Error("CARGO_TARGET_DIR is set; worktrees must not share build output")
	}
	if env := CacheEnv(home); env["GOPATH"] != filepath.Join(home, "go") {
		t.Errorf("GOPATH = %q, want writable %q", env["GOPATH"], filepath.Join(home, "go"))
	}
	if slices.Contains(binds, filepath.Join(home, ".go")) {
		t.Errorf("HomeBinds mounted .go read-write: %v", binds)
	}
	if env := CacheEnv(home); env["CARGO_HOME"] != cargoHome {
		t.Errorf("CARGO_HOME = %q, want writable %q", env["CARGO_HOME"], cargoHome)
	}
	if env := CacheEnv(home); env["UV_TOOL_DIR"] != filepath.Join(home, filepath.FromSlash(UVToolDir)) ||
		env["UV_CACHE_DIR"] != filepath.Join(home, filepath.FromSlash(UVCacheDir)) {
		t.Errorf("CacheEnv uv dirs = %q, %q; want writable dirs under ~/.cache/kanban/uv",
			env["UV_TOOL_DIR"], env["UV_CACHE_DIR"])
	}
	cacheEnv := CacheEnv(home)
	gotKeys := make([]string, 0, len(cacheEnv))
	for k := range cacheEnv {
		gotKeys = append(gotKeys, k)
	}
	slices.Sort(gotKeys)
	if !slices.Equal(gotKeys, CacheEnvKeys) {
		t.Errorf("CacheEnv keys = %v, want CacheEnvKeys %v", gotKeys, CacheEnvKeys)
	}
	mixed := map[string]string{
		"GOPATH":            cacheEnv["GOPATH"],
		"GOCACHE":           cacheEnv["GOCACHE"],
		"CARGO_HOME":        "",
		"KANBAN_SESSION_ID": "42",
	}
	gotFiltered := CacheEnvFrom(mixed)
	if len(gotFiltered) != 2 || gotFiltered["GOPATH"] != cacheEnv["GOPATH"] || gotFiltered["GOCACHE"] != cacheEnv["GOCACHE"] {
		t.Errorf("CacheEnvFrom = %v, want only non-empty CacheEnvKeys", gotFiltered)
	}

	dir := t.TempDir()
	sb := &Sandbox{Spec: Spec{Dir: dir, Binds: HomeBinds(home)}}
	args, err := sb.Args([]string{"true"}, dir)
	if err != nil {
		t.Fatal(err)
	}
	isBind := func(src string) bool {
		for i := 0; i+2 < len(args); i++ {
			if args[i] == "--bind" && args[i+1] == src && args[i+2] == src {
				return true
			}
		}
		return false
	}
	for _, forbidden := range []string{".cargo", ".rustup"} {
		if isBind(filepath.Join(home, forbidden)) {
			t.Errorf("bwrap args mount %s read-write: %v", forbidden, args)
		}
	}
	for _, want := range []string{".cargo/registry", ".cargo/git"} {
		if !isBind(filepath.Join(home, filepath.FromSlash(want))) {
			t.Errorf("bwrap args missing writable cargo cache %s: %v", want, args)
		}
	}
	if !isBind(filepath.Join(home, ".cache")) {
		t.Errorf("bwrap args missing writable ~/.cache parent of CARGO_HOME: %v", args)
	}
}

func TestPrepareBunNodeModulesLinksIntoBunMount(t *testing.T) {
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	newRepo := func(ignore string) string {
		t.Helper()
		dir := t.TempDir()
		git(dir, "init", "-q")
		git(dir, "config", "user.email", "test@example.com")
		git(dir, "config", "user.name", "Test")
		write(filepath.Join(dir, ".gitignore"), ignore)
		write(filepath.Join(dir, "package.json"), `{}`)
		write(filepath.Join(dir, "web/package.json"), `{}`)
		git(dir, "add", ".gitignore", "package.json", "web/package.json")
		git(dir, "commit", "-qm", "init")
		return dir
	}
	status := func(dir string) string {
		t.Helper()
		cmd := exec.Command("git", "status", "--porcelain")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git status: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	home := t.TempDir()
	clean := newRepo("node_modules/\n")
	if err := PrepareBunNodeModules(context.Background(), home, clean, clean); err != nil {
		t.Fatal(err)
	}
	if got := status(clean); got != "" {
		t.Errorf("git status after node_modules symlinks = %q, want clean", got)
	}
	wt := newRepo("node_modules/\n")
	write(filepath.Join(wt, "untracked/package.json"), `{}`)
	if err := PrepareBunNodeModules(context.Background(), home, wt, wt); err != nil {
		t.Fatal(err)
	}
	store := BunNodeModulesStore(home, wt)
	if store != filepath.Join(home, filepath.FromSlash(BunNodeModulesStoreDir), bunWorktreeKey(wt)) {
		t.Fatalf("BunNodeModulesStore = %q, want under %s", store, BunNodeModulesStoreDir)
	}
	for _, rel := range []string{"node_modules", "web/node_modules"} {
		link := filepath.Join(wt, filepath.FromSlash(rel))
		target := filepath.Join(store, filepath.FromSlash(rel))
		got, err := os.Readlink(link)
		if err != nil {
			t.Fatalf("%s not a symlink: %v", rel, err)
		}
		if got != target {
			t.Errorf("%s -> %q, want %q", rel, got, target)
		}
		if info, err := os.Stat(link); err != nil || !info.IsDir() {
			t.Errorf("%s target not a directory: %v", rel, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(wt, "untracked", "node_modules")); !os.IsNotExist(err) {
		t.Errorf("untracked package.json got node_modules symlink: %v", err)
	}

	// An existing node_modules path is never replaced.
	if err := os.Remove(filepath.Join(wt, "node_modules")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(wt, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := PrepareBunNodeModules(context.Background(), home, wt, wt); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(filepath.Join(wt, "node_modules")); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Errorf("existing node_modules replaced or missing: %v, %v", info, err)
	}

	// node_modules that is not gitignored is left alone.
	plain := newRepo("*.log\n")
	if err := PrepareBunNodeModules(context.Background(), home, plain, plain); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(plain, "node_modules")); !os.IsNotExist(err) {
		t.Errorf("non-ignored node_modules symlink created: %v", err)
	}

	if err := RemoveBunNodeModules(home, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store); !os.IsNotExist(err) {
		t.Errorf("Bun node_modules store still exists after removal: %v", err)
	}
}

func TestRestrictedStateHomeIsDedicatedAndSanitized(t *testing.T) {
	root := t.TempDir()
	a, err := RestrictedStateHome(root, "session-1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := RestrictedStateHome(root, "session-2")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatalf("distinct sandboxes share state home %q", a)
	}
	if an, err := RestrictedStateHome(root, "session-1"); err != nil || an != a {
		t.Fatalf("same key state home = %q, %v; want %q", an, err, a)
	}
	if info, err := os.Stat(a); err != nil || !info.IsDir() {
		t.Fatalf("state home %q not created: %v", a, err)
	}
	escaped, err := RestrictedStateHome(root, "../escape/../../x")
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(root, escaped)
	if err != nil {
		t.Fatal(err)
	}
	if rel == ".." || len(rel) > 3 && rel[:3] == ".."+string(filepath.Separator) {
		t.Fatalf("key escaped root: %q", escaped)
	}
}

func TestRestrictedStateKeysDoNotCollideAfterSanitizing(t *testing.T) {
	root := t.TempDir()
	pairs := [][2]string{
		{"staff-1-a/b", "staff-1-a_b"},
		{"staff-1-a/b", "staff-1-a_b-c8750d29"},
		{"lab-1-foo_", "lab-1-foo"},
		{"lab-1-foo_", "lab-1-foo-bdac1722"},
		{"session-1", "session-1-" + strings.Repeat("0", 64)},
		{"", "sandbox"},
	}
	for _, pair := range pairs {
		a, err := RestrictedStateHome(root, pair[0])
		if err != nil {
			t.Fatal(err)
		}
		b, err := RestrictedStateHome(root, pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if a == b {
			t.Fatalf("keys %q and %q share state home %q", pair[0], pair[1], a)
		}
	}
}

func TestArgsMasksHomeAndDropsX11ByDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	worktree := filepath.Join(home, ".local", "share", "kanban", "worktrees", "ticket")
	repoGit := filepath.Join(t.TempDir(), "repo", ".git")
	boardDir := filepath.Join(t.TempDir(), ".board")
	gitConfig := filepath.Join(repoGit, "config")
	gitWorktreeConfig := filepath.Join(repoGit, "config.worktree")
	for _, d := range []string{worktree, repoGit, boardDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{gitConfig, gitWorktreeConfig} {
		if err := os.WriteFile(f, []byte("[core]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := EnsureSharedCaches(home); err != nil {
		t.Fatal(err)
	}
	for _, harnessDir := range []string{".claude", ".gemini", ".codex", ".local/share/opencode", ".local/state/opencode"} {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(harnessDir)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	roFiles := []string{
		".gitconfig",
		".config/git/config",
		".config/git/ignore",
		".config/opencode/opencode.json",
		".local/bin/tool",
		".cargo/bin/cargo",
		".cargo/config.toml",
		".rustup/toolchains/stable",
		".config/nix/nix.conf",
		".local/state/nix/profiles/profile",
		".nix-defexpr/channels",
	}
	for _, rel := range roFiles {
		writeTestFile(t, filepath.Join(home, filepath.FromSlash(rel)), "data")
	}
	// Cargo credentials must not be mounted by default even when present.
	cargoCreds := filepath.Join(home, ".cargo", "credentials.toml")
	cargoCredsLegacy := filepath.Join(home, ".cargo", "credentials")
	writeTestFile(t, cargoCreds, "[registry]\ntoken = \"secret\"\n")
	writeTestFile(t, cargoCredsLegacy, "secret\n")
	// Symlinked kanban CLI pointing into ~/.local/share/kanban/bin: only the
	// resolved regular executable should be bound, never the directory holding kanban.db.
	kanbanDB := filepath.Join(home, ".local", "share", "kanban", "kanban.db")
	writeTestFile(t, kanbanDB, "secret-db")
	kanbanServer := filepath.Join(home, ".local", "share", "kanban", "bin", "kanban-server")
	writeTestFile(t, kanbanServer, "#!/bin/sh\n")
	if err := os.Chmod(kanbanServer, 0o755); err != nil {
		t.Fatal(err)
	}
	kanbanLink := filepath.Join(home, ".local", "bin", "kanban")
	if err := os.Symlink(kanbanServer, kanbanLink); err != nil {
		t.Fatal(err)
	}
	// Dangling symlink must be skipped rather than breaking bwrap.
	if err := os.Symlink(filepath.Join(home, "does-not-exist"), filepath.Join(home, ".nix-profile")); err != nil {
		t.Fatal(err)
	}
	// Secrets under $HOME must never appear in argv.
	sshKey := filepath.Join(home, ".ssh", "id_ed25519")
	awsCreds := filepath.Join(home, ".aws", "credentials")
	writeTestFile(t, sshKey, "private")
	writeTestFile(t, awsCreds, "aws-secret")

	binds := append([]string{worktree, repoGit, boardDir}, HomeBinds(home)...)
	sb := &Sandbox{Spec: Spec{
		Dir:     worktree,
		Binds:   binds,
		ROBinds: []string{gitConfig, gitWorktreeConfig},
	}}
	args, err := sb.Args([]string{"true"}, worktree)
	if err != nil {
		t.Fatal(err)
	}

	indexOf := func(want ...string) int {
		for i := range args {
			if i+len(want) <= len(args) && slices.Equal(args[i:i+len(want)], want) {
				return i
			}
		}
		return -1
	}

	if !slices.Contains(args, "--unshare-pid") {
		t.Fatalf("args %v missing --unshare-pid", args)
	}
	tmpfsHome := indexOf("--tmpfs", filepath.Clean(home))
	if tmpfsHome == -1 {
		t.Fatalf("args %v missing --tmpfs %s", args, home)
	}
	for i := range tmpfsHome {
		if strings.HasPrefix(args[i], filepath.Clean(home)) {
			t.Fatalf("args %v mounted %q before --tmpfs %s", args, args[i], home)
		}
	}
	if slices.Contains(args, "/tmp/.X11-unix") {
		t.Fatalf("args %v unexpectedly mounted /tmp/.X11-unix by default", args)
	}

	// Required read-write binds must follow --tmpfs $HOME.
	for _, wantRW := range append([]string{worktree, repoGit, boardDir}, HomeBinds(home)...) {
		idx := indexOf("--bind", wantRW, wantRW)
		if idx == -1 || idx < tmpfsHome {
			t.Errorf("args missing --bind %s after --tmpfs $HOME (idx=%d, tmpfs=%d)", wantRW, idx, tmpfsHome)
		}
	}
	// Shared git configs must stay read-only after the writable .git bind.
	gitBindIdx := indexOf("--bind", repoGit, repoGit)
	for _, wantGitRO := range []string{gitConfig, gitWorktreeConfig} {
		idx := indexOf("--ro-bind", wantGitRO, wantGitRO)
		if idx == -1 || idx < gitBindIdx {
			t.Errorf("args missing --ro-bind %s after --bind %s (idx=%d, git=%d)", wantGitRO, repoGit, idx, gitBindIdx)
		}
	}
	// Minimal read-only home configs and resolved kanban binary must follow --tmpfs $HOME.
	for _, rel := range []string{
		".gitconfig",
		".config/git/config",
		".config/git/ignore",
		".config/opencode",
		".local/bin",
		".cargo/bin",
		".cargo/config.toml",
		".rustup",
		".config/nix",
		".local/state/nix",
		".nix-defexpr",
	} {
		p := filepath.Join(home, filepath.FromSlash(rel))
		idx := indexOf("--ro-bind", p, p)
		if idx == -1 || idx < tmpfsHome {
			t.Errorf("args missing --ro-bind %s after --tmpfs $HOME (idx=%d, tmpfs=%d)", p, idx, tmpfsHome)
		}
	}
	if idx := indexOf("--ro-bind", kanbanServer, kanbanServer); idx == -1 || idx < tmpfsHome {
		t.Errorf("args missing --ro-bind for resolved kanban target %s", kanbanServer)
	}
	// Dangling symlink, Cargo credentials, secrets, and kanban database dir must not be mounted.
	for _, forbidden := range []string{
		filepath.Join(home, ".nix-profile"),
		cargoCreds,
		cargoCredsLegacy,
		sshKey,
		filepath.Dir(sshKey),
		awsCreds,
		filepath.Dir(awsCreds),
		kanbanDB,
		filepath.Dir(kanbanDB),
	} {
		if slices.Contains(args, forbidden) {
			t.Errorf("args unexpectedly mounted %q: %v", forbidden, args)
		}
	}

	// Explicit ro_binds opt-in still mounts /tmp/.X11-unix when it exists.
	if exists("/tmp/.X11-unix") {
		optIn := &Sandbox{Spec: Spec{Dir: worktree, ROBinds: []string{"/tmp/.X11-unix"}}}
		optArgs, err := optIn.Args([]string{"true"}, worktree)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for i := 0; i+2 < len(optArgs); i++ {
			if optArgs[i] == "--ro-bind" && optArgs[i+1] == "/tmp/.X11-unix" && optArgs[i+2] == "/tmp/.X11-unix" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("explicit /tmp/.X11-unix ro_bind was dropped: %v", optArgs)
		}
	}
}

func TestDefaultHomeReadOnlyPathsRejectsSymlinkBypasses(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "gitconfig"), "[user]\n")
	writeTestFile(t, filepath.Join(home, ".ssh", "config"), "secret\n")
	writeTestFile(t, filepath.Join(home, ".local", "share", "kanban", "kanban.db"), "db\n")
	if err := os.Chmod(filepath.Join(home, ".local", "share", "kanban", "kanban.db"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(home, ".cargo", "credentials.toml"), "token\n")
	writeTestFile(t, filepath.Join(home, ".cargo", "credentials"), "token\n")

	// Allowed: symlink to a regular file outside $HOME (e.g. /nix/store/...).
	if err := os.Symlink(filepath.Join(outside, "gitconfig"), filepath.Join(home, ".gitconfig")); err != nil {
		t.Fatal(err)
	}
	// Rejected: allowlisted entries symlinked to sensitive dirs or their ancestors.
	for _, tc := range []struct {
		rel    string
		target string
	}{
		{".config/opencode", filepath.Join(home, ".ssh")},
		{".cargo/config.toml", filepath.Join(home, ".ssh", "config")},
		{".config/nix", filepath.Join(home, ".local", "share")},
		{".rustup", filepath.Join(home, ".local", "share", "kanban")},
		{".config/git/config", filepath.Join(home, ".cargo", "credentials.toml")},
		{".config/git/ignore", filepath.Join(home, ".cargo", "credentials")},
	} {
		dst := filepath.Join(home, filepath.FromSlash(tc.rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(tc.target, dst); err != nil {
			t.Fatal(err)
		}
	}

	// Rejected: symlinked ~/.local/bin/kanban targeting kanban.db (even executable),
	// a non-executable regular file, or a directory.
	kanbanBinDir := filepath.Join(home, ".local", "share", "kanban", "bin")
	nonExec := filepath.Join(kanbanBinDir, "not-exec")
	writeTestFile(t, nonExec, "nope")
	dirTarget := filepath.Join(kanbanBinDir, "subdir")
	if err := os.MkdirAll(dirTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	goodKanban := filepath.Join(kanbanBinDir, "kanban-server")
	writeTestFile(t, goodKanban, "#!/bin/sh\n")
	if err := os.Chmod(goodKanban, 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(home, ".local", "bin", "kanban")
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		filepath.Join(home, ".local", "share", "kanban", "kanban.db"),
		nonExec,
		dirTarget,
	} {
		_ = os.Remove(linkPath)
		if err := os.Symlink(bad, linkPath); err != nil {
			t.Fatal(err)
		}
		got := defaultHomeReadOnlyPaths(home)
		if slices.Contains(got, bad) {
			t.Errorf("defaultHomeReadOnlyPaths accepted bad kanban target %q: %v", bad, got)
		}
		for _, badRel := range []string{".config/opencode", ".cargo/config.toml", ".config/nix", ".rustup", ".config/git/config", ".config/git/ignore", ".cargo/credentials.toml", ".cargo/credentials"} {
			if slices.Contains(got, filepath.Join(home, filepath.FromSlash(badRel))) {
				t.Errorf("defaultHomeReadOnlyPaths accepted bypass/credential entry %q: %v", badRel, got)
			}
		}
		if !slices.Contains(got, filepath.Join(home, ".gitconfig")) {
			t.Errorf("defaultHomeReadOnlyPaths dropped valid external symlink .gitconfig: %v", got)
		}
	}

	// Accepted: regular executable under ~/.local/share/kanban/bin/.
	_ = os.Remove(linkPath)
	if err := os.Symlink(goodKanban, linkPath); err != nil {
		t.Fatal(err)
	}
	got := defaultHomeReadOnlyPaths(home)
	if !slices.Contains(got, goodKanban) {
		t.Errorf("defaultHomeReadOnlyPaths dropped valid kanban target %q: %v", goodKanban, got)
	}
}

func TestDefaultSandboxMasksHomeAtRuntime(t *testing.T) {
	if err := Available(); err != nil {
		t.Skipf("bwrap not available: %v", err)
	}
	// Use a base outside /tmp so bwrap's private /tmp does not hide fixtures.
	var base string
	for _, candidate := range []string{"/var/tmp", "/dev/shm"} {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			//nolint:usetesting // bwrap mounts a private /tmp, so the fixtures must live outside it.
			d, err := os.MkdirTemp(candidate, "kanban-home-mask-*")
			if err == nil {
				base = d
				t.Cleanup(func() { _ = os.RemoveAll(d) })
				break
			}
		}
	}
	if base == "" {
		t.Skip("no writable temp dir outside /tmp for bwrap test")
	}
	home := filepath.Join(base, "home")
	worktree := filepath.Join(home, ".local", "share", "kanban", "worktrees", "wt")
	repoGit := filepath.Join(base, "repo", ".git")
	boardDir := filepath.Join(base, ".board")
	gitConfig := filepath.Join(repoGit, "config")
	for _, d := range []string{worktree, repoGit, boardDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, gitConfig, "[core]\n")
	if err := EnsureSharedCaches(home); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{".claude", ".gemini", ".codex", ".local/share/opencode", ".local/state/opencode"} {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(h)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(home, ".ssh", "secret"), "nope")
	writeTestFile(t, filepath.Join(home, ".local", "share", "kanban", "kanban.db"), "db-secret")
	writeTestFile(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = Test\n")
	writeTestFile(t, filepath.Join(home, ".cargo", "config.toml"), "[build]\n")
	writeTestFile(t, filepath.Join(home, ".cargo", "credentials.toml"), "token = \"secret\"\n")
	kanbanServer := filepath.Join(home, ".local", "share", "kanban", "bin", "kanban-server")
	writeTestFile(t, kanbanServer, "#!/bin/sh\necho kanban-ok\n")
	if err := os.Chmod(kanbanServer, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(kanbanServer, filepath.Join(home, ".local", "bin", "kanban")); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", "/tmp")
	sb := &Sandbox{Spec: Spec{
		Dir:     worktree,
		Binds:   append([]string{worktree, repoGit, boardDir}, HomeBinds(home)...),
		ROBinds: []string{gitConfig},
	}}
	// Probe bwrap capability separately so regressions in the hardened spec
	// fail the test instead of silently skipping.
	if out, err := exec.Command("bwrap", "--unshare-pid", "--ro-bind", "/", "/", "true").CombinedOutput(); err != nil {
		t.Skipf("bwrap cannot run in this environment: %v: %s", err, strings.TrimSpace(string(out)))
	}
	ctx := context.Background()
	script := `
set -e
test ! -e "$HOME/.ssh/secret"
test ! -e "$HOME/.local/share/kanban/kanban.db"
test ! -e "$HOME/.cargo/credentials.toml"
test ! -e /tmp/.X11-unix
test ! -e "/proc/$4"
test -r "$HOME/.gitconfig"
test -r "$HOME/.cargo/config.toml"
test "$( "$HOME/.local/bin/kanban" )" = "kanban-ok"
touch "$1/ok" "$2/ok" "$HOME/.claude/ok" "$HOME/.codex/ok" "$HOME/.gemini/ok" "$HOME/.local/share/opencode/ok" "$HOME/.local/state/opencode/ok" "$HOME/.cargo/registry/ok"
! sh -c 'echo bad >> "$1"' _ "$3" 2>/dev/null
echo all-ok
`
	hostPID := strconv.Itoa(os.Getpid())
	out, err := sb.Run(ctx, []string{"sh", "-c", script, "sh", worktree, boardDir, gitConfig, hostPID}, worktree)
	if err != nil {
		t.Fatalf("runtime home-mask check failed: %v\nout: %s", err, out)
	}
	if strings.TrimSpace(out) != "all-ok" {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestArgsMountsStateHomeAtHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	state, err := RestrictedStateHome(t.TempDir(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	// Git config is re-mounted read-only so commits keep the user's identity.
	gitconfig := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(gitconfig, []byte("[user]\n\tname = Test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(home, ".ssh", "id_test")
	if err := os.MkdirAll(filepath.Dir(secret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	sb := &Sandbox{Spec: Spec{Dir: home, StateHome: state}}
	args, err := sb.Args([]string{"true"}, home)
	if err != nil {
		t.Fatal(err)
	}
	contains := func(want ...string) bool {
		for i := range args {
			if i+len(want) <= len(args) && slices.Equal(args[i:i+len(want)], want) {
				return true
			}
		}
		return false
	}
	if !contains("--bind", filepath.Clean(state), filepath.Clean(home)) {
		t.Fatalf("args %v missing state home mount", args)
	}
	if !contains("--ro-bind", gitconfig, filepath.Join(home, ".gitconfig")) {
		t.Fatalf("args %v missing read-only gitconfig bind", args)
	}
	for _, a := range args {
		if a == secret || a == filepath.Dir(secret) {
			t.Fatalf("args mounted private home path %q: %v", a, args)
		}
	}
}

func TestArgsFailsClosedWhenStateHomeMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	missing := filepath.Join(t.TempDir(), "missing-state-home")
	sb := &Sandbox{Spec: Spec{Dir: home, StateHome: missing}}
	args, err := sb.Args([]string{"true"}, home)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--bind", filepath.Clean(missing), filepath.Clean(home)}
	for i := range args {
		if i+len(want) <= len(args) && slices.Equal(args[i:i+len(want)], want) {
			return
		}
	}
	t.Fatalf("args %v skipped missing state home instead of failing closed", args)
}

func TestArgsFailsClosedWhenHomeUnavailable(t *testing.T) {
	t.Setenv("HOME", "")
	state, err := RestrictedStateHome(t.TempDir(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	sb := &Sandbox{Spec: Spec{Dir: state, StateHome: state}}
	args, err := sb.Args([]string{"true"}, state)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(string(filepath.Separator), "nonexistent-home")
	for i := 0; i+2 < len(args); i++ {
		if args[i] != "--bind" || args[i+2] != dest {
			continue
		}
		if args[i+1] == filepath.Clean(state) {
			t.Fatalf("args %v bound state home to unrelated destination %q", args, dest)
		}
		if _, err := os.Lstat(args[i+1]); !os.IsNotExist(err) {
			t.Fatalf("bind source %q exists (stat err = %v); bwrap would not fail closed", args[i+1], err)
		}
		return
	}
	t.Fatalf("args %v missing fail-closed bind to %q", args, dest)
}

func TestStateHostPathOutsideHomeUnavailable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	state := filepath.Join(t.TempDir(), "state")
	sb := &Spec{StateHome: state}
	out := filepath.Join(t.TempDir(), "outside")
	if got := sb.StateHostPath(out); got != "" {
		t.Fatalf("StateHostPath(outside) = %q; want unavailable", got)
	}
	if got, want := sb.StateHostPath(filepath.Join(home, "x")), filepath.Join(state, "x"); got != want {
		t.Fatalf("StateHostPath(under home) = %q; want %q", got, want)
	}
}

func TestRestrictedBindsOverlappingHomeFailClosed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stateHome := filepath.Join(t.TempDir(), "state")
	linkDir := t.TempDir()
	link := filepath.Join(linkDir, "home-link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	ancestor := filepath.Dir(home)

	tests := []struct {
		name string
		bind string
	}{
		{"home", home},
		{"ancestor", ancestor},
		{"symlink_to_home", link},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec := Spec{Dir: t.TempDir(), StateHome: stateHome, Binds: []string{tc.bind}}
			if err := spec.Validate(); err == nil {
				t.Fatalf("Spec.Validate accepted bind %q overlapping $HOME %q", tc.bind, home)
			}
			sb := &Sandbox{Spec: spec}
			if _, err := sb.Args([]string{"true"}, spec.Dir); err == nil {
				t.Fatalf("Args accepted bind %q overlapping $HOME %q", tc.bind, home)
			}
			if _, err := sb.StartPTY([]string{"true"}, spec.Dir, nil); err == nil {
				t.Fatalf("StartPTY accepted bind %q overlapping $HOME %q", tc.bind, home)
			}
		})
	}

	// Read-only binds must be rejected the same way.
	spec := Spec{Dir: t.TempDir(), StateHome: stateHome, ROBinds: []string{home}}
	if err := spec.Validate(); err == nil {
		t.Fatal("Spec.Validate accepted ro_bind equal to $HOME")
	}
	// A descendant of $HOME is allowed.
	descendant := filepath.Join(home, "project")
	spec = Spec{Dir: t.TempDir(), StateHome: stateHome, Binds: []string{descendant}}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Spec.Validate rejected descendant bind %q: %v", descendant, err)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func newBunCacheRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	testGit(t, dir, "init", "-q")
	testGit(t, dir, "config", "user.email", "test@example.com")
	testGit(t, dir, "config", "user.name", "Test")
	for rel, content := range files {
		writeTestFile(t, filepath.Join(dir, filepath.FromSlash(rel)), content)
	}
	testGit(t, dir, "add", "-A")
	testGit(t, dir, "commit", "-qm", "init")
	return dir
}

func TestEnsureSharedCachesRejectsPlantedSymlinks(t *testing.T) {
	tests := []struct {
		name  string
		plant func(t *testing.T, home, outside string)
	}{
		{
			name: "cache/kanban",
			plant: func(t *testing.T, home, outside string) {
				if err := os.MkdirAll(filepath.Join(home, ".cache"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(home, ".cache", "kanban")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "cargo-home",
			plant: func(t *testing.T, home, outside string) {
				if err := os.MkdirAll(filepath.Join(home, ".cache", "kanban"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(home, ".cache", "kanban", "cargo-home")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "bun install",
			plant: func(t *testing.T, home, outside string) {
				if err := os.MkdirAll(filepath.Join(home, ".bun"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(home, ".bun", "install")); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			outside := t.TempDir()
			tc.plant(t, home, outside)
			if err := EnsureSharedCaches(home); err == nil {
				t.Fatal("EnsureSharedCaches followed a planted symlink")
			}
			entries, err := os.ReadDir(outside)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("EnsureSharedCaches wrote through planted symlink: %v", entries)
			}
		})
	}
}

func TestPrepareBunNodeModulesRejectsPlantedSymlinks(t *testing.T) {
	baseFiles := map[string]string{
		".gitignore":   "node_modules/\n",
		"package.json": "{}\n",
	}
	t.Run("store parent", func(t *testing.T) {
		home, outside := t.TempDir(), t.TempDir()
		repo := newBunCacheRepo(t, baseFiles)
		if err := os.MkdirAll(filepath.Join(home, ".bun", "install"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(home, ".bun", "install", "kanban-node-modules")); err != nil {
			t.Fatal(err)
		}
		if err := PrepareBunNodeModules(context.Background(), home, repo, repo); err == nil {
			t.Fatal("PrepareBunNodeModules followed symlinked store parent")
		}
		entries, _ := os.ReadDir(outside)
		if len(entries) != 0 {
			t.Fatalf("PrepareBunNodeModules wrote through store parent symlink: %v", entries)
		}
	})
	t.Run("store hash", func(t *testing.T) {
		home, outside := t.TempDir(), t.TempDir()
		repo := newBunCacheRepo(t, baseFiles)
		storeParent := filepath.Join(home, ".bun", "install", "kanban-node-modules")
		if err := os.MkdirAll(storeParent, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(storeParent, bunWorktreeKey(repo))); err != nil {
			t.Fatal(err)
		}
		if err := PrepareBunNodeModules(context.Background(), home, repo, repo); err == nil {
			t.Fatal("PrepareBunNodeModules followed symlinked store hash")
		}
		entries, _ := os.ReadDir(outside)
		if len(entries) != 0 {
			t.Fatalf("PrepareBunNodeModules wrote through store hash symlink: %v", entries)
		}
	})
	t.Run("worktree package parent", func(t *testing.T) {
		home, outside := t.TempDir(), t.TempDir()
		repo := newBunCacheRepo(t, map[string]string{
			".gitignore":       "node_modules/\n",
			"web/package.json": "{}\n",
		})
		writeTestFile(t, filepath.Join(outside, "package.json"), "{}\n")
		if err := os.RemoveAll(filepath.Join(repo, "web")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(repo, "web")); err != nil {
			t.Fatal(err)
		}
		if err := PrepareBunNodeModules(context.Background(), home, repo, repo); err == nil {
			t.Fatal("PrepareBunNodeModules followed symlinked package dir")
		}
		if _, err := os.Lstat(filepath.Join(outside, "node_modules")); !os.IsNotExist(err) {
			t.Fatalf("PrepareBunNodeModules created node_modules through package dir symlink: %v", err)
		}
	})
	t.Run("git exclude parent", func(t *testing.T) {
		home, outside := t.TempDir(), t.TempDir()
		repo := newBunCacheRepo(t, baseFiles)
		if err := os.RemoveAll(filepath.Join(repo, ".git", "info")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(repo, ".git", "info")); err != nil {
			t.Fatal(err)
		}
		if err := PrepareBunNodeModules(context.Background(), home, repo, repo); err == nil {
			t.Fatal("PrepareBunNodeModules wrote through symlinked .git/info")
		}
		entries, _ := os.ReadDir(outside)
		if len(entries) != 0 {
			t.Fatalf("PrepareBunNodeModules wrote through .git/info symlink: %v", entries)
		}
	})
	t.Run("git exclude file", func(t *testing.T) {
		home, outside := t.TempDir(), t.TempDir()
		repo := newBunCacheRepo(t, baseFiles)
		excludeDir := filepath.Join(repo, ".git", "info")
		if err := os.RemoveAll(excludeDir); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(excludeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(outside, "exclude")
		writeTestFile(t, sentinel, "keep\n")
		if err := os.Symlink(sentinel, filepath.Join(excludeDir, "exclude")); err != nil {
			t.Fatal(err)
		}
		if err := PrepareBunNodeModules(context.Background(), home, repo, repo); err == nil {
			t.Fatal("PrepareBunNodeModules followed symlinked .git/info/exclude")
		}
		if _, err := os.Lstat(filepath.Join(repo, "node_modules")); !os.IsNotExist(err) {
			t.Fatalf("failed ignore update still created node_modules symlink: %v", err)
		}
		got, err := os.ReadFile(sentinel)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "keep\n" {
			t.Fatalf("PrepareBunNodeModules modified symlinked exclude target: %q", got)
		}
	})
	t.Run("git exclude hardlink", func(t *testing.T) {
		home, outside := t.TempDir(), t.TempDir()
		repo := newBunCacheRepo(t, baseFiles)
		excludeDir := filepath.Join(repo, ".git", "info")
		if err := os.RemoveAll(excludeDir); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(excludeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(outside, "secret")
		writeTestFile(t, sentinel, "keep\n")
		if err := os.Link(sentinel, filepath.Join(excludeDir, "exclude")); err != nil {
			t.Fatal(err)
		}
		if err := PrepareBunNodeModules(context.Background(), home, repo, repo); err == nil {
			t.Fatal("PrepareBunNodeModules rewrote hardlinked .git/info/exclude")
		}
		if _, err := os.Lstat(filepath.Join(repo, "node_modules")); !os.IsNotExist(err) {
			t.Fatalf("failed ignore update still created node_modules symlink: %v", err)
		}
		got, err := os.ReadFile(sentinel)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "keep\n" {
			t.Fatalf("PrepareBunNodeModules modified hardlinked exclude target: %q", got)
		}
	})
	t.Run("git exclude fifo", func(t *testing.T) {
		home := t.TempDir()
		repo := newBunCacheRepo(t, baseFiles)
		excludeDir := filepath.Join(repo, ".git", "info")
		if err := os.RemoveAll(excludeDir); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(excludeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		excludePath := filepath.Join(excludeDir, "exclude")
		if err := syscall.Mkfifo(excludePath, 0o644); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			done <- PrepareBunNodeModules(context.Background(), home, repo, repo)
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("PrepareBunNodeModules accepted FIFO .git/info/exclude")
			}
		case <-time.After(8 * time.Second):
			// Unblock a blocked FIFO reader so later tests can take the exclude mutex.
			if wfd, err := syscall.Open(excludePath, syscall.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				_ = syscall.Close(wfd)
			}
			t.Fatal("PrepareBunNodeModules blocked opening FIFO .git/info/exclude")
		}
		if _, err := os.Lstat(filepath.Join(repo, "node_modules")); !os.IsNotExist(err) {
			t.Fatalf("failed ignore update still created node_modules symlink: %v", err)
		}
	})
}

func TestPrepareBunNodeModulesPreservesExistingExclude(t *testing.T) {
	home := t.TempDir()
	repo := newBunCacheRepo(t, map[string]string{
		".gitignore":   "node_modules/\n",
		"package.json": "{}\n",
	})
	excludeDir := filepath.Join(repo, ".git", "info")
	if err := os.MkdirAll(excludeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exclude := filepath.Join(excludeDir, "exclude")
	writeTestFile(t, exclude, "*.tmp")
	before, err := os.Stat(exclude)
	if err != nil {
		t.Fatal(err)
	}
	if err := PrepareBunNodeModules(context.Background(), home, repo, repo); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "*.tmp\n/node_modules\n"; got != want {
		t.Fatalf("exclude = %q, want %q", got, want)
	}
	after, err := os.Stat(exclude)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Fatal("existing exclude inode was modified in place; want atomic replacement")
	}
}

func TestPrepareBunNodeModulesIgnoresWorktreeGitRedirect(t *testing.T) {
	home := t.TempDir()
	trusted := newBunCacheRepo(t, map[string]string{
		".gitignore":   "node_modules/\n",
		"package.json": "{}\n",
	})
	evil := newBunCacheRepo(t, map[string]string{
		".gitignore":   "*.log\n",
		"package.json": "{}\n",
	})
	wt := t.TempDir()
	writeTestFile(t, filepath.Join(wt, ".gitignore"), "node_modules/\n")
	writeTestFile(t, filepath.Join(wt, "package.json"), "{}\n")
	writeTestFile(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(evil, ".git")+"\n")
	if err := PrepareBunNodeModules(context.Background(), home, trusted, wt); err != nil {
		t.Fatal(err)
	}
	exclude, err := os.ReadFile(filepath.Join(trusted, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(exclude), "/node_modules") {
		t.Fatalf("trusted repo exclude = %q, want /node_modules", exclude)
	}
	if data, err := os.ReadFile(filepath.Join(evil, ".git", "info", "exclude")); err == nil && strings.Contains(string(data), "node_modules") {
		t.Fatalf("worktree-redirected git exclude was modified: %q", data)
	}
	link := filepath.Join(wt, "node_modules")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("node_modules not linked: %v", err)
	}
	if want := filepath.Join(home, filepath.FromSlash(BunNodeModulesStoreDir), bunWorktreeKey(wt), "node_modules"); target != want {
		t.Fatalf("node_modules -> %q, want %q", target, want)
	}
}

func TestPrepareBunNodeModulesRepairsExistingTargetSymlink(t *testing.T) {
	home := t.TempDir()
	repo := newBunCacheRepo(t, map[string]string{
		".gitignore":   "node_modules/\n",
		"package.json": "{}\n",
	})
	target := filepath.Join(BunNodeModulesStore(home, repo), "node_modules")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(repo, "node_modules")); err != nil {
		t.Fatal(err)
	}
	if err := PrepareBunNodeModules(context.Background(), home, repo, repo); err != nil {
		t.Fatal(err)
	}
	exclude, err := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(exclude), "/node_modules") {
		t.Fatalf("existing target symlink ignore state was not repaired: %q", exclude)
	}
	cmd := exec.Command("git", "-C", repo, "status", "--porcelain")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v: %s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "" {
		t.Fatalf("git status after repaired symlink ignore = %q, want clean", got)
	}
}

func TestRemoveBunNodeModulesRejectsPlantedSymlinks(t *testing.T) {
	wt := "/tmp/planted-worktree"
	key := bunWorktreeKey(wt)
	t.Run("store parent", func(t *testing.T) {
		home, outside := t.TempDir(), t.TempDir()
		writeTestFile(t, filepath.Join(outside, key, "keep.txt"), "keep\n")
		if err := os.MkdirAll(filepath.Join(home, ".bun", "install"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(home, ".bun", "install", "kanban-node-modules")); err != nil {
			t.Fatal(err)
		}
		if err := RemoveBunNodeModules(home, wt); err == nil {
			t.Fatal("RemoveBunNodeModules followed symlinked store parent")
		}
		if _, err := os.Stat(filepath.Join(outside, key, "keep.txt")); err != nil {
			t.Fatalf("RemoveBunNodeModules deleted through store parent symlink: %v", err)
		}
	})
	t.Run("store hash", func(t *testing.T) {
		home, outside := t.TempDir(), t.TempDir()
		keep := filepath.Join(outside, "keep.txt")
		writeTestFile(t, keep, "keep\n")
		storeParent := filepath.Join(home, ".bun", "install", "kanban-node-modules")
		if err := os.MkdirAll(storeParent, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(storeParent, key)); err != nil {
			t.Fatal(err)
		}
		if err := RemoveBunNodeModules(home, wt); err == nil {
			t.Fatal("RemoveBunNodeModules followed symlinked store hash")
		}
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("RemoveBunNodeModules deleted through store hash symlink: %v", err)
		}
	})
	t.Run("missing store", func(t *testing.T) {
		if err := RemoveBunNodeModules(t.TempDir(), wt); err != nil {
			t.Fatalf("RemoveBunNodeModules(missing) = %v, want nil", err)
		}
	})
}

func TestPrependToolPathPutsUserToolsFirst(t *testing.T) {
	home := t.TempDir()
	for _, rel := range []string{".local/bin", ".cargo/bin", ".bun/bin"} {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(rel)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	local := filepath.Join(home, ".local", "bin")
	cargo := filepath.Join(home, ".cargo", "bin")
	bun := filepath.Join(home, ".bun", "bin")
	base := "/usr/bin:" + local
	got := PrependToolPath(base, home, HomeBinds(home), nil)
	want := strings.Join([]string{local, cargo, "/usr/bin"}, ":")
	if got != want {
		t.Fatalf("PrependToolPath(%q) = %q, want %q", base, got, want)
	}
	if strings.Contains(got, bun) {
		t.Errorf("PrependToolPath put session-writable %q on PATH: %q", bun, got)
	}

	// Missing tool directories are skipped; existing order is kept,
	// duplicates are dropped, and a missing home is a no-op.
	emptyHome := t.TempDir()
	if got, want := PrependToolPath("/usr/bin:/bin", emptyHome, HomeBinds(emptyHome), nil), "/usr/bin:/bin"; got != want {
		t.Errorf("PrependToolPath with no tool dirs = %q, want %q", got, want)
	}
	if got := PrependToolPath(base, "", nil, nil); got != base {
		t.Errorf("PrependToolPath with empty home = %q, want %q", got, base)
	}
}

func TestPrependToolPathStripsInheritedWritableEntries(t *testing.T) {
	home := t.TempDir()
	for _, rel := range []string{".local/bin", ".cargo/bin", ".bun/bin", "go/bin", ".cache/tools/bin"} {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(rel)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	worktree := t.TempDir()
	extraBind := t.TempDir()
	local := filepath.Join(home, ".local", "bin")
	cargo := filepath.Join(home, ".cargo", "bin")
	bun := filepath.Join(home, ".bun", "bin")
	goBin := filepath.Join(home, "go", "bin")
	cacheBin := filepath.Join(home, ".cache", "tools", "bin")
	worktreeBin := filepath.Join(worktree, "bin")
	extraBin := filepath.Join(extraBind, "bin")
	outside := filepath.Join(t.TempDir(), "bin")
	base := strings.Join([]string{
		"/usr/bin", bun, goBin, local, "/bin", cargo, cacheBin, worktreeBin, extraBin, outside,
	}, ":")
	writable := append(HomeBinds(home), worktree, extraBind)
	got := PrependToolPath(base, home, writable, nil)
	want := strings.Join([]string{local, cargo, "/usr/bin", "/bin", outside}, ":")
	if got != want {
		t.Fatalf("PrependToolPath = %q, want %q", got, want)
	}

	// A read-only bind nested inside a writable mount keeps that entry.
	roRoot := t.TempDir()
	roKept := filepath.Join(roRoot, "ro-bin")
	if err := os.MkdirAll(roKept, 0o755); err != nil {
		t.Fatal(err)
	}
	roBase := "/usr/bin:" + roKept + ":" + filepath.Join(roRoot, "rw-bin")
	got = PrependToolPath(roBase, "", []string{roRoot}, []string{roKept})
	if want := "/usr/bin:" + roKept; got != want {
		t.Fatalf("PrependToolPath with read-only bind = %q, want %q", got, want)
	}
}

func TestPrepareBunNodeModulesSeedsFromBoardCheckout(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	files := map[string]string{
		".gitignore":       "node_modules/\n",
		"web/package.json": `{"dependencies":{"pkg":"1.0.0"}}`,
		"web/bun.lock":     "lock-v1\n",
	}
	repo := newBunCacheRepo(t, files)
	writeTestFile(t, filepath.Join(repo, "web/node_modules/pkg/package.json"), `{"name":"pkg"}`)
	writeTestFile(t, filepath.Join(repo, "web/node_modules/pkg/bin/run.sh"), "#!/bin/sh\necho ok\n")
	if err := os.Chmod(filepath.Join(repo, "web/node_modules/pkg/bin/run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../pkg/bin/run.sh", filepath.Join(repo, "web/node_modules/pkg/bin-link")); err != nil {
		t.Fatal(err)
	}

	wt := newBunCacheRepo(t, files)
	if err := PrepareBunNodeModules(ctx, home, repo, wt); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(wt, "web", "node_modules")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("worktree node_modules not a symlink: %v", err)
	}
	if want := filepath.Join(BunNodeModulesStore(home, wt), "web", "node_modules"); target != want {
		t.Fatalf("node_modules -> %q, want %q", target, want)
	}
	seededPkg := filepath.Join(link, "pkg", "package.json")
	got, err := os.ReadFile(seededPkg)
	if err != nil {
		t.Fatalf("seeded package missing: %v", err)
	}
	if string(got) != `{"name":"pkg"}` {
		t.Fatalf("seeded package = %q", got)
	}
	// The seed copies into fresh inodes, so writing through the worktree
	// symlink cannot mutate the board checkout's installed files.
	srcPath := filepath.Join(repo, "web/node_modules/pkg/package.json")
	srcInfo, err := os.Stat(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	dstInfo, err := os.Stat(seededPkg)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(srcInfo, dstInfo) {
		t.Fatalf("seeded package is hardlinked to the checkout's installed file")
	}
	if err := os.WriteFile(seededPkg, []byte(`{"name":"mutated"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if srcGot, err := os.ReadFile(srcPath); err != nil || string(srcGot) != `{"name":"pkg"}` {
		t.Fatalf("writing seeded package changed checkout file: %q, err = %v", srcGot, err)
	}
	runInfo, err := os.Stat(filepath.Join(link, "pkg", "bin", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if runInfo.Mode().Perm()&0o111 == 0 {
		t.Errorf("seeded executable mode = %v, want executable", runInfo.Mode())
	}
	binLink, err := os.Lstat(filepath.Join(link, "pkg", "bin-link"))
	if err != nil {
		t.Fatal(err)
	}
	if binLink.Mode()&os.ModeSymlink == 0 {
		t.Errorf("seeded bin-link mode = %v, want symlink", binLink.Mode())
	}
	if got, err := os.Readlink(filepath.Join(link, "pkg", "bin-link")); err != nil || got != "../pkg/bin/run.sh" {
		t.Errorf("seeded bin-link -> %q, err = %v", got, err)
	}

	// A stale temp directory from a crashed seed is replaced, not trusted.
	staleWT := newBunCacheRepo(t, files)
	staleParent := filepath.Join(BunNodeModulesStore(home, staleWT), "web")
	writeTestFile(t, filepath.Join(staleParent, "node_modules.seed-tmp", "junk"), "partial")
	if err := PrepareBunNodeModules(ctx, home, repo, staleWT); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(staleParent, "node_modules", "pkg", "package.json")); err != nil {
		t.Fatalf("stale temp seed did not install fresh modules: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(staleParent, "node_modules.seed-tmp")); !os.IsNotExist(err) {
		t.Errorf("seed temp directory left behind: %v", err)
	}

	// A seed that fails midway leaves the store empty and removes its temp
	// directory, so the next session retries instead of trusting a partial copy.
	if os.Geteuid() != 0 {
		badRepo := newBunCacheRepo(t, files)
		writeTestFile(t, filepath.Join(badRepo, "web/node_modules/a-ok"), "ok")
		badFile := filepath.Join(badRepo, "web/node_modules/z-unreadable")
		writeTestFile(t, badFile, "secret")
		if err := os.Chmod(badFile, 0); err != nil {
			t.Fatal(err)
		}
		badWT := newBunCacheRepo(t, files)
		if err := PrepareBunNodeModules(ctx, home, badRepo, badWT); err == nil {
			t.Fatal("PrepareBunNodeModules accepted unreadable seed file")
		}
		badStore := filepath.Join(BunNodeModulesStore(home, badWT), "web", "node_modules")
		badEntries, err := os.ReadDir(badStore)
		if err != nil {
			t.Fatal(err)
		}
		if len(badEntries) != 0 {
			t.Errorf("failed seed left %d entries in store", len(badEntries))
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(badStore), "node_modules.seed-tmp")); !os.IsNotExist(err) {
			t.Errorf("failed seed left temp directory behind: %v", err)
		}
	}

	// A worktree whose manifest or lockfile differs is left empty for its own
	// bun install rather than seeded with stale packages.
	changed := newBunCacheRepo(t, files)
	if err := os.WriteFile(filepath.Join(changed, "web", "package.json"), []byte(`{"dependencies":{"pkg":"2.0.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PrepareBunNodeModules(ctx, home, repo, changed); err != nil {
		t.Fatal(err)
	}
	changedStore := filepath.Join(BunNodeModulesStore(home, changed), "web", "node_modules")
	entries, err := os.ReadDir(changedStore)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("changed manifest was seeded with %d entries", len(entries))
	}

	// A checkout whose node_modules is a symlink is not followed as a seed.
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "secret.txt"), "do not copy")
	symlinkRepo := newBunCacheRepo(t, files)
	if err := os.MkdirAll(filepath.Join(symlinkRepo, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(symlinkRepo, "web", "node_modules")); err != nil {
		t.Fatal(err)
	}
	symlinkWT := newBunCacheRepo(t, files)
	if err := PrepareBunNodeModules(ctx, home, symlinkRepo, symlinkWT); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(symlinkWT, "web", "node_modules", "secret.txt")); !os.IsNotExist(err) {
		t.Fatalf("seeded through symlinked checkout node_modules: %v", err)
	}
}

func writeExec(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCLIBinDirResolution(t *testing.T) {
	argsDir := filepath.Join(t.TempDir(), "args-bin")
	argsTargetDir := filepath.Join(t.TempDir(), "target-bin")
	argsTarget := writeExec(t, argsTargetDir, "kanban-server")
	if err := os.MkdirAll(argsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	argsLink := filepath.Join(argsDir, "kanban")
	if err := os.Symlink(argsTarget, argsLink); err != nil {
		t.Fatal(err)
	}

	lookDir := filepath.Join(t.TempDir(), "look-bin")
	lookBin := writeExec(t, lookDir, "kanban")

	exeDir := filepath.Join(t.TempDir(), "exe-bin")
	exeBin := writeExec(t, exeDir, "kanban")

	siblingDir := filepath.Join(t.TempDir(), "sibling-bin")
	siblingServer := writeExec(t, siblingDir, "kanban-server")
	writeExec(t, siblingDir, "kanban")

	nonExecDir := filepath.Join(t.TempDir(), "nonexec-bin")
	if err := os.MkdirAll(nonExecDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nonExec := filepath.Join(nonExecDir, "kanban")
	if err := os.WriteFile(nonExec, []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}

	noLook := func(string) (string, error) { return "", exec.ErrNotFound }
	noExe := func() (string, error) { return "", os.ErrNotExist }

	if got := cliBinDir([]string{argsLink}, func(string) (string, error) { return lookBin, nil }, func() (string, error) { return exeBin, nil }); got != argsDir {
		t.Errorf("symlink os.Args[0] = %q, want symlink dir %q", got, argsDir)
	}
	if got := cliBinDir([]string{"kanban"}, func(string) (string, error) { return lookBin, nil }, func() (string, error) { return exeBin, nil }); got != lookDir {
		t.Errorf("bare os.Args[0] fell back to LookPath = %q, want %q", got, lookDir)
	}
	if got := cliBinDir([]string{"/tmp/kanban-server"}, func(string) (string, error) { return lookBin, nil }, noExe); got != lookDir {
		t.Errorf("non-kanban os.Args[0] = %q, want LookPath %q", got, lookDir)
	}
	if got := cliBinDir([]string{"/tmp/foo.test"}, noLook, func() (string, error) { return exeBin, nil }); got != exeDir {
		t.Errorf("os.Executable() named kanban = %q, want %q", got, exeDir)
	}
	if got := cliBinDir([]string{"/tmp/foo.test"}, noLook, func() (string, error) { return siblingServer, nil }); got != siblingDir {
		t.Errorf("os.Executable() sibling kanban = %q, want %q", got, siblingDir)
	}
	if got := cliBinDir([]string{nonExec}, func(string) (string, error) { return nonExec, nil }, func() (string, error) { return nonExec, nil }); got != "" {
		t.Errorf("non-executable kanban = %q, want empty", got)
	}
	if got := cliBinDir([]string{"/tmp/foo.test"}, noLook, func() (string, error) { return "/tmp/foo.test", nil }); got != "" {
		t.Errorf("no matching kanban = %q, want empty", got)
	}
}

func TestEnsureCLIOnPath(t *testing.T) {
	cliDir := filepath.Join(t.TempDir(), "cli")
	if err := os.MkdirAll(cliDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Appends without shadowing earlier entries.
	if got, want := EnsureCLIOnPath("/devshell/bin:/usr/bin", cliDir, nil, nil), "/devshell/bin:/usr/bin:"+cliDir; got != want {
		t.Errorf("append = %q, want %q", got, want)
	}
	// Does not duplicate (including uncleaned path forms).
	already := "/devshell/bin:" + cliDir + "/:/usr/bin"
	if got := EnsureCLIOnPath(already, cliDir, nil, nil); got != already {
		t.Errorf("dedup = %q, want %q", got, already)
	}
	// Empty base PATH.
	if got := EnsureCLIOnPath("", cliDir, nil, nil); got != cliDir {
		t.Errorf("empty PATH = %q, want %q", got, cliDir)
	}
	// Blocked inside a writable mount unless covered by an RO bind.
	writableRoot := t.TempDir()
	writableCLI := filepath.Join(writableRoot, "bin")
	if got := EnsureCLIOnPath("/usr/bin", writableCLI, []string{writableRoot}, nil); got != "/usr/bin" {
		t.Errorf("writable CLI dir = %q, want unchanged", got)
	}
	if got, want := EnsureCLIOnPath("/usr/bin", writableCLI, []string{writableRoot}, []string{writableCLI}), "/usr/bin:"+writableCLI; got != want {
		t.Errorf("RO-bound CLI dir inside writable root = %q, want %q", got, want)
	}
}

func TestProcessEnvIncludesCLIAndSurvivesLoginShell(t *testing.T) {
	cliDir := filepath.Join(t.TempDir(), "kanban-cli")
	cliBin := writeExec(t, cliDir, "kanban")
	earlyDir := filepath.Join(t.TempDir(), "early-bin")
	if err := os.MkdirAll(earlyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	origPath := os.Getenv("PATH")
	var baseParts []string
	for _, p := range filepath.SplitList(origPath) {
		if _, err := os.Stat(filepath.Join(p, "kanban")); err == nil {
			continue
		}
		baseParts = append(baseParts, p)
	}
	basePath := strings.Join(baseParts, string(os.PathListSeparator))
	t.Setenv("PATH", cliDir+string(os.PathListSeparator)+basePath)
	t.Setenv("__NIXOS_SET_ENVIRONMENT_DONE", "")

	// Explicit PATH without cliDir: both PTYCommand and Command must append cliDir once.
	sb := &Sandbox{Spec: Spec{
		Dir:    t.TempDir(),
		Direct: true,
		Env:    map[string]string{"PATH": earlyDir + string(os.PathListSeparator) + basePath},
	}}
	assertEnv := func(label string, kvs []string, wantEarlier string) {
		t.Helper()
		m := envMap(kvs)
		parts := filepath.SplitList(m["PATH"])
		cliIdx, earlyIdx, count := -1, -1, 0
		for i, p := range parts {
			cp := filepath.Clean(p)
			if cp == filepath.Clean(cliDir) {
				if cliIdx == -1 {
					cliIdx = i
				}
				count++
			}
			if wantEarlier != "" && cp == filepath.Clean(wantEarlier) && earlyIdx == -1 {
				earlyIdx = i
			}
		}
		if count != 1 {
			t.Fatalf("%s: PATH contains %q %d times, want 1: %q", label, cliDir, count, m["PATH"])
		}
		if wantEarlier != "" && (earlyIdx == -1 || cliIdx < earlyIdx) {
			t.Fatalf("%s: cliDir index %d shadowed earlier %q index %d: %q", label, cliIdx, wantEarlier, earlyIdx, m["PATH"])
		}
		if m[nixosSetEnvDoneEnv] != "1" {
			t.Fatalf("%s: %s = %q, want 1", label, nixosSetEnvDoneEnv, m[nixosSetEnvDoneEnv])
		}
		if m[prekAllowNoConfigEnv] != "1" {
			t.Fatalf("%s: %s = %q, want 1", label, prekAllowNoConfigEnv, m[prekAllowNoConfigEnv])
		}
	}

	_, _, ptyEnv, err := sb.PTYCommand([]string{"true"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertEnv("PTYCommand", ptyEnv, earlyDir)

	cmd, err := sb.Command(context.Background(), []string{"true"}, "", []string{"PATH=" + earlyDir + string(os.PathListSeparator) + basePath})
	if err != nil {
		t.Fatal(err)
	}
	assertEnv("Command", cmd.Env, earlyDir)

	// An explicit non-empty value in extraEnv is preserved; an empty value is
	// replaced with "1" because NixOS login shells treat empty as unset.
	customEnv, err := sb.Command(context.Background(), []string{"true"}, "", []string{nixosSetEnvDoneEnv + "=custom"})
	if err != nil {
		t.Fatal(err)
	}
	if got := envMap(customEnv.Env)[nixosSetEnvDoneEnv]; got != "custom" {
		t.Errorf("explicit %s = %q, want custom", nixosSetEnvDoneEnv, got)
	}
	emptyDoneEnv, err := sb.Command(context.Background(), []string{"true"}, "", []string{nixosSetEnvDoneEnv + "="})
	if err != nil {
		t.Fatal(err)
	}
	if got := envMap(emptyDoneEnv.Env)[nixosSetEnvDoneEnv]; got != "1" {
		t.Errorf("empty %s = %q, want 1", nixosSetEnvDoneEnv, got)
	}

	// An explicit PREK_ALLOW_NO_CONFIG in extraEnv is preserved too, so a
	// board or job can opt back into failing commits without a prek config.
	prekEnv, err := sb.Command(context.Background(), []string{"true"}, "", []string{prekAllowNoConfigEnv + "=0"})
	if err != nil {
		t.Fatal(err)
	}
	if got := envMap(prekEnv.Env)[prekAllowNoConfigEnv]; got != "0" {
		t.Errorf("explicit %s = %q, want 0", prekAllowNoConfigEnv, got)
	}

	// Real bash -lc must still resolve kanban, keep earlyDir ahead of cliDir,
	// and carry the prek missing-config guard past /etc/profile.
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
	out, err := sb.Run(context.Background(), []string{"bash", "-lc", `printf '%s\n%s\n%s\n' "$(command -v kanban)" "$PATH" "$PREK_ALLOW_NO_CONFIG"`}, "")
	if err != nil {
		t.Fatalf("bash -lc failed: %v\nout: %s", err, out)
	}
	lines := strings.SplitN(strings.TrimSpace(out), "\n", 3)
	if len(lines) != 3 {
		t.Fatalf("unexpected output: %q", out)
	}
	if lines[0] != cliBin {
		t.Fatalf("bash -lc command -v kanban = %q, want %q (PATH=%q)", lines[0], cliBin, lines[1])
	}
	if lines[2] != "1" {
		t.Fatalf("bash -lc PREK_ALLOW_NO_CONFIG = %q, want 1", lines[2])
	}
}
