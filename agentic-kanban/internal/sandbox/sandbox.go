// Package sandbox runs a session's processes on the host inside a bubblewrap
// sandbox: the whole filesystem read-only with /tmp, the user's runtime
// directory (see runtime_dir.go) and (in the default profile) $HOME masked by
// tmpfs, with read-write binds only for the
// session's worktree, the repo's git directory, the agent CLIs' state, shared
// build caches, and any paths the project names, plus minimal read-only home
// configs. The network, /dev and the user are the host's, so a session reaches
// the kanban API on localhost, its ports are host ports and a game project can
// use the GPU.
//
// A Sandbox is only a description; each process (an agent PTY, a shell, a
// task, a one-off script) is its own bwrap invocation. Every one is started
// with --die-with-parent, so they all end with the kanban server.
package sandbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// Spec describes one session's sandbox.
type Spec struct {
	// Dir is the default working directory: the session's project root.
	Dir string
	// PreROBinds are host paths mounted read-only before Binds, so writable
	// role paths (such as a board's .board/ inside a read-only repo checkout)
	// can overlay them read-write. Missing paths are skipped.
	PreROBinds []string
	// Binds are host paths mounted read-write at the same path. Missing
	// paths are skipped.
	Binds []string
	// ROBinds are host paths re-mounted read-only over a read-write parent
	// (the whole filesystem is already read-only). Missing paths are skipped.
	ROBinds []string
	// StateHome, when set, is a host directory bound read-write at the user's
	// $HOME instead of mounting the shared DefaultHomeBinds. The restricted
	// profile uses one dedicated directory per sandbox here.
	StateHome string
	// Env is added to every process's environment, over the server's own.
	Env map[string]string
	// Unset names environment keys removed from the final environment after
	// base, Env and extra env are layered, so a value can't leak in from the
	// server or any overlay.
	Unset []string
	// UnsetPrefixes removes every environment key with one of these prefixes
	// from the final environment.
	UnsetPrefixes []string
	// NixDevelop, when set, runs every command through `nix develop <ref> -c`,
	// so the session gets the project's devShell.
	NixDevelop string
	// SecretService gives every process the desktop keyring through a filtered
	// session bus. Commands that run agy get it without this; it is for roles
	// that run agy from a shell.
	SecretService bool
	// Direct runs commands on the host without bwrap. For tests, and for
	// projects that opt out with [sandbox] enabled = false.
	Direct bool
}

// Sandbox is a running session's sandbox: a Spec plus the id kanban records
// on the session row.
type Sandbox struct {
	ID   string
	Spec Spec
}

// DefaultHomeBinds are the paths under $HOME every session gets read-write:
// the agent CLIs' config and conversation state, and the build caches a
// read-only home would otherwise break.
var DefaultHomeBinds = []string{
	".claude",
	".gemini",
	// Codex keeps auth.json and config.toml here and writes every session's
	// rollout JSONL under ~/.codex/sessions/YYYY/MM/DD, so the whole directory
	// is writable inside the sandbox.
	".codex",
	// OpenCode keeps its credentials, sessions database and logs in its
	// data dir and its model and prompt history in its state dir, and
	// writes both on every start. Its config dir (~/.config/opencode) is
	// only read, so it stays read-only.
	// See REGRESSIONS.md: "OpenCode workers must run --standalone".
	".local/share/opencode",
	".local/state/opencode",
	".cache",
	"go",
	".npm",
	".bun",
	// Only Cargo's registry and git caches are writable. ~/.cargo's config and
	// credentials and the ~/.rustup toolchains stay read-only through
	// DefaultHomeReadOnlyBinds.
	".cargo/registry",
	".cargo/git",
}

// DefaultHomeReadOnlyBinds are the minimal paths under $HOME mounted read-only
// over the masked tmpfs $HOME in the default sandbox profile: git identity and
// ignore rules, OpenCode's read-only config, user tool bins on PATH, Cargo's
// read-only config and Rustup toolchains, and Nix user config and profiles.
// Cargo credentials (.cargo/credentials, .cargo/credentials.toml) are omitted
// by default so registry tokens are not exposed unless opted in via
// [sandbox].ro_binds. Missing entries and dangling symlinks are skipped.
var DefaultHomeReadOnlyBinds = []string{
	".gitconfig",
	".config/git/config",
	".config/git/ignore",
	".config/opencode",
	".local/bin",
	".cargo/bin",
	".cargo/config.toml",
	".cargo/config",
	".rustup",
	".config/nix",
	".local/state/nix",
	".nix-profile",
	".nix-defexpr",
}

// SharedCacheDirs are the per-user build caches every default-profile worker
// sandbox shares with the host and with other worktrees. They are created
// before the sandbox mounts HomeBinds so bubblewrap never skips a missing
// bind and tools can write to them from the first run.
var SharedCacheDirs = []string{
	".cache",
	".cache/go-build",
	".cache/kanban",
	"go",
	"go/pkg/mod",
	"go/pkg/sumdb",
	".npm",
	".bun",
	".bun/install/cache",
	".cargo/registry",
	".cargo/git",
	".cache/kanban/cargo-home",
	".cache/kanban/uv",
	UVToolDir,
	UVCacheDir,
}

// UVToolDir and UVCacheDir are uv's writable tool-install and download cache
// directories under the shared ~/.cache mount. uv otherwise writes tools to
// ~/.local/share/uv, which stays read-only in the sandbox.
const (
	UVToolDir  = ".cache/kanban/uv/tools"
	UVCacheDir = ".cache/kanban/uv/cache"
)

// CargoHomeDir is the writable CARGO_HOME inside the shared ~/.cache bind.
// Cargo writes lock files (.package-cache, .package-cache-mutate) and its
// SQLite global cache directly in CARGO_HOME, so it cannot be the read-only
// ~/.cargo itself. EnsureSharedCaches links its registry and git directories
// to ~/.cargo's shared caches and links existing ~/.cargo config and
// credential files read-only through the root view.
const CargoHomeDir = ".cache/kanban/cargo-home"

// BunNodeModulesStoreDir is the per-worktree node_modules store inside the
// ~/.bun bind. Linux link() returns EXDEV across distinct bind mounts even on
// one host filesystem, so it lives on the Bun cache's mount for hardlinks.
const BunNodeModulesStoreDir = ".bun/install/kanban-node-modules"

// EnsureSharedCaches creates the shared cache directories under home that
// HomeBinds mounts read-write. A missing path is skipped by bwrap's bind, so
// without this the first sandboxed build would look read-only.
func EnsureSharedCaches(home string) error {
	if home == "" {
		return nil
	}
	for _, rel := range SharedCacheDirs {
		if err := ensureRealDirUnder(home, rel); err != nil {
			return err
		}
	}
	cargoHost := filepath.Join(home, ".cargo")
	cargoHomeFd, err := openDirUnderRoot(home, CargoHomeDir, false)
	if err != nil {
		return err
	}
	defer closeFD(cargoHomeFd)
	for _, name := range []string{"registry", "git"} {
		if err := ensureSymlinkAt(cargoHomeFd, name, filepath.Join(cargoHost, name)); err != nil {
			return err
		}
	}
	for _, name := range []string{"config.toml", "config", "credentials.toml", "credentials"} {
		src := filepath.Join(cargoHost, name)
		if _, err := os.Stat(src); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
		if err := ensureSymlinkAt(cargoHomeFd, name, src); err != nil {
			return err
		}
	}
	return nil
}

func cleanRelativeUnderRoot(rel string) (string, error) {
	rel = filepath.Clean(filepath.FromSlash(rel))
	if rel == "." || rel == "" {
		return "", nil
	}
	if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes root", rel)
	}
	return rel, nil
}

// CacheEnvKeys are the environment variable names managed by CacheEnv, sorted.
var CacheEnvKeys = []string{
	"BUN_INSTALL_CACHE_DIR",
	"CARGO_HOME",
	"GOCACHE",
	"GOMODCACHE",
	"GOPATH",
	"UV_CACHE_DIR",
	"UV_TOOL_DIR",
}

