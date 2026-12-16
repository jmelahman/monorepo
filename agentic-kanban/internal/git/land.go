package git

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// ErrNothingToLand is returned when the ticket branch has no commits ahead of
// the base branch (or every commit became empty after rebasing onto base).
var ErrNothingToLand = errors.New("nothing to land")

// LandedCommit is one commit replayed linearly onto the base branch.
type LandedCommit struct {
	SHA     string `json:"sha"`
	Short   string `json:"short"`
	Subject string `json:"subject"`
}

// LandOptions configures Land.
type LandOptions struct {
	// TempDir is the parent directory for the temporary worktree. When empty,
	// os.TempDir() is used. Never placed inside the user's checkout.
	TempDir string
	// DryRun rebases in the temporary worktree and reports what would land
	// without updating the base branch or touching the main checkout.
	DryRun bool
	// Identity optionally overrides user.name / user.email for rebased commits.
	Identity Identity
}

// LandResult describes a successful (or dry-run) linear land.
type LandResult struct {
	Branch      string         `json:"branch"`
	BaseBranch  string         `json:"base_branch"`
	PreviousSHA string         `json:"previous_sha"`
	MasterSHA   string         `json:"master_sha"`
	Commits     []LandedCommit `json:"commits"`
	DryRun      bool           `json:"dry_run,omitempty"`
}

// LandConflictError is returned when rebasing the ticket branch onto the base
// branch hits merge conflicts.
type LandConflictError struct {
	Branch    string
	Base      string
	Conflicts []string
	Detail    string
}

func (e *LandConflictError) Error() string {
	if len(e.Conflicts) > 0 {
		return fmt.Sprintf("rebase of %s onto %s conflicted in: %s", e.Branch, e.Base, strings.Join(e.Conflicts, ", "))
	}
	if e.Detail != "" {
		return fmt.Sprintf("rebase of %s onto %s conflicted: %s", e.Branch, e.Base, e.Detail)
	}
	return fmt.Sprintf("rebase of %s onto %s conflicted", e.Branch, e.Base)
}

// LandDirtyCheckoutError is returned when the main checkout has the base
// branch checked out and fast-forwarding would overwrite uncommitted changes.
type LandDirtyCheckoutError struct {
	Base   string
	Detail string
}

func (e *LandDirtyCheckoutError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("cannot fast-forward %s: checkout has conflicting uncommitted changes: %s", e.Base, e.Detail)
	}
	return fmt.Sprintf("cannot fast-forward %s: checkout has conflicting uncommitted changes", e.Base)
}

// BranchExists reports whether refs/heads/<branch> exists in repoPath.
func BranchExists(repoPath, branch string) bool {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return false
	}
	_, err := revParse(repoPath, "refs/heads/"+branch)
	return err == nil
}

