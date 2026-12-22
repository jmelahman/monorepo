package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/check"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

type checkTicketReq struct {
	With       []string `json:"with,omitempty"`
	Branch     string   `json:"branch,omitempty"`
	TimeoutSec int      `json:"timeout_sec,omitempty"`
}

type checkTicketResp struct {
	Job          jobs.Job           `json:"job"`
	Branch       string             `json:"branch"`
	BaseBranch   string             `json:"base_branch"`
	BaseSHA      string             `json:"base_sha"`
	SourceSHA    string             `json:"source_sha"`
	CommitSHA    string             `json:"commit_sha"`
	With         []string           `json:"with,omitempty"`
	WithBranches []string           `json:"with_branches,omitempty"`
	Commits      []git.LandedCommit `json:"commits"`
	Commands     []string           `json:"commands"`
}

// checkTicket prepares a detached temporary worktree containing the ticket's
// branch (and any --with branches) rebased linearly onto the base branch, then
// queues the board's director.check command(s) through the job system:
// POST /api/boards/{id}/tickets/{slug}/check.
func (h *handlers) checkTicket(w http.ResponseWriter, r *http.Request) {
	if h.jobs == nil {
		h.httpError(w, errors.New("job queue is unavailable"), http.StatusServiceUnavailable)
		return
	}
	actor, err := authorizeCheck(r)
	if err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}

	req, err := decodeOptionalBody[checkTicketReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if req.TimeoutSec < 0 {
		h.httpError(w, errors.New("timeout_sec must not be negative"), http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	b, err := h.store.GetBoard(ctx, pathID(r))
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	if actor == director.Actor {
		if err := h.directorMay(r, b.ID, board.ActJobs); err != nil {
			h.httpError(w, err, http.StatusForbidden)
			return
		}
		h.budget.Lock()
		defer h.budget.Unlock()
		if err := h.checkJobBudget(ctx, b.ID); err != nil {
			h.httpError(w, err, http.StatusTooManyRequests)
			return
		}
	}

	paths := session.ResolvePaths(b, nil)
	if !paths.HasRepo {
		h.httpError(w, errors.New("board has no associated git repository"), http.StatusBadRequest)
		return
	}

	cmds, err := h.boardCheckCommands(b)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}

	slug := strings.TrimSpace(r.PathValue("slug"))
	if slug == "" || strings.HasPrefix(slug, "-") {
		h.httpError(w, errors.New("invalid ticket slug"), http.StatusBadRequest)
		return
	}
	var withSlugs []string
	seenWith := map[string]bool{slug: true}
	for _, raw := range req.With {
		s := strings.TrimSpace(raw)
		if s == "" || strings.HasPrefix(s, "-") {
			h.httpError(w, fmt.Errorf("invalid --with ticket slug %q", raw), http.StatusBadRequest)
			return
		}
		if seenWith[s] {
			continue
		}
		seenWith[s] = true
		withSlugs = append(withSlugs, s)
	}

	unlock := func() {}
	if h.sessions != nil {
		unlock = h.sessions.LockRepo(paths.RepoPath)
	}
	t, _ := h.findTicket(ctx, b.ID, slug)
	branch, err := h.resolveLandBranch(ctx, b, paths.RepoPath, t, slug, strings.TrimSpace(req.Branch))
	if err != nil {
		unlock()
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	withBranches := make([]string, 0, len(withSlugs))
	for _, ws := range withSlugs {
		wtTicket, _ := h.findTicket(ctx, b.ID, ws)
		wb, err := h.resolveLandBranch(ctx, b, paths.RepoPath, wtTicket, ws, "")
		if err != nil {
			unlock()
			h.httpError(w, fmt.Errorf("--with %s: %w", ws, err), http.StatusNotFound)
			return
		}
		withBranches = append(withBranches, wb)
	}

	base := resolveBaseBranch(b, paths.RepoPath)
	tempDir := h.landTempDir()
	wt, err := git.PrepareCheckWorktree(paths.RepoPath, branch, base, withBranches, git.LandOptions{
		TempDir:  tempDir,
		DryRun:   true,
		Identity: git.Identity{Name: b.GitAuthorName, Email: b.GitAuthorEmail},
	})
	unlock()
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
		h.httpError(w, err, http.StatusConflict)
		return
	}

	checkDir := wt.Dir
	workDir := paths.RepoPath
	if paths.ProjectDir != "" {
		rel := filepath.FromSlash(paths.ProjectDir)
		checkDir = filepath.Join(wt.Dir, rel)
		workDir = filepath.Join(paths.RepoPath, rel)
	}
	env := map[string]string{
		"KANBAN_CHECK_BRANCH":   wt.Branch,
		"KANBAN_CHECK_BASE":     wt.BaseBranch,
		"KANBAN_CHECK_BASE_SHA": wt.BaseSHA,
		"KANBAN_CHECK_COMMIT":   wt.HeadSHA,
	}
	sb, err := h.checkJobSandbox(ctx, b, workDir, wt.Dir, checkDir, env)
	if err != nil {
		wt.Cleanup()
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}

	name := "check " + slug
	if len(withSlugs) > 0 {
		name += " (+" + strings.Join(withSlugs, ",") + ")"
	}
	var ticketID int64
	if t != nil {
		ticketID = t.ID
	}
	j, err := h.jobs.Submit(jobs.Spec{
		Name:     name,
		BoardID:  b.ID,
		TicketID: ticketID,
		// SessionID stays 0 so check jobs never poke a worker PTY and count
		// toward director.max_jobs_per_hour.
		Command: check.BuildScript(cmds),
		Dir:     checkDir,
		Timeout: time.Duration(req.TimeoutSec) * time.Second,
		Sandbox: sb,
		Cleanup: &jobs.WorktreeCleanup{
			RepoPath:  paths.RepoPath,
			Worktree:  wt.Dir,
			ParentDir: wt.ParentDir,
		},
	})
	if err != nil {
		wt.Cleanup()
		h.httpError(w, err, http.StatusBadRequest)
		return
	}

	writeJSON(w, http.StatusCreated, checkTicketResp{
		Job:          j,
		Branch:       wt.Branch,
		BaseBranch:   wt.BaseBranch,
		BaseSHA:      wt.BaseSHA,
		SourceSHA:    wt.SourceSHA,
		CommitSHA:    wt.HeadSHA,
		With:         withSlugs,
		WithBranches: withBranches,
		Commits:      wt.Commits,
		Commands:     slices.Clone(cmds),
	})
}

func (h *handlers) boardCheckCommands(b *db.Board) ([]string, error) {
	root := filesync.Root(b)
	if root == "" {
		return nil, errors.New("no check command configured: board has no .board directory; set director.check in .board/board.json")
	}
	fs, err := board.Open(root)
	if err != nil {
		return nil, fmt.Errorf("read board.json: %w", err)
	}
	fb, err := fs.Board()
	if err != nil {
		return nil, fmt.Errorf("read board.json: %w", err)
	}
	if fb.Director == nil || len(fb.Director.Check) == 0 {
		return nil, errors.New("no check command configured: set director.check in .board/board.json (a command string or list of commands)")
	}
	return slices.Clone([]string(fb.Director.Check)), nil
}

func (h *handlers) checkJobSandbox(ctx context.Context, b *db.Board, workDir, wtDir, checkDir string, env map[string]string) (*sandbox.Sandbox, error) {
	if h.sessions == nil {
		return &sandbox.Sandbox{
			ID:   fmt.Sprintf("check-%d", b.ID),
			Spec: sandbox.Spec{Dir: checkDir, Direct: true, Env: env},
		}, nil
	}
	// Load project config from the board's checkout, bind only the temporary
	// worktree read-write so the user's checkout, branches and git config stay
	// read-only, and run commands inside checkDir.
	spec, err := h.sessions.StandaloneSpec(ctx, b, workDir, []string{wtDir}, env, fmt.Sprintf("check-%d", b.ID))
	if err != nil {
		return nil, err
	}
	spec.Dir = checkDir
	return &sandbox.Sandbox{ID: fmt.Sprintf("check-%d", b.ID), Spec: spec}, nil
}

func (h *handlers) cleanupCheckWorktree(c jobs.WorktreeCleanup) {
	unlock := func() {}
	if h.sessions != nil && c.RepoPath != "" {
		unlock = h.sessions.LockRepo(c.RepoPath)
	}
	defer unlock()
	if c.RepoPath != "" && c.Worktree != "" {
		_ = git.RemoveWorktree(c.RepoPath, c.Worktree)
	}
	if c.ParentDir != "" {
		_ = os.RemoveAll(c.ParentDir)
	}
}

func authorizeCheck(r *http.Request) (string, error) {
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return "", errors.New("worker sessions may not run ticket checks; only the board director or user may")
	}
	actor := strings.TrimSpace(r.Header.Get(ActorHeader))
	switch actor {
	case "", "user":
		return "user", nil
	case director.Actor:
		return director.Actor, nil
	default:
		return "", fmt.Errorf("actor %q may not run ticket checks; only the board director or user may", actor)
	}
}
