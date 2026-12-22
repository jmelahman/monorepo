package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
)

type modelMismatchKey struct {
	sessionID int64
	requested string
	observed  string
}

type opencodeModelTokens struct {
	Input     *int64 `json:"input"`
	Output    *int64 `json:"output"`
	Reasoning *int64 `json:"reasoning"`
	Cache     *struct {
		Read  *int64 `json:"read"`
		Write *int64 `json:"write"`
	} `json:"cache"`
}

type opencodeModelReq struct {
	Phase string `json:"phase"`
	// PTYID identifies the agent PTY ($KANBAN_PTY_ID) that sent the report so
	// late reports from a stopped or replaced agent run are ignored.
	PTYID             string               `json:"pty_id,omitempty"`
	OpencodeSessionID string               `json:"opencode_session_id,omitempty"`
	TurnID            string               `json:"turn_id,omitempty"`
	Model             string               `json:"model,omitempty"`
	Variant           string               `json:"variant,omitempty"`
	Finish            string               `json:"finish,omitempty"`
	Tokens            *opencodeModelTokens `json:"tokens,omitempty"`
}

func formatOpencodeObservedModel(model, variant string) string {
	return harness.FormatOpencodeModel(model, variant)
}

func opencodeModelMatches(requested, observed string) bool {
	requested = strings.TrimSpace(requested)
	observed = strings.TrimSpace(observed)
	if requested == "" || observed == "" {
		return true
	}
	if strings.ContainsRune(requested, '#') {
		return requested == observed
	}
	return harness.OpencodeBaseModel(requested) == harness.OpencodeBaseModel(observed)
}

func (h *handlers) requestedOpencodeModelForSession(ctx context.Context, sess *db.Session, b *db.Board) (string, error) {
	if override := strings.TrimSpace(sess.Model); override != "" {
		return override, nil
	}
	return h.requestedOpenCodeModel(ctx, b)
}

// reportOpencodeModel receives model readiness and observed-model reports from
// the kanban-activity OpenCode plugin: POST /api/sessions/{id}/opencode-model.
func (h *handlers) reportOpencodeModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := pathID(r)
	sess, err := h.store.GetSession(ctx, id)
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	req, err := decodeBody[opencodeModelReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	switch req.Phase {
	case "ready", "session.created", "session.step.started", "session.step.ended":
	default:
		h.httpError(w, errors.New("phase must be ready, session.created, session.step.started, or session.step.ended"), http.StatusBadRequest)
		return
	}
	runID, ok := h.resolveActivityRunID(sess.ID, req.PTYID)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch req.Phase {
	case "ready":
		if h.sessions != nil {
			h.sessions.MarkAgentModelReady(sess.ID)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case "session.created", "session.step.started":
		observed := formatOpencodeObservedModel(req.Model, req.Variant)
		if observed == "" {
			h.httpError(w, errors.New("model is required"), http.StatusBadRequest)
			return
		}
		// The model a new session would use hasn't answered yet.
		if req.Phase == "session.step.started" {
			if err := h.store.ObserveAttemptModels(ctx, runID, observed); err != nil {
				log.Printf("session %d: record observed model: %v", sess.ID, err)
			}
		}
		b, err := h.boardForSession(ctx, sess)
		if err != nil {
			h.httpError(w, err, http.StatusNotFound)
			return
		}
		ticket, err := h.store.GetTicket(ctx, sess.TicketID)
		if err != nil {
			h.httpError(w, err, http.StatusNotFound)
			return
		}
		requested, err := h.requestedOpencodeModelForSession(ctx, sess, b)
		if err != nil {
			h.httpError(w, err, http.StatusInternalServerError)
			return
		}
		sid := strings.TrimSpace(req.OpencodeSessionID)
		if sid == "" {
			sid = "session"
		}
		turnID := "opencode:" + sid + ":session"
		if t := strings.TrimSpace(req.TurnID); t != "" {
			turnID = "opencode:" + sid + ":" + t
		}
		now := time.Now().Unix()
		tid := ticket.ID
		row := db.WorkerTurn{
			SessionID:        sess.ID,
			BoardID:          b.ID,
			TicketID:         &tid,
			TicketSlug:       ticket.Slug,
			RolloutSessionID: sid,
			TurnID:           turnID,
			RequestedModel:   requested,
			ObservedModel:    observed,
			ObservedModels:   []string{observed},
			TaskCategory:     sess.TaskCategory,
			Status:           "running",
			StartedAt:        &now,
		}
		if err := h.store.UpsertWorkerTurns(ctx, []db.WorkerTurn{row}); err != nil {
			h.httpError(w, err, http.StatusInternalServerError)
			return
		}
		h.invalidateInsights()
		if !opencodeModelMatches(requested, observed) {
			h.notifyOpencodeModelMismatch(ctx, b.ID, sess.ID, ticket.Slug, requested, observed)
		}
		h.publishTicketProgress(ctx, ticket.ID)
		w.WriteHeader(http.StatusNoContent)
		return
	case "session.step.ended":
		sid := strings.TrimSpace(req.OpencodeSessionID)
		tid := strings.TrimSpace(req.TurnID)
		if sid != "" && tid != "" {
			var input, cachedInput, cacheWrite, output, reasoning, total *int64
			if req.Tokens != nil {
				input = req.Tokens.Input
				output = req.Tokens.Output
				reasoning = req.Tokens.Reasoning
				if req.Tokens.Cache != nil {
					cachedInput = req.Tokens.Cache.Read
					cacheWrite = req.Tokens.Cache.Write
				}
				var sum int64
				var hasTokens bool
				for _, p := range []*int64{input, cachedInput, cacheWrite, output, reasoning} {
					if p != nil {
						sum += *p
						hasTokens = true
					}
				}
				if hasTokens {
					total = &sum
				}
			}
			_ = h.store.CompleteWorkerTurn(ctx, sess.ID, "opencode:"+sid+":"+tid, "completed", time.Now().Unix(), input, cachedInput, cacheWrite, output, reasoning, total)
			h.invalidateInsights()
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
}

func (h *handlers) notifyOpencodeModelMismatch(ctx context.Context, boardID, sessionID int64, slug, requested, observed string) {
	if h.director == nil {
		return
	}
	key := modelMismatchKey{sessionID: sessionID, requested: requested, observed: observed}
	h.modelMismatchMu.Lock()
	if h.modelMismatchSeen == nil {
		h.modelMismatchSeen = map[modelMismatchKey]bool{}
	}
	if h.modelMismatchSeen[key] {
		h.modelMismatchMu.Unlock()
		return
	}
	h.modelMismatchSeen[key] = true
	h.modelMismatchMu.Unlock()
	h.director.NotifyModelMismatch(ctx, boardID, sessionID, slug, requested, observed)
}