// Land linearly replays branch's commits onto base in a temporary worktree
// outside repoPath, then fast-forwards base to the rebased tip.
//
// It never creates merge commits, never pushes, never force-updates, and never
// rewrites existing base history. If repoPath has base checked out, it uses
// `git -C repoPath merge --ff-only <sha>` so uncommitted changes in touched
// files are refused rather than overwritten; otherwise it advances
// refs/heads/<base> via `git update-ref` guarded by the previous SHA.
func Land(repoPath, branch, base string, opts LandOptions) (*LandResult, error) {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return nil, fmt.Errorf("invalid branch name %q", branch)
	}
	if base == "" || strings.HasPrefix(base, "-") {
		return nil, fmt.Errorf("invalid base branch name %q", base)
	}
	baseSHA, err := revParse(repoPath, "refs/heads/"+base)
	if err != nil {
		return nil, fmt.Errorf("base branch %q not found: %w", base, err)
	}
	branchSHA, err := revParse(repoPath, "refs/heads/"+branch)
	if err != nil {
		return nil, fmt.Errorf("ticket branch %q not found: %w", branch, err)
	}

	ahead, err := captureGit("-C", repoPath, "rev-list", baseSHA+".."+branchSHA)
	if err != nil {
		return nil, fmt.Errorf("list commits on %s: %w", branch, err)
	}
	if strings.TrimSpace(ahead) == "" {
		return nil, fmt.Errorf("%w: branch %s has no commits ahead of %s", ErrNothingToLand, branch, base)
	}

	parentDir, err := os.MkdirTemp(opts.TempDir, "kanban-land-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	wtDir := filepath.Join(parentDir, "wt")
	if err := run("-C", repoPath, "worktree", "add", "--detach", wtDir, branchSHA); err != nil {
		_ = os.RemoveAll(parentDir)
		return nil, fmt.Errorf("create temp worktree: %w", err)
	}
	defer func() {
		_ = RemoveWorktree(repoPath, wtDir)
		_ = os.RemoveAll(parentDir)
	}()

	rebaseArgs := append([]string{}, opts.Identity.configArgs()...)
	rebaseArgs = append(rebaseArgs, "rebase", baseSHA)
	if err := runCommitting(wtDir, rebaseArgs...); err != nil {
		conflicts := conflictedFiles(wtDir)
		RebaseAbort(wtDir)
		return nil, &LandConflictError{
			Branch:    branch,
			Base:      base,
			Conflicts: conflicts,
			Detail:    strings.TrimSpace(err.Error()),
		}
	}

	newHead, err := revParse(wtDir, "HEAD")
	if err != nil {
		return nil, fmt.Errorf("read rebased HEAD: %w", err)
	}
	if newHead == baseSHA {
		return nil, fmt.Errorf("%w: all commits on %s are already in %s", ErrNothingToLand, branch, base)
	}
	if err := exec.Command("git", "-C", repoPath, "merge-base", "--is-ancestor", baseSHA, newHead).Run(); err != nil {
		return nil, fmt.Errorf("rebased tip %s is not a descendant of %s", newHead, baseSHA)
	}
	merges, err := captureGit("-C", repoPath, "rev-list", "--merges", baseSHA+".."+newHead)
	if err != nil {
		return nil, fmt.Errorf("check linear history: %w", err)
	}
	if strings.TrimSpace(merges) != "" {
		return nil, fmt.Errorf("refusing non-linear history: merge commits found between %s and %s", baseSHA, newHead)
	}

	commits, err := listCommits(repoPath, baseSHA, newHead)
	if err != nil {
		return nil, err
	}

	res := &LandResult{
		Branch:      branch,
		BaseBranch:  base,
		PreviousSHA: baseSHA,
		MasterSHA:   newHead,
		Commits:     commits,
		DryRun:      opts.DryRun,
	}
	if opts.DryRun {
		return res, nil
	}

	cur, err := CurrentBranch(repoPath)
	if err != nil {
		return nil, fmt.Errorf("read main checkout branch: %w", err)
	}
	if cur == base {
		if err := MergeFFOnly(repoPath, newHead); err != nil {
			msg := strings.TrimSpace(err.Error())
			if isDirtyCheckoutError(msg) {
				return nil, &LandDirtyCheckoutError{Base: base, Detail: msg}
			}
			return nil, fmt.Errorf("fast-forward %s: %w", base, err)
		}
	} else {
		if err := run("-C", repoPath, "update-ref", "refs/heads/"+base, newHead, baseSHA); err != nil {
			return nil, fmt.Errorf("update-ref %s: %w", base, err)
		}
	}

	return res, nil
}

func conflictedFiles(wtDir string) []string {
	var files []string
	if out, err := captureGit("-C", wtDir, "diff", "--name-only", "--diff-filter=U"); err == nil {
		for line := range strings.SplitSeq(out, "\n") {
			if p := strings.TrimSpace(line); p != "" {
				files = append(files, p)
			}
		}
	}
	if len(files) == 0 {
		if out, err := captureGit("-C", wtDir, "status", "--porcelain"); err == nil {
			for line := range strings.SplitSeq(out, "\n") {
				if len(line) < 4 {
					continue
				}
				xy := line[:2]
				switch xy {
				case "DD", "AU", "UD", "UA", "DU", "AA", "UU":
					if p := strings.TrimSpace(line[3:]); p != "" {
						files = append(files, p)
					}
				}
			}
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

func listCommits(repoPath, baseSHA, newHead string) ([]LandedCommit, error) {
	out, err := captureGit("-C", repoPath, "log", "--reverse", "--format=%H%x1f%h%x1f%s", baseSHA+".."+newHead)
	if err != nil {
		return nil, fmt.Errorf("list landed commits: %w", err)
	}
	var commits []LandedCommit
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 3)
		if len(parts) != 3 {
			continue
		}
		commits = append(commits, LandedCommit{
			SHA:     parts[0],
			Short:   parts[1],
			Subject: parts[2],
		})
	}
	return commits, nil
}

func isDirtyCheckoutError(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "would be overwritten") ||
		strings.Contains(lower, "local changes") ||
		strings.Contains(lower, "untracked working tree files")
}
