package git

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	// CheckTip validates the immutable source commit before replay.
	CheckTip func(string) error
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
	SourceSHA   string         `json:"source_sha"`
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

// LandRebaseError is a failed replay with no unmerged files, such as a
// signing failure. The underlying git error preserves the diagnostic.
type LandRebaseError struct {
	Branch string
	Base   string
	Err    error
}

func (e *LandRebaseError) Error() string {
	// Git uses the same exit status for conflicts and failed commits.
	detail := e.Err.Error()
	msg := strings.ToLower(detail)
	reason := "failed"
	switch {
	case strings.Contains(msg, ".git_signing_key_tmp"),
		strings.Contains(msg, "couldn't load public key"),
		strings.Contains(msg, "cannot sign with ssh-agent"),
		strings.Contains(msg, "couldn't find key in agent"),
		strings.Contains(msg, "couldn't get agent socket"),
		strings.Contains(msg, "gpg.ssh.defaultkeycommand"),
		strings.Contains(msg, "needs to be set for ssh signing"):
		reason = "failed to sign a commit (check that the server's ssh-agent has your key with ssh-add -l)"
	case strings.Contains(msg, "gpg failed to sign"):
		reason = "failed to sign a commit"
	case strings.Contains(msg, "failed to write commit object"):
		// A failed commit write can also mean an object-store error.
		reason = "failed to write a commit (if using SSH signing, check the server's ssh-agent with ssh-add -l)"
	}
	return fmt.Sprintf("rebase of %s onto %s %s: %s", e.Branch, e.Base, reason, detail)
}

func (e *LandRebaseError) Unwrap() error { return e.Err }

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

// BranchTip returns the full object ID of a local branch.
func BranchTip(repoPath, branch string) (string, error) {
	return revParse(repoPath, "refs/heads/"+branch)
}

// BranchExists reports whether refs/heads/<branch> exists in repoPath.
func BranchExists(repoPath, branch string) bool {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return false
	}
	_, err := revParse(repoPath, "refs/heads/"+branch)
	return err == nil
}

// CheckWorktree is a detached temporary worktree holding one or more ticket
// branches linearly rebased onto the base branch. The caller owns it and must
// call Cleanup when finished.
type CheckWorktree struct {
	RepoPath    string
	ParentDir   string
	Dir         string
	Branch      string
	BaseBranch  string
	BaseSHA     string
	SourceSHA   string
	HeadSHA     string
	Branches    []string
	Commits     []LandedCommit
	cleanupOnce sync.Once
}

// Cleanup removes the temporary worktree and its parent directory. It is safe
// to call multiple times or on a nil receiver.
func (w *CheckWorktree) Cleanup() {
	if w == nil {
		return
	}
	w.cleanupOnce.Do(func() {
		_ = RemoveWorktree(w.RepoPath, w.Dir)
		_ = os.RemoveAll(w.ParentDir)
	})
}

// PrepareCheckWorktree creates a detached temporary worktree outside repoPath
// with branch rebased onto base, optionally followed by each branch in with
// stacked linearly on top. On error, the temporary worktree is removed before
// returning. On success, the caller must call Cleanup.
func PrepareCheckWorktree(repoPath, branch, base string, with []string, opts LandOptions) (*CheckWorktree, error) {
	return prepareRebasedWorktree(repoPath, branch, base, with, "kanban-check-*", opts)
}

