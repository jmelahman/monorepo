package api

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// listLabs returns a board's .board/labs/*.json definitions:
// GET /api/boards/{id}/labs.
func (h *handlers) listLabs(w http.ResponseWriter, r *http.Request) {
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	labs, err := fs.ListLabs()
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, labs)
}

type runLabReq struct {
	Values    map[string]any `json:"values"`
	SessionID int64          `json:"session_id,omitempty"`
}

// runLab validates parameter values against .board/labs/{name}.json, quotes
// them safely into the command template, and submits a job to the queue:
// POST /api/boards/{id}/labs/{name}/run {"values": {...}}.
func (h *handlers) runLab(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[runLabReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	b, err := h.store.GetBoard(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	lab, err := fs.GetLab(r.PathValue("name"))
	switch {
	case errors.Is(err, board.ErrNotFound):
		h.httpError(w, err, http.StatusNotFound)
		return
	case err != nil:
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	cmd, err := lab.RenderCommand(req.Values)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}

	spec := jobs.Spec{
		Name:      "lab:" + lab.Name,
		BoardID:   b.ID,
		Resource:  lab.Resource,
		Command:   cmd,
		Artifacts: lab.Shots,
	}

	if req.SessionID != 0 && h.sessions != nil {
		sess, err := h.store.GetSession(r.Context(), req.SessionID)
		if err != nil {
			h.httpError(w, fmt.Errorf("session %d: %w", req.SessionID, err), http.StatusNotFound)
			return
		}
		sb := h.sessions.Sandbox(sess.ID)
		if sb == nil {
			h.httpError(w, fmt.Errorf("session %d isn't running", sess.ID), http.StatusConflict)
			return
		}
		spec.TicketID = sess.TicketID
		spec.SessionID = sess.ID
		spec.Sandbox = sb
		spec.Dir = sess.WorkspaceDir()
	} else {
		var sb *sandbox.Sandbox
		if h.director != nil {
			sb = h.director.SandboxFor(r.Context(), b.ID)
		}
		if sb == nil {
			if h.sessions != nil {
				sbSpec, err := h.sessions.StandaloneSpec(r.Context(), b, fs.Root(), nil, nil, fmt.Sprintf("lab-%d-%s", b.ID, lab.Name))
				if err != nil {
					h.httpError(w, err, http.StatusInternalServerError)
					return
				}
				if !sbSpec.Direct {
					if err := sandbox.Available(); err != nil {
						h.httpError(w, err, http.StatusInternalServerError)
						return
					}
				}
				sb = &sandbox.Sandbox{ID: fmt.Sprintf("lab-%d-%s", b.ID, lab.Name), Spec: sbSpec}
			} else {
				sb = &sandbox.Sandbox{
					ID:   fmt.Sprintf("lab-%d-%s", b.ID, lab.Name),
					Spec: sandbox.Spec{Direct: true, Dir: fs.Root()},
				}
			}
		}
		spec.Sandbox = sb
		spec.Dir = sb.Spec.Dir
	}

	if err := h.directorMay(r, b.ID, board.ActJobs); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	h.budget.Lock()
	defer h.budget.Unlock()
	if err := h.checkJobBudget(r.Context(), b.ID); err != nil {
		h.httpError(w, err, http.StatusTooManyRequests)
		return
	}

	j, err := h.jobs.Submit(spec)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, j)
}

// jobOutput serves image output n produced by a job:
// GET /api/jobs/{id}/outputs/{n}.
func (h *handlers) jobOutput(w http.ResponseWriter, r *http.Request) {
	j, ok := h.jobs.Get(pathID(r))
	if !ok {
		h.httpError(w, errors.New("job not found"), http.StatusNotFound)
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(j.Outputs) {
		h.httpError(w, errors.New("output not found"), http.StatusNotFound)
		return
	}
	p := j.Outputs[n]
	if !filepath.IsAbs(p) {
		p = filepath.Join(j.Dir, p)
	}
	h.serveImageFile(w, r, p)
}
