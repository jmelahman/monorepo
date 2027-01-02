package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jmelahman/kanban/internal/attachstore"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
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
	return h.openBoardFiles(r.Context(), b)
}

// openBoardFiles opens b's .board/ files, restoring them if they are missing.
func (h *handlers) openBoardFiles(ctx context.Context, b *db.Board) (*board.Store, int, error) {
	root := filesync.Root(b)
	if root == "" {
		return nil, http.StatusNotFound, fmt.Errorf("board %d keeps no files", b.ID)
	}
	if fi, err := os.Stat(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, http.StatusNotFound, fmt.Errorf("board %d files root %s does not exist", b.ID, root)
		}
		return nil, http.StatusInternalServerError, err
	} else if !fi.IsDir() {
		return nil, http.StatusNotFound, fmt.Errorf("board %d files root %s is not a directory", b.ID, root)
	}
	fs, err := board.Open(root)
	if err == nil {
		missing, merr := board.Missing(root)
		if merr != nil {
			return nil, http.StatusInternalServerError, merr
		}
		if !missing {
			return fs, 0, nil
		}
	} else if !errors.Is(err, board.ErrNoBoard) {
		return nil, http.StatusNotFound, err
	}
	if h.syncer != nil {
		err = h.syncer.Ensure(ctx, b.ID)
	} else {
		err = filesync.Ensure(ctx, h.store, b)
	}
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if fs, err = board.Open(root); err != nil {
		return nil, http.StatusNotFound, err
	}
	return fs, 0, nil
}

// listFileTickets lists a board's .board/ tickets and broken files:
// GET /api/boards/{id}/files[?all=1].
func (h *handlers) listFileTickets(w http.ResponseWriter, r *http.Request) {
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	q := r.URL.Query()
	all := q.Get("all") == "1"
	summary := q.Get("summary") == "1"
	tickets, problems, err := fs.List(all)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	column, lane, reporter := q.Get("column"), q.Get("lane"), q.Get("reporter")
	inbox := q.Get("inbox") == "1"
	var labels []string
	for _, v := range q["label"] {
		for l := range strings.SplitSeq(v, ",") {
			if l = strings.TrimSpace(l); l != "" {
				labels = append(labels, l)
			}
		}
	}
	var staff []string
	if bb, err := fs.Board(); err == nil && bb.Director != nil {
		for _, st := range bb.Director.Staff {
			staff = append(staff, st.Name)
		}
	}
	selected := make([]board.Ticket, 0, len(tickets))
	for _, t := range tickets {
		if column != "" && !strings.EqualFold(t.Column, column) {
			continue
		}
		if lane != "" && t.Lane != lane {
			continue
		}
		if inbox && !t.Waiting() {
			continue
		}
		if !board.ReporterMatches(t.Reporter, reporter, staff...) {
			continue
		}
		missingLabel := false
		for _, want := range labels {
			if !slices.ContainsFunc(t.Labels, func(have string) bool { return strings.EqualFold(have, want) }) {
				missingLabel = true
				break
			}
		}
		if missingLabel {
			continue
		}
		selected = append(selected, t)
	}
	// Load each ticket's database id and active session once for the whole
	// list instead of scanning all board tickets per returned row.
	var metas map[string]fileTicketMeta
	if len(selected) > 0 {
		metas = h.fileTicketMetas(r.Context(), pathID(r))
	}
	out := make([]fileTicketResp, 0, len(selected))
	for _, t := range selected {
		m := metas[t.Slug]
		if summary {
			t = t.Summary()
		}
		out = append(out, fileTicketResp{Slug: t.Slug, ID: m.id, ActiveSessionID: m.active, Ticket: t})
	}
	if problems == nil {
		problems = []board.Problem{}
	}
	writeJSON(w, http.StatusOK, struct {
		Tickets  []fileTicketResp `json:"tickets"`
		Problems []board.Problem  `json:"problems"`
	}{out, problems})
}

// fileSlug reads the ticket slug from the route path and rejects anything that
// is not a valid ticket slug before the store touches the filesystem.
func (h *handlers) fileSlug(w http.ResponseWriter, r *http.Request) (string, bool) {
	sl := r.PathValue("slug")
	if !board.ValidSlug(sl) {
		h.httpError(w, fmt.Errorf("%w: %q", board.ErrInvalidSlug, sl), http.StatusBadRequest)
		return "", false
	}
	return sl, true
}

// InboxItem is a question waiting on the user. A slug is only unique within a
// board, so an item is identified by board and slug together.
type InboxItem struct {
	BoardID      int64     `json:"board_id"`
	ProjectLabel string    `json:"project_label"`
	Slug         string    `json:"slug"`
	Title        string    `json:"title"`
	Column       string    `json:"column"`
	Question     string    `json:"question"`
	Options      []string  `json:"options,omitempty"`
	Recommended  string    `json:"recommended,omitempty"`
	Asked        time.Time `json:"asked"`
}