func prepareRebasedWorktree(repoPath, branch, base string, with []string, prefix string, opts LandOptions) (*CheckWorktree, error) {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return nil, fmt.Errorf("invalid branch name %q", branch)
	}
	if base == "" || strings.HasPrefix(base, "-") {
		return nil, fmt.Errorf("invalid base branch name %q", base)
	}
	seen := map[string]bool{branch: true}
	var extraBranches []string
	for _, extra := range with {
		if extra == "" || strings.HasPrefix(extra, "-") {
			return nil, fmt.Errorf("invalid branch name %q", extra)
		}
		if seen[extra] {
			continue
		}
		seen[extra] = true
		extraBranches = append(extraBranches, extra)
	}
	if err := CheckWorkTree(repoPath); err != nil {
		return nil, err
	}
	baseSHA, err := revParse(repoPath, "refs/heads/"+base)
	if err != nil {
		return nil, fmt.Errorf("base branch %q not found: %w", base, err)
	}
	branchSHA, err := BranchTip(repoPath, branch)
	if err != nil {
		return nil, fmt.Errorf("ticket branch %q not found: %w", branch, err)
	}

	if opts.CheckTip != nil && !opts.DryRun {
		if err := opts.CheckTip(branchSHA); err != nil {
			return nil, err
		}
	}
	ahead, err := captureGit("-C", repoPath, "rev-list", baseSHA+".."+branchSHA)
	if err != nil {
		return nil, fmt.Errorf("list commits on %s: %w", branch, err)
	}
	if strings.TrimSpace(ahead) == "" {
		return nil, fmt.Errorf("%w: branch %s has no commits ahead of %s", ErrNothingToLand, branch, base)
	}
	// Resolve every extra branch before creating the temp worktree.
	extraRefs, err := resolveExtraBranches(repoPath, base, baseSHA, extraBranches)
	if err != nil {
		return nil, err
	}

	parentDir, err := os.MkdirTemp(opts.TempDir, prefix)
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	wtDir := filepath.Join(parentDir, "wt")
	env := landWorktreeEnv()
	addArgs := append(append([]string{}, landWorktreeArgs...), "-C", repoPath, "worktree", "add", "--detach", wtDir, branchSHA)
	if err := runEnv(env, addArgs...); err != nil {
		_ = os.RemoveAll(parentDir)
		return nil, fmt.Errorf("create temp worktree: %w", err)
	}
	wt := &CheckWorktree{
		RepoPath:   repoPath,
		ParentDir:  parentDir,
		Dir:        wtDir,
		Branch:     branch,
		BaseBranch: base,
		BaseSHA:    baseSHA,
		SourceSHA:  branchSHA,
		Branches:   append([]string{branch}, extraBranches...),
	}
	cleanupOnErr := true
	defer func() {
		if cleanupOnErr {
			wt.Cleanup()
		}
	}()

	if err := rebaseInWorktree(env, wtDir, branch, base, opts.Identity, "rebase", "--no-autostash", "--no-update-refs", baseSHA); err != nil {
		return nil, err
	}
	newHead, err := revParse(wtDir, "HEAD")
	if err != nil {
		return nil, fmt.Errorf("read rebased HEAD: %w", err)
	}
	if newHead == baseSHA && len(extraBranches) == 0 {
		return nil, fmt.Errorf("%w: all commits on %s are already in %s", ErrNothingToLand, branch, base)
	}
	for _, extra := range extraRefs {
		checkoutArgs := append(append([]string{}, landWorktreeArgs...), "-C", wtDir, "checkout", "--detach", extra.sha)
		if err := runEnv(env, checkoutArgs...); err != nil {
			return nil, fmt.Errorf("checkout %s in temp worktree: %w", extra.branch, err)
		}
		if err := rebaseInWorktree(env, wtDir, extra.branch, base, opts.Identity, "rebase", "--no-autostash", "--no-update-refs", "--onto", newHead, extra.mergeBase); err != nil {
			return nil, err
		}
		newHead, err = revParse(wtDir, "HEAD")
		if err != nil {
			return nil, fmt.Errorf("read rebased HEAD after %s: %w", extra.branch, err)
		}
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
	wt.HeadSHA = newHead
	wt.Commits = commits
	cleanupOnErr = false
	return wt, nil
}

type extraBranchRef struct {
	branch    string
	sha       string
	mergeBase string
}

