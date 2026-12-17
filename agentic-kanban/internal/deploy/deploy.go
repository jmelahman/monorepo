// Package deploy implements self-building, smoke-testing, atomic binary
// swapping, and rollback for the live kanban server.
package deploy

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultRef          = "master"
	defaultSmokeTimeout = 15 * time.Second
)

// State records the last deployed (or rolled-back) binary metadata on disk
// alongside the server binary (<bin-dir>/deploy.json).
type State struct {
	Commit         string `json:"commit,omitempty"`
	Short          string `json:"short,omitempty"`
	PreviousCommit string `json:"previous_commit,omitempty"`
	PreviousShort  string `json:"previous_short,omitempty"`
	DeployedAt     string `json:"deployed_at,omitempty"`
	DeployedBy     string `json:"deployed_by,omitempty"`
	BinPath        string `json:"bin_path,omitempty"`
	Action         string `json:"action,omitempty"`
}

// Result describes the outcome of a Deploy call.
type Result struct {
	OldCommit  string `json:"old_commit,omitempty"`
	OldShort   string `json:"old_short,omitempty"`
	NewCommit  string `json:"new_commit"`
	NewShort   string `json:"new_short"`
	Ref        string `json:"ref"`
	BinPath    string `json:"bin_path"`
	PrevPath   string `json:"prev_path,omitempty"`
	DryRun     bool   `json:"dry_run,omitempty"`
	Restarting bool   `json:"restarting,omitempty"`
}

// RollbackResult describes the outcome of a Rollback call.
type RollbackResult struct {
	OldCommit  string `json:"old_commit,omitempty"`
	OldShort   string `json:"old_short,omitempty"`
	NewCommit  string `json:"new_commit,omitempty"`
	NewShort   string `json:"new_short,omitempty"`
	BinPath    string `json:"bin_path"`
	PrevPath   string `json:"prev_path"`
	Restarting bool   `json:"restarting,omitempty"`
}

// Options configures a Deploy run.
type Options struct {
	// SourceDir is the kanban module directory inside the git repository
	// (e.g. <monorepo>/agentic-kanban or a standalone repo root).
	SourceDir string
	// Ref is the git ref to archive and build from (default: "master").
	Ref string
	// BinPath is the destination path for the server binary.
	BinPath string
	// DataDir is used for temporary working directories (<data-dir>/tmp) when set.
	DataDir string
	// Actor identifies who triggered the deploy ("director" or "user").
	Actor string
	// OldCommit is the currently running binary's commit SHA, used when no
	// prior deploy.json exists.
	OldCommit string
	// DryRun builds and smoke-tests without swapping the binary or recording state.
	DryRun bool
	// SmokeTimeout bounds how long SmokeTest waits for the new binary to serve
	// GET / and GET /api/boards. Defaults to 15s.
	SmokeTimeout time.Duration
	// BuildFunc optionally overrides the web+go build step. When nil,
	// DefaultBuild is used.
	BuildFunc func(ctx context.Context, workDir, outBin, commit, short string) error
	// SmokeFunc optionally overrides the smoke test step. When nil, SmokeTest
	// is used.
	SmokeFunc func(ctx context.Context, binPath string, timeout time.Duration) error
}

// ResolveBinPath returns the target path for the server binary. If
// KANBAN_SERVER_BIN is set, it wins; otherwise <dataDir>/bin/kanban-server.
func ResolveBinPath(dataDir string) string {
	if p := strings.TrimSpace(os.Getenv("KANBAN_SERVER_BIN")); p != "" {
		return filepath.Clean(p)
	}
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "bin", "kanban-server")
}

// PrevPath returns the backup path kept alongside binPath for rollback.
func PrevPath(binPath string) string {
	return binPath + ".prev"
}

// StatePath returns the deploy metadata JSON file path alongside binPath.
func StatePath(binPath string) string {
	return filepath.Join(filepath.Dir(binPath), "deploy.json")
}

// HasPrev reports whether a rollback backup binary exists for binPath.
func HasPrev(binPath string) bool {
	if binPath == "" {
		return false
	}
	fi, err := os.Stat(PrevPath(binPath))
	return err == nil && fi.Mode().IsRegular()
}

// ReadState reads the persisted deploy state alongside binPath. If no state
// file exists yet, it returns os.ErrNotExist.
func ReadState(binPath string) (*State, error) {
	if binPath == "" {
		return nil, os.ErrNotExist
	}
	raw, err := os.ReadFile(StatePath(binPath))
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("parse deploy state: %w", err)
	}
	return &st, nil
}

