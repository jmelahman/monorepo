package sandbox

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// mountOverlay is one mount in the sandbox's view of the filesystem. source
// is the host directory backing dest; synthetic mounts (tmpfs and proc) start
// empty.
type mountOverlay struct {
	dest      string
	source    string
	synthetic bool
}

// CheckProgram verifies that argv[0] can be resolved and executed inside the
// sandbox before a process is launched for it. It catches a resolved host
// path hidden by the sandbox (for example a binary under $HOME in the
// restricted profile, whose dedicated state home replaces $HOME) and reports
// the program and path instead of letting bwrap fail after the PTY holder has
// started. env is the final environment the process will get, used to resolve
// bare command names against the sandbox's PATH.
func (s *Sandbox) CheckProgram(argv, env []string, dir string) error {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return errors.New("no program to run")
	}
	program := argv[0]
	pathEnv := envValue(env, "PATH")
	if pathEnv == "" {
		pathEnv = os.Getenv("PATH")
	}
	base := dir
	if base == "" {
		base = s.Spec.Dir
	}

	if s.Spec.Direct {
		// Direct sessions still run through `nix develop -c` when configured,
		// so a bare name may come from the devShell rather than the host PATH.
		if s.Spec.NixDevelop != "" && !strings.ContainsRune(program, filepath.Separator) {
			return nil
		}
		candidate, err := resolveHostCommand(program, pathEnv, base)
		if err != nil {
			return err
		}
		if err := checkExecutable(candidate); err != nil {
			return fmt.Errorf("program %q (%s) is not executable: %w", program, candidate, err)
		}
		return nil
	}

	mounts := s.sandboxMounts()
	if strings.ContainsRune(program, filepath.Separator) {
		dest := program
		if !filepath.IsAbs(dest) {
			if filepath.IsAbs(base) {
				dest = filepath.Join(base, dest)
			}
		}
		if !filepath.IsAbs(dest) {
			// A relative program with no absolute working directory can only
			// resolve inside the sandbox; leave it for bwrap.
			return nil
		}
		return s.checkSandboxProgram(program, dest, mounts)
	}

	// `nix develop` builds the devShell's PATH when it starts; a bare name
	// may legitimately come from the project's devShell, not the host PATH.
	if s.Spec.NixDevelop != "" {
		return nil
	}

	var firstErr error
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry == "" {
			continue
		}
		destDir := entry
		if !filepath.IsAbs(destDir) {
			if !filepath.IsAbs(base) {
				continue
			}
			destDir = filepath.Join(base, destDir)
		}
		dest := filepath.Join(destDir, program)
		err := s.checkSandboxProgram(program, dest, mounts)
		if err == nil {
			return nil
		}
		if firstErr == nil || isHiddenByRestrictedHome(err) {
			firstErr = err
		}
	}
	if firstErr != nil {
		return fmt.Errorf("program %q is not available inside the sandbox on PATH %q: %w", program, pathEnv, firstErr)
	}
	return fmt.Errorf("program %q is not available inside the sandbox: %q is empty", program, "PATH")
}

func (s *Sandbox) checkSandboxProgram(program, dest string, mounts []mountOverlay) error {
	finalDest, hostPath, synthetic, err := resolveInSandbox(dest, mounts, 0)
	if err != nil {
		if synthetic {
			return fmt.Errorf("program %q at %q is not available inside the sandbox: the sandbox mounts an empty filesystem there: %w", program, dest, err)
		}
		reason := s.hiddenProgramReason(dest, finalDest, mounts)
		if reason != "" {
			return hiddenProgramError{fmt.Errorf("program %q at %q is not available inside the sandbox: %s: %w", program, dest, reason, err)}
		}
		return fmt.Errorf("program %q at %q is not available inside the sandbox: %w", program, dest, err)
	}
	if err := checkExecutable(hostPath); err != nil {
		if hidden := s.hiddenProgramReason(dest, finalDest, mounts); hidden != "" {
			return hiddenProgramError{fmt.Errorf("program %q at %q is not executable inside the sandbox: %s: %w", program, dest, hidden, err)}
		}
		if finalDest != dest {
			return fmt.Errorf("program %q at %q (resolves to %q inside the sandbox) is not executable: %w", program, dest, finalDest, err)
		}
		return fmt.Errorf("program %q at %q is not executable inside the sandbox: %w", program, dest, err)
	}
	return nil
}