// CacheEnvFrom returns the CacheEnvKeys entries present with non-empty values
// in env. Callers pass this to harnesses (such as Codex) whose shell snapshot
// sources user rc files that could otherwise overwrite inherited cache paths.
func CacheEnvFrom(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	var out map[string]string
	for _, k := range CacheEnvKeys {
		if v := env[k]; v != "" {
			if out == nil {
				out = make(map[string]string, len(CacheEnvKeys))
			}
			out[k] = v
		}
	}
	return out
}

// CacheEnv returns the shared build-cache environment for a default-profile
// session in repoPath. Go, Bun and Cargo read and write the host caches
// mounted by HomeBinds (Cargo's CARGO_HOME is a writable directory under
// ~/.cache/kanban/cargo-home whose registry and git entries link to ~/.cargo's
// shared caches, while ~/.cargo's config and credentials remain readable
// read-only). CARGO_TARGET_DIR is deliberately unset, so each worktree builds
// into its own target/ directory; see PrepareCargoTargets. Callers layer
// explicit [sandbox].env and board env vars over these defaults.
func CacheEnv(home string) map[string]string {
	if home == "" {
		return nil
	}
	return map[string]string{
		"GOCACHE":    filepath.Join(home, ".cache", "go-build"),
		"GOMODCACHE": filepath.Join(home, "go", "pkg", "mod"),
		// Go keeps pkg/sumdb under GOPATH, not GOMODCACHE; pin GOPATH to the
		// writable ~/go bind so toolchain verification never hits read-only ~/.go.
		"GOPATH":                filepath.Join(home, "go"),
		"BUN_INSTALL_CACHE_DIR": filepath.Join(home, ".bun", "install", "cache"),
		"CARGO_HOME":            filepath.Join(home, filepath.FromSlash(CargoHomeDir)),
		"UV_TOOL_DIR":           filepath.Join(home, filepath.FromSlash(UVToolDir)),
		"UV_CACHE_DIR":          filepath.Join(home, filepath.FromSlash(UVCacheDir)),
	}
}

// UserToolDirs are the per-user tool directories a session shell needs on
// PATH even when the server's own (systemd) PATH is minimal: kanban lives in
// ~/.local/bin and rustup's Cargo in ~/.cargo/bin. ~/.bun/bin is deliberately
// excluded: ~/.bun is mounted session-writable, so a previous session could
// plant binary names there and persist a PATH hijack into later sessions.
func UserToolDirs(home string) []string {
	if home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".cargo", "bin"),
	}
}

// nixosSetEnvDoneEnv is checked by NixOS's /etc/profile (bash -lc, sh -l) and
// /etc/zshenv (zsh -c, zsh -lc) before sourcing set-environment, which
// unconditionally overwrites PATH and drops both the kanban CLI directory and
// any nix develop devShell tools.
const nixosSetEnvDoneEnv = "__NIXOS_SET_ENVIRONMENT_DONE"

// prekAllowNoConfigEnv makes the user's global core.hooksPath prek shim exit
// 0 in a repository with no prek configuration instead of failing every
// commit, clone and checkout there. Worker sessions and jobs create throwaway
// repositories (tests, seeded servers, prek's own cache clones) that have no
// prek config, and only the user's interactive shell exports this variable.
// A repository that does have a prek config still runs every hook: the
// variable only silences the missing-config error. Set when unset, so a board
// can override it deliberately via [sandbox].env or per-job Env.
const prekAllowNoConfigEnv = "PREK_ALLOW_NO_CONFIG"

// CLIBinDir returns the directory containing the kanban CLI executable, or ""
// when it cannot be resolved. It prefers an explicit os.Args[0] path to a
// "kanban" executable (preserving symlink directories before exec resolution,
// such as a symlink to kanban-server), then exec.LookPath("kanban"), then
// os.Executable() when it is named "kanban" or sits alongside one.
func CLIBinDir() string {
	return cliBinDir(os.Args, exec.LookPath, os.Executable)
}

func cliBinDir(args []string, lookPath func(string) (string, error), executable func() (string, error)) string {
	if len(args) > 0 && strings.ContainsRune(args[0], filepath.Separator) {
		if abs, err := filepath.Abs(args[0]); err == nil && filepath.Base(abs) == "kanban" && isExecutableFile(abs) {
			return filepath.Dir(abs)
		}
	}
	if p, err := lookPath("kanban"); err == nil && p != "" {
		if abs, err := filepath.Abs(p); err == nil && isExecutableFile(abs) {
			return filepath.Dir(abs)
		}
	}
	if exe, err := executable(); err == nil && exe != "" {
		dir := filepath.Dir(exe)
		if filepath.Base(exe) == "kanban" && isExecutableFile(exe) {
			return dir
		}
		if isExecutableFile(filepath.Join(dir, "kanban")) {
			return dir
		}
	}
	return ""
}

func isExecutableFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// EnsureCLIOnPath appends dir to pathEnv unless dir is empty, already present
// on pathEnv (compared via filepath.Clean), or inside a session-writable mount
// not covered by readOnlyDirs. Appending keeps devShell and user tools earlier
// on PATH from being shadowed.
func EnsureCLIOnPath(pathEnv, dir string, writableDirs, readOnlyDirs []string) string {
	if dir == "" {
		return pathEnv
	}
	dir = filepath.Clean(dir)
	if pathBlocklist(writableDirs, readOnlyDirs)(dir) {
		return pathEnv
	}
	var parts []string
	for _, part := range filepath.SplitList(pathEnv) {
		if part == "" {
			continue
		}
		if filepath.Clean(part) == dir {
			return pathEnv
		}
		parts = append(parts, part)
	}
	parts = append(parts, dir)
	return strings.Join(parts, string(filepath.ListSeparator))
}

// ApplyCLIEnv ensures the resolved kanban CLI directory is on env["PATH"]
// (appended, without duplicating, and never inside a writable mount), sets
// __NIXOS_SET_ENVIRONMENT_DONE=1 when unset or empty so NixOS /etc/profile
// (bash -lc) and /etc/zshenv (zsh -c/-lc) do not reset PATH by sourcing
// set-environment, and sets PREK_ALLOW_NO_CONFIG=1 when unset so the user's
// global prek hook does not fail commits in throwaway repositories without a
// prek config.
func ApplyCLIEnv(env map[string]string, home string, spec Spec) {
	if env == nil {
		return
	}
	basePath, ok := env["PATH"]
	if !ok {
		basePath = os.Getenv("PATH")
	}
	env["PATH"] = EnsureCLIOnPath(basePath, CLIBinDir(), spec.SessionWritableDirs(home), spec.ROBinds)
	// NixOS login shells test [ -z "$__NIXOS_SET_ENVIRONMENT_DONE" ], so an
	// empty string triggers set-environment and wipes PATH just like unset.
	if env[nixosSetEnvDoneEnv] == "" {
		env[nixosSetEnvDoneEnv] = "1"
	}
	if _, set := env[prekAllowNoConfigEnv]; !set {
		env[prekAllowNoConfigEnv] = "1"
	}
}

func pathBlocklist(writableDirs, readOnlyDirs []string) func(string) bool {
	writable := cleanPathRoots(writableDirs)
	readOnly := cleanPathRoots(readOnlyDirs)
	return func(p string) bool {
		if p == "" || !filepath.IsAbs(p) {
			return false
		}
		cp := filepath.Clean(p)
		for _, ro := range readOnly {
			if pathEqualsOrAncestor(ro, cp) {
				return false
			}
		}
		for _, w := range writable {
			if pathEqualsOrAncestor(w, cp) {
				return true
			}
		}
		return false
	}
}

// SessionWritableDirs returns the host directories a sandbox mounts
// writable whose paths could also appear in PATH: every writable bind, plus
// the dedicated state home and its mounted $HOME destination when the
// restricted profile replaces the home directory.
func (s *Spec) SessionWritableDirs(home string) []string {
	out := append([]string(nil), s.Binds...)
	if s.StateHome != "" {
		out = append(out, s.StateHome)
		if home != "" {
			out = append(out, home)
		}
	}
	return out
}

