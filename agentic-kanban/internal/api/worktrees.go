package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// orphanPruneGrace keeps recently modified orphan paths: a session may be in
// the middle of starting before its row with the worktree path is saved.
const orphanPruneGrace = 10 * time.Minute

// worktreeCleanupOutcome is the result of removing one session's worktree.
type worktreeCleanupOutcome struct {
	RemovedPath     string
	RemovedBranches []string
	// KeptBranch is the branch left for a removed folder to be recreated from.
	KeptBranch    string
	SkippedReason string
	Warnings      []string
}

// cleanupArchivedSessionForTicket removes the archived ticket's worktree and
// branch when doing so cannot lose work, keeping the session row marked
// cleaned up like landing does. A Done ticket's unmerged branch is kept while
// its folder is removed; otherwise unmerged commits, and always uncommitted
// changes, keep the worktree with a log warning.
func (h *handlers) cleanupArchivedSessionForTicket(ctx context.Context, ticketID int64) {
	if h.sessions == nil || h.store == nil {
		return
	}
	// Serialize with unarchive and re-check the ticket is still archived before
	// stopping its session or removing its worktree; an unarchive between the
	// archive write and this cleanup wins.
	unlock := h.store.LockTicketArchive(ticketID)
	defer unlock()
	t, err := h.store.GetTicket(ctx, ticketID)
	if err != nil || t.ArchivedAt == nil {
		return
	}
	sess, err := h.store.GetSessionByTicket(ctx, ticketID)
	if err != nil || sess == nil || sess.WorktreeCleanedAt != nil {
		return
	}
	b, err := h.store.GetBoard(ctx, t.BoardID)
	if err != nil {
		return
	}
	paths := session.ResolvePaths(b, sess)
	if !paths.HasRepo || paths.RepoPath == "" || sess.WorktreePath == "" {
		return
	}
	done := t.ColumnID == h.doneColumnID(ctx, b.ID)
	out := h.cleanupPruneSessionWorktree(ctx, sess, b, resolveBoardBase(b, paths.RepoPath), done, false)
	if out.SkippedReason != "" {
		log.Printf("archive cleanup kept worktree %s: %s", sess.WorktreePath, out.SkippedReason)
	}
	for _, w := range out.Warnings {
		log.Printf("archive cleanup for ticket %d: %s", ticketID, w)
	}
}

// cleanupSessionWorktree stops the session and removes its worktree and
// branch when doing so cannot lose work. A busy session (starting, working,
// awaiting_perm, or reviewing — never idle), uncommitted changes, untracked
// files and commits not patch-equivalent in base keep it in place with a
// warning/skip reason. sourceSHA is the exact commit the landing just rebased
// from sess.BranchName: when both the branch and the worktree's HEAD still
// point at it, the commit landed even if rebasing onto changed surrounding
// lines changed its patch id. If the branch or worktree HEAD moved after
// landing started, it is kept.
//
// See REGRESSIONS.md: "Worktree locking, removal, and attachments".
func (h *handlers) cleanupSessionWorktree(ctx context.Context, sess *db.Session, b *db.Board, base, landedBranch, sourceSHA string) worktreeCleanupOutcome {
	paths := session.ResolvePaths(b, sess)
	if !paths.HasRepo || paths.RepoPath == "" || sess.WorktreePath == "" {
		return worktreeCleanupOutcome{SkippedReason: "session has no worktree in a git repository"}
	}
	if reason := h.sessionBusyReason(ctx, sess); reason != "" {
		return worktreeCleanupOutcome{SkippedReason: reason}
	}
	source := ""
	if landedBranch == sess.BranchName {
		source = sourceSHA
	}
	// Share the same hook-file list the review diff uses so unedited kanban-written
	// hook files under project_dir don't block cleanup in repos without .gitignore.
	hookFiles := session.KanbanHookFiles(sess.WorktreePath, paths.ProjectDir)
	blocked := git.WorktreeRemovalBlockedWithSource(paths.RepoPath, sess.WorktreePath, sess.BranchName, base, source, hookFiles...)
	if exists, _ := git.WorktreeCleanBlocked(sess.WorktreePath, hookFiles...); exists && blocked == "" {
		blocked = git.IgnoredBlocked(sess.WorktreePath, append(h.savedAttachments(b, sess.WorktreePath, true), hookFiles...)...)
	}
	return h.removeSessionWorktree(ctx, sess, b, paths.RepoPath, base, worktreeRemoval{
		blocked: blocked, branches: []string{sess.BranchName}, keepIgnored: true, hookFiles: hookFiles,
	})
}

