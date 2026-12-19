package api

import (
	"errors"
	"io"
	"net/http"
)

// pauseStatus returns the server-wide pause switch: GET /api/pause.
func (h *handlers) pauseStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, h.director.PauseState())
}

// setPause turns the pause-everything switch on or off:
// PUT/PATCH/POST /api/pause with {"paused": true|false}.
func (h *handlers) setPause(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[pauseReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.applyPause(w, r, req.Paused)
}

// postPause accepts an optional {"paused": ...} body; no body turns the pause
// on.
func (h *handlers) postPause(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[pauseReq](r)
	if errors.Is(err, io.EOF) {
		h.applyPause(w, r, true)
		return
	}
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.applyPause(w, r, req.Paused)
}

// deletePause resumes everything: DELETE /api/pause.
func (h *handlers) deletePause(w http.ResponseWriter, r *http.Request) {
	h.applyPause(w, r, false)
}

// resumeEverything is POST /api/resume, a shorthand for clearing the pause.
func (h *handlers) resumeEverything(w http.ResponseWriter, r *http.Request) {
	h.applyPause(w, r, false)
}

func (h *handlers) applyPause(w http.ResponseWriter, r *http.Request, paused bool) {
	st, err := h.director.SetPaused(r.Context(), paused)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, st)
}