// PrependToolPath puts the existing UserToolDirs first on pathEnv and drops
// entries under session-writable mounts (spec.Binds, including HomeBinds such
// as ~/.bun, ~/go and ~/.cache) from both those tool directories and the
// inherited PATH, unless a read-only bind covers the entry. The remaining
// inherited entries keep their original order.
func PrependToolPath(pathEnv, home string, writableDirs, readOnlyDirs []string) string {
	blocked := pathBlocklist(writableDirs, readOnlyDirs)
	var parts []string
	seen := map[string]bool{}
	add := func(p string) {
		if blocked(p) || seen[p] {
			return
		}
		seen[p] = true
		parts = append(parts, p)
	}
	for _, dir := range UserToolDirs(home) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			add(dir)
		}
	}
	for _, part := range filepath.SplitList(pathEnv) {
		if part == "" {
			continue
		}
		add(part)
	}
	return strings.Join(parts, string(filepath.ListSeparator))
}

func cleanPathRoots(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		out = append(out, filepath.Clean(p))
	}
	return out
}

// bunWorktreeKey identifies a worktree's node_modules store directory.
func bunWorktreeKey(worktreePath string) string {
	if worktreePath == "" {
		return ""
	}
	abs, err := filepath.Abs(worktreePath)
	if err != nil {
		abs = worktreePath
	}
	sum := sha256.Sum256([]byte(filepath.Clean(abs)))
	return hex.EncodeToString(sum[:12])
}

// BunNodeModulesStore returns the host directory that backs worktreePath's
// node_modules symlinks. It is on the ~/.bun mount, next to the shared Bun
// package cache, so sandboxed Bun installs can hardlink package files from the
// cache without crossing a bind-mount boundary. The directory is removed when
// the worktree is removed.
func BunNodeModulesStore(home, worktreePath string) string {
	if home == "" || worktreePath == "" {
		return ""
	}
	return filepath.Join(home, filepath.FromSlash(BunNodeModulesStoreDir), bunWorktreeKey(worktreePath))
}

// cacheGitCommandTimeout bounds host-side Git invocations that inspect
// session-writable paths, so a planted blocking file cannot hang startup.
const cacheGitCommandTimeout = 5 * time.Second

// PrepareBunNodeModules links each ignored, currently-missing node_modules next
// to a tracked package.json in worktreePath to a directory on the ~/.bun mount.
// Bun follows an existing node_modules symlink and installs into the target, so
// its package files are hardlinked from ~/.bun/install/cache within one mount.
// An empty target is first seeded by copying the board checkout's installed
// package node_modules when manifests and lockfiles match. Paths whose
// node_modules is not gitignored are left alone so the worktree never gains
// untracked files. repoPath is the board's trusted repository checkout;
// excludes are derived from its git directory, never from git metadata inside
// the writable worktree.
//
// See REGRESSIONS.md: "Host-side cache operations must not follow sandbox-planted symlinks".
func PrepareBunNodeModules(ctx context.Context, home, repoPath, worktreePath string) error {
	if home == "" || repoPath == "" || worktreePath == "" {
		return nil
	}
	worktreeFd, err := openDirPathNoFollow(worktreePath)
	if err != nil {
		switch {
		case errors.Is(err, syscall.ENOENT):
			return nil
		case errors.Is(err, syscall.ELOOP):
			return fmt.Errorf("worktree %q is a symlink", worktreePath)
		case errors.Is(err, syscall.ENOTDIR):
			return fmt.Errorf("worktree %q is not a directory", worktreePath)
		default:
			return err
		}
	}
	defer closeFD(worktreeFd)
	repoAbs, err := filepath.Abs(repoPath)
	if err != nil {
		return err
	}
	gitDir, err := trustedGitDirPath(repoAbs)
	if err != nil {
		return err
	}
	// Reject a symlink, hardlink, or blocking FIFO at info/exclude before Git
	// can open it and hang.
	if err := validateGitExclude(repoAbs); err != nil {
		return err
	}
	homeFd, err := openRootDir(home)
	if err != nil {
		return err
	}
	defer closeFD(homeFd)
	worktreeAbs, err := filepath.Abs(worktreePath)
	if err != nil {
		return err
	}
	lsCtx, cancel := context.WithTimeout(ctx, cacheGitCommandTimeout)
	defer cancel()
	out, err := exec.CommandContext(lsCtx, "git", "-C", worktreeAbs, "ls-files", "-z", "--", "*package.json").Output()
	if err != nil {
		return fmt.Errorf("list tracked package.json files: %w", err)
	}
	storeRelBase := filepath.FromSlash(path.Join(BunNodeModulesStoreDir, bunWorktreeKey(worktreePath)))
	for rel := range strings.SplitSeq(string(out), "\x00") {
		rel = filepath.ToSlash(rel)
		if rel == "" || path.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") ||
			(rel != "package.json" && !strings.HasSuffix(rel, "/package.json")) {
			continue
		}
		dirRel := path.Dir(rel)
		if dirRel == "." {
			dirRel = ""
		}
		dirFd, err := openDirRelAt(worktreeFd, filepath.FromSlash(dirRel))
		if err != nil {
			return fmt.Errorf("prepare node_modules for %s: %w", rel, err)
		}
		if err := prepareBunNodeModuleDir(ctx, home, repoAbs, gitDir, worktreeAbs, storeRelBase, rel, dirRel, dirFd, homeFd); err != nil {
			closeFD(dirFd)
			return err
		}
		closeFD(dirFd)
	}
	return nil
}

// prepareBunNodeModuleDir handles one tracked package.json's directory. dirFd
// is the opened package directory; the caller closes it.
func prepareBunNodeModuleDir(ctx context.Context, home, repoAbs, gitDir, worktreeAbs, storeRelBase, rel, dirRel string, dirFd, homeFd int) error {
	pkgSt, err := lstatAt(dirFd, path.Base(rel))
	if err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil
		}
		return err
	}
	if pkgSt.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil
	}
	nmRel := path.Join(dirRel, "node_modules")
	nmSt, nmErr := lstatAt(dirFd, "node_modules")
	if nmErr == nil {
		if nmSt.Mode&syscall.S_IFMT == syscall.S_IFLNK {
			target := filepath.Join(home, storeRelBase, filepath.FromSlash(nmRel))
			current, rerr := readlinkAt(dirFd, "node_modules")
			if rerr == nil && current == target {
				// Revalidate an existing target symlink too: a previous run may
				// have left it behind when the exclude write failed.
				if err := ensureGitIgnored(ctx, repoAbs, worktreeAbs, nmRel); err != nil {
					return err
				}
				if err := seedBunNodeModules(repoAbs, dirRel, dirFd, homeFd, filepath.Join(storeRelBase, filepath.FromSlash(nmRel))); err != nil {
					return fmt.Errorf("seed %s: %w", nmRel, err)
				}
			}
		}
		return nil
	}
	if !errors.Is(nmErr, syscall.ENOENT) {
		return nmErr
	}
	ignoredAsDir, err := gitCheckIgnored(ctx, gitDir, worktreeAbs, nmRel+"/")
	if err != nil {
		return err
	}
	if !ignoredAsDir {
		return nil
	}
	// Make sure the symlink itself is ignored before creating it, so a
	// failed exclude update can never leave an untracked symlink behind.
	if err := ensureGitIgnored(ctx, repoAbs, worktreeAbs, nmRel); err != nil {
		return err
	}
	storeRel := filepath.Join(storeRelBase, filepath.FromSlash(nmRel))
	targetFd, err := ensureDirRelAt(homeFd, storeRel)
	if err != nil {
		return err
	}
	closeFD(targetFd)
	target := filepath.Join(home, storeRel)
	if err := symlinkAt(target, dirFd, "node_modules"); err != nil {
		if errors.Is(err, syscall.EEXIST) {
			return nil
		}
		return err
	}
	ignored, err := gitCheckIgnored(ctx, gitDir, worktreeAbs, nmRel)
	if err != nil || !ignored {
		_ = unlinkAt(dirFd, "node_modules", 0)
		if err != nil {
			return err
		}
		return fmt.Errorf("%s is not ignored after creating node_modules symlink", nmRel)
	}
	if err := seedBunNodeModules(repoAbs, dirRel, dirFd, homeFd, storeRel); err != nil {
		return fmt.Errorf("seed %s: %w", nmRel, err)
	}
	return nil
}