// openQuestions lists the unanswered questions in one board's files.
func openQuestions(boardID int64, label string, fs *board.Store) ([]InboxItem, error) {
	tickets, _, err := fs.List(false)
	if err != nil {
		return nil, err
	}
	out := []InboxItem{}
	for _, t := range tickets {
		if !t.Waiting() {
			continue
		}
		out = append(out, InboxItem{
			BoardID: boardID, ProjectLabel: label, Slug: t.Slug, Title: t.Title, Column: t.Column,
			Question: t.NeedsUser.Question, Options: t.NeedsUser.Options,
			Recommended: t.NeedsUser.Recommended, Asked: t.NeedsUser.Asked,
		})
	}
	return out, nil
}

// writeInbox sends questions oldest first: those have waited longest.
func writeInbox(w http.ResponseWriter, items []InboxItem) {
	slices.SortStableFunc(items, func(a, b InboxItem) int { return a.Asked.Compare(b.Asked) })
	writeJSON(w, http.StatusOK, items)
}

// boardInbox lists a board's unanswered questions, oldest first:
// GET /api/boards/{id}/inbox.
func (h *handlers) boardInbox(w http.ResponseWriter, r *http.Request) {
	// ListBoards is one query, while GetBoard would add a second; the label
	// needs the whole board list to disambiguate names across boards.
	boards, err := h.store.ListBoards(r.Context())
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	boardID := pathID(r)
	var b *db.Board
	for i := range boards {
		if boards[i].ID == boardID {
			b = &boards[i]
			break
		}
	}
	if b == nil {
		h.httpError(w, fmt.Errorf("board %d: %w", boardID, db.ErrNotFound), http.StatusNotFound)
		return
	}
	fs, code, err := h.openBoardFiles(r.Context(), b)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	out, err := openQuestions(b.ID, projectLabelForBoard(b, boards), fs)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeInbox(w, out)
}

// inbox lists the unanswered questions of every board, oldest first:
// GET /api/inbox. A board whose files can't be read is left out rather than
// hiding everyone else's questions.
func (h *handlers) inbox(w http.ResponseWriter, r *http.Request) {
	boards, err := h.store.ListBoards(r.Context())
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	labels := inboxBoardLabels(boards)
	out := []InboxItem{}
	// Two boards on one directory share its files: list them once.
	seen := map[string]bool{}
	for i := range boards {
		b := &boards[i]
		root := filesync.Root(b)
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true
		fs, code, err := h.openBoardFiles(r.Context(), b)
		if err != nil {
			if code != http.StatusNotFound {
				log.Printf("inbox: board %d: %v", b.ID, err)
			}
			continue
		}
		items, err := openQuestions(b.ID, labels[root], fs)
		if err != nil {
			log.Printf("inbox: board %d: %v", b.ID, err)
			continue
		}
		out = append(out, items...)
	}
	writeInbox(w, out)
}

// ProgressStill is one captioned image or video attachment in a board-wide timeline.
type ProgressStill struct {
	Slug    string    `json:"slug"`
	Title   string    `json:"title"`
	Index   int       `json:"index"`
	Caption string    `json:"caption"`
	Group   string    `json:"group,omitempty"`
	Added   time.Time `json:"added"`
	Width   int       `json:"width,omitempty"`
	Height  int       `json:"height,omitempty"`
	Hash    string    `json:"hash,omitempty"`
	Media   string    `json:"media,omitempty"`    // "video" for mp4/webm, "animated" for animated GIF/WebP; omitted for stills
	NoThumb bool      `json:"no_thumb,omitempty"` // true when no thumbnail can be generated for a tile
}

// boardProgress lists captioned image and video attachments across all of a
// board's tickets (including archived ones) whose file still exists, ordered by
// added time ascending:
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
	store := h.attachments()
	wantCaption := strings.TrimSpace(r.URL.Query().Get("caption"))
	out := []ProgressStill{}
	for _, t := range tickets {
		for i, att := range t.Attachments {
			if !isAllowedMediaExt(att.Path) {
				continue
			}
			capText := strings.TrimSpace(att.Caption)
			if capText == "" {
				continue
			}
			if wantCaption != "" && !strings.EqualFold(capText, wantCaption) {
				continue
			}
			// A still whose file is gone (a removed worktree, a deleted
			// shot) would only show as a broken tile.
			// See REGRESSIONS.md: "Worktree locking, removal, and attachments".
			fi, err := os.Stat(att.Path)
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			var meta inspectedMedia
			if h.thumbs != nil {
				meta = h.thumbs.inspectMedia(att.Path, fi, store)
			}
			var media string
			if attachstore.IsVideo(att.Path) {
				media = "video"
			} else if meta.animated {
				media = "animated"
			}
			out = append(out, ProgressStill{
				Slug:    t.Slug,
				Title:   t.Title,
				Index:   i,
				Caption: capText,
				Group:   att.Group,
				Added:   att.Added,
				Width:   meta.width,
				Height:  meta.height,
				Hash:    meta.token,
				Media:   media,
				NoThumb: meta.noThumb,
			})
		}
	}
	slices.SortStableFunc(out, func(a, b ProgressStill) int { return a.Added.Compare(b.Added) })
	writeJSON(w, http.StatusOK, out)
}

