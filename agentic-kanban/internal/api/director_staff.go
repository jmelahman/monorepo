package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jmelahman/kanban/internal/director"
)

func (h *handlers) staffSend(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[sendReq](r)
	if err != nil || strings.TrimSpace(req.Text) == "" {
		h.httpError(w, errors.New("text is required"), 400)
		return
	}
	if err := h.director.SendStaff(r.Context(), pathID(r), r.PathValue("name"), req.Text); err != nil {
		code := http.StatusConflict
		if errors.Is(err, director.ErrStaffNotFound) {
			code = http.StatusNotFound
		}
		h.httpError(w, err, code)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) staffScreen(w http.ResponseWriter, r *http.Request) {
	raw, cols, rows, err := h.director.ScreenStaff(r.Context(), pathID(r), r.PathValue("name"))
	if errors.Is(err, director.ErrStaffNotFound) {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	h.writeScreen(w, r, raw, cols, rows, err)
}

func (h *handlers) staffLog(w http.ResponseWriter, r *http.Request) {
	turns, err := h.director.LogStaff(r.Context(), pathID(r), r.PathValue("name"), queryInt(r, "n", 10))
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, director.ErrStaffNotFound) {
			code = http.StatusNotFound
		}
		h.httpError(w, err, code)
		return
	}
	writeJSON(w, 200, turns)
}

func (h *handlers) wsStaff(w http.ResponseWriter, r *http.Request) {
	_ = h.director.AttachStaff(r.Context(), pathID(r), r.PathValue("name"), w, r)
}