// sessionBusyReason reports why sess must not be stopped by post-land cleanup,
// reading the session status fresh from the store and overlaying an active
// auto-review. Only mid-turn or reviewing states block cleanup; an idle
// session sitting at its prompt is stopped and removed even when its agent and
// sandbox are still alive.
func (h *handlers) sessionBusyReason(ctx context.Context, sess *db.Session) string {
	if sess == nil {
		return ""
	}
	if h.store != nil {
		fresh, err := h.store.GetSession(ctx, sess.ID)
		if err != nil {
			return fmt.Sprintf("check session status: %v", err)
		}
		if fresh != nil {
			sess = fresh
		}
	}
	switch status := h.sessionViewStatus(sess); status {
	case db.SessionStatusStarting, db.SessionStatusWorking, db.SessionStatusAwaitingPerm, db.SessionStatusReviewing:
		return "session is " + status
	default:
		return ""
	}
}

// worktreeRemoval is what may be removed for one session's worktree.
type worktreeRemoval struct {
	blocked  string
	branches []string
	// keptBranch outlives the folder, so the worktree can be recreated.
	keptBranch string
	// keepIgnored keeps a worktree holding ignored files that would be lost.
	keepIgnored bool
	hookFiles   []string
	warnings    []string
}

// planPrune decides what prune may remove for sess. For a ticket in Done
// (done) a worktree without changes loses only its folder when its branch has
// commits not in base; other tickets are kept whole in that case.
func (h *handlers) planPrune(b *db.Board, sess *db.Session, paths session.ResolvedPaths, base string, done bool) worktreeRemoval {
	repo, wt := paths.RepoPath, sess.WorktreePath
	plan := worktreeRemoval{keepIgnored: done, hookFiles: session.KanbanHookFiles(wt, paths.ProjectDir)}
	exists, dirty := git.WorktreeCleanBlocked(wt, plan.hookFiles...)
	if !done || !exists || dirty != "" {
		plan.blocked = git.WorktreePruneBlocked(repo, wt, sess.BranchName, base, plan.hookFiles...)
		if plan.blocked == "" {
			plan.branches, plan.warnings = pruneBranchesToDelete(repo, wt, sess.BranchName, base)
			plan.keptBranch = keptBranch(repo, base, plan.branches, sess.BranchName)
		}
		return plan
	}
	saved := h.savedAttachments(b, wt, true)
	if plan.blocked = git.IgnoredBlocked(wt, append(saved, plan.hookFiles...)...); plan.blocked != "" {
		return plan
	}
	head, err := git.WorktreeBranch(wt)
	if err != nil || head == "" {
		plan.blocked = fmt.Sprintf("check worktree HEAD: %v", err)
		return plan
	}
	merged, err := git.BranchMergedIntoBase(repo, base, head)
	if err != nil {
		plan.blocked = fmt.Sprintf("check branch %s against %s: %v", head, base, err)
		return plan
	}
	headBranch := ""
	if git.BranchExists(repo, head) {
		headBranch = head
	}
	switch {
	case merged:
		plan.branches, plan.warnings = pruneBranchesToDelete(repo, wt, sess.BranchName, base)
	case headBranch == "":
		// A detached HEAD's commits survive only if a branch holds them.
		refs := []string{base}
		if git.BranchExists(repo, sess.BranchName) {
			refs = append(refs, sess.BranchName)
		}
		if held, err := git.BranchContainedIn(repo, head, refs...); err != nil || !held {
			plan.blocked = fmt.Sprintf("worktree HEAD is detached at %s with commits on no kept branch", head)
			return plan
		}
	case sess.BranchName != headBranch && sess.BranchName != base && git.BranchExists(repo, sess.BranchName):
		if merged, err := git.BranchMergedIntoBase(repo, base, sess.BranchName); err == nil && merged {
			plan.branches = []string{sess.BranchName}
		}
	}
	plan.keptBranch = keptBranch(repo, base, plan.branches, headBranch, sess.BranchName)
	return plan
}

// keptBranch returns the first candidate that exists and isn't being deleted.
func keptBranch(repo, base string, deleted []string, candidates ...string) string {
	for _, c := range candidates {
		if c != "" && c != base && !slices.Contains(deleted, c) && git.BranchExists(repo, c) {
			return c
		}
	}
	return ""
}

// activeSessionReason reports why a Done ticket's session keeps its worktree
// from prune: a review, or a status with a sandbox that is still there.
func (h *handlers) activeSessionReason(ctx context.Context, sess *db.Session) string {
	if h.sessions == nil {
		return ""
	}
	if fresh, err := h.store.GetSession(ctx, sess.ID); err != nil {
		return fmt.Sprintf("check session status: %v", err)
	} else if fresh != nil {
		sess = fresh
	}
	status := h.sessionViewStatus(sess)
	if status != db.SessionStatusReviewing && (!isActiveSessionStatus(status) || h.sessions.SandboxGone(ctx, sess)) {
		return ""
	}
	return "session is " + status
}