// fileTicketMeta is a file ticket's database number and active session id.
type fileTicketMeta struct {
	id     int64
	active *int64
}

// fileTicketMetas loads the database ids and active session ids of every
// ticket on a board in one pass, for listFileTickets. It avoids a full
// board-ticket scan (and progress decoration) per listed ticket.
func (h *handlers) fileTicketMetas(ctx context.Context, boardID int64) map[string]fileTicketMeta {
	out := map[string]fileTicketMeta{}
	active, err := h.store.ListTickets(ctx, boardID)
	if err != nil {
		active = nil
	}
	archived, err := h.store.ListArchivedTickets(ctx, boardID)
	if err != nil {
		archived = nil
	}
	sessions, err := h.store.ListSessionsByBoard(ctx, boardID)
	if err != nil {
		sessions = nil
	}
	// Index only live sessions: a historical stopped/error row must never
	// overwrite or hide an active session for the same ticket.
	byTicket := h.activeSessionsByTicket(sessions)
	add := func(ts []db.Ticket) {
		for i := range ts {
			if _, seen := out[ts[i].Slug]; seen {
				continue
			}
			var activeID *int64
			if sess := byTicket[ts[i].ID]; sess != nil {
				id := sess.ID
				activeID = &id
			}
			out[ts[i].Slug] = fileTicketMeta{id: ts[i].ID, active: activeID}
		}
	}
	add(active)
	add(archived)
	return out
}

// activeSessionsByTicket indexes only sessions whose agent has not exited.
// The schema currently keeps one session per ticket, but selection stays
// defensive for imported or legacy rows: an exited row must never replace a
// live one with the same ticket id.
func (h *handlers) activeSessionsByTicket(sessions []db.Session) map[int64]*db.Session {
	byTicket := make(map[int64]*db.Session, len(sessions))
	for i := range sessions {
		if !h.sessionNotExited(&sessions[i]) {
			continue
		}
		byTicket[sessions[i].TicketID] = &sessions[i]
	}
	return byTicket
}

// AttachmentInfo reports server-observed state for one entry of
// Ticket.Attachments, indexed by position. Response-only: never persisted in
// .board/tickets/*.json.
type AttachmentInfo struct {
	Exists bool  `json:"exists"`
	Size   int64 `json:"size,omitempty"`
}