// bunManifestFiles are the files that must match between the board checkout
// and the worktree before its installed node_modules is seeded from the
// checkout. A branch that changed a package manifest gets an empty store and
// runs its own bun install instead of stale packages.
var bunManifestFiles = []string{
	"package.json",
	"bun.lock",
	"bun.lockb",
	"package-lock.json",
	"pnpm-lock.yaml",
	"yarn.lock",
}

// seedBunNodeModules fills an empty worktree node_modules store from the
// board checkout's installed node_modules for the same package directory. It
// copies regular files (never hardlinks them, so a session writing through its
// symlink cannot mutate the read-only board checkout), recreates symlinks
// verbatim without following them, and skips the seed when any manifest or
// lockfile differs. Files are written to a temporary sibling directory and
// renamed into place only after the full copy succeeds, so a failed or partial
// seed never leaves a non-empty store for later sessions to trust.
func seedBunNodeModules(repoAbs, dirRel string, dirFd, homeFd int, storeRel string) error {
	parentRel := filepath.Dir(filepath.FromSlash(storeRel))
	base := filepath.Base(filepath.FromSlash(storeRel))
	parentFd, err := openDirRelAt(homeFd, parentRel)
	if err != nil {
		return err
	}
	defer closeFD(parentFd)
	targetFd, err := openDirAt(parentFd, base)
	if err != nil {
		return err
	}
	empty, err := dirIsEmpty(targetFd)
	closeFD(targetFd)
	if err != nil || !empty {
		return err
	}
	repoFd, err := openRootDir(repoAbs)
	if err != nil {
		return err
	}
	defer closeFD(repoFd)
	repoDirFd, err := openDirRelAt(repoFd, filepath.FromSlash(dirRel))
	if err != nil {
		// A package that only exists in the worktree (or a symlinked checkout
		// directory) has no trusted seed source.
		return nil
	}
	defer closeFD(repoDirFd)
	if !bunManifestsMatch(repoDirFd, dirFd) {
		return nil
	}
	srcFd, err := openDirAt(repoDirFd, "node_modules")
	if err != nil {
		// Missing, or a symlink (possibly to an empty store): nothing to seed.
		return nil
	}
	defer closeFD(srcFd)
	tmpName := base + ".seed-tmp"
	if err := removePathAt(parentFd, tmpName); err != nil {
		return err
	}
	tmpFd, err := ensureDirAt(parentFd, tmpName)
	if err != nil {
		return err
	}
	copyErr := cloneDirContents(srcFd, tmpFd)
	if closeErr := syscall.Close(tmpFd); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = removePathAt(parentFd, tmpName)
		return copyErr
	}
	if err := syscall.Renameat(parentFd, tmpName, parentFd, base); err != nil {
		_ = removePathAt(parentFd, tmpName)
		return fmt.Errorf("install seeded node_modules: %w", err)
	}
	return nil
}

// removePathAt removes name under dirFd without following a symlink at the
// final component, so a stale seed temp file or directory is safely cleaned.
func removePathAt(dirFd int, name string) error {
	child, err := openDirAt(dirFd, name)
	if err == nil {
		removeErr := removeDirContents(child)
		closeErr := syscall.Close(child)
		if removeErr != nil {
			return removeErr
		}
		if closeErr != nil {
			return closeErr
		}
		if err := unlinkAt(dirFd, name, atRemoveDir); err != nil && !errors.Is(err, syscall.ENOENT) {
			return err
		}
		return nil
	}
	if errors.Is(err, syscall.ENOENT) {
		return nil
	}
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
		if err := unlinkAt(dirFd, name, 0); err != nil && !errors.Is(err, syscall.ENOENT) {
			return err
		}
		return nil
	}
	return err
}

func dirIsEmpty(dirFd int) (bool, error) {
	dup, err := syscall.Dup(dirFd)
	if err != nil {
		return false, err
	}
	f := os.NewFile(uintptr(dup), "dir")
	entries, err := f.ReadDir(1)
	_ = f.Close()
	if errors.Is(err, io.EOF) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return len(entries) == 0, nil
}

// bunManifestsMatch compares the package.json and any lockfiles in the repo
// and worktree package directories. A missing file in either is a mismatch
// when the other side has it.
func bunManifestsMatch(repoDirFd, worktreeDirFd int) bool {
	for _, name := range bunManifestFiles {
		a, aOK, err := readSmallRegularAt(repoDirFd, name)
		if err != nil {
			return false
		}
		b, bOK, err := readSmallRegularAt(worktreeDirFd, name)
		if err != nil {
			return false
		}
		if aOK != bOK || !bytes.Equal(a, b) {
			return false
		}
	}
	return true
}

const maxBunManifestSize = 4 << 20

// readSmallRegularAt reads name under dirFd without following symlinks and
// without blocking on a planted FIFO. Missing files return (nil, false, nil).
func readSmallRegularAt(dirFd int, name string) ([]byte, bool, error) {
	fd, err := syscall.Openat(dirFd, name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return nil, false, err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Size > maxBunManifestSize {
		return nil, false, fmt.Errorf("%s is not a small regular file", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBunManifestSize+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > maxBunManifestSize {
		return nil, false, fmt.Errorf("%s is too large", name)
	}
	return data, true, nil
}

// cloneDirContents recursively copies directory contents from srcFd to
// dstFd. Regular files are copied into fresh inodes, symlinks are recreated
// verbatim, and special files are skipped.
func cloneDirContents(srcFd, dstFd int) error {
	return cloneDirContentsExcept(srcFd, dstFd, nil)
}

// cloneDirContentsExcept is cloneDirContents without the top-level entries
// that skip reports true for.
func cloneDirContentsExcept(srcFd, dstFd int, skip func(name string) bool) error {
	dup, err := syscall.Dup(srcFd)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(dup), "src")
	entries, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if skip != nil && skip(name) {
			continue
		}
		st, err := lstatAt(srcFd, name)
		if err != nil {
			if errors.Is(err, syscall.ENOENT) {
				continue
			}
			return err
		}
		switch st.Mode & syscall.S_IFMT {
		case syscall.S_IFDIR:
			if err := syscall.Mkdirat(dstFd, name, 0o755); err != nil && !errors.Is(err, syscall.EEXIST) {
				return err
			}
			src, err := openDirAt(srcFd, name)
			if err != nil {
				if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) {
					continue
				}
				return err
			}
			dst, err := openDirAt(dstFd, name)
			if err != nil {
				closeFD(src)
				return err
			}
			err = cloneDirContents(src, dst)
			closeFD(src)
			closeFD(dst)
			if err != nil {
				return err
			}
		case syscall.S_IFREG:
			if err := copyRegularFileAt(srcFd, name, st.Mode&0o777, dstFd); err != nil {
				return err
			}
		case syscall.S_IFLNK:
			target, err := readlinkAt(srcFd, name)
			if err != nil {
				return err
			}
			if err := symlinkAt(target, dstFd, name); err != nil && !errors.Is(err, syscall.EEXIST) {
				return err
			}
		}
	}
	return nil
}