// cleanupPruneSessionWorktree removes a Done or archived ticket's worktree as
// planPrune allows. strict, set for prune, keeps a Done ticket's worktree
// while its session is active; archiving stops an idle session itself, so
// there that only holds when the branch is kept.
func (h *handlers) cleanupPruneSessionWorktree(ctx context.Context, sess *db.Session, b *db.Board, base string, done, strict bool) worktreeCleanupOutcome {
	paths := session.ResolvePaths(b, sess)
	if !paths.HasRepo || paths.RepoPath == "" || sess.WorktreePath == "" {
		return worktreeCleanupOutcome{SkippedReason: "session has no worktree in a git repository"}
	}
	plan := h.planPrune(b, sess, paths, base, done)
	if plan.blocked != "" {
		return worktreeCleanupOutcome{SkippedReason: plan.blocked}
	}
	if done {
		reason := h.sessionBusyReason(ctx, sess)
		if strict || plan.keptBranch != "" {
			reason = h.activeSessionReason(ctx, sess)
		}
		if reason != "" {
			return worktreeCleanupOutcome{SkippedReason: reason}
		}
	}
	return h.removeSessionWorktree(ctx, sess, b, paths.RepoPath, base, plan)
}

func (h *handlers) doneColumnID(ctx context.Context, boardID int64) int64 {
	cols, err := h.store.ListColumns(ctx, boardID)
	if err != nil {
		return 0
	}
	for _, c := range cols {
		if strings.EqualFold(c.Name, "Done") {
			return c.ID
		}
	}
	return 0
}

// noteRemoval records on the session's ticket what cleanup removed, with each
// branch and the commit it was at, so the work can be found again.
func (h *handlers) noteRemoval(ctx context.Context, b *db.Board, ticketID int64, text string) error {
	root := filesync.Root(b)
	if root == "" {
		return nil
	}
	t, err := h.store.GetTicket(ctx, ticketID)
	if err != nil {
		return err
	}
	files, err := board.Open(root)
	if errors.Is(err, board.ErrNoBoard) {
		return nil // no ticket files to note it on
	}
	if err != nil {
		return err
	}
	if _, err := files.AddNote(t.Slug, board.Note{Author: "kanban", Text: text}); err != nil {
		return err
	}
	if h.kick != nil {
		h.kick(b.ID)
	}
	return nil
}

// pruneBranchesToDelete returns the local branches to delete after removing a
// Done ticket's worktree, plus warnings for branches it chose to keep. With a
// worktree present it targets the checked-out HEAD branch, and only includes
// the original session branch when its commits are contained in base or HEAD.
func pruneBranchesToDelete(repoPath, worktreePath, originalBranch, base string) ([]string, []string) {
	var branches, warnings []string
	add := func(branch string) {
		if branch == "" || branch == base {
			return
		}
		if slices.Contains(branches, branch) {
			return
		}
		branches = append(branches, branch)
	}
	headRef := ""
	if worktreePath != "" {
		if _, err := os.Stat(worktreePath); err == nil {
			if head, err := git.WorktreeBranch(worktreePath); err == nil {
				headRef = head
			}
		}
	}
	if headRef == "" {
		add(originalBranch)
		return branches, warnings
	}
	headBranch := ""
	if git.BranchExists(repoPath, headRef) {
		headBranch = headRef
		add(headRef)
	}
	if originalBranch != "" && originalBranch != headBranch && git.BranchExists(repoPath, originalBranch) {
		contained, err := git.BranchContainedIn(repoPath, originalBranch, base, headRef)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("keep branch %s: check commits against %s and %s: %v", originalBranch, base, headRef, err))
		} else if contained {
			add(originalBranch)
		} else {
			warnings = append(warnings, fmt.Sprintf("keep branch %s: it has commits not in %s or %s", originalBranch, base, headRef))
		}
	}
	return branches, warnings
}