func resolveExtraBranches(repoPath, base, baseSHA string, branches []string) ([]extraBranchRef, error) {
	refs := make([]extraBranchRef, len(branches))
	for i, extra := range branches {
		sha, err := BranchTip(repoPath, extra)
		if err != nil {
			return nil, fmt.Errorf("branch %q not found: %w", extra, err)
		}
		mb, err := captureGit("-C", repoPath, "merge-base", baseSHA, sha)
		if err != nil {
			return nil, fmt.Errorf("find merge-base for %s and %s: %w", extra, base, err)
		}
		mb = strings.TrimSpace(mb)
		extraAhead, err := captureGit("-C", repoPath, "rev-list", mb+".."+sha)
		if err != nil {
			return nil, fmt.Errorf("list commits on %s: %w", extra, err)
		}
		if strings.TrimSpace(extraAhead) == "" {
			return nil, fmt.Errorf("%w: branch %s has no commits ahead of %s", ErrNothingToLand, extra, base)
		}
		refs[i] = extraBranchRef{branch: extra, sha: sha, mergeBase: mb}
	}
	return refs, nil
}

func rebaseInWorktree(env []string, wtDir, branch, base string, identity Identity, args ...string) error {
	rebaseArgs := append([]string{}, landWorktreeArgs...)
	rebaseArgs = append(rebaseArgs, identity.configArgs()...)
	rebaseArgs = append(rebaseArgs, args...)
	if err := runCommittingEnv(env, wtDir, rebaseArgs...); err != nil {
		conflicts := conflictedFiles(wtDir)
		_ = runEnv(env, append(append([]string{}, landWorktreeArgs...), "-C", wtDir, "rebase", "--abort")...)
		if len(conflicts) == 0 {
			return &LandRebaseError{Branch: branch, Base: base, Err: err}
		}
		return &LandConflictError{
			Branch:    branch,
			Base:      base,
			Conflicts: conflicts,
			Detail:    strings.TrimSpace(err.Error()),
		}
	}
	return nil
}