// WriteState atomically writes st to StatePath(binPath).
func WriteState(binPath string, st *State) error {
	dir := filepath.Dir(binPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir bin dir: %w", err)
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := StatePath(binPath) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return fmt.Errorf("write deploy state: %w", err)
	}
	if err := os.Rename(tmp, StatePath(binPath)); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename deploy state: %w", err)
	}
	return nil
}

// Deploy archives ref from SourceDir into a temporary directory, builds the
// binary, smoke-tests it on a free loopback port with a temp data dir, and
// (unless DryRun is set) atomically swaps it into BinPath while saving the
// previous binary as <BinPath>.prev.
func Deploy(ctx context.Context, opts Options) (*Result, error) {
	if strings.TrimSpace(opts.SourceDir) == "" {
		return nil, errors.New("deploy source directory is required")
	}
	if strings.TrimSpace(opts.BinPath) == "" {
		return nil, errors.New("deploy target binary path is required")
	}
	ref := strings.TrimSpace(opts.Ref)
	if ref == "" {
		ref = defaultRef
	}
	if strings.HasPrefix(ref, "-") {
		return nil, fmt.Errorf("invalid git ref %q", ref)
	}

	commit, short, err := ResolveCommit(ctx, opts.SourceDir, ref)
	if err != nil {
		return nil, err
	}

	oldCommit, oldShort := resolveOldCommit(opts.BinPath, opts.OldCommit)

	tmpParent := ""
	if opts.DataDir != "" {
		candidate := filepath.Join(opts.DataDir, "tmp")
		if err := os.MkdirAll(candidate, 0o755); err == nil {
			tmpParent = candidate
		}
	}
	workDir, err := os.MkdirTemp(tmpParent, "kanban-deploy-*")
	if err != nil {
		return nil, fmt.Errorf("create deploy temp dir: %w", err)
	}
	defer os.RemoveAll(workDir)

	srcDir := filepath.Join(workDir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir archive dir: %w", err)
	}
	if err := Archive(ctx, opts.SourceDir, commit, srcDir); err != nil {
		return nil, fmt.Errorf("archive %s: %w", short, err)
	}

	outBin := filepath.Join(workDir, "kanban-server")
	buildFn := opts.BuildFunc
	if buildFn == nil {
		buildFn = DefaultBuild
	}
	if err := buildFn(ctx, srcDir, outBin, commit, short); err != nil {
		return nil, fmt.Errorf("build %s: %w", short, err)
	}

	smokeTimeout := opts.SmokeTimeout
	if smokeTimeout <= 0 {
		smokeTimeout = defaultSmokeTimeout
	}
	smokeFn := opts.SmokeFunc
	if smokeFn == nil {
		smokeFn = SmokeTest
	}
	if err := smokeFn(ctx, outBin, smokeTimeout); err != nil {
		return nil, fmt.Errorf("smoke test %s: %w", short, err)
	}

	res := &Result{
		OldCommit: oldCommit,
		OldShort:  oldShort,
		NewCommit: commit,
		NewShort:  short,
		Ref:       ref,
		BinPath:   opts.BinPath,
		DryRun:    opts.DryRun,
	}
	if opts.DryRun {
		return res, nil
	}

	prevPath, err := Swap(outBin, opts.BinPath)
	if err != nil {
		return nil, fmt.Errorf("swap binary: %w", err)
	}
	res.PrevPath = prevPath

	st := &State{
		Commit:         commit,
		Short:          short,
		PreviousCommit: oldCommit,
		PreviousShort:  oldShort,
		DeployedAt:     time.Now().UTC().Format(time.RFC3339),
		DeployedBy:     opts.Actor,
		BinPath:        opts.BinPath,
		Action:         "deploy",
	}
	if err := WriteState(opts.BinPath, st); err != nil {
		return nil, fmt.Errorf("record deploy state: %w", err)
	}
	return res, nil
}

// Rollback atomically restores <binPath>.prev to binPath and records the
// rollback in deploy.json.
func Rollback(binPath, actor, runningCommit string) (*RollbackResult, error) {
	if strings.TrimSpace(binPath) == "" {
		return nil, errors.New("target binary path is required")
	}
	prevPath := PrevPath(binPath)
	fi, err := os.Stat(prevPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("no previous binary to roll back to (%s not found)", prevPath)
		}
		return nil, fmt.Errorf("stat previous binary: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("previous binary path %s is not a regular file", prevPath)
	}

	oldCommit, oldShort := resolveOldCommit(binPath, runningCommit)
	var restoredCommit, restoredShort string
	if st, err := ReadState(binPath); err == nil && st != nil {
		restoredCommit = st.PreviousCommit
		restoredShort = st.PreviousShort
		if restoredShort == "" {
			restoredShort = ShortSHA(restoredCommit)
		}
	}

	tmpNew := binPath + ".new"
	if err := copyFileAtomicStage(prevPath, tmpNew); err != nil {
		return nil, fmt.Errorf("stage rollback binary: %w", err)
	}
	if err := os.Rename(tmpNew, binPath); err != nil {
		_ = os.Remove(tmpNew)
		return nil, fmt.Errorf("activate rollback binary: %w", err)
	}

	st := &State{
		Commit:         restoredCommit,
		Short:          restoredShort,
		PreviousCommit: oldCommit,
		PreviousShort:  oldShort,
		DeployedAt:     time.Now().UTC().Format(time.RFC3339),
		DeployedBy:     actor,
		BinPath:        binPath,
		Action:         "rollback",
	}
	if err := WriteState(binPath, st); err != nil {
		return nil, fmt.Errorf("record rollback state: %w", err)
	}

	return &RollbackResult{
		OldCommit: oldCommit,
		OldShort:  oldShort,
		NewCommit: restoredCommit,
		NewShort:  restoredShort,
		BinPath:   binPath,
		PrevPath:  prevPath,
	}, nil
}