func (h *handlers) removeSessionWorktree(ctx context.Context, sess *db.Session, b *db.Board, repoPath, base string, plan worktreeRemoval) worktreeCleanupOutcome {
	out := worktreeCleanupOutcome{KeptBranch: plan.keptBranch, Warnings: plan.warnings}
	pathExists := false
	if sess.WorktreePath != "" {
		info, err := os.Lstat(sess.WorktreePath)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 {
				out.SkippedReason = "worktree path is a symlink"
				return out
			}
			if !info.IsDir() {
				out.SkippedReason = "worktree path is not a directory"
				return out
			}
			pathExists = true
		case errors.Is(err, fs.ErrNotExist):
		default:
			out.SkippedReason = fmt.Sprintf("inspect worktree: %v", err)
			return out
		}
	}
	existingBranches := make([]string, 0, len(plan.branches))
	for _, branch := range plan.branches {
		if branch == "" || branch == base {
			continue
		}
		if git.BranchExists(repoPath, branch) {
			existingBranches = append(existingBranches, branch)
		}
	}
	if !pathExists {
		h.removeBunNodeModulesStore(&out, sess.WorktreePath)
	}
	if !pathExists && len(existingBranches) == 0 && plan.keptBranch == "" {
		if sess.WorktreeCleanedAt == nil {
			if err := h.store.UpdateSessionWorktreeCleaned(ctx, sess.ID, time.Now().Unix()); err == nil {
				h.publishSessionUpdated(ctx, sess.ID)
			}
		}
		out.SkippedReason = "worktree and branch are already gone"
		return out
	}
	if plan.blocked != "" {
		out.SkippedReason = plan.blocked
		return out
	}

	if h.sessions != nil {
		if err := h.sessions.Stop(ctx, sess.ID); err != nil {
			out.SkippedReason = fmt.Sprintf("stop session: %v", err)
			return out
		}
	}

	// Read before removal, for the ticket's note.
	tips := map[string]string{}
	for _, branch := range append([]string{plan.keptBranch}, existingBranches...) {
		if sha, err := git.ResolveCommit(repoPath, "refs/heads/"+branch); err == nil {
			tips[branch] = sha
		}
	}
	var note []string

	if pathExists {
		head, _ := git.WorktreeBranch(sess.WorktreePath)
		sha, _ := git.ResolveCommit(sess.WorktreePath, "HEAD")
		if head == sha {
			head = "detached"
		}
		h.rescueAttachments(b, sess.WorktreePath)
		if err := git.RemoveCleanWorktree(repoPath, sess.WorktreePath, plan.keepIgnored, h.savedAttachments(b, sess.WorktreePath, false), plan.hookFiles...); err != nil {
			out.SkippedReason = fmt.Sprintf("git worktree remove: %v", err)
			return out
		}
		h.removeBunNodeModulesStore(&out, sess.WorktreePath)
		out.RemovedPath = sess.WorktreePath
		note = append(note, fmt.Sprintf("Removed the worktree folder %s (branch %s, head %s).", sess.WorktreePath, head, sha))
	}

	for _, branch := range existingBranches {
		if err := git.DeleteBranch(repoPath, branch); err != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("delete branch %s: %v", branch, err))
		} else {
			out.RemovedBranches = append(out.RemovedBranches, branch)
			note = append(note, fmt.Sprintf("Deleted branch %s (was at %s): all of it is in %s.", branch, tips[branch], base))
		}
	}

	if plan.keptBranch == "" {
		if err := h.store.UpdateSessionWorktreeCleaned(ctx, sess.ID, time.Now().Unix()); err != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("mark session %d cleaned up: %v", sess.ID, err))
		}
	} else {
		// The session stays usable: starting it recreates the folder from
		// the kept branch.
		note = append(note, fmt.Sprintf("Kept branch %s at %s; starting a session recreates the folder.", plan.keptBranch, tips[plan.keptBranch]))
		if plan.keptBranch != sess.BranchName {
			if err := h.store.RepointSessionBranch(ctx, sess.ID, plan.keptBranch); err != nil {
				out.Warnings = append(out.Warnings, fmt.Sprintf("point session %d at branch %s: %v", sess.ID, plan.keptBranch, err))
			}
		}
	}
	if len(note) > 0 {
		if err := h.noteRemoval(ctx, b, sess.TicketID, strings.Join(note, "\n")); err != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("note removal on ticket %d: %v", sess.TicketID, err))
		}
	}
	h.publishSessionUpdated(ctx, sess.ID)
	return out
}