func copyRegularFileAt(srcDirFd int, name string, mode uint32, dstDirFd int) error {
	srcFd, err := syscall.Openat(srcDirFd, name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(srcFd)
	var st syscall.Stat_t
	if err := syscall.Fstat(srcFd, &st); err != nil {
		return err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil
	}
	dstFd, err := syscall.Openat(dstDirFd, name, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, mode)
	if err != nil {
		if errors.Is(err, syscall.EEXIST) {
			return nil
		}
		return err
	}
	buf := make([]byte, 128*1024)
	for {
		n, rerr := syscall.Read(srcFd, buf)
		if n > 0 {
			for off := 0; off < n; {
				w, werr := syscall.Write(dstFd, buf[off:n])
				if werr != nil {
					if errors.Is(werr, syscall.EINTR) {
						continue
					}
					_ = syscall.Close(dstFd)
					_ = unlinkAt(dstDirFd, name, 0)
					return werr
				}
				off += w
			}
		}
		if rerr != nil {
			if errors.Is(rerr, syscall.EINTR) {
				continue
			}
			_ = syscall.Close(dstFd)
			_ = unlinkAt(dstDirFd, name, 0)
			return rerr
		}
		if n == 0 {
			break
		}
	}
	// Keep the source mtime: Cargo compares mtimes to decide what is stale.
	mtime := syscall.NsecToTimeval(st.Mtim.Nano())
	if err := syscall.Futimes(dstFd, []syscall.Timeval{mtime, mtime}); err != nil {
		_ = syscall.Close(dstFd)
		_ = unlinkAt(dstDirFd, name, 0)
		return err
	}
	if err := syscall.Fchmod(dstFd, mode); err != nil {
		_ = syscall.Close(dstFd)
		_ = unlinkAt(dstDirFd, name, 0)
		return err
	}
	if err := syscall.Close(dstFd); err != nil {
		_ = unlinkAt(dstDirFd, name, 0)
		return err
	}
	return nil
}

func gitCheckIgnored(ctx context.Context, gitDir, worktreePath, rel string) (bool, error) {
	checkCtx, cancel := context.WithTimeout(ctx, cacheGitCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, "git", "--git-dir", gitDir, "--work-tree", worktreePath, "check-ignore", "-q", "--", rel)
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("check git ignore for %s: %w", rel, err)
}

var (
	// gitExcludeWriteMu serializes read-modify-replace updates to info/exclude
	// within the server process.
	gitExcludeWriteMu sync.Mutex
	gitExcludeTempSeq uint64
)

func appendGitExclude(repoPath, rel string) error {
	gitExcludeWriteMu.Lock()
	defer gitExcludeWriteMu.Unlock()
	repoAbs, err := filepath.Abs(repoPath)
	if err != nil {
		return err
	}
	gitFd, err := openTrustedGitDir(repoAbs)
	if err != nil {
		return err
	}
	defer closeFD(gitFd)
	infoFd, err := ensureDirAt(gitFd, "info")
	if err != nil {
		return fmt.Errorf("git info dir: %w", err)
	}
	defer closeFD(infoFd)
	data, mode, err := readGitExclude(infoFd)
	if err != nil {
		return err
	}
	content := string(data)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += "/" + filepath.ToSlash(rel) + "\n"
	return replaceGitExclude(infoFd, []byte(content), mode)
}

// validateGitExclude checks info/exclude in the trusted repo without letting
// Git or appendGitExclude block on a planted special file.
func validateGitExclude(repoPath string) error {
	gitFd, err := openTrustedGitDir(repoPath)
	if err != nil {
		return err
	}
	defer closeFD(gitFd)
	infoFd, err := openDirAt(gitFd, "info")
	if errors.Is(err, syscall.ENOENT) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("git info dir: %w", err)
	}
	defer closeFD(infoFd)
	_, _, err = readGitExclude(infoFd)
	return err
}

// readGitExclude reads info/exclude through a read-only no-follow descriptor.
// It refuses a symlink, a non-regular file, or a file with extra hardlinks so a
// planted link can never make the host read or rewrite another inode.
func readGitExclude(infoFd int) ([]byte, uint32, error) {
	fd, err := syscall.Openat(infoFd, "exclude",
		syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) {
		return nil, 0o644, nil
	}
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, 0, errors.New("git exclude file is a symlink")
		}
		return nil, 0, fmt.Errorf("open git exclude: %w", err)
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		closeFD(fd)
		return nil, 0, err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		closeFD(fd)
		return nil, 0, errors.New("git exclude path is not a regular file")
	}
	if st.Nlink != 1 {
		closeFD(fd)
		return nil, 0, errors.New("git exclude file has multiple links")
	}
	f := os.NewFile(uintptr(fd), "exclude")
	data, err := io.ReadAll(f)
	closeErr := f.Close()
	if err != nil {
		return nil, 0, err
	}
	if closeErr != nil {
		return nil, 0, closeErr
	}
	return data, st.Mode & 0o777, nil
}

// replaceGitExclude writes content to a fresh O_EXCL|O_NOFOLLOW file in the
// held info directory and renames it over exclude, never mutating an existing
// exclude inode in place.
func replaceGitExclude(infoFd int, content []byte, mode uint32) error {
	var name string
	var fd int
	for range 100 {
		gitExcludeTempSeq++
		candidate := fmt.Sprintf("exclude.tmp-%d-%d", os.Getpid(), gitExcludeTempSeq)
		var err error
		fd, err = syscall.Openat(infoFd, candidate,
			syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, mode)
		if errors.Is(err, syscall.EEXIST) {
			continue
		}
		if err != nil {
			return fmt.Errorf("create git exclude temp: %w", err)
		}
		name = candidate
		break
	}
	if name == "" {
		return errors.New("create git exclude temp: too many collisions")
	}
	f := os.NewFile(uintptr(fd), name)
	_, err := f.Write(content)
	if err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err != nil {
		_ = unlinkAt(infoFd, name, 0)
		return err
	}
	if err := syscall.Renameat(infoFd, name, infoFd, "exclude"); err != nil {
		_ = unlinkAt(infoFd, name, 0)
		return fmt.Errorf("replace git exclude: %w", err)
	}
	return nil
}

// ensureGitIgnored makes sure rel is ignored as a symlink. A .gitignore
// pattern like "node_modules/" only matches directories, not the symlink
// PrepareBunNodeModules creates, so add an anchored pattern for it to the
// repository's trusted info/exclude when needed, then verify Git agrees.
func ensureGitIgnored(ctx context.Context, repoPath, worktreePath, rel string) error {
	cleanRel, err := cleanRelativeUnderRoot(rel)
	if err != nil {
		return err
	}
	gitRel := filepath.ToSlash(cleanRel)
	if gitRel == "" {
		return errors.New("refusing to ignore the worktree root")
	}
	gitDir, err := trustedGitDirPath(repoPath)
	if err != nil {
		return err
	}
	worktreeAbs, err := filepath.Abs(worktreePath)
	if err != nil {
		return err
	}
	ignored, err := gitCheckIgnored(ctx, gitDir, worktreeAbs, gitRel)
	if err != nil {
		return err
	}
	if !ignored {
		if err := appendGitExclude(repoPath, gitRel); err != nil {
			return err
		}
		ignored, err = gitCheckIgnored(ctx, gitDir, worktreeAbs, gitRel)
		if err != nil {
			return err
		}
	}
	if !ignored {
		return fmt.Errorf("%s is still not ignored", gitRel)
	}
	return nil
}

// RemoveBunNodeModules deletes the store directory backing worktreePath's
// node_modules symlinks when the worktree is removed.
func RemoveBunNodeModules(home, worktreePath string) error {
	if home == "" || worktreePath == "" {
		return nil
	}
	storeRel := filepath.FromSlash(path.Join(BunNodeModulesStoreDir, bunWorktreeKey(worktreePath)))
	return removeRealDirUnder(home, storeRel)
}

// ClaudeConfigDir readies home/.claude as Claude Code's config directory and
// returns it, for sessions to set as CLAUDE_CONFIG_DIR. Claude Code saves
// ~/.claude.json by renaming a new file over it, which a read-only $HOME
// refuses, so trust answers and settings would be lost every session. With
// CLAUDE_CONFIG_DIR set, it keeps that file inside the directory, which
// sessions may write. The first call seeds it from ~/.claude.json, so
// onboarding and settings carry over; after that the two copies diverge.
func ClaudeConfigDir(home string) (string, error) {
	return prepareClaudeConfigDir(filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json"))
}

// PrepareClaudeConfigDir readies dir as Claude Code's config directory,
// creating it when missing and seeding .claude.json from seedPath when it does
// not exist yet. A restricted sandbox can point CLAUDE_CONFIG_DIR at a
// directory other than $HOME/.claude, so the caller passes that mapped path.
func PrepareClaudeConfigDir(dir, seedPath string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("claude config directory is empty")
	}
	return prepareClaudeConfigDir(dir, seedPath)
}

