package api

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/friction"
)

const (
	// frictionStopTimeout bounds analyzing one session when it stops.
	frictionStopTimeout = 2 * time.Minute
	// frictionBackfillTimeout bounds one POST /api/friction/analyze.
	frictionBackfillTimeout = 10 * time.Minute
	// maxFrictionBackfill is the longest window a backfill may cover.
	maxFrictionBackfill = 90 * 24 * time.Hour
)

// frictionAnalyzer is the trace analyzer for this server's sessions. Its
// mutex keeps two backfills from reading the same logs at once.
type frictionAnalyzer struct {
	*friction.Analyzer
	meta *friction.MetaReviewer
	mu   sync.Mutex
}

func newFrictionAnalyzer(h *handlers) *frictionAnalyzer {
	a := &friction.Analyzer{Store: h.store}
	if h.sessions != nil {
		a.State = func(ctx context.Context, sess *db.Session) (string, map[string]string) {
			st := h.sessions.SessionSandboxState(ctx, sess)
			return st.Home, st.Env
		}
	}
	runner := h.metaReviewRunner
	if runner == nil {
		runner = h.runMetaReviewModel
	}
	h.metaReview = &friction.MetaReviewer{Store: h.store, Analyzer: a, Runner: runner}
	return &frictionAnalyzer{Analyzer: a, meta: h.metaReview}
}

// OnStop analyzes a stopped session in the background and, when its board
// opted into meta-review and it was flagged, runs the meta-review too.
func (f *frictionAnalyzer) OnStop(timeout time.Duration) func(sessionID int64) {
	sem := make(chan struct{}, 1)
	return func(sessionID int64) {
		row, err := func() (db.SessionFriction, error) {
			sem <- struct{}{}
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			return f.AnalyzeSession(ctx, sessionID)
		}()
		if err != nil {
			log.Printf("friction: analyze session %d: %v", sessionID, err)
			return
		}
		if !row.Flagged || f.meta == nil {
			return
		}
		// The stop notifier already runs each session in its own goroutine;
		// analysis stays serialized above, but a slow model review must not
		// hold up the next session's deterministic analysis.
		reviewCtx, cancel := context.WithTimeout(context.Background(), metaReviewModelTimeout)
		defer cancel()
		if _, err := f.meta.ReviewSession(reviewCtx, sessionID, false); err != nil &&
			!errors.Is(err, friction.ErrMetaReviewDisabled) &&
			!errors.Is(err, friction.ErrMetaReviewNotFlagged) &&
			!errors.Is(err, friction.ErrMetaReviewDailyCap) {
			log.Printf("friction: meta-review session %d: %v", sessionID, err)
		}
	}
}

// maybeMetaReview runs meta-review for a just-analyzed flagged session when
// the board opted in. Disabled boards and cap/not-flagged skips are silent.
func (h *handlers) maybeMetaReview(ctx context.Context, row db.SessionFriction) {
	if !row.Flagged || h.metaReview == nil {
		return
	}
	if _, err := h.metaReview.ReviewSession(ctx, row.SessionID, false); err != nil &&
		!errors.Is(err, friction.ErrMetaReviewDisabled) &&
		!errors.Is(err, friction.ErrMetaReviewNotFlagged) &&
		!errors.Is(err, friction.ErrMetaReviewDailyCap) {
		log.Printf("friction: meta-review session %d: %v", row.SessionID, err)
	}
}

type analyzeFrictionReq struct {
	SessionID int64 `json:"session_id"`
	// Since is an RFC 3339 time: analyze every session stopped since then.
	Since string `json:"since"`
}

// analyzeFriction runs the trace analyzer over one session (session_id) or
// every session stopped since a time (since), stores the results and
// returns them, highest score first.
func (h *handlers) analyzeFriction(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[analyzeFrictionReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if req.SessionID < 0 || (req.SessionID == 0) == (strings.TrimSpace(req.Since) == "") {
		h.httpError(w, errors.New("give exactly one of session_id or since"), http.StatusBadRequest)
		return
	}
	if !h.friction.mu.TryLock() {
		h.httpError(w, errors.New("a friction analysis is already running"), http.StatusConflict)
		return
	}
	defer h.friction.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), frictionBackfillTimeout)
	defer cancel()
	if req.SessionID != 0 {
		f, err := h.friction.AnalyzeSession(ctx, req.SessionID)
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, err, http.StatusNotFound)
			return
		}
		if err != nil {
			h.httpError(w, err, http.StatusInternalServerError)
			return
		}
		h.maybeMetaReview(ctx, f)
		if fresh, err := h.store.GetSessionFriction(ctx, f.SessionID); err == nil && fresh != nil {
			f = *fresh
		}
		writeJSON(w, http.StatusOK, frictionAnalyzeResp{Sessions: []db.SessionFriction{f}})
		return
	}
	since, err := time.Parse(time.RFC3339, strings.TrimSpace(req.Since))
	if err != nil {
		h.httpError(w, errors.New("since must be an RFC 3339 time"), http.StatusBadRequest)
		return
	}
	if time.Since(since) > maxFrictionBackfill+time.Minute {
		h.httpError(w, errors.New("since may reach back at most 90 days"), http.StatusBadRequest)
		return
	}
	out, err := h.friction.Backfill(ctx, since)
	resp := frictionAnalyzeResp{Sessions: out}
	if resp.Sessions == nil {
		resp.Sessions = []db.SessionFriction{}
	}
	if err != nil {
		if ctx.Err() != nil {
			h.httpError(w, err, http.StatusGatewayTimeout)
			return
		}
		resp.Errors = strings.Split(err.Error(), "\n")
	}
	for i := range resp.Sessions {
		if ctx.Err() != nil {
			break
		}
		f := &resp.Sessions[i]
		h.maybeMetaReview(ctx, *f)
		if fresh, err := h.store.GetSessionFriction(ctx, f.SessionID); err == nil && fresh != nil {
			*f = *fresh
		}
	}
	sortSessionFriction(resp.Sessions)
	writeJSON(w, http.StatusOK, resp)
}

type frictionAnalyzeResp struct {
	Sessions []db.SessionFriction `json:"sessions"`
	// Errors names sessions that could not be analyzed.
	Errors []string `json:"errors,omitempty"`
}

func sortSessionFriction(fs []db.SessionFriction) {
	slices.SortFunc(fs, func(a, b db.SessionFriction) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(b.SessionID, a.SessionID))
	})
}

// listSessionFriction lists stored analyses, highest score first:
// ?board_id= limits them to one board, ?flagged=1 to flagged sessions, and
// ?since= (RFC 3339) to those analyzed (with flagged, first flagged) since.
func (h *handlers) listSessionFriction(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f db.SessionFrictionFilter
	if v := strings.TrimSpace(q.Get("board_id")); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			h.httpError(w, errors.New("board_id must be a positive integer"), http.StatusBadRequest)
			return
		}
		f.BoardID = id
	}
	if v := strings.TrimSpace(q.Get("flagged")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			h.httpError(w, errors.New("flagged must be true or false"), http.StatusBadRequest)
			return
		}
		f.FlaggedOnly = b
	}
	if v := strings.TrimSpace(q.Get("since")); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			h.httpError(w, errors.New("since must be an RFC 3339 time"), http.StatusBadRequest)
			return
		}
		f.Since = t
	}
	f.Limit = 500
	out, err := h.store.ListSessionFriction(r.Context(), f)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
