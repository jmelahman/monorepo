package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/session"
)

type landTicketReq struct {
	DryRun     bool   `json:"dry_run,omitempty"`
	MoveToDone bool   `json:"move_to_done,omitempty"`
	Branch     string `json:"branch,omitempty"`
}

type landTicketResp struct {
	git.LandResult
	MovedToDone     bool     `json:"moved_to_done,omitempty"`
	RemovedWorktree string   `json:"removed_worktree,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

type landConflictResp struct {
	Error     string   `json:"error"`
	Conflicts []string `json:"conflicts,omitempty"`
}

// landTicket linearly rebases a ticket branch onto the board's base branch in
// a temporary worktree and fast-forwards the base branch to the result:
// POST /api/boards/{id}/tickets/{slug}/land.
//
// Only the board's director (X-Kanban-Actor: director, without a worker
// session header) or the user (no actor / X-Kanban-Actor: user, without a
// worker session header) may call this endpoint; worker sessions receive 403.
func (h *handlers) landTicket(w http.ResponseWriter, r *http.Request) {
	actor, err := authorizeLand(r)
	if err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}

	req, err := decodeOptionalBody[landTicketReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("dry_run") == "true" {
		req.DryRun = true
	}
	if r.URL.Query().Get("move_to_done") == "true" {
		req.MoveToDone = true
	}

	ctx := r.Context()
	b, err := h.store.GetBoard(ctx, pathID(r))
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	if err := h.directorMay(r, b.ID, board.ActLand); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	paths := session.ResolvePaths(b, nil)
	if !paths.HasRepo {
		h.httpError(w, errors.New("board has no associated git repository"), http.StatusBadRequest)
		return
	}

	slug := strings.TrimSpace(r.PathValue("slug"))
	if slug == "" || strings.HasPrefix(slug, "-") {
		h.httpError(w, errors.New("invalid ticket slug"), http.StatusBadRequest)
		return
	}

	// Share the per-repo mutex with session Merge/Sync so concurrent
	// operations can't race on the base branch, reset/abort cleanup or
	// temporary worktrees.
	unlock := func() {}
	if h.sessions != nil {
		unlock = h.sessions.LockRepo(paths.RepoPath)
	}
	defer unlock()

	t, _ := h.findTicket(ctx, b.ID, slug)
	if err := h.refuseUntriagedLand(ctx, t, actor, req.MoveToDone, req.DryRun); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	branch, err := h.resolveLandBranch(ctx, b, paths.RepoPath, t, slug, strings.TrimSpace(req.Branch))
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}

	base := resolveBaseBranch(b, paths.RepoPath)
	tempDir := h.landTempDir()

	var checkTip func(string) error
	if !req.DryRun {
		checkTip = h.checkReviewed(ctx, b, t, slug)
	}
	res, err := git.Land(paths.RepoPath, branch, base, git.LandOptions{
		TempDir:  tempDir,
		CheckTip: checkTip,
		DryRun:   req.DryRun,
		Identity: git.Identity{Name: b.GitAuthorName, Email: b.GitAuthorEmail},
	})

	if err != nil {
		if ce, ok := errors.AsType[*git.LandConflictError](err); ok {
			writeJSON(w, http.StatusConflict, landConflictResp{
				Error:     ce.Error(),
				Conflicts: ce.Conflicts,
			})
			return
		}
		if _, ok := errors.AsType[*git.LandRebaseError](err); ok {
			h.httpError(w, err, http.StatusInternalServerError)
			return
		}
		if _, ok := errors.AsType[*git.LandDirtyCheckoutError](err); ok {
			h.httpError(w, err, http.StatusConflict)
			return
		}
		if errors.Is(err, git.ErrNothingToLand) {
			h.httpError(w, err, http.StatusConflict)
			return
		}
		h.httpError(w, err, http.StatusConflict)
		return
	}

	resp := landTicketResp{LandResult: *res}
	if req.MoveToDone && !req.DryRun {
		resp.MovedToDone = h.markTicketLandedDone(ctx, b, t, slug, actor, res)
		if t != nil {
			if sess, err := h.store.GetSessionByTicket(ctx, t.ID); err == nil && sess != nil {
				out := h.cleanupSessionWorktree(ctx, sess, b, base, res.Branch, res.SourceSHA)
				resp.RemovedWorktree = out.RemovedPath
				resp.Warnings = append(resp.Warnings, out.Warnings...)
				if out.SkippedReason != "" && out.RemovedPath == "" {
					resp.Warnings = append(resp.Warnings, fmt.Sprintf("kept worktree %s: %s", sess.WorktreePath, out.SkippedReason))
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// refuseUntriagedLand refuses an agent landing a ticket with move_to_done
// while the ticket still sits in Untriaged.
func (h *handlers) refuseUntriagedLand(ctx context.Context, t *db.Ticket, actor string, moveToDone, dryRun bool) error {
	if !moveToDone || dryRun || t == nil {
		return nil
	}
	cur, err := h.store.GetColumn(ctx, t.ColumnID)
	if err == nil && board.IsUntriaged(cur.Name) && !h.mayMoveTicketFromUntriaged(ctx, t, actor) {
		return board.ErrUntriaged
	}
	return nil
}

// landingBlockedReason returns a short reason a ticket in Review cannot be
// landed yet from cheap server state, for the progress chip. need is the
// board's director.review_required_for list. It runs a read-only git lookup
// only when a guarded harness actually applies.
func (h *handlers) landingBlockedReason(ctx context.Context, b *db.Board, slug string, sess *db.Session, need []string) string {
	if len(need) == 0 || sess == nil {
		return ""
	}
	harnessID := ""
	if h.sessions != nil {
		if id, running := h.sessions.AgentHarness(sess.ID); running && id != "" {
			harnessID = id
		}
	}
	if harnessID == "" {
		repoPath := session.ResolvePaths(b, nil).RepoPath
		harnessID = harness.ForSession(sess.Harness, repoPath).ID
	}
	if !slices.Contains(need, harnessID) {
		return ""
	}
	head := sessionBranchHead(ctx, b, sess)
	if head == "" {
		return "branch missing"
	}
	if root := filesync.Root(b); root != "" {
		if fs, err := board.Open(root); err == nil {
			if ft, err := fs.Get(slug); err == nil && ft.HasReview(head) {
				return ""
			}
		}
	}
	return "needs director review"
}

// checkReviewed returns a commit validator only for guarded harnesses.
func (h *handlers) checkReviewed(ctx context.Context, b *db.Board, t *db.Ticket, slug string) func(string) error {
	need := h.directorLimits(ctx, b.ID).ReviewRequiredFor
	if len(need) == 0 || t == nil {
		return nil
	}
	sess, _ := h.store.GetSessionByTicket(ctx, t.ID)
	if sess == nil {
		return nil
	}
	harnessID := ""
	if h.sessions != nil {
		if id, running := h.sessions.AgentHarness(sess.ID); running && id != "" {
			harnessID = id
		}
	}
	if harnessID == "" {
		repoPath := session.ResolvePaths(b, nil).RepoPath
		harnessID = harness.ForSession(sess.Harness, repoPath).ID
	}
	if !slices.Contains(need, harnessID) {
		return nil
	}
	return func(tip string) error {
		if root := filesync.Root(b); root != "" {
			if fs, err := board.Open(root); err == nil {
				if ft, err := fs.Get(slug); err == nil && ft.HasReview(tip) {
					return nil
				}
			}
		}
		return fmt.Errorf("ticket %q was worked by %s, which this board's director.review_required_for lists: "+
			"have a Claude or agy session review it, then record a director note starting %q for commit %s before landing",
			slug, harnessID, "Review:", tip)
	}
}

func authorizeLand(r *http.Request) (string, error) {
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return "", errors.New("worker sessions may not land branches; only the board director or user may land")
	}
	actor := strings.TrimSpace(r.Header.Get(ActorHeader))
	switch actor {
	case "", "user":
		return "user", nil
	case director.Actor:
		return director.Actor, nil
	default:
		return "", fmt.Errorf("actor %q may not land branches; only the board director or user may land", actor)
	}
}

func (h *handlers) resolveLandBranch(ctx context.Context, b *db.Board, repoPath string, t *db.Ticket, slug, override string) (string, error) {
	if override != "" {
		if !git.BranchExists(repoPath, override) {
			return "", fmt.Errorf("branch %q not found", override)
		}
		return override, nil
	}

	var candidates []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name != "" && !slices.Contains(candidates, name) {
			candidates = append(candidates, name)
		}
	}

	if t != nil {
		if sess, err := h.store.GetSessionByTicket(ctx, t.ID); err == nil && sess != nil && sess.BranchName != "" {
			add(sess.BranchName)
		}
	}
	add(boardBranchPrefix(b, repoPath) + "/" + slug)
	if b.ProjectDir != "" {
		add("kanban/" + filepath.Base(filepath.FromSlash(b.ProjectDir)) + "/" + slug)
	}
	add("kanban/" + b.Slug + "/" + slug)

	for _, cand := range candidates {
		if git.BranchExists(repoPath, cand) {
			return cand, nil
		}
	}
	return "", fmt.Errorf("ticket branch not found for %q (tried %s)", slug, strings.Join(candidates, ", "))
}

func resolveBaseBranch(b *db.Board, repoPath string) string {
	base := strings.TrimSpace(b.BaseBranch)
	if base == "" {
		base, _ = git.DefaultBranch(repoPath)
	}
	if base == "" {
		base = "master"
	}
	return base
}

func (h *handlers) landTempDir() string {
	if h.config != nil && h.config.DataDir != "" {
		candidate := filepath.Join(h.config.DataDir, "tmp")
		if err := os.MkdirAll(candidate, 0o755); err == nil {
			return candidate
		}
	}
	return ""
}

func boardBranchPrefix(b *db.Board, repoPath string) string {
	if p := strings.TrimSpace(b.BranchPrefix); p != "" {
		return p
	}
	cfg := kanbantoml.Load(repoPath)
	if cfg.Branches != nil && cfg.Branches.Prefix != nil {
		if p := strings.TrimSpace(*cfg.Branches.Prefix); p != "" {
			return p
		}
	}
	return "kanban/" + b.Slug
}

func (h *handlers) markTicketLandedDone(ctx context.Context, b *db.Board, t *db.Ticket, slug, actor string, res *git.LandResult) bool {
	noteText := formatLandNote(res)
	moved := false
	blocked := false

	if root := filesync.Root(b); root != "" {
		if fs, err := board.Open(root); err == nil {
			if fb, err := fs.Board(); err == nil && len(fb.Columns) > 0 {
				doneCol := fb.Columns[len(fb.Columns)-1]
				for _, col := range fb.Columns {
					if strings.EqualFold(col, "Done") {
						doneCol = col
						break
					}
				}
				if _, err := fs.AddNote(slug, board.Note{Author: actor, Text: noteText}); err != nil {
					log.Printf("land: add note to %s: %v", slug, err)
				}
				if _, err := fs.Move(slug, doneCol, "", actor); err != nil {
					if errors.Is(err, board.ErrUntriaged) {
						blocked = true
					} else {
						log.Printf("land: move file ticket %s to %s: %v", slug, doneCol, err)
					}
				} else {
					moved = true
					if h.kick != nil {
						h.kick(b.ID)
					}
				}
			}
		}
	}

	if t != nil && !blocked {
		cols, err := h.store.ListColumns(ctx, b.ID)
		if err == nil && len(cols) > 0 {
			doneCol := cols[len(cols)-1]
			for _, col := range cols {
				if strings.EqualFold(col.Name, "Done") {
					doneCol = col
					break
				}
			}
			if maxPos, err := h.store.MaxTicketPosition(ctx, doneCol.ID); err == nil {
				if err := h.store.MoveTicket(ctx, t.ID, doneCol.ID, maxPos+1); err != nil {
					log.Printf("land: move db ticket %d to %s: %v", t.ID, doneCol.Name, err)
				} else {
					moved = true
					if updated, _ := h.store.GetTicket(ctx, t.ID); updated != nil {
						h.decorateTicket(ctx, updated)
						h.bus.Publish(updated.BoardID, "ticket_moved", updated)
					}
				}
			}
		}
	}

	return moved
}

func formatLandNote(res *git.LandResult) string {
	shortMaster := res.MasterSHA
	if len(shortMaster) > 8 {
		shortMaster = shortMaster[:8]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Landed %s onto %s (%s):", res.Branch, res.BaseBranch, shortMaster)
	for _, c := range res.Commits {
		fmt.Fprintf(&b, "\n- %s %s", c.Short, c.Subject)
	}
	return b.String()
}
