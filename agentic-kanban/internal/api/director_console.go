package api

import (
	"errors"
	"net/http"
	"strings"
)

func (h *handlers) directorSend(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[sendReq](r)
	if err != nil || strings.TrimSpace(req.Text) == "" {
		h.httpError(w, errors.New("text is required"), 400)
		return
	}
	if err := h.director.Send(pathID(r), req.Text); err != nil {
		h.httpError(w, err, 409)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) directorLog(w http.ResponseWriter, r *http.Request) {
	turns, err := h.director.Log(pathID(r), queryInt(r, "n", 10))
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, turns)
}

func (h *handlers) wsDirector(w http.ResponseWriter, r *http.Request) {
	_ = h.director.Attach(pathID(r), w, r)
}

func (h *handlers) wsBoardShell(w http.ResponseWriter, r *http.Request) {
	_ = h.director.AttachShell(r.Context(), pathID(r), w, r)
}
