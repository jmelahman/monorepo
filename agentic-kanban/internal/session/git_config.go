package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// gitConfigReadOnlyBinds returns the repository's shared git config files that
// sandboxes must re-mount read-only over a writable .git bind. The common git
// dir holds objects, refs and per-worktree admin dirs that linked worktrees
// need to write, but its config is shared by every checkout: `git config
// core.worktree ...` in a linked worktree without --worktree writes there and
// makes git in the main checkout act on another directory.
//
// config.worktree is always protected, even when absent: with
// extensions.worktreeConfig enabled the main checkout reads it, and a writable
// .git bind would let a worker create it (directly or with `git config
// --worktree`) to configure the main checkout. When missing, seed an empty
// placeholder so it can be mounted read-only too.
//
// See REGRESSIONS.md: "core.worktree in the shared git config".
func gitConfigReadOnlyBinds(repoPath string) []string {
	common := gitCommonDir(repoPath)
	if common == "" {
		return nil
	}
	var binds []string
	config := filepath.Join(common, "config")
	if info, err := os.Stat(config); err == nil && info.Mode().IsRegular() {
		binds = append(binds, config)
	}
	configWorktree := filepath.Join(common, "config.worktree")
	if err := ensureEmptyRegularFile(configWorktree); err == nil {
		if info, statErr := os.Stat(configWorktree); statErr == nil && info.Mode().IsRegular() {
			binds = append(binds, configWorktree)
		}
	}
	return binds
}

// ensureEmptyRegularFile leaves path as an existing regular file, creating an
// empty one when missing. O_EXCL avoids truncating a file another process just
// created or following a symlink.
func ensureEmptyRegularFile(path string) error {
	if info, err := os.Stat(path); err == nil {
		if info.Mode().IsRegular() {
			return nil
		}
		return errors.New(path + " is not a regular file")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, os.ErrExist) {
		info, statErr := os.Stat(path)
		if statErr == nil && info.Mode().IsRegular() {
			return nil
		}
		return err
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// gitCommonDir resolves repoPath's common git dir from its .git entry without
// invoking git. A primary checkout has a .git directory; a linked worktree has
// a .git file pointing at its per-worktree gitdir, whose commondir file points
// back at the shared git dir.
func gitCommonDir(repoPath string) string {
	if strings.TrimSpace(repoPath) == "" {
		return ""
	}
	dotgit := filepath.Join(repoPath, ".git")
	info, err := os.Stat(dotgit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return dotgit
	}
	if !info.Mode().IsRegular() {
		return ""
	}
	data, err := os.ReadFile(dotgit)
	if err != nil {
		return ""
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !ok {
		return ""
	}
	gitdir = strings.TrimSpace(gitdir)
	if gitdir == "" {
		return ""
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(repoPath, gitdir)
	}
	if data, err := os.ReadFile(filepath.Join(gitdir, "commondir")); err == nil {
		common := strings.TrimSpace(string(data))
		if common != "" {
			if !filepath.IsAbs(common) {
				common = filepath.Join(gitdir, common)
			}
			if info, err := os.Stat(common); err == nil && info.IsDir() {
				return filepath.Clean(common)
			}
		}
	}
	if info, err := os.Stat(gitdir); err == nil && info.IsDir() {
		return filepath.Clean(gitdir)
	}
	return ""
}