// Land linearly replays branch's commits onto base in a temporary worktree
// outside repoPath, then fast-forwards base to the rebased tip.
//
// It never creates merge commits, never pushes, never force-updates, and never
// rewrites existing base history. If repoPath has base checked out, it uses
// `git -C repoPath merge --ff-only <sha>` so uncommitted changes in touched
// files are refused rather than overwritten; otherwise it advances
// refs/heads/<base> via `git update-ref` guarded by the previous SHA. It
// refuses with a *ForeignWorkTreeError when git in repoPath would act on
// another directory (see CheckWorkTree).
func Land(repoPath, branch, base string, opts LandOptions) (*LandResult, error) {
	wt, err := prepareRebasedWorktree(repoPath, branch, base, nil, "kanban-land-*", opts)
	if err != nil {
		return nil, err
	}
	defer wt.Cleanup()

	baseSHA, branchSHA, newHead := wt.BaseSHA, wt.SourceSHA, wt.HeadSHA
	res := &LandResult{
		Branch:      branch,
		BaseBranch:  base,
		PreviousSHA: baseSHA,
		SourceSHA:   branchSHA,
		MasterSHA:   newHead,
		Commits:     wt.Commits,
		DryRun:      opts.DryRun,
	}
	if opts.DryRun {
		return res, nil
	}

	if opts.CheckTip != nil {
		if tip, err := BranchTip(repoPath, branch); err != nil || tip != branchSHA {
			return nil, fmt.Errorf("ticket branch %q changed during landing, review the new tip", branch)
		}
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

// emptyTreeSHA is git's well-known empty tree, which every repository can
// resolve without storing it.
const emptyTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// landWorktreeArgs are config overrides for every git command Land runs in
// its temporary worktree. The user's rebase.autoStash must not stash (into
// the stash stack every worktree shares) or make the rebase depend on what
// the fresh checkout looks like; rebase.updateRefs must not move other
// branches; and the repo's hooks (post-checkout, git-lfs's, prek's) have no
// business in a throwaway replay of commits that were already made.
var landWorktreeArgs = []string{
	"-c", "rebase.autoStash=false",
	"-c", "rebase.updateRefs=false",
	"-c", "core.hooksPath=" + os.DevNull,
}

// landWorktreeEnv is the environment for git in Land's temporary worktree.
// GIT_ATTR_SOURCE points attribute lookup at the empty tree, so no in-tree
// .gitattributes applies: no clean/smudge filters (git-lfs) and no eol
// conversion. Blobs are written and read back byte for byte, so the fresh
// checkout is clean even when a file was committed raw under an lfs
// attribute, a state that otherwise shows as modified forever and made the
// rebase autostash and then fail. GIT_LFS_SKIP_SMUDGE covers a git-lfs run
// some other way (a hook or an older git).
func landWorktreeEnv() []string {
	return append(os.Environ(), "GIT_ATTR_SOURCE="+emptyTreeSHA, "GIT_LFS_SKIP_SMUDGE=1")
}

// ForeignWorkTreeError is returned when git run in a checkout acts on a
// different directory, usually because core.worktree was set in the
// repository's shared config (by `git config` instead of
// `git config --worktree` in a linked worktree). Every git command in the
// main checkout then reads and writes that other directory: a fast-forward
// moves HEAD and the index but leaves the files on disk behind.
type ForeignWorkTreeError struct {
	RepoPath     string
	WorkTree     string
	CoreWorktree string
	ConfigFile   string
}

func (e *ForeignWorkTreeError) Error() string {
	if e.CoreWorktree != "" {
		return fmt.Sprintf("git in %s acts on %s because core.worktree = %s is set in %s; remove it with `git config --file %s --unset core.worktree` (set per-worktree values with `git config --worktree`)",
			e.RepoPath, e.WorkTree, e.CoreWorktree, e.ConfigFile, e.ConfigFile)
	}
	return fmt.Sprintf("git in %s acts on a different working tree, %s", e.RepoPath, e.WorkTree)
}

// CheckWorkTree reports a *ForeignWorkTreeError when git run in repoPath
// would act on a working tree that does not contain repoPath. A path that
// isn't a working tree at all (a bare repo) is not an error here.
func CheckWorkTree(repoPath string) error {
	// An error here means no working tree (a bare repo), which is fine.
	top, _ := captureGit("-C", repoPath, "rev-parse", "--show-toplevel")
	top = strings.TrimSpace(top)
	if top == "" || pathWithin(repoPath, top) {
		return nil
	}
	e := &ForeignWorkTreeError{RepoPath: repoPath, WorkTree: top}
	if common, err := captureGit("-C", repoPath, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil {
		cfgFile := filepath.Join(strings.TrimSpace(common), "config")
		if v, err := captureGit("config", "--file", cfgFile, "--get", "core.worktree"); err == nil {
			e.CoreWorktree = strings.TrimSpace(v)
			e.ConfigFile = cfgFile
		}
	}
	return e
}

// pathWithin reports whether path is dir or inside it, after resolving
// symlinks on both.
func pathWithin(path, dir string) bool {
	resolve := func(p string) string {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return filepath.Clean(p)
	}
	rel, err := filepath.Rel(resolve(dir), resolve(path))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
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

// BranchMergedIntoBase reports whether every commit on branch that isn't in
// base has an equivalent patch already in base, checked with
// `git cherry <base> <branch>` rather than ancestry (landing replays commits
// by rebasing, so the branch tip is not an ancestor of base).
func BranchMergedIntoBase(repoPath, base, branch string) (bool, error) {
	if base == "" || strings.HasPrefix(base, "-") || branch == "" || strings.HasPrefix(branch, "-") {
		return false, fmt.Errorf("branch merged check: invalid refs %q and %q", base, branch)
	}
	out, err := captureGit("-C", repoPath, "cherry", base, branch)
	if err != nil {
		return false, err
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "+") {
			return false, nil
		}
	}
	return true, nil
}

// worktreeCleanBlocked reports whether worktreePath exists as a real
// directory and why cleanup must be refused, failing closed on any inspection
// error. Untracked non-ignored files count as work too, except strictly
// untracked paths explicitly listed in ignoreUntracked (used for kanban's own
// unedited hook files).
//
// See REGRESSIONS.md: "Worktree locking, removal, and attachments".
func worktreeCleanBlocked(worktreePath string, ignoreUntracked ...string) (bool, string) {
	info, err := os.Lstat(worktreePath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, ""
	}
	if err != nil {
		return true, fmt.Sprintf("inspect worktree: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return true, "worktree path is a symlink"
	}
	if !info.IsDir() {
		return true, "worktree path is not a directory"
	}
	clean, err := isCleanIgnoringUntracked(worktreePath, ignoreUntracked)
	if err != nil {
		return true, fmt.Sprintf("check worktree changes: %v", err)
	}
	if !clean {
		return true, "uncommitted changes or untracked files"
	}
	return true, ""
}

// WorktreeRemovalBlocked returns a non-empty reason when removing worktreePath
// and branch would lose work: uncommitted changes or untracked files in the
// worktree (except strictly untracked paths listed in ignoreUntracked), or
// commits on branch whose patch isn't in base.
func WorktreeRemovalBlocked(repoPath, worktreePath, branch, base string, ignoreUntracked ...string) string {
	return WorktreeRemovalBlockedWithSource(repoPath, worktreePath, branch, base, "", ignoreUntracked...)
}

// WorktreeRemovalBlockedWithSource is WorktreeRemovalBlocked for a branch that
// was just landed from sourceSHA. When both branch and worktreePath's HEAD
// still point at sourceSHA, that exact commit was rebased and landed onto
// base, so patch-equivalence is not required: rebasing onto changed
// surrounding lines changes a commit's patch id and makes git cherry report it
// as missing. If the branch or worktree HEAD moved since the landing started
// (for example another branch checked out or commits left on a detached HEAD),
// it is kept even if the new tip happens to be merged, since the new work was
// not what the landing replayed.
func WorktreeRemovalBlockedWithSource(repoPath, worktreePath, branch, base, sourceSHA string, ignoreUntracked ...string) string {
	worktreeExists := false
	if worktreePath != "" {
		var blocked string
		worktreeExists, blocked = worktreeCleanBlocked(worktreePath, ignoreUntracked...)
		if blocked != "" {
			return blocked
		}
	}
	if branch == "" {
		return ""
	}
	tip, err := revParse(repoPath, branch)
	if err != nil {
		return ""
	}
	if sourceSHA != "" {
		if tip != sourceSHA {
			return fmt.Sprintf("branch %s moved after landing started (now %s, landed %s)", branch, tip, sourceSHA)
		}
		if worktreeExists {
			head, err := revParse(worktreePath, "HEAD")
			if err != nil {
				return fmt.Sprintf("check worktree HEAD: %v", err)
			}
			if head != sourceSHA {
				return fmt.Sprintf("worktree HEAD is at %s, not landed %s", head, sourceSHA)
			}
		}
		return ""
	}
	if base == "" {
		return ""
	}
	merged, err := BranchMergedIntoBase(repoPath, base, branch)
	if err != nil {
		return fmt.Sprintf("check branch %s against %s: %v", branch, base, err)
	}
	if !merged {
		return fmt.Sprintf("branch %s has commits not in %s", branch, base)
	}
	return ""
}

// WorktreePruneBlocked returns a non-empty reason when pruning worktreePath
// for a Done ticket would lose work: uncommitted changes or untracked files
// in the worktree (except strictly untracked paths listed in ignoreUntracked),
// or commits on the branch checked out there (its HEAD) whose patch isn't in
// base. It does not block on the session's original branch, whose commits are
// kept on that branch unless already contained in base or HEAD. When the
// worktree is absent it checks branch as WorktreeRemovalBlocked does.
func WorktreePruneBlocked(repoPath, worktreePath, branch, base string, ignoreUntracked ...string) string {
	if worktreePath != "" {
		exists, blocked := worktreeCleanBlocked(worktreePath, ignoreUntracked...)
		if blocked != "" {
			return blocked
		}
		if exists {
			head, err := WorktreeBranch(worktreePath)
			if err != nil {
				return fmt.Sprintf("check worktree HEAD: %v", err)
			}
			if head == "" {
				head = branch
			}
			if head != "" && base != "" {
				merged, err := BranchMergedIntoBase(repoPath, base, head)
				if err != nil {
					return fmt.Sprintf("check branch %s against %s: %v", head, base, err)
				}
				if !merged {
					return fmt.Sprintf("branch %s has commits not in %s", head, base)
				}
			}
			return ""
		}
	}
	return WorktreeRemovalBlocked(repoPath, "", branch, base)
}

// BranchContainedIn reports whether every commit reachable from branch is
// also reachable from at least one of refs, i.e. branch has no commits outside
// those refs.
func BranchContainedIn(repoPath, branch string, refs ...string) (bool, error) {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return false, fmt.Errorf("branch contained check: invalid branch %q", branch)
	}
	args := []string{"-C", repoPath, "rev-list", "--count", branch, "--not"}
	for _, ref := range refs {
		if ref == "" {
			continue
		}
		if strings.HasPrefix(ref, "-") {
			return false, fmt.Errorf("branch contained check: invalid ref %q", ref)
		}
		args = append(args, ref)
	}
	out, err := captureGit(args...)
	if err != nil {
		return false, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return false, fmt.Errorf("parse rev-list count %q: %w", out, err)
	}
	return n == 0, nil
}

// WorktreeBranch returns the branch checked out at worktreePath, or its HEAD
// commit SHA when the worktree is detached.
func WorktreeBranch(worktreePath string) (string, error) {
	out, err := exec.Command("git", "-C", worktreePath, "symbolic-ref", "--quiet", "--short", "HEAD").Output()
	if err == nil {
		if branch := strings.TrimSpace(string(out)); branch != "" {
			return branch, nil
		}
	}
	if err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); !ok || ee.ExitCode() != 1 {
			return "", err
		}
	}
	sha, err := captureGit("-C", worktreePath, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(sha), nil
}

// IsRegisteredWorktree reports whether worktreePath is registered as a
// worktree of repoPath, either in `git worktree list --porcelain` or through
// its `.git` file pointing into repoPath's common git dir's worktrees/.
func IsRegisteredWorktree(repoPath, worktreePath string) bool {
	want := canonicalPath(worktreePath)
	if out, err := captureGit("-C", repoPath, "worktree", "list", "--porcelain"); err == nil {
		for line := range strings.SplitSeq(out, "\n") {
			p, ok := strings.CutPrefix(line, "worktree ")
			if ok && canonicalPath(strings.TrimSpace(p)) == want {
				return true
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(worktreePath, ".git"))
	if err != nil {
		return false
	}
	line := strings.TrimSpace(string(data))
	gitdir, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return false
	}
	gitdir = strings.TrimSpace(gitdir)
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(worktreePath, gitdir)
	}
	common := filepath.Join(repoPath, ".git")
	if out, err := captureGit("-C", repoPath, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil {
		if v := strings.TrimSpace(out); v != "" {
			common = v
		}
	}
	worktreesDir := filepath.Join(common, "worktrees")
	if canonicalPath(gitdir) == canonicalPath(worktreesDir) {
		return false
	}
	return pathWithin(gitdir, worktreesDir)
}

func canonicalPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return filepath.Clean(p)
}

// PruneWorktrees drops stale worktree admin entries for repoPath.
func PruneWorktrees(repoPath string) error {
	return run("-C", repoPath, "worktree", "prune")
}

// CommitsAhead counts the commits on branch that base doesn't have, in
// repoPath. It errs when either ref doesn't exist.
func CommitsAhead(repoPath, branch, base string) (int, error) {
	if branch == "" || base == "" || strings.HasPrefix(branch, "-") || strings.HasPrefix(base, "-") {
		return 0, fmt.Errorf("commits ahead: branch %q and base %q must both be set", branch, base)
	}
	out, err := captureGit("-C", repoPath, "rev-list", "--count", base+".."+branch, "--")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}
