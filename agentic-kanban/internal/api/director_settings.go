package api

import (
	"context"
	"net/http"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
)

func (h *handlers) directorLimits(ctx context.Context, boardID int64) board.Director {
	if h.director != nil {
		return h.director.Limits(ctx, boardID)
	}
	if b, err := h.store.GetBoard(ctx, boardID); err == nil {
		if root := filesync.Root(b); root != "" {
			if fs, err := board.Open(root); err == nil {
				if fb, err := fs.Board(); err == nil {
					return fb.Limits()
				}
			}
		}
	}
	return (*board.Board)(nil).Limits()
}

// directorSetLimits updates the board's director settings in
// .board/board.json: PATCH /api/boards/{id}/director/limits. Fields left out
// keep their values.
func (h *handlers) directorSetLimits(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[director.Settings](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	id := pathID(r)
	onlyLimits := (req.MaxSessions != nil || req.HarnessLimits != nil) &&
		req.MaxJobsPerHour == nil && req.AutocompactTokens == nil && req.Mode == nil &&
		req.WorkerHarness == nil && req.Forbid == nil && req.Check == nil && req.MetaReview == nil
	if onlyLimits {
		if err := limitChangeUserOnly(r, id, req); err != nil {
			h.httpError(w, err, http.StatusForbidden)
			return
		}
	} else if err := userOnly(r, "change the director's settings"); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	st, err := h.director.SetLimits(r.Context(), id, req)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}

// directorGetBrief returns the brief: GET /api/boards/{id}/director/brief.
func (h *handlers) directorGetBrief(w http.ResponseWriter, r *http.Request) {
	text, ok, err := h.director.ReadBrief(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	writeJSON(w, 200, directorBrief{Path: director.Brief, Text: text, Exists: ok})
}

// directorPutBrief replaces the brief: PUT /api/boards/{id}/director/brief
// with {"text": "..."}. It answers with the brief as written.
func (h *handlers) directorPutBrief(w http.ResponseWriter, r *http.Request) {
	if err := userOnly(r, "edit the director's brief"); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	req, err := decodeBody[sendReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if _, err := h.director.WriteBrief(r.Context(), pathID(r), req.Text); err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.directorGetBrief(w, r)
}
