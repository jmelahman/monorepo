package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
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
	Slug     string    `json:"slug"`
	Title    string    `json:"title"`
	Column   string    `json:"column"`
	Question string    `json:"question"`
	Options  []string  `json:"options,omitempty"`
	Asked    time.Time `json:"asked"`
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
			Question: t.NeedsUser.Question, Options: t.NeedsUser.Options, Asked: t.NeedsUser.Asked,
		})
	}
	// Oldest first: the director has waited longest on those.
	slices.SortStableFunc(out, func(a, b InboxItem) int { return a.Asked.Compare(b.Asked) })
	writeJSON(w, 200, out)
}

type fileEditReq struct {
	Text string `json:"text"`
	// As names who is writing; the UI leaves it empty for the user.
	As string `json:"as"`
}

// answerQuestion settles a ticket's open question:
// POST /api/boards/{id}/files/{slug}/answer {"text": "..."}.
func (h *handlers) answerQuestion(w http.ResponseWriter, r *http.Request) {
	h.editFile(w, r, func(fs *board.Store, slug string, req fileEditReq) (board.Ticket, error) {
		return fs.Answer(slug, req.Text, req.As)
	})
}

// addFileNote adds a note to a ticket:
// POST /api/boards/{id}/files/{slug}/note {"text": "...", "as": "worker"}.
func (h *handlers) addFileNote(w http.ResponseWriter, r *http.Request) {
	h.editFile(w, r, func(fs *board.Store, slug string, req fileEditReq) (board.Ticket, error) {
		return fs.AddNote(slug, board.Note{Author: req.As, Text: req.Text})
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