func prepareClaudeConfigDir(dir, seedPath string) (string, error) {
	dst := filepath.Join(dir, ".claude.json")
	if exists(dst) {
		return dir, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if seedPath == "" {
		return dir, nil
	}
	data, err := os.ReadFile(seedPath)
	if errors.Is(err, fs.ErrNotExist) {
		return dir, nil
	} else if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".claude.json.seed-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	// Link, not rename: if a session's Claude wrote the file meanwhile, keep it.
	if err := os.Link(tmp.Name(), dst); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	return dir, nil
}

// HomeBinds resolves DefaultHomeBinds against home.
func HomeBinds(home string) []string {
	if home == "" {
		return nil
	}
	out := make([]string, 0, len(DefaultHomeBinds))
	for _, p := range DefaultHomeBinds {
		out = append(out, filepath.Join(home, p))
	}
	return out
}

// Profile values for [sandbox].profile.
const (
	ProfileDefault    = "default"
	ProfileRestricted = "restricted"
)

// ValidateProfile rejects unknown [sandbox].profile values instead of letting
// them silently fall back to the default profile.
func ValidateProfile(cfg *kanbantoml.SandboxSection) error {
	if cfg == nil || cfg.Profile == nil {
		return nil
	}
	switch *cfg.Profile {
	case "", ProfileDefault, ProfileRestricted:
		return nil
	default:
		return fmt.Errorf("invalid [sandbox].profile %q: must be empty, %q, or %q", *cfg.Profile, ProfileDefault, ProfileRestricted)
	}
}

// RestrictedProfile reports whether cfg opts into the restricted profile.
func RestrictedProfile(cfg *kanbantoml.SandboxSection) bool {
	return cfg != nil && cfg.Profile != nil && *cfg.Profile == ProfileRestricted
}

// RestrictedHomeReadOnlyFiles are safe host-home config files mounted
// read-only into a restricted sandbox's dedicated home so git still sees the
// user's global identity and config. Credentials and agent state are not
// included.
var RestrictedHomeReadOnlyFiles = []string{
	".gitconfig",
	".config/git/config",
	".config/git/ignore",
}

// RestrictedStateHomePath returns the dedicated state home path for key under
// root without creating it.
func RestrictedStateHomePath(root, key string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("sandbox state root is not configured")
	}
	return filepath.Join(root, sanitizeStateKey(key), "home"), nil
}

// RestrictedStateHome creates and returns a dedicated state directory for
// key under root. The directory is bound at the sandbox's $HOME, isolating
// agent credentials, history and caches from the host and other sandboxes.
func RestrictedStateHome(root, key string) (string, error) {
	home, err := RestrictedStateHomePath(root, key)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", err
	}
	for _, rel := range RestrictedHomeReadOnlyFiles {
		dst := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return "", err
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return "", err
		}
		if err := f.Close(); err != nil {
			return "", err
		}
	}
	return home, nil
}

func sanitizeStateKey(key string) string {
	var b strings.Builder
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "sandbox"
	}
	// Always hash the original key so the encoding is injective: a raw key
	// equal to another key's sanitized prefix (or its old hash suffix) still
	// gets its own state home. The full SHA-256 avoids collisions entirely
	// for practical key lengths; cap the readable prefix for NAME_MAX.
	if len(out) > 64 {
		out = out[:64]
	}
	h := sha256.Sum256([]byte(key))
	return out + "-" + hex.EncodeToString(h[:])
}

// Validate checks the spec for restricted-profile bind rules. When StateHome
// is set, the dedicated state home is mounted at $HOME, so a bind whose
// source or destination equals $HOME or is an ancestor of it (after resolving
// symlinks) would replace or shadow the dedicated state home. Such binds are
// rejected with an error instead of being mounted.
func (s *Spec) Validate() error {
	if s == nil || s.StateHome == "" {
		return nil
	}
	// When $HOME is unavailable there is no home path for a bind to overlap;
	// Args still fails closed with a missing bind source.
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		resolvedHome, err := resolveBindPath(home)
		if err != nil {
			return fmt.Errorf("restricted sandbox: resolve $HOME %q: %w", home, err)
		}
		for _, b := range s.PreROBinds {
			if err := validateRestrictedBind(s.StateHome, resolvedHome, "pre_ro_bind", b); err != nil {
				return err
			}
		}
		for _, b := range s.Binds {
			if err := validateRestrictedBind(s.StateHome, resolvedHome, "bind", b); err != nil {
				return err
			}
		}
		for _, b := range s.ROBinds {
			if err := validateRestrictedBind(s.StateHome, resolvedHome, "ro_bind", b); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateRestrictedBind(stateHome, resolvedHome, kind, path string) error {
	if stateHome == "" || strings.TrimSpace(path) == "" {
		return nil
	}
	// The source and destination are the same host path for Spec binds, but
	// check both roles explicitly so a future split cannot bypass the rule.
	for _, role := range []string{"source", "destination"} {
		resolved, err := resolveBindPath(path)
		if err != nil {
			return fmt.Errorf("restricted sandbox: resolve %s %s %q: %w", kind, role, path, err)
		}
		if pathEqualsOrAncestor(resolved, resolvedHome) {
			return fmt.Errorf("restricted sandbox: %s %q resolves to %q, which equals or is an ancestor of $HOME %q; refusing to replace the dedicated state home", kind, path, resolved, resolvedHome)
		}
	}
	return nil
}

// resolveBindPath resolves symlinks for path, following the deepest existing
// ancestor when the path does not exist yet.
func resolveBindPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	missing := ""
	for dir := abs; ; {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			if missing == "" {
				return resolved, nil
			}
			return filepath.Join(resolved, missing), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs, nil
		}
		missing = filepath.Join(filepath.Base(dir), missing)
		dir = parent
	}
}

