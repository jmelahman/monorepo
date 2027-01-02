package git

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Folders and files a build or an install recreates, so losing them with a
// worktree loses nothing. Anything else git ignores may be someone's only copy.
var (
	rebuildableDirs = []string{
		"node_modules", "__pycache__", ".venv", "venv",
		"dist", "build", "target",
		".pytest_cache", ".ruff_cache", ".mypy_cache",
		".direnv", "test-results", "playwright-report",
	}
	rebuildableSuffixes = []string{".pyc", ".pyo", ".tsbuildinfo"}
	// Names that are rebuildable only as a symlink: an installed dependency
	// folder kept elsewhere, or a nix build result.
	rebuildableLinks = []string{"node_modules", "result"}
)

// maxListedIgnored bounds how many paths a refusal names.
const maxListedIgnored = 20

// IgnoredAtRisk returns the ignored files and non-empty folders in
// worktreePath that removing it would lose and no build or install would
// bring back. Paths in skip (saved elsewhere, or kanban's own) don't count.
func IgnoredAtRisk(worktreePath string, skip ...string) ([]string, error) {
	out, err := captureGit("-C", worktreePath, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory", "--no-empty-directory")
	if err != nil {
		return nil, err
	}
	var lost []string
	for entry := range strings.SplitSeq(out, "\x00") {
		if entry == "" {
			continue
		}
		rel, isDir := strings.CutSuffix(entry, "/")
		if !isDir {
			if !rebuildable(worktreePath, rel, skip) {
				lost = append(lost, entry)
			}
			continue
		}
		if slices.ContainsFunc(strings.Split(rel, "/"), func(s string) bool { return slices.Contains(rebuildableDirs, s) }) {
			continue
		}
		// git names a wholly ignored folder once; look inside so one that
		// holds only rebuildable files doesn't count.
		errFound := errors.New("found")
		err := filepath.WalkDir(filepath.Join(worktreePath, filepath.FromSlash(rel)), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if slices.Contains(rebuildableDirs, d.Name()) {
					return fs.SkipDir
				}
				return nil
			}
			sub, err := filepath.Rel(worktreePath, p)
			if err != nil {
				return err
			}
			if !rebuildable(worktreePath, filepath.ToSlash(sub), skip) {
				return errFound
			}
			return nil
		})
		switch {
		case errors.Is(err, errFound):
			lost = append(lost, entry)
		case err != nil:
			return nil, err
		}
	}
	return lost, nil
}

func rebuildable(worktreePath, rel string, skip []string) bool {
	if slices.Contains(skip, rel) {
		return true
	}
	parts := strings.Split(rel, "/")
	if slices.ContainsFunc(parts[:len(parts)-1], func(s string) bool { return slices.Contains(rebuildableDirs, s) }) {
		return true
	}
	name := path.Base(rel)
	if slices.ContainsFunc(rebuildableSuffixes, func(s string) bool { return strings.HasSuffix(name, s) }) {
		return true
	}
	if !slices.Contains(rebuildableLinks, name) {
		return false
	}
	info, err := os.Lstat(filepath.Join(worktreePath, filepath.FromSlash(rel)))
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// IgnoredBlocked returns why ignored files keep worktreePath, or "".
func IgnoredBlocked(worktreePath string, skip ...string) string {
	lost, err := IgnoredAtRisk(worktreePath, skip...)
	if err != nil {
		return fmt.Sprintf("check ignored files: %v", err)
	}
	if len(lost) == 0 {
		return ""
	}
	more := ""
	if n := len(lost) - maxListedIgnored; n > 0 {
		lost, more = lost[:maxListedIgnored], fmt.Sprintf(" and %d more", n)
	}
	return "ignored files would be lost: " + strings.Join(lost, ", ") + more
}

// RemoveCleanWorktree removes the linked worktree at worktreePath without
// --force, so git's own checks apply, after checking once more that it holds
// no work (and, with keepIgnored, no ignored files that would be lost).
// saved are ignored files kept elsewhere. hookFiles are kanban's own unedited hook files: untracked ones are deleted
// first, since git counts them as untracked work. A worktree locked by anyone
// but kanban is kept.
//
// See REGRESSIONS.md: "Worktree locking, removal, and attachments".
func RemoveCleanWorktree(repoPath, worktreePath string, keepIgnored bool, saved []string, hookFiles ...string) error {
	if _, blocked := worktreeCleanBlocked(worktreePath, hookFiles...); blocked != "" {
		return errors.New(blocked)
	}
	if keepIgnored {
		if blocked := IgnoredBlocked(worktreePath, slices.Concat(saved, hookFiles)...); blocked != "" {
			return errors.New(blocked)
		}
	}
	gitDir, err := captureGit("-C", worktreePath, "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return err
	}
	reason, err := os.ReadFile(filepath.Join(strings.TrimSpace(gitDir), "locked"))
	locked := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read worktree lock: %w", err)
	}
	if locked && strings.TrimSpace(string(reason)) != lockReason {
		return fmt.Errorf("worktree is locked: %s", strings.TrimSpace(string(reason)))
	}
	for _, rel := range hookFiles {
		out, err := captureGit("-C", worktreePath, "ls-files", "--others", "--exclude-standard", "--", rel)
		if err != nil {
			return err
		}
		if strings.TrimSpace(out) == "" {
			continue
		}
		if err := os.Remove(filepath.Join(worktreePath, filepath.FromSlash(rel))); err != nil {
			return err
		}
	}
	if locked {
		if err := run("-C", repoPath, "worktree", "unlock", worktreePath); err != nil {
			return err
		}
	}
	if err := run("-C", repoPath, "worktree", "remove", worktreePath); err != nil {
		if locked {
			if lockErr := LockWorktree(worktreePath); lockErr != nil {
				err = errors.Join(err, lockErr)
			}
		}
		return err
	}
	return nil
}

// WorktreeCleanBlocked reports whether worktreePath exists and, if so, why its
// changes keep it from being removed.
func WorktreeCleanBlocked(worktreePath string, ignoreUntracked ...string) (bool, string) {
	return worktreeCleanBlocked(worktreePath, ignoreUntracked...)
}

// ResolveCommit returns the commit ref names in the repository at dir.
func ResolveCommit(dir, ref string) (string, error) {
	return revParse(dir, ref)
}