func (h *handlers) removeBunNodeModulesStore(out *worktreeCleanupOutcome, worktreePath string) {
	if worktreePath == "" {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if err := sandbox.RemoveBunNodeModules(home, worktreePath); err != nil {
		out.Warnings = append(out.Warnings, fmt.Sprintf("remove bun node_modules store for %s: %v", worktreePath, err))
	}
}

func resolveBoardBase(b *db.Board, repoPath string) string {
	base := strings.TrimSpace(b.BaseBranch)
	if base == "" {
		base, _ = git.DefaultBranch(repoPath)
	}
	if base == "" {
		base = "master"
	}
	return base
}

// Worktree prune request/response shapes.

type pruneWorktreesReq struct {
	Board    json.RawMessage `json:"board,omitempty"`
	DryRun   bool            `json:"dry_run,omitempty"`
	IdleDays int             `json:"idle_days,omitempty"`
}

// isActiveSessionStatus reports whether a session still has a live or
// starting sandbox. Idle-day pruning only considers stopped/error sessions so
// it never yanks a worktree out from under a running agent.
func isActiveSessionStatus(status string) bool {
	switch status {
	case db.SessionStatusStarting, db.SessionStatusIdle, db.SessionStatusWorking, db.SessionStatusAwaitingPerm:
		return true
	default:
		return false
	}
}

// maxIdleDays caps idle_days so the duration cannot overflow and clients
// cannot ask for absurd idle windows. It is 10 years.
const maxIdleDays = 3650

// validateIdleDays rejects negative or unreasonably large idle-day windows.
func validateIdleDays(days int) error {
	if days < 0 || days > maxIdleDays {
		return fmt.Errorf("idle_days must be between 0 and %d", maxIdleDays)
	}
	return nil
}

// idleThreshold converts idle days to a safe Duration. Callers validate first;
// clamping here also keeps direct callers from overflowing a Duration.
func idleThreshold(days int) time.Duration {
	if days <= 0 {
		return 0
	}
	if days > maxIdleDays {
		days = maxIdleDays
	}
	return time.Duration(days) * 24 * time.Hour
}

// pruneSessionSelection decides whether a ticket's worktree is eligible for
// prune/report consideration. Done and archived tickets are eligible without
// an age flag; other tickets become eligible only with idle_days > 0, a
// known last activity, and no recent activity. Merge and worktree cleanliness
// safety are checked separately before any removal.
func pruneSessionSelection(t *db.Ticket, sess *db.Session, doneColID int64, idleDays int, now, lastActivity time.Time, activityErr error) (bool, string) {
	if doneColID != 0 && t.ColumnID == doneColID {
		return true, fmt.Sprintf("ticket #%d (%s) is in Done", t.ID, t.Slug)
	}
	if t.ArchivedAt != nil {
		return true, fmt.Sprintf("ticket #%d (%s) is archived", t.ID, t.Slug)
	}
	if idleDays > 0 && !isActiveSessionStatus(sess.Status) {
		if activityErr != nil {
			return false, fmt.Sprintf("ticket #%d (%s): cannot determine worktree activity: %v", t.ID, t.Slug, activityErr)
		}
		if !lastActivity.IsZero() && now.Sub(lastActivity) >= idleThreshold(idleDays) {
			return true, fmt.Sprintf("worktree idle since %s (%d+ days)", lastActivity.UTC().Format(time.RFC3339), idleDays)
		}
	}
	return false, fmt.Sprintf("ticket #%d (%s) is not in Done", t.ID, t.Slug)
}

// sessionActivityTime returns the newest of the session's recorded lifecycle
// timestamps and the worktree's newest file activity. Used as the idle clock.
func sessionActivityTime(sess *db.Session, worktreeActivity time.Time) time.Time {
	latest := worktreeActivity
	for _, ts := range []*int64{sess.StartedAt, sess.StoppedAt} {
		if ts != nil && *ts > 0 {
			if t := time.Unix(*ts, 0); t.After(latest) {
				latest = t
			}
		}
	}
	return latest
}

// newestWorktreeActivity returns the newest mtime among path and everything
// below it, without following symlinks. A missing path has no activity; any
// inspection error is returned so callers fail safe.
//
// See REGRESSIONS.md: "Worktree locking, removal, and attachments".
func newestWorktreeActivity(path string) (time.Time, error) {
	if path == "" {
		return time.Time{}, nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return time.Time{}, fmt.Errorf("worktree path %q is a symlink", path)
	}
	if !info.IsDir() {
		return time.Time{}, fmt.Errorf("worktree path %q is not a directory", path)
	}
	latest := info.ModTime()
	err = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		return nil
	})
	if err != nil {
		return time.Time{}, err
	}
	return latest, nil
}