// pathEqualsOrAncestor reports whether path equals target or is an ancestor
// of target.
func pathEqualsOrAncestor(path, target string) bool {
	path = filepath.Clean(path)
	target = filepath.Clean(target)
	if path == target {
		return true
	}
	rel, err := filepath.Rel(path, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// StateHostPath maps a path as seen inside the sandbox to the host path that
// backs it when the restricted profile mounts a dedicated StateHome. A path
// outside $HOME, a relative path, or a missing host home returns "", making
// the state unavailable instead of falling back to host state.
func (s *Spec) StateHostPath(path string) string {
	if s == nil || s.StateHome == "" {
		return path
	}
	if path == "" || !filepath.IsAbs(path) {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	home = filepath.Clean(home)
	clean := filepath.Clean(path)
	if clean == home {
		return s.StateHome
	}
	if rel, ok := strings.CutPrefix(clean, home+string(filepath.Separator)); ok {
		return filepath.Join(s.StateHome, rel)
	}
	return ""
}

// Args returns the argv that runs argv in the sandbox with dir as its working
// directory. env entries ("K=V") are set inside the sandbox on top of
// Spec.Env.
func (s *Sandbox) Args(argv []string, dir string) ([]string, error) {
	if dir == "" {
		dir = s.Spec.Dir
	}
	inner := argv
	if s.Spec.NixDevelop != "" {
		inner = append([]string{"nix", "develop", s.Spec.NixDevelop, "-c"}, argv...)
	}
	if err := s.Spec.Validate(); err != nil {
		return nil, err
	}
	if s.Spec.Direct {
		return inner, nil
	}
	args := []string{
		"bwrap",
		"--unshare-pid",
		"--die-with-parent",
		"--ro-bind", "/", "/",
		"--dev-bind", "/dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
	}
	args = append(args, runtimeDirArgs()...)
	if s.Spec.StateHome != "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			// Without a home to shadow, fail closed by binding a verified
			// missing source, so bwrap aborts rather than running with the
			// host home visible.
			args = append(args, "--bind", missingBindSource(s.Spec.StateHome), filepath.Join(string(filepath.Separator), "nonexistent-home"))
		} else {
			home = filepath.Clean(home)
			// Do not skip a missing source: bwrap itself must fail instead of
			// falling back to exposing the real host home read-only.
			args = append(args, "--bind", filepath.Clean(s.Spec.StateHome), home)
			for _, rel := range RestrictedHomeReadOnlyFiles {
				hostPath := filepath.Join(home, filepath.FromSlash(rel))
				if info, err := os.Stat(hostPath); err != nil || info.IsDir() {
					continue
				}
				args = append(args, "--ro-bind", hostPath, filepath.Join(home, filepath.FromSlash(rel)))
			}
		}
	} else if home := maskableHomeDir(); home != "" {
		// Mask the host $HOME so dotfiles and secrets not explicitly bound
		// (e.g. ~/.ssh, ~/.aws, ~/.gnupg, ~/.local/share/kanban/kanban.db)
		// are hidden even read-only. Minimal read-only configs go on first so
		// later writable binds (such as ~/.cargo/registry) can overlay them.
		args = append(args, "--tmpfs", home)
		for _, p := range defaultHomeReadOnlyPaths(home) {
			args = append(args, "--ro-bind", p, p)
		}
	}
	seenPreRO := map[string]bool{}
	for _, b := range s.Spec.PreROBinds {
		b = filepath.Clean(b)
		if b == "" || seenPreRO[b] || !exists(b) {
			continue
		}
		seenPreRO[b] = true
		args = append(args, "--ro-bind", b, b)
	}
	seen := map[string]bool{}
	for _, b := range s.Spec.Binds {
		b = filepath.Clean(b)
		if b == "" || seen[b] || !exists(b) {
			continue
		}
		seen[b] = true
		args = append(args, "--bind", b, b)
	}
	for _, b := range s.Spec.ROBinds {
		b = filepath.Clean(b)
		if b == "" || !exists(b) {
			continue
		}
		args = append(args, "--ro-bind", b, b)
	}
	if s.needsSecretService(argv) {
		if bus := newSecretBus(); bus != nil {
			// prefix ends with bwrap's path, replacing args[0].
			args = slices.Concat(bus.prefix, args[1:], bus.args)
		}
	}
	args = append(args, "--chdir", dir, "--")
	return append(args, inner...), nil
}

// baseEnvKeys are the server environment variables inherited by sandboxed
// processes and hooks. Server-only secrets such as GH_TOKEN and tokens are
// intentionally excluded; sessions get what they need through Spec.Env
// ([sandbox].env and board env vars), and the user can add names with the
// user-config-only [sandbox].inherit_env key.
var baseEnvKeys = map[string]bool{
	"PATH":              true,
	"HOME":              true,
	"USER":              true,
	"LOGNAME":           true,
	"SHELL":             true,
	"LANG":              true,
	"TERM":              true,
	"COLORTERM":         true,
	"TZ":                true,
	"TMPDIR":            true,
	"EDITOR":            true,
	"VISUAL":            true,
	"PAGER":             true,
	"LOCALE_ARCHIVE":    true,
	"TERMINFO":          true,
	"TERMINFO_DIRS":     true,
	"TZDIR":             true,
	"NIX_PATH":          true,
	"NIX_PROFILES":      true,
	"NIX_SSL_CERT_FILE": true,
	"SSL_CERT_FILE":     true,
	"SSL_CERT_DIR":      true,
	"GIT_SSL_CAINFO":    true,
	"XDG_RUNTIME_DIR":   true,
	"XDG_CONFIG_HOME":   true,
	"XDG_DATA_HOME":     true,
	"XDG_CACHE_HOME":    true,
	"XDG_STATE_HOME":    true,
	"XDG_CONFIG_DIRS":   true,
	"XDG_DATA_DIRS":     true,
	"HTTP_PROXY":        true,
	"HTTPS_PROXY":       true,
	"NO_PROXY":          true,
	"http_proxy":        true,
	"https_proxy":       true,
	"no_proxy":          true,
	"SSH_AUTH_SOCK":     true,
}

func isBaseEnvKey(key string) bool {
	return baseEnvKeys[key] || strings.HasPrefix(key, "LC_")
}

// InheritEnvNames returns the user config's [sandbox].inherit_env list.
func InheritEnvNames() []string {
	f := kanbantoml.Load("")
	if f.Sandbox == nil {
		return nil
	}
	return f.Sandbox.InheritEnv
}

// BaseEnv returns the allowlisted subset of the server's environment, plus
// any names in the user config's [sandbox].inherit_env.
func BaseEnv() []string {
	return BaseEnvFrom(os.Environ(), InheritEnvNames()...)
}

// BaseEnvFrom returns the entries of environ whose keys are safe to pass into
// sandboxed processes and hooks, plus any extra names from
// [sandbox].inherit_env.
func BaseEnvFrom(environ []string, extra ...string) []string {
	extraKeys := make(map[string]bool, len(extra))
	for _, key := range extra {
		if key = strings.TrimSpace(key); key != "" {
			extraKeys[key] = true
		}
	}
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		key, _, ok := strings.Cut(kv, "=")
		if ok && (isBaseEnvKey(key) || extraKeys[key]) {
			out = append(out, kv)
		}
	}
	return out
}

// Command builds the exec.Cmd for argv in the sandbox. extraEnv ("K=V") wins
// over Spec.Env, which wins over the allowlisted server environment. The
// command runs in its own process group, so Signal reaches everything it
// starts.
func (s *Sandbox) Command(ctx context.Context, argv []string, dir string, extraEnv []string) (*exec.Cmd, error) {
	args, err := s.Args(argv, dir)
	if err != nil {
		return nil, err
	}
	var cmd *exec.Cmd
	if ctx != nil {
		cmd = exec.CommandContext(ctx, args[0], args[1:]...)
	} else {
		cmd = exec.Command(args[0], args[1:]...)
	}
	if s.Spec.Direct {
		cmd.Dir = dir
		if cmd.Dir == "" {
			cmd.Dir = s.Spec.Dir
		}
	}
	cmd.Env = s.processEnv(extraEnv)
	if err := s.CheckProgram(argv, cmd.Env, dir); err != nil {
		return nil, err
	}
	newGroup(cmd)
	return cmd, nil
}

// processEnv builds the sorted environment for a process launched in s,
// ensuring the kanban CLI directory is on PATH and survives NixOS login shells.
func (s *Sandbox) processEnv(extraEnv []string) []string {
	m := mergeEnvMap(BaseEnv(), s.Spec.Env, extraEnv)
	home, _ := os.UserHomeDir()
	ApplyCLIEnv(m, home, s.Spec)
	return finalizeEnvMap(m, s.Spec.Unset, s.Spec.UnsetPrefixes)
}

