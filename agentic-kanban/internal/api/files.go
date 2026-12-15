package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/filesync"
)

// These routes reach a repo board's .board/ files through the server, for
// the web UI and for agents whose sandbox can't write the board directory.
// The syncer carries the edit to the database and the activity feed.

// boardFiles opens the .board/ files of the board in the path.
func (h *handlers) boardFiles(r *http.Request) (*board.Store, int, error) {
	b, err := h.store.GetBoard(r.Context(), pathID(r))
	if err != nil {
		return nil, http.StatusNotFound, err
	}
	root := filesync.Root(b)
	if root == "" {
		return nil, http.StatusNotFound, fmt.Errorf("board %d keeps no files", b.ID)
	}
	fs, err := board.Open(root)
	if err != nil {
		return nil, http.StatusNotFound, err
	}
	return fs, 0, nil
}

// InboxItem is a question waiting on the user.
type InboxItem struct {
	Slug        string    `json:"slug"`
	Title       string    `json:"title"`
	Column      string    `json:"column"`
	Question    string    `json:"question"`
	Options     []string  `json:"options,omitempty"`
	Recommended string    `json:"recommended,omitempty"`
	Asked       time.Time `json:"asked"`
}

// boardInbox lists a board's unanswered questions, oldest first:
// GET /api/boards/{id}/inbox.
func (h *handlers) boardInbox(w http.ResponseWriter, r *http.Request) {
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	tickets, _, err := fs.List(false)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	out := []InboxItem{}
	for _, t := range tickets {
		if !t.Waiting() {
			continue
		}
		out = append(out, InboxItem{
			Slug: t.Slug, Title: t.Title, Column: t.Column,
			Question: t.NeedsUser.Question, Options: t.NeedsUser.Options,
			Recommended: t.NeedsUser.Recommended, Asked: t.NeedsUser.Asked,
		})
	}
	// Oldest first: the director has waited longest on those.
	slices.SortStableFunc(out, func(a, b InboxItem) int { return a.Asked.Compare(b.Asked) })
	writeJSON(w, 200, out)
}

// ProgressStill is one captioned image attachment in a board-wide timeline.
type ProgressStill struct {
	Slug    string    `json:"slug"`
	Title   string    `json:"title"`
	Index   int       `json:"index"`
	Caption string    `json:"caption"`
	Group   string    `json:"group,omitempty"`
	Added   time.Time `json:"added"`
}

// boardProgress lists captioned image attachments across all of a board's
// tickets (including archived ones), ordered by added time ascending:
// GET /api/boards/{id}/progress[?caption=...].
func (h *handlers) boardProgress(w http.ResponseWriter, r *http.Request) {
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	tickets, _, err := fs.List(true)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	wantCaption := strings.TrimSpace(r.URL.Query().Get("caption"))
	out := []ProgressStill{}
	for _, t := range tickets {
		for i, att := range t.Attachments {
			if !isAllowedImageExt(att.Path) {
				continue
			}
			capText := strings.TrimSpace(att.Caption)
			if capText == "" {
				continue
			}
			if wantCaption != "" && !strings.EqualFold(capText, wantCaption) {
				continue
			}
			out = append(out, ProgressStill{
				Slug:    t.Slug,
				Title:   t.Title,
				Index:   i,
				Caption: capText,
				Group:   att.Group,
				Added:   att.Added,
			})
		}
	}
	slices.SortStableFunc(out, func(a, b ProgressStill) int { return a.Added.Compare(b.Added) })
	writeJSON(w, http.StatusOK, out)
}

type fileTicketResp struct {
	Slug string `json:"slug"`
	board.Ticket
}

// getFileTicket returns a ticket's .board/ file data (attachments, notes,
// needs_user, history): GET /api/boards/{id}/files/{slug}.
func (h *handlers) getFileTicket(w http.ResponseWriter, r *http.Request) {
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	t, err := fs.Get(r.PathValue("slug"))
	switch {
	case errors.Is(err, board.ErrNotFound):
		h.httpError(w, err, http.StatusNotFound)
		return
	case err != nil:
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, fileTicketResp{Slug: t.Slug, Ticket: t})
}

func isAllowedImageExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return true
	default:
		return false
	}
}

// getFileAttachment serves attachment n's bytes for a ticket:
// GET /api/boards/{id}/files/{slug}/attachments/{n}.
// Only regular files with an image extension may be served.
func (h *handlers) getFileAttachment(w http.ResponseWriter, r *http.Request) {
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	t, err := fs.Get(r.PathValue("slug"))
	switch {
	case errors.Is(err, board.ErrNotFound):
		h.httpError(w, err, http.StatusNotFound)
		return
	case err != nil:
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(t.Attachments) {
		h.httpError(w, errors.New("attachment not found"), http.StatusNotFound)
		return
	}
	att := t.Attachments[n]
	h.serveImageFile(w, r, att.Path)
}

func (h *handlers) serveImageFile(w http.ResponseWriter, r *http.Request, path string) {
	if !isAllowedImageExt(path) {
		h.httpError(w, errors.New("only image attachments may be served"), http.StatusForbidden)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			h.httpError(w, err, http.StatusNotFound)
			return
		}
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	if !info.Mode().IsRegular() {
		h.httpError(w, errors.New("attachment is not a regular file"), http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=60")
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}

type fileEditReq struct {
	Text string `json:"text"`
	// As names who is writing; the UI leaves it empty for the user.
	As string   `json:"as"`
	On string   `json:"on,omitempty"`
	X  *float64 `json:"x,omitempty"`
	Y  *float64 `json:"y,omitempty"`
}

// answerQuestion settles a ticket's open question:
// POST /api/boards/{id}/files/{slug}/answer {"text": "..."}.
func (h *handlers) answerQuestion(w http.ResponseWriter, r *http.Request) {
	h.editFile(w, r, func(fs *board.Store, slug string, req fileEditReq) (board.Ticket, error) {
		return fs.Answer(slug, req.Text, req.As)
	})
}

// addFileNote adds a note to a ticket:
// POST /api/boards/{id}/files/{slug}/note {"text": "...", "as": "worker", "on": "/path", "x": 0.5, "y": 0.5}.
func (h *handlers) addFileNote(w http.ResponseWriter, r *http.Request) {
	h.editFile(w, r, func(fs *board.Store, slug string, req fileEditReq) (board.Ticket, error) {
		on := strings.TrimSpace(req.On)
		if on != "" || req.X != nil || req.Y != nil {
			if on == "" {
				return board.Ticket{}, errors.New("on is required when pinning a note")
			}
			if (req.X == nil) != (req.Y == nil) {
				return board.Ticket{}, errors.New("both x and y are required when pinning a note")
			}
			if req.X != nil {
				x, y := *req.X, *req.Y
				if math.IsNaN(x) || math.IsNaN(y) || x < 0 || x > 1 || y < 0 || y > 1 {
					return board.Ticket{}, errors.New("x and y must be between 0 and 1")
				}
			}
			t, err := fs.Get(slug)
			if err != nil {
				return board.Ticket{}, err
			}
			if !slices.ContainsFunc(t.Attachments, func(a board.Attachment) bool { return a.Path == on }) {
				return board.Ticket{}, errors.New("on must match one of the ticket's attachment paths")
			}
		}
		return fs.AddNote(slug, board.Note{
			Author: req.As,
			Text:   req.Text,
			On:     on,
			X:      req.X,
			Y:      req.Y,
		})
	})
}

func (h *handlers) editFile(w http.ResponseWriter, r *http.Request, edit func(*board.Store, string, fileEditReq) (board.Ticket, error)) {
	req, err := decodeBody[fileEditReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" {
		h.httpError(w, errors.New("text is required"), 400)
		return
	}
	if req.As = strings.TrimSpace(req.As); req.As == "" {
		req.As = "user"
	}
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	t, err := edit(fs, r.PathValue("slug"), req)
	switch {
	case errors.Is(err, board.ErrNotFound):
		h.httpError(w, err, 404)
		return
	case err != nil:
		h.httpError(w, err, 400)
		return
	}
	if h.kick != nil {
		h.kick(pathID(r))
	}
	writeJSON(w, 200, t)
}
