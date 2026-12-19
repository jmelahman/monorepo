package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// checkJobBudget enforces director.max_jobs_per_hour across director jobs and
// lab runs on a board. Hold h.budget from this check until the job is
// submitted. Workers' non-lab jobs don't count: max_sessions bounds them, and
// a resource's queue runs its jobs one at a time.
func (h *handlers) checkJobBudget(ctx context.Context, boardID int64) error {
	limit := h.directorLimits(ctx, boardID).MaxJobsPerHour
	since := time.Now().Add(-time.Hour)
	n := 0
	for _, j := range h.jobs.List(jobs.Filter{BoardID: boardID}) {
		if j.CreatedAt.After(since) && (j.SessionID == 0 || strings.HasPrefix(j.Name, "lab:")) {
			n++
		}
	}
	if n >= limit {
		return fmt.Errorf("%d board jobs have been submitted in the last hour, the board's limit (director.max_jobs_per_hour in board.json)", n)
	}
	return nil
}

// directorJobSandbox picks the sandbox for a job the board's director
// submits, enforcing director.max_jobs_per_hour. Hold h.budget from this
// check until the job is submitted.
func (h *handlers) directorJobSandbox(ctx context.Context, boardID int64) (*sandbox.Sandbox, int, error) {
	if h.director == nil {
		return nil, 400, errors.New("session_id is required")
	}
	if !h.directorLimits(ctx, boardID).May(board.ActJobs) {
		return nil, http.StatusForbidden, fmt.Errorf("the director may not %s on this board (director.forbid in board.json): ask the user to", actWords[board.ActJobs])
	}
	sb := h.director.SandboxFor(ctx, boardID)
	if sb == nil {
		return nil, 409, director.ErrNotRunning
	}
	if err := h.checkJobBudget(ctx, boardID); err != nil {
		return nil, http.StatusTooManyRequests, err
	}
	return sb, 0, nil
}