// ResolveCommit resolves ref to its full and short commit SHAs in sourceDir.
func ResolveCommit(ctx context.Context, sourceDir, ref string) (string, string, error) {
	if strings.HasPrefix(ref, "-") {
		return "", "", fmt.Errorf("invalid git ref %q", ref)
	}
	full, err := gitOutput(ctx, sourceDir, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", "", fmt.Errorf("resolve ref %q: %w", ref, err)
	}
	short, err := gitOutput(ctx, sourceDir, "rev-parse", "--short", full)
	if err != nil {
		short = ShortSHA(full)
	}
	return full, short, nil
}

// Archive extracts the committed tree at commit from sourceDir into destDir
// using `git archive --format=tar`.
func Archive(ctx context.Context, sourceDir, commit, destDir string) error {
	if strings.HasPrefix(commit, "-") {
		return fmt.Errorf("invalid commit %q", commit)
	}
	cmd := exec.CommandContext(ctx, "git", "-C", sourceDir, "archive", "--format=tar", commit, ".")
	cmd.Env = cleanGitEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	extractErr := extractTar(stdout, destDir)
	waitErr := cmd.Wait()
	if extractErr != nil {
		return extractErr
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("git archive: %s", msg)
		}
		return fmt.Errorf("git archive: %w", waitErr)
	}
	return nil
}

// DefaultBuild builds the embedded web frontend and Go server binary in workDir.
// It uses bun and go directly when available on PATH, falling back to
// `nix shell nixpkgs#bun` / `nix shell nixpkgs#go` when nix is installed.
func DefaultBuild(ctx context.Context, workDir, outBin, commit, short string) error {
	webDir := filepath.Join(workDir, "web")
	if _, err := os.Stat(filepath.Join(webDir, "package.json")); err == nil {
		if err := runWithTool(ctx, webDir, "bun", "nixpkgs#bun", "sh", "-c", "bun install --frozen-lockfile && bun run build"); err != nil {
			return fmt.Errorf("web build: %w", err)
		}
	}

	ldflags := fmt.Sprintf(
		"-X github.com/jmelahman/kanban/cmd/server.version=%s -X github.com/jmelahman/kanban/cmd/server.commit=%s",
		short, commit,
	)
	if err := runWithTool(ctx, workDir, "go", "nixpkgs#go", "go", "build", "-tags=embed", "-ldflags", ldflags, "-o", outBin, "."); err != nil {
		return fmt.Errorf("go build: %w", err)
	}
	return nil
}

// SmokeTest starts binPath on a free loopback port with an isolated temporary
// data directory and verifies that both GET / and GET /api/boards return 200.
func SmokeTest(ctx context.Context, binPath string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = defaultSmokeTimeout
	}
	addr, err := freeLoopbackAddr()
	if err != nil {
		return fmt.Errorf("allocate smoke port: %w", err)
	}
	smokeDir, err := os.MkdirTemp("", "kanban-smoke-*")
	if err != nil {
		return fmt.Errorf("create smoke data dir: %w", err)
	}
	defer os.RemoveAll(smokeDir)

	cmd := exec.Command(binPath, "serve", "--addr", addr, "--data-dir", smokeDir)
	cmd.Env = smokeEnv(smokeDir)
	var logs safeBuffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start smoke server: %w", err)
	}

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	defer stopProcess(cmd, done)

	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	baseURL := "http://" + addr
	var lastErr error
	for {
		if err := probeSmokeEndpoints(ctx, client, baseURL); err == nil {
			return nil
		} else {
			lastErr = err
		}

		select {
		case <-done:
			return fmt.Errorf("smoke server exited early (%w)\n%s", waitErr, logs.String())
		case <-ctx.Done():
			return fmt.Errorf("smoke test cancelled: %w\n%s", ctx.Err(), logs.String())
		case <-deadline.C:
			return fmt.Errorf("smoke test timed out after %s (last error: %w)\n%s", timeout, lastErr, logs.String())
		case <-ticker.C:
		}
	}
}

