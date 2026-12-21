package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/friction"
	"github.com/jmelahman/kanban/internal/sandbox"
)

const metaReviewModelTimeout = 5 * time.Minute

// metaReviewFriction runs (or dry-runs) the opt-in decision-model review of
// one session's condensed trace.
func (h *handlers) metaReviewFriction(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[struct {
		SessionID int64 `json:"session_id"`
		DryRun    bool  `json:"dry_run"`
	}](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if req.SessionID <= 0 {
		h.httpError(w, errors.New("session_id must be a positive integer"), http.StatusBadRequest)
		return
	}
	if h.metaReview == nil {
		h.httpError(w, errors.New("meta-review is not configured"), http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), metaReviewModelTimeout)
	defer cancel()
	out, err := h.metaReview.ReviewSession(ctx, req.SessionID, req.DryRun)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			h.httpError(w, err, http.StatusNotFound)
		case errors.Is(err, friction.ErrMetaReviewDisabled),
			errors.Is(err, friction.ErrMetaReviewNotFlagged),
			errors.Is(err, friction.ErrMetaReviewDailyCap):
			h.httpError(w, err, http.StatusConflict)
		case ctx.Err() != nil:
			h.httpError(w, err, http.StatusGatewayTimeout)
		default:
			h.httpError(w, err, http.StatusBadGateway)
		}
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// runMetaReviewModel runs the configured reviewer harness headlessly in a
// read-only sandbox, reusing the auto-review command plan.
func (h *handlers) runMetaReviewModel(ctx context.Context, req friction.ModelRequest) (string, error) {
	b, err := h.store.GetBoard(ctx, req.BoardID)
	if err != nil {
		return "", fmt.Errorf("board %d: %w", req.BoardID, err)
	}
	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" {
		workDir = b.RepoPath
	}
	if info, statErr := os.Stat(workDir); statErr != nil || !info.IsDir() {
		workDir = b.RepoPath
	}
	if h.sessions == nil {
		return "", errors.New("sessions are unavailable for the meta-review sandbox")
	}
	runCtx, cancel := context.WithTimeout(ctx, metaReviewModelTimeout)
	defer cancel()
	spec, err := h.sessions.ReviewerSpec(b, workDir, fmt.Sprintf("meta-review-%d", req.SessionID))
	if err != nil {
		return "", err
	}
	if !spec.Direct {
		if err := sandbox.Available(); err != nil {
			return "", err
		}
	}
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("meta-review-%d", req.SessionID), Spec: spec}
	out, err := runAutoReviewer(runCtx, req.Harness, req.Model, req.Prompt, sb, workDir)
	if err != nil {
		return "", err
	}
	log.Printf("friction: meta-review session %d: %s reviewer finished", req.SessionID, req.Harness)
	return cleanReviewerOutput(out), nil
}