// hiddenProgramReason explains when the sandbox replaces the host home with
// a dedicated state home, hiding host paths under it that were not bound.
func (s *Sandbox) hiddenProgramReason(requested, final string, mounts []mountOverlay) string {
	if s.Spec.StateHome == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	home = filepath.Clean(home)
	underHome := func(p string) bool {
		p = filepath.Clean(p)
		return p == home || strings.HasPrefix(p, home+string(filepath.Separator))
	}
	if !underHome(requested) && !underHome(final) {
		return ""
	}
	probe := final
	if probe == "" {
		probe = requested
	}
	_, _, overlay, ok := mapOverlay(probe, mounts)
	if !ok || overlay.source == "" || overlay.synthetic || filepath.Clean(overlay.source) != filepath.Clean(s.Spec.StateHome) {
		return ""
	}
	return fmt.Sprintf("host path %q is under $HOME %q, which the restricted sandbox replaces with its dedicated state home %q; host paths under $HOME are hidden unless bound (add the program's directory to [sandbox].binds or point [agents].bin_dir at a path outside $HOME)", requested, home, filepath.Clean(s.Spec.StateHome))
}

type hiddenProgramError struct{ err error }

func (e hiddenProgramError) Error() string { return e.err.Error() }
func (e hiddenProgramError) Unwrap() error { return e.err }

func isHiddenByRestrictedHome(err error) bool {
	var hidden hiddenProgramError
	return errors.As(err, &hidden)
}

func (s *Sandbox) sandboxMounts() []mountOverlay {
	mounts := []mountOverlay{
		{dest: "/", source: "/"},
		{dest: "/dev", source: "/dev"},
		{dest: "/proc", synthetic: true},
		{dest: "/tmp", synthetic: true},
	}
	masks, _ := runtimeMasks()
	for _, m := range masks {
		mounts = append(mounts, mountOverlay{dest: m, synthetic: true})
	}
	if s.Spec.StateHome != "" {
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			home = filepath.Clean(home)
			mounts = append(mounts, mountOverlay{dest: home, source: filepath.Clean(s.Spec.StateHome)})
			for _, rel := range RestrictedHomeReadOnlyFiles {
				hostPath := filepath.Join(home, filepath.FromSlash(rel))
				if info, err := os.Stat(hostPath); err != nil || info.IsDir() {
					continue
				}
				mounts = append(mounts, mountOverlay{dest: hostPath, source: hostPath})
			}
		}
	} else if home := maskableHomeDir(); home != "" {
		mounts = append(mounts, mountOverlay{dest: home, synthetic: true})
		for _, p := range defaultHomeReadOnlyPaths(home) {
			mounts = append(mounts, mountOverlay{dest: p, source: p})
		}
	}
	seenPreRO := map[string]bool{}
	for _, b := range s.Spec.PreROBinds {
		b = filepath.Clean(b)
		if b == "" || seenPreRO[b] || !exists(b) {
			continue
		}
		seenPreRO[b] = true
		mounts = append(mounts, mountOverlay{dest: b, source: b})
	}
	for _, b := range s.Spec.Binds {
		b = filepath.Clean(b)
		if b == "" || !exists(b) {
			continue
		}
		mounts = append(mounts, mountOverlay{dest: b, source: b})
	}
	for _, b := range s.Spec.ROBinds {
		b = filepath.Clean(b)
		if b == "" || !exists(b) {
			continue
		}
		mounts = append(mounts, mountOverlay{dest: b, source: b})
	}
	return mounts
}