// Swap copies newBin onto binPath's filesystem as <binPath>.new, backs up any
// existing binPath to <binPath>.prev (atomically), and atomically renames
// <binPath>.new to binPath.
func Swap(newBin, binPath string) (string, error) {
	binDir := filepath.Dir(binPath)
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir bin dir: %w", err)
	}

	staged := binPath + ".new"
	if err := copyFileAtomicStage(newBin, staged); err != nil {
		return "", fmt.Errorf("stage new binary: %w", err)
	}

	var prevPath string
	if fi, err := os.Stat(binPath); err == nil && fi.Mode().IsRegular() {
		prevPath = PrevPath(binPath)
		prevStaged := prevPath + ".new"
		if err := copyFileAtomicStage(binPath, prevStaged); err != nil {
			_ = os.Remove(staged)
			return "", fmt.Errorf("backup previous binary: %w", err)
		}
		if err := os.Rename(prevStaged, prevPath); err != nil {
			_ = os.Remove(prevStaged)
			_ = os.Remove(staged)
			return "", fmt.Errorf("finalize previous binary backup: %w", err)
		}
	}

	if err := os.Rename(staged, binPath); err != nil {
		_ = os.Remove(staged)
		return "", fmt.Errorf("activate new binary: %w", err)
	}
	return prevPath, nil
}

// ShortSHA returns up to the first 8 characters of a commit SHA.
func ShortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func resolveOldCommit(binPath, fallback string) (string, string) {
	if st, err := ReadState(binPath); err == nil && st != nil && st.Commit != "" {
		short := st.Short
		if short == "" {
			short = ShortSHA(st.Commit)
		}
		return st.Commit, short
	}
	fallback = strings.TrimSpace(fallback)
	return fallback, ShortSHA(fallback)
}

func runWithTool(ctx context.Context, dir, tool, nixPkg, name string, args ...string) error {
	var cmd *exec.Cmd
	if _, err := exec.LookPath(tool); err == nil {
		cmd = exec.CommandContext(ctx, name, args...)
	} else if _, err := exec.LookPath("nix"); err == nil {
		nixArgs := append([]string{"shell", nixPkg, "-c", name}, args...)
		cmd = exec.CommandContext(ctx, "nix", nixArgs...)
	} else {
		return fmt.Errorf("neither %s nor nix found on PATH", tool)
	}
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = cleanGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func cleanGitEnv() []string {
	environ := os.Environ()
	env := make([]string, 0, len(environ))
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR":
			continue
		}
		env = append(env, kv)
	}
	return env
}

func extractTar(r io.Reader, destDir string) error {
	cleanDest := filepath.Clean(destDir)
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeXHeader {
			continue
		}
		rel := filepath.Clean(hdr.Name)
		if rel == "." || rel == "" {
			continue
		}
		target := filepath.Join(cleanDest, rel)
		if target != cleanDest && !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) {
			return fmt.Errorf("tar entry escapes destination: %q", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}
}

func copyFileAtomicStage(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

func freeLoopbackAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr, nil
}

func smokeEnv(smokeDir string) []string {
	scrub := map[string]bool{
		"KANBAN_SESSION_ID":    true,
		"KANBAN_BOARD_ID":      true,
		"KANBAN_API_URL":       true,
		"KANBAN_DATA_DIR":      true,
		"KANBAN_PTY_ID":        true,
		"KANBAN_ACTOR":         true,
		"KANBAN_SERVER_BIN":    true,
		"KANBAN_AGENTS_BIN":    true,
		"KANBAN_CONFIG":        true,
		"KANBAN_URL":           true,
		"KANBAN_API_BASE":      true,
		"KANBAN_BOARD_COMMIT":  true,
		"KANBAN_WORKTREES_DIR": true,
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if scrub[k] {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"KANBAN_BOARD_COMMIT=0",
		"KANBAN_CONFIG="+filepath.Join(smokeDir, "config.toml"),
	)
	return env
}

func probeSmokeEndpoints(ctx context.Context, client *http.Client, baseURL string) error {
	for _, p := range []string{"/", "/api/boards"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+p, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("GET %s: %w", p, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("GET %s: status %d", p, resp.StatusCode)
		}
	}
	return nil
}

func stopProcess(cmd *exec.Cmd, done <-chan struct{}) {
	if cmd.Process == nil {
		return
	}
	select {
	case <-done:
		return
	default:
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
		return
	case <-time.After(3 * time.Second):
	}
	_ = cmd.Process.Kill()
	<-done
}

type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