type worktreePruneEntry struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Action    string `json:"action"`
	Reason    string `json:"reason"`
	Kind      string `json:"kind,omitempty"`
	BoardID   int64  `json:"board_id,omitempty"`
	SessionID int64  `json:"session_id,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Removed   bool   `json:"removed,omitempty"`
	// KeepBranch marks a removal of the folder that leaves its branch.
	KeepBranch bool `json:"keep_branch,omitempty"`
}

type worktreePruneResult struct {
	DryRun      bool                 `json:"dry_run,omitempty"`
	Entries     []worktreePruneEntry `json:"entries"`
	PrunedRepos []string             `json:"pruned_repos,omitempty"`
	Warnings    []string             `json:"warnings,omitempty"`
	// FreedBytes totals the sizes of the removed, or to be removed, entries.
	FreedBytes int64 `json:"freed_bytes"`
}

// pruneWorktrees removes worktrees and branches for sessions whose ticket is
// in Done and whose branch is fully merged, plus orphan directories under the
// boards' worktree roots. With dry_run it only reports each path, its size and
// why it would be kept or removed:
// POST /api/worktrees/prune.
func (h *handlers) pruneWorktrees(w http.ResponseWriter, r *http.Request) {
	h.worktreesPrune(w, r, false)
}

// reportWorktrees is GET /api/worktrees/report: the same selection and safety
// checks as prune, always in dry-run mode, for a lifecycle report of idle,
// Done and archived worktrees.
func (h *handlers) reportWorktrees(w http.ResponseWriter, r *http.Request) {
	h.worktreesPrune(w, r, true)
}

func (h *handlers) worktreesPrune(w http.ResponseWriter, r *http.Request, forceDryRun bool) {
	if _, err := authorizeLand(r); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	req, err := decodeOptionalBody[pruneWorktreesReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("dry_run") == "true" || forceDryRun {
		req.DryRun = true
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("idle_days")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			h.httpError(w, fmt.Errorf("idle_days must be an integer between 0 and %d", maxIdleDays), http.StatusBadRequest)
			return
		}
		req.IdleDays = n
	}
	if err := validateIdleDays(req.IdleDays); err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	boardIdent := ""
	if len(req.Board) > 0 && string(req.Board) != "null" {
		var id int64
		if err := json.Unmarshal(req.Board, &id); err == nil {
			if id > 0 {
				boardIdent = strconv.FormatInt(id, 10)
			}
		} else {
			var slug string
			if err := json.Unmarshal(req.Board, &slug); err != nil {
				h.httpError(w, errors.New("board must be an id or slug"), http.StatusBadRequest)
				return
			}
			boardIdent = strings.TrimSpace(slug)
		}
	}
	if qb := strings.TrimSpace(r.URL.Query().Get("board")); qb != "" {
		boardIdent = qb
	}

	ctx := r.Context()
	allBoards, err := h.store.ListBoards(ctx)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	selected := allBoards
	if boardIdent != "" {
		b, err := h.resolvePruneBoard(ctx, boardIdent)
		if err != nil {
			h.httpError(w, err, http.StatusNotFound)
			return
		}
		if err := h.directorMay(r, b.ID, board.ActLand); err != nil {
			h.httpError(w, err, http.StatusForbidden)
			return
		}
		selected = []db.Board{*b}
	}

	referenced := map[string]bool{}
	protected := map[string]bool{}
	for i := range allBoards {
		b := &allBoards[i]
		for _, p := range []string{b.RepoPath, b.MountPath} {
			if strings.TrimSpace(p) != "" {
				protected[cleanAbsPath(p)] = true
			}
		}
		sessions, err := h.store.ListSessionsByBoard(ctx, b.ID)
		if err != nil {
			h.httpError(w, err, http.StatusInternalServerError)
			return
		}
		for i := range sessions {
			if sessions[i].WorktreePath != "" {
				referenced[cleanAbsPath(sessions[i].WorktreePath)] = true
			}
		}
	}

	res := worktreePruneResult{DryRun: req.DryRun, Entries: []worktreePruneEntry{}}
	seenEntries := map[string]bool{}
	prunedRepos := map[string]bool{}

	for i := range selected {
		b := &selected[i]
		if b.RepoPath == "" {
			continue
		}
		base := resolveBoardBase(b, b.RepoPath)

		doneColID := h.doneColumnID(ctx, b.ID)

		h.pruneBoardSessions(ctx, b, base, doneColID, req.IdleDays, req.DryRun, &res, seenEntries)
		h.pruneOrphanDirs(ctx, b, base, doneColID, req.DryRun, referenced, protected, seenEntries, &res)

		if req.DryRun {
			continue
		}
		if err := git.PruneWorktrees(b.RepoPath); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("git worktree prune in %s: %v", b.RepoPath, err))
		} else if !prunedRepos[cleanAbsPath(b.RepoPath)] {
			prunedRepos[cleanAbsPath(b.RepoPath)] = true
			res.PrunedRepos = append(res.PrunedRepos, b.RepoPath)
		}
	}

	for _, e := range res.Entries {
		if e.Action == "remove" {
			res.FreedBytes += e.Size
		}
	}
	sort.Slice(res.Entries, func(i, j int) bool { return res.Entries[i].Path < res.Entries[j].Path })
	writeJSON(w, http.StatusOK, res)
}

func (h *handlers) pruneBoardSessions(ctx context.Context, b *db.Board, base string, doneColID int64, idleDays int, dryRun bool, res *worktreePruneResult, seen map[string]bool) {
	sessions, err := h.store.ListSessionsByBoard(ctx, b.ID)
	if err != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("list sessions for board %d: %v", b.ID, err))
		return
	}
	for j := range sessions {
		h.pruneSessionWorktree(ctx, b, base, doneColID, idleDays, dryRun, &sessions[j], res, seen)
	}
}

func (h *handlers) pruneSessionWorktree(ctx context.Context, b *db.Board, base string, doneColID int64, idleDays int, dryRun bool, sess *db.Session, res *worktreePruneResult, seen map[string]bool) {
	t, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return
	}
	path := sess.WorktreePath
	size := pathSize(path)
	kind := "session"
	var pathActivity time.Time
	var activityErr error
	if path != "" {
		pathActivity, activityErr = newestWorktreeActivity(path)
	}
	selected, selectionReason := pruneSessionSelection(t, sess, doneColID, idleDays, time.Now(), sessionActivityTime(sess, pathActivity), activityErr)
	if !selected {
		if path == "" {
			return
		}
		if _, statErr := os.Stat(path); statErr != nil && (sess.BranchName == "" || !git.BranchExists(b.RepoPath, sess.BranchName)) {
			return
		}
		key := cleanAbsPath(path)
		if seen[key] {
			return
		}
		seen[key] = true
		res.Entries = append(res.Entries, worktreePruneEntry{
			Path: path, Size: size, Action: "keep", Kind: kind, BoardID: b.ID, SessionID: sess.ID,
			Branch: sess.BranchName,
			Reason: selectionReason,
		})
		return
	}

	pathExists := false
	if path != "" {
		if _, statErr := os.Stat(path); statErr == nil {
			pathExists = true
		}
	}
	branchExists := sess.BranchName != "" && git.BranchExists(b.RepoPath, sess.BranchName)
	if !pathExists && !branchExists {
		return
	}
	key := cleanAbsPath(path)
	if key != "" && seen[key] {
		return
	}
	paths := session.ResolvePaths(b, sess)
	done := doneColID != 0 && t.ColumnID == doneColID
	plan := h.planPrune(b, sess, paths, base, done)
	if plan.blocked == "" && done {
		plan.blocked = h.activeSessionReason(ctx, sess)
	}
	if plan.blocked != "" {
		// A Done ticket whose folder is already gone has nothing left to give
		// back while its branch is unmerged.
		if done && !pathExists && sess.WorktreeCleanedAt == nil && strings.Contains(plan.blocked, "has commits not in") {
			return
		}
		if key != "" {
			seen[key] = true
		}
		res.Entries = append(res.Entries, worktreePruneEntry{
			Path: path, Size: size, Action: "keep", Kind: kind, BoardID: b.ID, SessionID: sess.ID,
			Branch: sess.BranchName,
			Reason: "kept: " + plan.blocked,
		})
		res.Warnings = append(res.Warnings, fmt.Sprintf("kept worktree %s: %s", path, plan.blocked))
		return
	}
	keepBranch := pathExists && plan.keptBranch != ""
	mergedBranch := sess.BranchName
	if pathExists {
		if head, err := git.WorktreeBranch(path); err == nil && head != "" {
			mergedBranch = head
		}
	}
	reason := fmt.Sprintf("%s and branch %s is merged into %s", selectionReason, mergedBranch, base)
	branch := sess.BranchName
	if keepBranch {
		branch = plan.keptBranch
		reason = fmt.Sprintf("%s: remove folder, keep branch %s", selectionReason, plan.keptBranch)
	}
	entry := worktreePruneEntry{
		Path: path, Size: size, Action: "remove", Kind: kind, BoardID: b.ID, SessionID: sess.ID,
		Branch: branch, Reason: reason, KeepBranch: keepBranch,
	}
	if key != "" {
		seen[key] = true
	}
	if dryRun {
		res.Warnings = append(res.Warnings, plan.warnings...)
		res.Entries = append(res.Entries, entry)
		return
	}
	out := h.cleanupPruneSessionWorktree(ctx, sess, b, base, done, done)
	res.Warnings = append(res.Warnings, out.Warnings...)
	if entry, ok := entry.after(out); ok {
		res.Entries = append(res.Entries, entry)
	}
}

// after returns the planned entry as out turned out, if it is worth listing.
func (e worktreePruneEntry) after(out worktreeCleanupOutcome) (worktreePruneEntry, bool) {
	switch {
	case out.RemovedPath != "":
		if len(out.RemovedBranches) > 0 {
			e.Reason += "; removed branch " + strings.Join(out.RemovedBranches, ", ")
		}
		e.Removed = true
	case out.SkippedReason != "":
		e.Action, e.KeepBranch, e.Reason = "keep", false, "kept: "+out.SkippedReason
	default:
		return e, false
	}
	return e, true
}

func (h *handlers) pruneOrphanDirs(ctx context.Context, b *db.Board, base string, doneColID int64, dryRun bool, referenced, protected, seen map[string]bool, res *worktreePruneResult) {
	root := strings.TrimSpace(b.WorktreeRoot)
	if root == "" {
		return
	}
	dirents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, de := range dirents {
		p := filepath.Join(root, de.Name())
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			continue
		}
		h.pruneOrphanPath(ctx, b, base, doneColID, dryRun, p, fi.ModTime(), referenced, protected, seen, res)
	}
}

func (h *handlers) pruneOrphanPath(ctx context.Context, b *db.Board, base string, doneColID int64, dryRun bool, p string, modTime time.Time, referenced, protected, seen map[string]bool, res *worktreePruneResult) {
	key := cleanAbsPath(p)
	if referenced[key] || seen[key] {
		return
	}
	if protected[key] {
		seen[key] = true
		res.Warnings = append(res.Warnings, fmt.Sprintf("kept path %s: it is a board checkout, not a worktree", p))
		return
	}
	size := pathSize(p)
	keep := func(reason string, warn bool) {
		seen[key] = true
		res.Entries = append(res.Entries, worktreePruneEntry{
			Path: p, Size: size, Action: "keep", Kind: "orphan", BoardID: b.ID, Reason: reason,
		})
		if warn {
			res.Warnings = append(res.Warnings, fmt.Sprintf("kept %s: %s", p, reason))
		}
	}
	if latest, err := newestWorktreeActivity(p); err != nil {
		keep("kept: cannot inspect worktree activity: "+err.Error(), true)
		return
	} else if latest.After(modTime) {
		modTime = latest
	}
	recent := time.Since(modTime) < orphanPruneGrace
	if info, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			keep("not a worktree of "+b.RepoPath, false)
			return
		}
		if !git.IsRegisteredWorktree(b.RepoPath, p) {
			keep("not a worktree of "+b.RepoPath, false)
			return
		}
		branch, _ := git.WorktreeBranch(p)
		if reason := h.nonDoneTicketBranchReason(ctx, b, branch, doneColID); reason != "" {
			keep(reason, false)
			return
		}
		if recent {
			keep("kept: modified less than 10 minutes ago", false)
			return
		}
		h.pruneOrphanWorktree(b, base, dryRun, p, key, size, branch, keep, seen, res)
		return
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		keep("kept: cannot inspect directory: "+err.Error(), false)
		return
	}
	if len(entries) > 0 {
		keep("not a worktree of "+b.RepoPath, false)
		return
	}
	if recent {
		keep("kept: modified less than 10 minutes ago", false)
		return
	}
	h.pruneOrphanPlainDir(b, dryRun, p, key, size, keep, seen, res)
}

func (h *handlers) pruneOrphanWorktree(b *db.Board, base string, dryRun bool, p, key string, size int64, branch string, keep func(reason string, warn bool), seen map[string]bool, res *worktreePruneResult) {
	paths := session.ResolvePaths(b, nil)
	if blocked := git.WorktreeRemovalBlocked(b.RepoPath, p, branch, base, session.KanbanHookFiles(p, paths.ProjectDir)...); blocked != "" {
		keep("kept: "+blocked, true)
		return
	}
	reason := "orphan worktree not referenced by any session"
	if dryRun {
		seen[key] = true
		res.Entries = append(res.Entries, worktreePruneEntry{
			Path: p, Size: size, Action: "remove", Kind: "orphan", BoardID: b.ID,
			Branch: branch, Reason: reason,
		})
		return
	}
	h.rescueAttachments(b, p)
	if err := git.RemoveCleanWorktree(b.RepoPath, p, false, nil, session.KanbanHookFiles(p, paths.ProjectDir)...); err != nil {
		keep("kept: removal failed: "+err.Error(), true)
		return
	}
	if home, err := os.UserHomeDir(); err == nil {
		_ = sandbox.RemoveBunNodeModules(home, p)
	}
	seen[key] = true
	res.Entries = append(res.Entries, worktreePruneEntry{
		Path: p, Size: size, Action: "remove", Kind: "orphan", BoardID: b.ID,
		Branch: branch, Reason: reason, Removed: true,
	})
}

// nonDoneTicketBranchReason reports why a branch belongs to an existing ticket
// that isn't in Done, or "" when it doesn't.
func (h *handlers) nonDoneTicketBranchReason(ctx context.Context, b *db.Board, branch string, doneColID int64) string {
	if branch == "" || branch == "HEAD" {
		return ""
	}
	prefix := boardBranchPrefix(b, b.RepoPath) + "/"
	slug, ok := strings.CutPrefix(branch, prefix)
	if !ok || slug == "" {
		return ""
	}
	t, err := h.lookupTicket(ctx, b.ID, slug)
	if err != nil {
		return ""
	}
	if doneColID == 0 || t.ColumnID != doneColID {
		return fmt.Sprintf("branch %s belongs to ticket #%d (%s) not in Done", branch, t.ID, t.Slug)
	}
	return ""
}

func (h *handlers) pruneOrphanPlainDir(b *db.Board, dryRun bool, p, key string, size int64, keep func(reason string, warn bool), seen map[string]bool, res *worktreePruneResult) {
	reason := "empty orphan directory not referenced by any session"
	if dryRun {
		seen[key] = true
		res.Entries = append(res.Entries, worktreePruneEntry{
			Path: p, Size: size, Action: "remove", Kind: "orphan", BoardID: b.ID, Reason: reason,
		})
		return
	}
	if err := os.Remove(p); err != nil {
		keep("kept: removal failed: "+err.Error(), true)
		res.Warnings = append(res.Warnings, fmt.Sprintf("remove orphan directory %s: %v", p, err))
		return
	}
	seen[key] = true
	res.Entries = append(res.Entries, worktreePruneEntry{
		Path: p, Size: size, Action: "remove", Kind: "orphan", BoardID: b.ID,
		Reason: reason, Removed: true,
	})
}

func (h *handlers) resolvePruneBoard(ctx context.Context, ident string) (*db.Board, error) {
	if id, err := strconv.ParseInt(ident, 10, 64); err == nil {
		return h.store.GetBoard(ctx, id)
	}
	if b, err := h.store.GetBoardBySlug(ctx, ident); err == nil {
		return b, nil
	}
	boards, err := h.store.ListBoards(ctx)
	if err != nil {
		return nil, err
	}
	for i := range boards {
		if boards[i].Name == ident {
			return &boards[i], nil
		}
	}
	return nil, db.ErrNotFound
}

func cleanAbsPath(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

func pathSize(path string) int64 {
	if path == "" {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // best-effort size walk; skip unreadable entries
		}
		if d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}
