package session

import (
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
// config.worktree is included when present because the main checkout also
// reads it when extensions.worktreeConfig is enabled.
//
// See REGRESSIONS.md: "core.worktree in the shared git config".
func gitConfigReadOnlyBinds(repoPath string) []string {
	common := gitCommonDir(repoPath)
	if common == "" {
		return nil
	}
	var binds []string
	for _, name := range []string{"config", "config.worktree"} {
		p := filepath.Join(common, name)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			binds = append(binds, p)
		}
	}
	return binds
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
