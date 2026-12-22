package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
)

// maxFrictionText caps a friction report's text; reports are a line or two.
const maxFrictionText = 4000

type frictionReq struct {
	Category string `json:"category"`
	Minutes  int    `json:"minutes"`
	Text     string `json:"text"`
	// SessionID, BoardID and Ticket are for callers outside a session; a
	// worker's X-Kanban-Session-ID header wins over them.
	SessionID int64  `json:"session_id"`
	BoardID   int64  `json:"board_id"`
	Ticket    string `json:"ticket"`
}

// addFriction records a friction report. Board, ticket, harness and model
// come from the calling worker's session.
func (h *handlers) addFriction(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[frictionReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	req.Category = strings.ToLower(strings.TrimSpace(req.Category))
	req.Text = strings.TrimSpace(req.Text)
	switch {
	case !db.IsFrictionCategory(req.Category):
		h.httpError(w, fmt.Errorf("category must be one of %s", strings.Join(db.FrictionCategories, ", ")), http.StatusBadRequest)
		return
	case req.Text == "":
		h.httpError(w, errors.New("text is required: say what happened and what would have helped"), http.StatusBadRequest)
		return
	case len(req.Text) > maxFrictionText:
		h.httpError(w, fmt.Errorf("text is over %d bytes", maxFrictionText), http.StatusBadRequest)
		return
	case req.Minutes < 0 || req.Minutes > 24*60:
		h.httpError(w, errors.New("minutes must be between 0 and 1440"), http.StatusBadRequest)
		return
	}
	rep := db.FrictionReport{
		BoardID: req.BoardID, SessionID: req.SessionID, TicketSlug: strings.TrimSpace(req.Ticket),
		Category: req.Category, Minutes: req.Minutes, Text: req.Text,
	}
	if v := strings.TrimSpace(r.Header.Get(SessionIDHeader)); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			rep.SessionID = id
		}
	}
	if rep.SessionID != 0 {
		sess, err := h.store.GetSession(r.Context(), rep.SessionID)
		if err != nil {
			h.httpError(w, fmt.Errorf("session %d: %w", rep.SessionID, err), http.StatusNotFound)
			return
		}
		t, b, code, err := h.ticketBoard(r.Context(), sess.TicketID)
		if err != nil {
			h.httpError(w, err, code)
			return
		}
		rep.BoardID, rep.TicketSlug = b.ID, t.Slug
		resolved := harness.ForSession(sess.Harness, b.RepoPath)
		rep.Harness, rep.Model = resolved.ID, strings.TrimSpace(sess.Model)
		if rep.Model == "" {
			rep.Model = harness.ModelForFrom(b.RepoPath, boardProjectPath(b), resolved.ID)
		}
	}
	rep, err = h.store.AddFrictionReport(r.Context(), rep)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	h.invalidateInsights()
	writeJSON(w, http.StatusCreated, rep)
}

type linkFrictionReq struct {
	IDs     []int64 `json:"ids"`
	BoardID int64   `json:"board_id"`
	Ticket  string  `json:"ticket"`
	Unlink  bool    `json:"unlink"`
}

// linkFriction links one or more friction reports to the ticket meant to fix
// their cause (or clears the link when unlink is true).
func (h *handlers) linkFriction(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[linkFrictionReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	slug := strings.TrimSpace(req.Ticket)
	switch {
	case len(req.IDs) == 0:
		h.httpError(w, errors.New("at least one report id is required"), http.StatusBadRequest)
		return
	case req.BoardID < 0:
		h.httpError(w, errors.New("board_id must be a positive integer"), http.StatusBadRequest)
		return
	case req.Unlink && slug != "":
		h.httpError(w, errors.New("cannot specify both ticket and unlink"), http.StatusBadRequest)
		return
	case !req.Unlink && slug == "":
		h.httpError(w, errors.New("ticket is required (or set unlink: true to clear)"), http.StatusBadRequest)
		return
	}
	ids := make([]int64, 0, len(req.IDs))
	for _, id := range req.IDs {
		if id <= 0 {
			h.httpError(w, fmt.Errorf("report id %d must be a positive integer", id), http.StatusBadRequest)
			return
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	ctx := r.Context()
	existing, err := h.store.GetFrictionReportsByIDs(ctx, ids)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	if len(existing) != len(ids) {
		have := make(map[int64]bool, len(existing))
		for _, rep := range existing {
			have[rep.ID] = true
		}
		var missing []string
		for _, id := range ids {
			if !have[id] {
				missing = append(missing, strconv.FormatInt(id, 10))
			}
		}
		h.httpError(w, fmt.Errorf("friction report not found: %s", strings.Join(missing, ", ")), http.StatusNotFound)
		return
	}

	var fixBoardID int64
	var fixSlug string
	if !req.Unlink {
		if req.BoardID != 0 {
			tk, err := h.store.GetTicketBySlug(ctx, req.BoardID, slug)
			if errors.Is(err, db.ErrNotFound) {
				h.httpError(w, fmt.Errorf("ticket %q not found on board %d", slug, req.BoardID), http.StatusNotFound)
				return
			}
			if err != nil {
				h.httpError(w, err, http.StatusInternalServerError)
				return
			}
			fixBoardID, fixSlug = tk.BoardID, tk.Slug
		} else {
			matches, err := h.store.ListTicketsBySlug(ctx, slug)
			if err != nil {
				h.httpError(w, err, http.StatusInternalServerError)
				return
			}
			switch len(matches) {
			case 0:
				h.httpError(w, fmt.Errorf("ticket %q not found", slug), http.StatusNotFound)
				return
			case 1:
				fixBoardID, fixSlug = matches[0].BoardID, matches[0].Slug
			default:
				// If all reports come from one board and that board has the
				// ticket, prefer it; otherwise ask the caller to disambiguate.
				commonBoard := existing[0].BoardID
				for _, rep := range existing[1:] {
					if rep.BoardID != commonBoard {
						commonBoard = 0
						break
					}
				}
				if commonBoard != 0 {
					for _, tk := range matches {
						if tk.BoardID == commonBoard {
							fixBoardID, fixSlug = tk.BoardID, tk.Slug
							break
						}
					}
				}
				if fixSlug == "" {
					var boardList []string
					for _, tk := range matches {
						boardList = append(boardList, strconv.FormatInt(tk.BoardID, 10))
					}
					h.httpError(w, fmt.Errorf("ticket %q exists on multiple boards (%s); specify board_id", slug, strings.Join(boardList, ", ")), http.StatusConflict)
					return
				}
			}
		}
	}

	updated, err := h.store.LinkFrictionReports(ctx, ids, fixBoardID, fixSlug)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, db.ErrNotFound) {
			code = http.StatusNotFound
		}
		h.httpError(w, err, code)
		return
	}
	h.invalidateInsights()
	writeJSON(w, http.StatusOK, updated)
}

// listFriction lists friction reports, newest first: ?board_id= limits them
// to one board, ?since= (RFC 3339) to those made since then (default: 7 days).
func (h *handlers) listFriction(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var boardID int64
	if v := strings.TrimSpace(q.Get("board_id")); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			h.httpError(w, errors.New("board_id must be a positive integer"), http.StatusBadRequest)
			return
		}
		boardID = id
	}
	since := time.Now().Add(-7 * 24 * time.Hour)
	if v := strings.TrimSpace(q.Get("since")); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			h.httpError(w, errors.New("since must be an RFC 3339 time"), http.StatusBadRequest)
			return
		}
		since = t
	}
	reports, err := h.store.ListFrictionReports(r.Context(), boardID, since)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, reports)
}