// Run runs argv in the sandbox and returns its combined output.
func (s *Sandbox) Run(ctx context.Context, argv []string, dir string) (string, error) {
	cmd, err := s.Command(ctx, argv, dir, nil)
	if err != nil {
		return "", err
	}
	cmd.Cancel = func() error { return SignalGroup(cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// MergeEnv layers env maps and K=V lists over base, later layers winning,
// and returns a sorted K=V list with each key once.
func MergeEnv(base []string, layer map[string]string, extra []string) []string {
	return mergeEnv(base, layer, extra, nil, nil)
}

func mergeEnv(base []string, layer map[string]string, extra []string, unset, unsetPrefixes []string) []string {
	return finalizeEnvMap(mergeEnvMap(base, layer, extra), unset, unsetPrefixes)
}

func mergeEnvMap(base []string, layer map[string]string, extra []string) map[string]string {
	m := map[string]string{}
	add := func(kvs []string) {
		for _, kv := range kvs {
			if k, v, ok := strings.Cut(kv, "="); ok {
				m[k] = v
			}
		}
	}
	add(base)
	maps.Copy(m, layer)
	add(extra)
	return m
}

func finalizeEnvMap(m map[string]string, unset, unsetPrefixes []string) []string {
	for _, k := range unset {
		delete(m, k)
	}
	for k := range m {
		for _, prefix := range unsetPrefixes {
			if prefix != "" && strings.HasPrefix(k, prefix) {
				delete(m, k)
				break
			}
		}
	}
	keys := slices.Collect(maps.Keys(m))
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+m[k])
	}
	return out
}

// Available reports whether bwrap is on PATH.
func Available() error {
	if _, err := exec.LookPath("bwrap"); err != nil {
		return errors.New("bwrap (bubblewrap) is not on PATH; install it, or set [sandbox] enabled = false in .kanban.toml to run sessions unsandboxed")
	}
	return nil
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// maskableHomeDir returns the cleaned user home directory when it can be
// masked with --tmpfs (non-empty, not "/", and an existing directory).
func maskableHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	home = filepath.Clean(home)
	if home == string(filepath.Separator) {
		return ""
	}
	info, err := os.Stat(home)
	if err != nil || !info.IsDir() {
		return ""
	}
	return home
}

// sensitiveHomePaths are directories and files under $HOME that must never be
// exposed by defaultHomeReadOnlyPaths even if an allowlisted entry is replaced
// by a symlink pointing to them or to an ancestor directory.
var sensitiveHomePaths = []string{
	".ssh",
	".aws",
	".gnupg",
	".password-store",
	".config/gh",
	".config/gcloud",
	".config/op",
	".kube",
	".docker",
	".netrc",
	".local/share/keyrings",
	".local/share/kanban",
	".cargo/credentials.toml",
	".cargo/credentials",
}

func overlapsSensitiveHomePath(home, resolved string) bool {
	if resolved == home || pathEqualsOrAncestor(resolved, home) {
		return true
	}
	for _, rel := range sensitiveHomePaths {
		sens := filepath.Join(home, filepath.FromSlash(rel))
		if pathEqualsOrAncestor(resolved, sens) || pathEqualsOrAncestor(sens, resolved) {
			return true
		}
	}
	return false
}

func allowedKanbanTarget(home, resolvedHome, resolved string) bool {
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return false
	}
	inHome := pathEqualsOrAncestor(home, resolved) && resolved != home
	inResolvedHome := resolvedHome != home && pathEqualsOrAncestor(resolvedHome, resolved) && resolved != resolvedHome
	if !inHome && !inResolvedHome {
		return false
	}
	for _, h := range []string{home, resolvedHome} {
		kanbanData := filepath.Join(h, ".local", "share", "kanban")
		kanbanBin := filepath.Join(kanbanData, "bin")
		if pathEqualsOrAncestor(kanbanData, resolved) {
			return pathEqualsOrAncestor(kanbanBin, resolved) && resolved != kanbanBin
		}
	}
	if overlapsSensitiveHomePath(home, resolved) {
		return false
	}
	if resolvedHome != home && overlapsSensitiveHomePath(resolvedHome, resolved) {
		return false
	}
	return true
}

// defaultHomeReadOnlyPaths returns the existing DefaultHomeReadOnlyBinds under
// home whose resolved targets do not overlap sensitive home directories, plus
// the resolved target of ~/.local/bin/kanban when it is a regular executable
// file strictly under home (and, inside ~/.local/share/kanban, strictly under
// bin/ so the live kanban database directory is never exposed).
func defaultHomeReadOnlyPaths(home string) []string {
	if home == "" {
		return nil
	}
	home = filepath.Clean(home)
	resolvedHome := home
	if rh, err := filepath.EvalSymlinks(home); err == nil {
		resolvedHome = filepath.Clean(rh)
	}
	out := make([]string, 0, len(DefaultHomeReadOnlyBinds)+1)
	seen := map[string]bool{}
	add := func(p string) {
		p = filepath.Clean(p)
		if p == "" || seen[p] || p == home || !pathEqualsOrAncestor(home, p) {
			return
		}
		if _, err := os.Stat(p); err != nil {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, rel := range DefaultHomeReadOnlyBinds {
		candidate := filepath.Join(home, filepath.FromSlash(rel))
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			continue
		}
		resolved = filepath.Clean(resolved)
		if overlapsSensitiveHomePath(home, resolved) {
			continue
		}
		if resolvedHome != home && overlapsSensitiveHomePath(resolvedHome, resolved) {
			continue
		}
		add(candidate)
	}
	if resolved, err := filepath.EvalSymlinks(filepath.Join(home, ".local", "bin", "kanban")); err == nil {
		resolved = filepath.Clean(resolved)
		if allowedKanbanTarget(home, resolvedHome, resolved) {
			add(resolved)
		}
	}
	return out
}

// missingBindSource returns a path under stateHome that does not exist, so a
// bwrap --bind from it fails closed when the host home cannot be resolved.
func missingBindSource(stateHome string) string {
	base := filepath.Join(filepath.Clean(stateHome), ".kanban-missing-home")
	p := base
	for i := 1; exists(p); i++ {
		p = fmt.Sprintf("%s-%d", base, i)
	}
	return p
}

// TrustDir marks dir as trusted in the Claude Code config in configDir, so
// an agent started there without a terminal attached doesn't stop at the
// folder-trust prompt.
func TrustDir(configDir, dir string) error {
	return editClaudeConfig(configDir, func(cfg map[string]json.RawMessage) (bool, error) {
		projects := map[string]map[string]json.RawMessage{}
		if raw, ok := cfg["projects"]; ok {
			if err := json.Unmarshal(raw, &projects); err != nil {
				return false, fmt.Errorf("projects: %w", err)
			}
		}
		p := projects[dir]
		if p == nil {
			p = map[string]json.RawMessage{}
		}
		if string(p["hasTrustDialogAccepted"]) == "true" {
			return false, nil
		}
		p["hasTrustDialogAccepted"] = json.RawMessage("true")
		projects[dir] = p
		raw, err := json.Marshal(projects)
		cfg["projects"] = raw
		return true, err
	})
}

var agySettingsMu sync.Mutex

// AgySettingsPath is the Antigravity CLI's settings.json under home, where it
// keeps its trusted workspace folders.
func AgySettingsPath(home string) string {
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
}

// TrustAgyDir adds dir to the Antigravity CLI's trustedWorkspaces setting in
// home, so an agy started in a fresh worktree doesn't stop at its folder-trust
// prompt. Other settings and trusted folders are kept.
func TrustAgyDir(home, dir string) error {
	if home == "" || dir == "" {
		return nil
	}
	dir = filepath.Clean(dir)
	agySettingsMu.Lock()
	defer agySettingsMu.Unlock()

	path := AgySettingsPath(home)
	cfg := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	workspaces := make([]string, 0, 1)
	if raw, ok := cfg["trustedWorkspaces"]; ok && len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &workspaces); err != nil {
			return fmt.Errorf("%s: trustedWorkspaces: %w", path, err)
		}
	}
	if slices.Contains(workspaces, dir) {
		return nil
	}
	workspaces = append(workspaces, dir)
	raw, err := json.Marshal(workspaces)
	if err != nil {
		return err
	}
	cfg["trustedWorkspaces"] = raw
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings.json.edit-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// AcceptCodeMode answers Claude Code's one-time Code Mode opt-in in the
// config in configDir, which an agent started without a terminal attached
// would otherwise wait at. Only call it for agents whose sandbox asks for
// Code Mode.
func AcceptCodeMode(configDir string) error {
	return editClaudeConfig(configDir, func(cfg map[string]json.RawMessage) (bool, error) {
		changed := false
		for _, k := range []string{"codeModeCaveatsAcceptedV1", "codeModeAutoModeCaveatAcceptedV1"} {
			if string(cfg[k]) != "true" {
				cfg[k] = json.RawMessage("true")
				changed = true
			}
		}
		return changed, nil
	})
}

// editClaudeConfig rewrites configDir/.claude.json when edit reports a
// change. Claude Code may rewrite the file at the same moment; the write is
// a rename, so the file is never left half-written.
func editClaudeConfig(configDir string, edit func(map[string]json.RawMessage) (bool, error)) error {
	path := filepath.Join(configDir, ".claude.json")
	cfg := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	changed, err := edit(cfg)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if !changed {
		return nil
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(configDir, ".claude.json.edit-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