// AttachReceipt confirms what attach or attach/upload stored on the server.
// Response-only: never persisted in .board/tickets/*.json.
type AttachReceipt struct {
	Index int    `json:"index"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
}

type fileTicketResp struct {
	Slug            string `json:"slug"`
	ID              int64  `json:"id,omitempty"`
	ActiveSessionID *int64 `json:"active_session_id,omitempty"`
	// DirectorNotified is set by the answer and dismiss routes for the user:
	// false means it was saved but no director will be told.
	DirectorNotified *bool `json:"director_notified,omitempty"`
	// AttachmentStatus reports whether each attachment exists on the server and
	// its byte size (response-only, never persisted in the ticket file).
	AttachmentStatus []AttachmentInfo `json:"attachment_status,omitempty"`
	// Attached is set by attach and attach/upload to confirm what the server
	// stored (response-only, never persisted in the ticket file).
	Attached *AttachReceipt `json:"attached,omitempty"`
	board.Ticket
}

func attachmentStatuses(atts []board.Attachment) []AttachmentInfo {
	if len(atts) == 0 {
		return nil
	}
	out := make([]AttachmentInfo, len(atts))
	for i, a := range atts {
		if fi, err := os.Stat(a.Path); err == nil && fi.Mode().IsRegular() {
			out[i] = AttachmentInfo{Exists: true, Size: fi.Size()}
		}
	}
	return out
}

func decorateAttachReceipt(kept string, size int64) func(*fileTicketResp) {
	return func(resp *fileTicketResp) {
		if idx := slices.IndexFunc(resp.Attachments, func(a board.Attachment) bool { return a.Path == kept }); idx >= 0 {
			resp.Attached = &AttachReceipt{Index: idx, Path: kept, Size: size}
		}
		resp.AttachmentStatus = attachmentStatuses(resp.Attachments)
	}
}

// getFileTicket returns a ticket's .board/ file data (attachments, notes,
// needs_user, history): GET /api/boards/{id}/files/{slug}.
func (h *handlers) getFileTicket(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	t, err := fs.Get(slug)
	switch {
	case errors.Is(err, board.ErrInvalidSlug):
		h.httpError(w, err, http.StatusBadRequest)
		return
	case errors.Is(err, board.ErrNotFound):
		h.httpError(w, err, http.StatusNotFound)
		return
	case err != nil:
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	id, active := h.fileTicketMeta(r.Context(), pathID(r), t.Slug)
	writeJSON(w, http.StatusOK, fileTicketResp{
		Slug:             t.Slug,
		ID:               id,
		ActiveSessionID:  active,
		AttachmentStatus: attachmentStatuses(t.Attachments),
		Ticket:           t,
	})
}

func isAllowedMediaExt(path string) bool { return attachstore.IsMedia(path) }

func videoContentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	default:
		return ""
	}
}

// attachments is the durable store attached stills are copied into.
func (h *handlers) attachments() attachstore.Store {
	if h.config == nil {
		return attachstore.Store{}
	}
	return attachstore.New(h.config.DataDir)
}

// rescueAttachments copies every attachment of b's tickets that points inside
// dir into the attachment store before dir is deleted. It never blocks the
// removal: failures are logged.
// See REGRESSIONS.md: "Worktree locking, removal, and attachments".
func (h *handlers) rescueAttachments(b *db.Board, dir string) {
	if b == nil {
		return
	}
	h.attachments().RescueBoard(b, dir)
}

// savedAttachments lists the files in dir that removing it would not lose.
func (h *handlers) savedAttachments(b *db.Board, dir string, pending bool) []string {
	if b == nil {
		return nil
	}
	return h.attachments().Saved(b, dir, pending)
}

// fileAttachReq points a ticket at a file.
type fileAttachReq struct {
	Path    string `json:"path"`
	Kind    string `json:"kind,omitempty"`
	Caption string `json:"caption,omitempty"`
	Group   string `json:"group,omitempty"`
	As      string `json:"as"`
}

// attachFile points a ticket at a file, copying an image into the durable
// attachment store first so it outlives the worktree it was made in:
// POST /api/boards/{id}/files/{slug}/attach {"path": "/abs/shot.png", "caption": "...", "as": "worker"}.
// The path must lie in the board's repo, a worktree, or the attachment store:
// the server never copies in a file from elsewhere on the host for a caller to
// read back.
func (h *handlers) attachFile(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	req, err := decodeBody[fileAttachReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	path := strings.TrimSpace(req.Path)
	if path == "" || !filepath.IsAbs(path) {
		h.httpError(w, errors.New("path must be an absolute path"), 400)
		return
	}
	path = filepath.Clean(path)
	b, err := h.store.GetBoard(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	st := h.attachments()
	roots := h.attachableRoots(b, st)
	f, fi, err := openAllowedAttachment(roots, path)
	if err != nil {
		switch {
		case errors.Is(err, errOutsideAllowed):
			h.httpError(w, fmt.Errorf("%s is outside the allowed folders (%s)", path, strings.Join(roots, ", ")), http.StatusForbidden)
		case errors.Is(err, os.ErrNotExist):
			h.httpError(w, fmt.Errorf("%s is not a file", path), http.StatusBadRequest)
		case errors.Is(err, errNotRegularFile):
			h.httpError(w, fmt.Errorf("%s is not a regular file", path), http.StatusBadRequest)
		default:
			h.httpError(w, fmt.Errorf("open %s: %w", path, err), http.StatusForbidden)
		}
		return
	}
	defer func() { _ = f.Close() }()
	isVideo := attachstore.IsVideo(path)
	if isVideo && fi.Size() > attachstore.MaxBytes {
		h.httpError(w, fmt.Errorf("attachment too large: %s is %d bytes (limit %d bytes / %d MiB)", path, fi.Size(), attachstore.MaxBytes, attachstore.MaxBytes>>20), http.StatusRequestEntityTooLarge)
		return
	}
	kept, err := st.KeepFile(strconv.FormatInt(b.ID, 10), slug, path, f)
	if err != nil {
		h.httpError(w, fmt.Errorf("keep %s: %w", path, err), 500)
		return
	}
	if isVideo && st.Dir != "" && kept == path && !st.Contains(path) {
		// File grew past MaxBytes while copying.
		h.httpError(w, fmt.Errorf("attachment too large (limit %d bytes / %d MiB)", attachstore.MaxBytes, attachstore.MaxBytes>>20), http.StatusRequestEntityTooLarge)
		return
	}
	storedSize := fi.Size()
	if sfi, serr := os.Stat(kept); serr == nil {
		storedSize = sfi.Size()
	}
	a := board.Attachment{Path: kept, Kind: req.Kind, Caption: req.Caption, Group: req.Group}
	if kept != path {
		a.Source = path
	}
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		return fs.Attach(slug, a, requestActor(r, req.As))
	}, decorateAttachReceipt(kept, storedSize))
}

const maxAttachSourceLen = 4096

// attachFileUpload stores image bytes uploaded directly by the caller into the
// durable attachment store and attaches the stored copy to the ticket:
// POST /api/boards/{id}/files/{slug}/attach/upload?name=shot.png&source=...&caption=...
// This lets sandboxed workers attach screenshots from their private /tmp or
// agent scratch folders (which the host server cannot see) without the server
// ever opening a client-supplied path.
func (h *handlers) attachFileUpload(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	if sid := strings.TrimSpace(r.Header.Get(SessionIDHeader)); sid != "" && !h.sessionOwnsTicket(r.Context(), sid, pathID(r), slug) {
		h.httpError(w, errors.New("a worker session can only upload attachments to its own ticket"), http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	name := strings.TrimSpace(q.Get("name"))
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		h.httpError(w, fmt.Errorf("%w: %q", attachstore.ErrInvalidName, name), http.StatusBadRequest)
		return
	}
	if !attachstore.IsMedia(name) {
		h.httpError(w, fmt.Errorf("%w: %q", attachstore.ErrNotImage, name), http.StatusBadRequest)
		return
	}
	source := strings.TrimSpace(q.Get("source"))
	if len(source) > maxAttachSourceLen {
		h.httpError(w, errors.New("source path is too long"), http.StatusBadRequest)
		return
	}
	b, err := h.store.GetBoard(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	st := h.attachments()
	if st.Dir == "" {
		h.httpError(w, errors.New("attachment store is not configured"), http.StatusInternalServerError)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, attachstore.MaxBytes)
	kept, err := st.KeepReader(strconv.FormatInt(b.ID, 10), slug, name, r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case errors.As(err, &maxErr), errors.Is(err, attachstore.ErrTooLarge):
			h.httpError(w, fmt.Errorf("attachment too large (limit %d bytes / %d MiB)", attachstore.MaxBytes, attachstore.MaxBytes>>20), http.StatusRequestEntityTooLarge)
		case errors.Is(err, attachstore.ErrEmpty), errors.Is(err, attachstore.ErrNotImage), errors.Is(err, attachstore.ErrInvalidName):
			h.httpError(w, err, http.StatusBadRequest)
		default:
			h.httpError(w, fmt.Errorf("keep %s: %w", name, err), http.StatusInternalServerError)
		}
		return
	}
	var storedSize int64
	if sfi, serr := os.Stat(kept); serr == nil {
		storedSize = sfi.Size()
	}
	a := board.Attachment{
		Path:    kept,
		Source:  source,
		Kind:    q.Get("kind"),
		Caption: q.Get("caption"),
		Group:   q.Get("group"),
	}
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		return fs.Attach(slug, a, requestActor(r, q.Get("as")))
	}, decorateAttachReceipt(kept, storedSize))
}

var (
	errOutsideAllowed = errors.New("outside allowed folders")
	errNotRegularFile = errors.New("not a regular file")
)

// attachableRoots returns the deduplicated absolute directories attachFile may
// read from for board b.
func (h *handlers) attachableRoots(b *db.Board, st attachstore.Store) []string {
	candidates := []string{b.RepoPath, b.WorktreeRoot}
	if h.config != nil {
		candidates = append(candidates, h.config.WorktreesDir())
	}
	if st.Dir != "" {
		candidates = append(candidates, st.Dir)
	}
	seen := make(map[string]bool, len(candidates))
	roots := make([]string, 0, len(candidates))
	for _, root := range candidates {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		root = filepath.Clean(root)
		if seen[root] {
			continue
		}
		seen[root] = true
		roots = append(roots, root)
	}
	return roots
}

// openAllowedAttachment opens path strictly beneath one of roots via
// os.OpenRoot so symlink resolution, containment verification, and opening
// happen without a check-then-open gap. It rejects secret locations, escaping
// symlinks, and non-regular files (without blocking on FIFOs).
func openAllowedAttachment(roots []string, path string) (*os.File, os.FileInfo, error) {
	if attachstore.IsSecretPath(path) {
		return nil, nil, errOutsideAllowed
	}
	cleanPath := filepath.Clean(path)
	lexicallyMatched := false
	for _, root := range roots {
		rel, matchedRoot, ok := matchAttachRoot(root, cleanPath)
		if !ok {
			continue
		}
		lexicallyMatched = true
		if rel == "." {
			return nil, nil, errNotRegularFile
		}
		rootFS, err := os.OpenRoot(matchedRoot)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, nil, err
		}
		f, err := rootFS.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		_ = rootFS.Close()
		if err != nil {
			if strings.Contains(err.Error(), "escapes from parent") {
				return nil, nil, errOutsideAllowed
			}
			if errors.Is(err, os.ErrNotExist) {
				if isEscapingSymlink(matchedRoot, rel) {
					return nil, nil, errOutsideAllowed
				}
				return nil, nil, os.ErrNotExist
			}
			return nil, nil, err
		}
		fi, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, nil, err
		}
		if !fi.Mode().IsRegular() {
			_ = f.Close()
			return nil, nil, errNotRegularFile
		}
		if resolved, err := filepath.EvalSymlinks(filepath.Join(matchedRoot, rel)); err == nil && attachstore.IsSecretPath(resolved) {
			_ = f.Close()
			return nil, nil, errOutsideAllowed
		}
		return f, fi, nil
	}
	if lexicallyMatched {
		return nil, nil, os.ErrNotExist
	}
	return nil, nil, errOutsideAllowed
}

func matchAttachRoot(root, cleanPath string) (rel, matchedRoot string, ok bool) {
	if r, err := filepath.Rel(root, cleanPath); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return r, root, true
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", false
	}
	if r, err := filepath.Rel(resolvedRoot, cleanPath); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return r, resolvedRoot, true
	}
	return "", "", false
}

func isEscapingSymlink(root, rel string) bool {
	full := filepath.Join(root, rel)
	fi, err := os.Lstat(full)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return false
	}
	target, err := os.Readlink(full)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(full), target)
	}
	return !attachstore.Within(root, target)
}

// fileDetachReq names the attachment detachFile removes.
type fileDetachReq struct {
	Index *int   `json:"index"`
	As    string `json:"as"`
}

// detachFile removes a ticket's attachment by index, leaving the file:
// POST /api/boards/{id}/files/{slug}/detach {"index": 0, "as": "director"}.
func (h *handlers) detachFile(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	req, err := decodeBody[fileDetachReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.Index == nil {
		h.httpError(w, errors.New("index is required"), 400)
		return
	}
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		return fs.Detach(slug, *req.Index, requestActor(r, req.As))
	})
}

// deleteFileAttachment removes a ticket's attachment n and, when it is a copy
// in this board's own attachment store that nothing else on the board names,
// deletes that file too: DELETE /api/boards/{id}/files/{slug}/attachments/{n}[?as=...].
// A file anywhere else (the repo, a worktree, the original "source") is left
// alone. The actor is ?as=, else X-Kanban-Actor, else worker/user, as for
// attach and detach, which share its permissions.
func (h *handlers) deleteFileAttachment(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 {
		h.httpError(w, fmt.Errorf("attachment index must be a number from 0: %q", r.PathValue("n")), http.StatusBadRequest)
		return
	}
	actor := requestActor(r, r.URL.Query().Get("as"))
	boardKey := strconv.FormatInt(pathID(r), 10)
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		t, att, err := fs.DetachAttachment(slug, n, actor)
		if errors.Is(err, board.ErrNoAttachment) {
			return t, fmt.Errorf("%w: %w", board.ErrNotFound, err)
		}
		if err != nil {
			return t, err
		}
		// The entry is gone either way; a file left behind is only clutter.
		if _, err := h.attachments().Delete(fs, boardKey, att.Path); err != nil {
			log.Printf("board %s: %s: delete attachment file %s: %v", boardKey, slug, att.Path, err)
		}
		return t, nil
	})
}

// getFileAttachment serves attachment n's bytes for a ticket:
// GET /api/boards/{id}/files/{slug}/attachments/{n}.
// Only regular files with an image or video (mp4, webm) extension may be served.
func (h *handlers) getFileAttachment(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	fs, code, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	t, err := fs.Get(slug)
	switch {
	case errors.Is(err, board.ErrInvalidSlug):
		h.httpError(w, err, http.StatusBadRequest)
		return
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
	h.serveMediaFile(w, r, att.Path)
}

func (h *handlers) serveMediaFile(w http.ResponseWriter, r *http.Request, path string) {
	if !isAllowedMediaExt(path) {
		h.httpError(w, errors.New("only image or video (mp4, webm) attachments may be served"), http.StatusForbidden)
		return
	}
	bucket, ok := parseThumbWidth(r.URL.Query().Get("w"))
	if !ok {
		h.httpError(w, errors.New("width must be a positive integer"), http.StatusBadRequest)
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
	cacheControl := shortCacheControl
	if v := r.URL.Query().Get("v"); v != "" && h.thumbs != nil {
		if _, _, token := h.thumbs.inspect(path, info, h.attachments()); token != "" && v == token {
			cacheControl = immutableCacheControl
		}
	}
	isVideo := attachstore.IsVideo(path)
	if !isVideo && bucket > 0 && h.thumbs != nil {
		status := h.thumbs.serve(w, r, path, info, bucket, info.Size(), cacheControl)
		if status == thumbServed {
			return
		}
		// Never cache a ?w= fallback to the original immutably.
		cacheControl = shortCacheControl
		if r.URL.Query().Get("thumb") == "1" && status == thumbFallbackFailed && info.Size() > maxInlineThumbFallbackBytes {
			w.Header().Set("Cache-Control", shortCacheControl)
			h.httpError(w, errors.New("thumbnail unavailable"), http.StatusUnprocessableEntity)
			return
		}
	}
	if isVideo {
		if ct := videoContentType(path); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
	}
	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}

type fileEditReq struct {
	Text string `json:"text"`
	// As names who is writing; the UI leaves it empty for the user.
	As      string   `json:"as"`
	On      string   `json:"on,omitempty"`
	X       *float64 `json:"x,omitempty"`
	Y       *float64 `json:"y,omitempty"`
	Options []string `json:"options,omitempty"`
}

// fileTicketReq is a new ticket, for createFileTicket.
type fileTicketReq struct {
	Title  string   `json:"title"`
	Column string   `json:"column,omitempty"`
	Lane   string   `json:"lane,omitempty"`
	Body   string   `json:"body,omitempty"`
	Parent string   `json:"parent,omitempty"`
	Labels []string `json:"labels,omitempty"`
	// Difficulty is the estimate: S, M or L.
	Difficulty string `json:"difficulty,omitempty"`
	As         string `json:"as"`
}

// fileLabelsReq replaces a ticket's labels.
type fileLabelsReq struct {
	Labels []string `json:"labels"`
	As     string   `json:"as"`
}

// fileMoveReq is where moveFileTicket puts a ticket.
type fileMoveReq struct {
	Column string `json:"column"`
	Before string `json:"before,omitempty"`
	As     string `json:"as"`
}

// fileTicketEditReq changes selected fields of an existing ticket.
type fileTicketEditReq struct {
	Title      *string `json:"title,omitempty"`
	Body       *string `json:"body,omitempty"`
	Lane       *string `json:"lane,omitempty"`
	Difficulty *string `json:"difficulty,omitempty"`
	As         string  `json:"as"`
}

// answerQuestion settles a ticket's open question:
// POST /api/boards/{id}/files/{slug}/answer {"text": "..."}.
func (h *handlers) answerQuestion(w http.ResponseWriter, r *http.Request) {
	var notified *bool
	h.editFile(w, r, func(fs *board.Store, slug string, req fileEditReq) (board.Ticket, error) {
		t, err := fs.Answer(slug, req.Text, req.As)
		if err != nil {
			return t, err
		}
		if h.director != nil && !strings.EqualFold(strings.TrimSpace(req.As), director.Actor) && t.NeedsUser != nil {
			sent := h.director.NotifyAnswer(r.Context(), pathID(r), t.Slug, t.NeedsUser.Answer, t.NeedsUser.Question)
			notified = &sent
		}
		return t, nil
	}, func(resp *fileTicketResp) { resp.DirectorNotified = notified })
}

// fileCloseReq closes a question without answering it. Reason is optional.
type fileCloseReq struct {
	Reason string `json:"reason,omitempty"`
	As     string `json:"as,omitempty"`
}

// dismissQuestion is the user closing a question that needs no answer:
// POST /api/boards/{id}/files/{slug}/dismiss {"reason": "..."}. Agents are
// refused; they withdraw instead, so the history never shows their doing as the
// user's. It only touches the ticket's question, never an agent's permission
// prompt.
func (h *handlers) dismissQuestion(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	req, err := decodeBody[fileCloseReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	actor := requestActor(r, req.As)
	if r.Header.Get(SessionIDHeader) != "" || r.Header.Get(ActorHeader) != "" || board.IsAgentActor(actor) {
		h.httpError(w, errors.New("only the user can dismiss a question; agents use `kanban files ask <slug> --withdraw`"), http.StatusForbidden)
		return
	}
	var notified *bool
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		t, q, err := fs.Dismiss(slug, req.Reason, actor)
		if err == nil && h.director != nil {
			sent := h.director.NotifyDismissed(r.Context(), pathID(r), t.Slug, req.Reason, q.Question)
			notified = &sent
		}
		return t, err
	}, func(resp *fileTicketResp) { resp.DirectorNotified = notified })
}

// withdrawQuestion takes back a question that was settled some other way:
// POST /api/boards/{id}/files/{slug}/withdraw {"reason": "...", "as": "director"}.
// A worker session may only do so on its own ticket, and is recorded as worker.
func (h *handlers) withdrawQuestion(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	req, err := decodeBody[fileCloseReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	actor := requestActor(r, req.As)
	if sid := r.Header.Get(SessionIDHeader); sid != "" {
		if !h.sessionOwnsTicket(r.Context(), sid, pathID(r), slug) {
			h.httpError(w, errors.New("a worker can only withdraw its own ticket's question"), http.StatusForbidden)
			return
		}
		actor = "worker"
	}
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		t, _, err := fs.Withdraw(slug, req.Reason, actor)
		return t, err
	})
}

// sessionOwnsTicket reports whether the session sid works on that board's ticket.
func (h *handlers) sessionOwnsTicket(ctx context.Context, sid string, boardID int64, slug string) bool {
	id, err := strconv.ParseInt(strings.TrimSpace(sid), 10, 64)
	if err != nil {
		return false
	}
	sess, err := h.store.GetSession(ctx, id)
	if err != nil || sess == nil {
		return false
	}
	t, err := h.store.GetTicket(ctx, sess.TicketID)
	return err == nil && t != nil && t.BoardID == boardID && t.Slug == slug
}

// askFileQuestion puts a question to the user on a ticket:
// POST /api/boards/{id}/files/{slug}/ask {"text": "...", "options": ["..."], "as": "director"}.
func (h *handlers) askFileQuestion(w http.ResponseWriter, r *http.Request) {
	h.editFile(w, r, func(fs *board.Store, slug string, req fileEditReq) (board.Ticket, error) {
		return fs.Ask(slug, req.Text, req.Options, req.As)
	})
}

// createFileTicket adds a ticket to a board's files:
// POST /api/boards/{id}/files {"title": "...", "column": "...", "lane": "...", "body": "...", "parent": "...", "labels": [...], "difficulty": "M", "as": "director"}.
func (h *handlers) createFileTicket(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[fileTicketReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		h.httpError(w, errors.New("title is required"), 400)
		return
	}
	h.writeFile(w, r, http.StatusCreated, func(fs *board.Store) (board.Ticket, error) {
		return fs.Create(board.Ticket{
			Title: strings.TrimSpace(req.Title), Column: req.Column, Lane: req.Lane,
			Body: req.Body, Labels: req.Labels, Parent: req.Parent, Difficulty: req.Difficulty,
		}, requestActor(r, req.As))
	})
}

// moveFileTicket moves a ticket to a column, at its bottom or above another:
// POST /api/boards/{id}/files/{slug}/move {"column": "...", "before": "...", "as": "director"}.
func (h *handlers) moveFileTicket(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	req, err := decodeBody[fileMoveReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if strings.TrimSpace(req.Column) == "" {
		h.httpError(w, errors.New("column is required"), 400)
		return
	}
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		return fs.Move(slug, req.Column, req.Before, requestActor(r, req.As))
	})
}

// editFileTicket corrects an existing ticket's title, body, lane or difficulty
// in place; workers are refused:
// POST /api/boards/{id}/files/{slug}/edit {"title": "...", "body": "...", "lane": "...", "difficulty": "M", "as": "director"}.
func (h *handlers) editFileTicket(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		h.httpError(w, board.ErrEditForbidden, http.StatusForbidden)
		return
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get(ActorHeader)), "worker") {
		h.httpError(w, board.ErrEditForbidden, http.StatusForbidden)
		return
	}
	req, err := decodeBody[fileTicketEditReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.Title == nil && req.Body == nil && req.Lane == nil && req.Difficulty == nil {
		h.httpError(w, errors.New("nothing to edit"), 400)
		return
	}
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		return fs.Edit(slug, board.TicketEdit{
			Title:      req.Title,
			Body:       req.Body,
			Lane:       req.Lane,
			Difficulty: req.Difficulty,
		}, requestActor(r, req.As))
	})
}

// setFileLabels replaces a ticket's labels:
// POST /api/boards/{id}/files/{slug}/labels {"labels": ["bug"], "as": "user"}.
func (h *handlers) setFileLabels(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	req, err := decodeBody[fileLabelsReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		return fs.SetLabels(slug, req.Labels, requestActor(r, req.As))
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
		n := board.Note{
			Author: req.As,
			Text:   req.Text,
			On:     on,
			X:      req.X,
			Y:      req.Y,
		}
		actor := strings.TrimSpace(r.Header.Get(ActorHeader))
		if board.IsDirectorReview(n) && r.Header.Get(SessionIDHeader) == "" && (actor == "" || actor == n.Author) {
			n.ReviewedSHA = h.reviewTip(r.Context(), pathID(r), slug)
		}
		return fs.AddNote(slug, n)
	})
}

// editFile makes an edit that takes a text, such as a note or an answer.
func (h *handlers) editFile(w http.ResponseWriter, r *http.Request, edit func(*board.Store, string, fileEditReq) (board.Ticket, error), decorate ...func(*fileTicketResp)) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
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
	req.As = requestActor(r, req.As)
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		return edit(fs, slug, req)
	}, decorate...)
}

// writeFile runs a write on the board's files, wakes the syncer and returns
// the ticket with code.
func (h *handlers) writeFile(w http.ResponseWriter, r *http.Request, code int, write func(*board.Store) (board.Ticket, error), decorate ...func(*fileTicketResp)) {
	fs, status, err := h.boardFiles(r)
	if err != nil {
		h.httpError(w, err, status)
		return
	}
	t, err := write(fs)
	switch {
	case errors.Is(err, board.ErrInvalidSlug):
		h.httpError(w, err, http.StatusBadRequest)
		return
	case errors.Is(err, board.ErrNotFound):
		h.httpError(w, err, 404)
		return
	case errors.Is(err, board.ErrUntriaged), errors.Is(err, board.ErrEditForbidden):
		h.httpError(w, err, http.StatusForbidden)
		return
	case err != nil:
		h.httpError(w, err, 400)
		return
	}
	h.invalidateInsights()
	if h.kick != nil {
		h.kick(pathID(r))
	}
	id, active := h.fileTicketMeta(r.Context(), pathID(r), t.Slug)
	resp := fileTicketResp{Slug: t.Slug, ID: id, ActiveSessionID: active, Ticket: t}
	for _, d := range decorate {
		d(&resp)
	}
	writeJSON(w, code, resp)
}