func mapOverlay(dest string, mounts []mountOverlay) (source string, synthetic bool, overlay mountOverlay, ok bool) {
	dest = filepath.Clean(dest)
	var best mountOverlay
	for _, m := range mounts {
		m.dest = filepath.Clean(m.dest)
		match := m.dest == "/" || dest == m.dest || strings.HasPrefix(dest, m.dest+string(filepath.Separator))
		if !match {
			continue
		}
		if !ok || len(m.dest) >= len(best.dest) {
			best = m
			ok = true
		}
	}
	if !ok {
		return "", false, mountOverlay{}, false
	}
	if best.synthetic {
		return "", true, best, true
	}
	var rel string
	if best.dest != "/" {
		rel = strings.TrimPrefix(dest, best.dest)
		rel = strings.TrimPrefix(rel, string(filepath.Separator))
	} else {
		rel = strings.TrimPrefix(dest, string(filepath.Separator))
	}
	if rel == "" {
		return best.source, false, best, true
	}
	return filepath.Join(best.source, rel), false, best, true
}

// mountPathNeeded reports whether dest is a mount destination or an
// ancestor directory of one. The sandbox creates those paths even inside an
// otherwise empty synthetic mount (for example a bind under /tmp).
func mountPathNeeded(dest string, mounts []mountOverlay) bool {
	dest = filepath.Clean(dest)
	for _, m := range mounts {
		md := filepath.Clean(m.dest)
		if md == dest || strings.HasPrefix(md, dest+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// resolveInSandbox resolves dest as the sandbox sees it, following symlinks
// in the destination namespace and mapping each component through the mount
// overlays. It returns the final destination path, the host path backing it,
// and whether the path lands on a synthetic empty mount.
func resolveInSandbox(dest string, mounts []mountOverlay, depth int) (finalDest, hostPath string, synthetic bool, err error) {
	if depth > 40 {
		return dest, "", false, errors.New("too many levels of symbolic links")
	}
	dest = filepath.Clean(dest)
	if !filepath.IsAbs(dest) {
		return dest, "", false, fs.ErrNotExist
	}
	parts := strings.Split(strings.TrimPrefix(dest, string(filepath.Separator)), string(filepath.Separator))
	cur := string(filepath.Separator)
	for i := range parts {
		comp := parts[i]
		if comp == "" || comp == "." {
			continue
		}
		if comp == ".." {
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, comp)
		host, syn, _, ok := mapOverlay(next, mounts)
		if !ok {
			cur = next
			continue
		}
		if syn {
			if mountPathNeeded(next, mounts) {
				cur = next
				continue
			}
			return next, "", true, fs.ErrNotExist
		}
		info, lerr := os.Lstat(host)
		if lerr != nil {
			return next, host, false, lerr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, rerr := os.Readlink(host)
			if rerr != nil {
				return next, host, false, rerr
			}
			var targetDest string
			if filepath.IsAbs(target) {
				targetDest = target
			} else {
				targetDest = filepath.Join(cur, target)
			}
			if i+1 < len(parts) {
				targetDest = filepath.Join(targetDest, filepath.Join(parts[i+1:]...))
			}
			return resolveInSandbox(targetDest, mounts, depth+1)
		}
		cur = next
	}
	host, syn, _, _ := mapOverlay(cur, mounts)
	if syn {
		return cur, "", true, fs.ErrNotExist
	}
	return cur, host, false, nil
}

func resolveHostCommand(program, pathEnv, dir string) (string, error) {
	if strings.ContainsRune(program, filepath.Separator) {
		candidate := program
		if !filepath.IsAbs(candidate) {
			base := dir
			if base == "" {
				if abs, err := filepath.Abs("."); err == nil {
					base = abs
				}
			}
			candidate = filepath.Join(base, candidate)
		}
		return candidate, nil
	}
	var lastErr error
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry == "" {
			continue
		}
		base := dir
		if base == "" {
			if abs, err := filepath.Abs("."); err == nil {
				base = abs
			}
		}
		if !filepath.IsAbs(entry) {
			entry = filepath.Join(base, entry)
		}
		candidate := filepath.Join(entry, program)
		if err := checkExecutable(candidate); err == nil {
			return candidate, nil
		} else {
			lastErr = err
		}
	}
	if lastErr != nil {
		return "", fmt.Errorf("program %q not found on PATH %q: %w", program, pathEnv, lastErr)
	}
	return "", fmt.Errorf("program %q not found on PATH %q", program, pathEnv)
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

func envValue(env []string, key string) string {
	prefix := key + "="
	for _, kv := range slices.Backward(env) {
		if value, ok := strings.CutPrefix(kv, prefix); ok {
			return value
		}
	}
	return ""
}
