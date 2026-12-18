package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// AgentsBinEnv names the environment variable that points the server at a
// directory containing the pinned agent CLI binaries (claude, agy, opencode, codex).
const AgentsBinEnv = "KANBAN_AGENTS_BIN"

// versionProbeTimeout bounds each `<agent> --version` invocation.
const versionProbeTimeout = 5 * time.Second

// BinaryInfo describes the resolved binary path and reported version for a
// harness CLI. Error is non-empty when the binary is missing or could not be
// executed.
type BinaryInfo struct {
	Binary  string `json:"binary,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// AgentsBinDir returns the configured directory for pinned agent CLI binaries,
// or "" when unset (meaning fall back to PATH). Precedence:
//  1. $KANBAN_AGENTS_BIN
//  2. [agents].bin_dir in the user-level kanban config (never a repo's
//     .kanban.toml, so a repository cannot redirect host binaries).
func AgentsBinDir() string {
	dir := strings.TrimSpace(os.Getenv(AgentsBinEnv))
	if dir == "" {
		f := kanbantoml.Load("")
		if f.Agents != nil && f.Agents.BinDir != nil {
			dir = strings.TrimSpace(*f.Agents.BinDir)
		}
	}
	if dir == "" {
		return ""
	}
	return expandHomeDir(dir)
}

// ResolveBinary resolves a harness executable name (e.g. "claude", "agy",
// "opencode", "codex") using AgentsBinDir() when set, falling back to PATH when unset.
func ResolveBinary(name string) (string, error) {
	return ResolveBinaryIn(AgentsBinDir(), name)
}

// ResolveBinaryIn resolves name against binDir when non-empty, or against PATH
// when binDir is empty. When binDir is set and the binary is missing or not
// executable, it returns a clear error rather than silently falling back to an
// unpinned system binary on PATH.
func ResolveBinaryIn(binDir, name string) (string, error) {
	if name == "" {
		return "", errors.New("harness binary name is empty")
	}
	if strings.ContainsRune(name, filepath.Separator) {
		if err := checkExecutable(name); err != nil {
			return "", fmt.Errorf("harness binary %q: %w", name, err)
		}
		return name, nil
	}
	if binDir != "" {
		candidate := filepath.Join(binDir, name)
		if err := checkExecutable(candidate); err != nil {
			return "", fmt.Errorf("harness binary %q not available in %q (%s / [agents].bin_dir): %w", name, binDir, AgentsBinEnv, err)
		}
		return candidate, nil
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("harness binary %q not found on PATH: %w", name, err)
	}
	return p, nil
}

// ResolveCommand returns a copy of cmd with cmd[0] resolved via ResolveBinary.
func ResolveCommand(cmd []string) ([]string, error) {
	return ResolveCommandIn(AgentsBinDir(), cmd)
}

// ResolveCommandIn returns a copy of cmd with cmd[0] resolved via
// ResolveBinaryIn.
func ResolveCommandIn(binDir string, cmd []string) ([]string, error) {
	if len(cmd) == 0 {
		return nil, errors.New("harness command is empty")
	}
	bin, err := ResolveBinaryIn(binDir, cmd[0])
	if err != nil {
		return nil, err
	}
	out := slices.Clone(cmd)
	out[0] = bin
	return out, nil
}

// PrependAgentsBin returns pathEnv with binDir placed first, unless binDir is
// empty or already the leading entry.
func PrependAgentsBin(pathEnv, binDir string) string {
	if binDir == "" {
		return pathEnv
	}
	if pathEnv == "" {
		return binDir
	}
	sep := string(os.PathListSeparator)
	first, _, _ := strings.Cut(pathEnv, sep)
	if filepath.Clean(first) == filepath.Clean(binDir) {
		return pathEnv
	}
	return binDir + sep + pathEnv
}

type versionCacheKey struct {
	realPath string
	size     int64
	modUnix  int64
}

var (
	versionCacheMu sync.Mutex
	versionCache   = map[versionCacheKey]string{}
)

// ProbeBinary resolves name using AgentsBinDir() and runs `<bin> --version`
// (cached by the resolved target's real path, size, and mtime).
func ProbeBinary(ctx context.Context, name string) BinaryInfo {
	return ProbeBinaryIn(ctx, AgentsBinDir(), name)
}

// ProbeBinaryIn resolves name against binDir (or PATH when empty) and runs
// `<bin> --version` with caching.
func ProbeBinaryIn(ctx context.Context, binDir, name string) BinaryInfo {
	bin, err := ResolveBinaryIn(binDir, name)
	if err != nil {
		return BinaryInfo{Error: err.Error()}
	}
	ver, err := probeVersion(ctx, bin)
	if err != nil {
		return BinaryInfo{Binary: bin, Error: err.Error()}
	}
	return BinaryInfo{Binary: bin, Version: ver}
}

// ProbeAll probes all registered harnesses concurrently and returns a map from
// harness ID to BinaryInfo.
func ProbeAll(ctx context.Context) map[string]BinaryInfo {
	return ProbeAllIn(ctx, AgentsBinDir())
}

// ProbeAllIn probes all registered harnesses concurrently against binDir.
func ProbeAllIn(ctx context.Context, binDir string) map[string]BinaryInfo {
	out := make(map[string]BinaryInfo, len(Registry))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, h := range Registry {
		if len(h.PTYCommand) == 0 {
			continue
		}
		wg.Add(1)
		go func(id, binName string) {
			defer wg.Done()
			info := ProbeBinaryIn(ctx, binDir, binName)
			mu.Lock()
			out[id] = info
			mu.Unlock()
		}(h.ID, h.PTYCommand[0])
	}
	wg.Wait()
	return out
}

func probeVersion(ctx context.Context, bin string) (string, error) {
	realPath, err := filepath.EvalSymlinks(bin)
	if err != nil {
		realPath = bin
	}
	var key versionCacheKey
	var cacheable bool
	if st, err := os.Stat(realPath); err == nil {
		key = versionCacheKey{
			realPath: realPath,
			size:     st.Size(),
			modUnix:  st.ModTime().UnixNano(),
		}
		cacheable = true
		versionCacheMu.Lock()
		if ver, ok := versionCache[key]; ok {
			versionCacheMu.Unlock()
			return ver, nil
		}
		versionCacheMu.Unlock()
	}

	probeCtx, cancel := context.WithTimeout(ctx, versionProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, bin, "--version")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := firstNonEmptyLine(stderr.String())
		if msg == "" {
			msg = firstNonEmptyLine(stdout.String())
		}
		if msg != "" {
			return "", fmt.Errorf("--version failed: %w (%s)", err, msg)
		}
		return "", fmt.Errorf("--version failed: %w", err)
	}
	ver := firstNonEmptyLine(stdout.String())
	if ver == "" {
		ver = firstNonEmptyLine(stderr.String())
	}
	if cacheable && ver != "" {
		versionCacheMu.Lock()
		versionCache[key] = ver
		versionCacheMu.Unlock()
	}
	return ver, nil
}

func firstNonEmptyLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func checkExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("is a directory")
	}
	if info.Mode().Perm()&0o111 == 0 {
		return errors.New("not executable")
	}
	return nil
}

func expandHomeDir(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}
