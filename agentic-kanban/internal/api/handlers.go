package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/errreport"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	gh "github.com/jmelahman/kanban/internal/github"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/push"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/slug"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/tasks"
)

type handlers struct {
	insightsCache insightsCache
	// budget holds the director's budget checks and what they allow
	// together, so two requests at once can't both pass a limit.
	budget sync.Mutex
	// deployMu serializes server self-deploy and rollback operations.
	deployMu sync.Mutex
	// activityMu serializes activity reports with deferred finish checks, so a
	// new working hook and a settle watcher can't interleave.
	activityMu sync.Mutex
	// deferredMu guards deferredFinishes, pending finishes for workers
	// whose screens still show activity.
	deferredMu       sync.Mutex
	deferredFinishes map[int64]*deferredFinish
	// usageMu guards the cached Claude and OpenCode screen-derived usage files.
	usageMu sync.Mutex
	// reviewMu guards autoReviews, per-session auto-review rounds and the
	// reviewer run in flight. Lock order: activityMu before reviewMu.
	reviewMu    sync.Mutex
	autoReviews map[int64]*autoReviewState

	store       *db.Store
	sessions    *session.Manager
	hooks       *hooks.Runner
	config      *config.Config
	tasks       *tasks.Runner
	bus         *EventBus
	build       BuildInfo
	reporter    *errreport.Reporter
	push        *push.Service
	jobs        *jobs.Queue
	director    *director.Director
	triage      systemone.Asker
	deployCfg   *DeployConfig
	feed        *activity.Feed
	kick        func(boardID int64)
	sync        func(ctx context.Context, boardID int64) error
	forgetBoard func(ctx context.Context, boardID int64) error
	reboard     func(ctx context.Context, board *db.Board) error
	syncer      *filesync.Syncer
}

func (h *handlers) health(w http.ResponseWriter, r *http.Request) {
	if err := h.store.DB().PingContext(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"db": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Boards

type createBoardReq struct {
	Name           string `json:"name"`
	RepoPath       string `json:"repo_path"`
	MountPath      string `json:"mount_path"`
	ProjectDir     string `json:"project_dir"`
	WorktreeRoot   string `json:"worktree_root"`
	BaseBranch     string `json:"base_branch"`
	BranchPrefix   string `json:"branch_prefix"`
	GitAuthorName  string `json:"git_author_name"`
	GitAuthorEmail string `json:"git_author_email"`
}

func (h *handlers) listBoards(w http.ResponseWriter, r *http.Request) {
	boards, err := h.store.ListBoards(r.Context())
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	for i := range boards {
		h.decorateBoard(&boards[i])
	}
	writeJSON(w, 200, boards)
}

// boardStaffNames returns the names of the board's configured director.staff
// agents from its .board/board.json, or an empty list when it has none (or
// keeps no board files).
func boardStaffNames(b *db.Board) []string {
	names := []string{}
	root := filesync.Root(b)
	if root == "" {
		return names
	}
	fs, err := board.Open(root)
	if err != nil {
		return names
	}
	fb, err := fs.Board()
	if err != nil || fb.Director == nil {
		return names
	}
	for _, staff := range fb.Director.Staff {
		names = append(names, staff.Name)
	}
	return names
}

func (h *handlers) decorateBoard(b *db.Board) *db.Board {
	b.Staff = boardStaffNames(b)
	return b
}

func (h *handlers) createBoard(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[createBoardReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.RepoPath = strings.TrimSpace(req.RepoPath)
	req.MountPath = strings.TrimSpace(req.MountPath)
	if req.Name == "" {
		h.httpError(w, errors.New("name required"), 400)
		return
	}
	if req.RepoPath == "" && req.MountPath == "" {
		h.httpError(w, errors.New("at least one of repo_path or mount_path required"), 400)
		return
	}
	projectDir, err := session.ValidateProjectDir(req.ProjectDir, req.RepoPath, req.MountPath)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.BaseBranch == "" && req.RepoPath != "" {
		if b, err := git.DefaultBranch(req.RepoPath); err == nil {
			req.BaseBranch = strings.TrimSpace(b)
		}
	}
	if req.BaseBranch == "" {
		req.BaseBranch = "main"
	}
	if req.WorktreeRoot == "" && req.RepoPath != "" {
		req.WorktreeRoot = filepath.Join(h.config.WorktreesDir(), slug.Make(req.Name, "x"))
	}
	board := &db.Board{
		Name:           req.Name,
		Slug:           slug.Make(req.Name, "x"),
		RepoPath:       req.RepoPath,
		MountPath:      req.MountPath,
		ProjectDir:     projectDir,
		WorktreeRoot:   req.WorktreeRoot,
		BaseBranch:     req.BaseBranch,
		BranchPrefix:   strings.TrimSpace(req.BranchPrefix),
		GitAuthorName:  strings.TrimSpace(req.GitAuthorName),
		GitAuthorEmail: strings.TrimSpace(req.GitAuthorEmail),
	}
	if err := h.store.CreateBoard(r.Context(), board); err != nil {
		if db.IsUniqueViolation(err) {
			h.httpError(w, fmt.Errorf("a board named %q already exists", req.Name), http.StatusConflict)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	h.insightsCache.invalidate()
	writeJSON(w, 201, h.decorateBoard(board))
}

type updateBoardReq struct {
	Name           *string `json:"name"`
	RepoPath       *string `json:"repo_path"`
	MountPath      *string `json:"mount_path"`
	ProjectDir     *string `json:"project_dir"`
	WorktreeRoot   *string `json:"worktree_root"`
	BaseBranch     *string `json:"base_branch"`
	BranchPrefix   *string `json:"branch_prefix"`
	GitAuthorName  *string `json:"git_author_name"`
	GitAuthorEmail *string `json:"git_author_email"`
}

func (h *handlers) updateBoard(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	board, err := h.store.GetBoard(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	oldRoot := filesync.Root(board)
	req, err := decodeBody[updateBoardReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			h.httpError(w, errors.New("name cannot be empty"), 400)
			return
		}
		board.Name = name
	}
	if req.RepoPath != nil {
		board.RepoPath = strings.TrimSpace(*req.RepoPath)
	}
	if req.MountPath != nil {
		board.MountPath = strings.TrimSpace(*req.MountPath)
	}
	if board.RepoPath == "" && board.MountPath == "" {
		h.httpError(w, errors.New("at least one of repo_path or mount_path required"), 400)
		return
	}
	if req.ProjectDir != nil {
		board.ProjectDir = strings.TrimSpace(*req.ProjectDir)
	}
	// Re-validate on every update, not just when project_dir itself changes:
	// setting mount_path on a board that already has a project_dir is the
	// same invalid pair arrived at from the other side.
	projectDir, err := session.ValidateProjectDir(board.ProjectDir, board.RepoPath, board.MountPath)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	board.ProjectDir = projectDir
	if req.WorktreeRoot != nil {
		board.WorktreeRoot = strings.TrimSpace(*req.WorktreeRoot)
	}
	if req.BaseBranch != nil {
		base := strings.TrimSpace(*req.BaseBranch)
		if base == "" {
			h.httpError(w, errors.New("base_branch cannot be empty"), 400)
			return
		}
		board.BaseBranch = base
	}
	if req.BranchPrefix != nil {
		board.BranchPrefix = strings.TrimSpace(*req.BranchPrefix)
	}
	if req.GitAuthorName != nil {
		board.GitAuthorName = strings.TrimSpace(*req.GitAuthorName)
	}
	if req.GitAuthorEmail != nil {
		board.GitAuthorEmail = strings.TrimSpace(*req.GitAuthorEmail)
	}
	if err := h.store.UpdateBoard(r.Context(), board); err != nil {
		h.httpError(w, err, 500)
		return
	}
	if filesync.Root(board) != oldRoot && h.reboard != nil {
		if err := h.reboard(r.Context(), board); err != nil {
			log.Printf("update board %d: reboard: %v", id, err)
		}
	}
	h.insightsCache.invalidate()
	writeJSON(w, 200, h.decorateBoard(board))
}

type moveBoardReq struct {
	Position int `json:"position"`
}

func (h *handlers) moveBoard(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[moveBoardReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if err := h.store.MoveBoard(r.Context(), id, req.Position); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, err, 404)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) deleteBoard(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	board, err := h.store.GetBoard(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	// Stop the watcher and wait for any in-flight sync before the DB row
	// disappears, so a queued sync can't hit FK errors against a deleted
	// board. Re-adopt the root if a later step fails.
	if h.forgetBoard != nil {
		if err := h.forgetBoard(r.Context(), id); err != nil {
			log.Printf("delete board %d: forget in filesync: %v", id, err)
		}
	}
	readopt := func() {
		if h.reboard != nil {
			if err := h.reboard(r.Context(), board); err != nil {
				log.Printf("delete board %d: re-adopt after failed delete: %v", id, err)
			}
		}
	}
	sessions, err := h.store.ListSessionsByBoard(r.Context(), id)
	if err != nil {
		readopt()
		h.httpError(w, err, 500)
		return
	}
	for _, sess := range sessions {
		h.cancelDeferredFinishForStop(sess.ID)
		if err := h.sessions.Destroy(r.Context(), sess.ID); err != nil {
			log.Printf("delete board %d: destroy session %d: %v", id, sess.ID, err)
		}
	}
	if err := h.store.DeleteBoard(r.Context(), id); err != nil {
		readopt()
		h.httpError(w, err, 500)
		return
	}
	h.insightsCache.invalidate()
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) getBoard(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	board, err := h.store.GetBoard(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	writeJSON(w, 200, h.decorateBoard(board))
}

// Board env vars — write-only secrets injected into session containers at
// launch. Responses carry key names only; values never leave the server.

// envKeyRe matches POSIX-style environment variable names.
var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedEnvPrefix guards the system-injected KANBAN_* variables
// (KANBAN_SESSION_ID, KANBAN_API_URL) from being shadowed by board vars.
const reservedEnvPrefix = "KANBAN_"

type boardEnvResp struct {
	Keys []string `json:"keys"`
}

type patchBoardEnvReq struct {
	Set   map[string]string `json:"set"`
	Unset []string          `json:"unset"`
}

func (h *handlers) listBoardEnv(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if _, err := h.store.GetBoard(r.Context(), id); err != nil {
		h.httpError(w, err, 404)
		return
	}
	keys, err := h.store.ListBoardEnvVarKeys(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, boardEnvResp{Keys: keys})
}

func (h *handlers) patchBoardEnv(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if _, err := h.store.GetBoard(r.Context(), id); err != nil {
		h.httpError(w, err, 404)
		return
	}
	req, err := decodeBody[patchBoardEnvReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if len(req.Set) == 0 && len(req.Unset) == 0 {
		h.httpError(w, errors.New("nothing to set or unset"), 400)
		return
	}
	for key := range req.Set {
		if err := validateEnvKey(key); err != nil {
			h.httpError(w, err, 400)
			return
		}
	}
	for _, key := range req.Unset {
		if err := validateEnvKey(key); err != nil {
			h.httpError(w, err, 400)
			return
		}
	}
	for key, value := range req.Set {
		if err := h.store.SetBoardEnvVar(r.Context(), id, key, value); err != nil {
			h.httpError(w, err, 500)
			return
		}
	}
	for _, key := range req.Unset {
		if err := h.store.DeleteBoardEnvVar(r.Context(), id, key); err != nil {
			h.httpError(w, err, 500)
			return
		}
	}
	keys, err := h.store.ListBoardEnvVarKeys(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, boardEnvResp{Keys: keys})
}

func validateEnvKey(key string) error {
	if !envKeyRe.MatchString(key) {
		return fmt.Errorf("invalid env var key %q", key)
	}
	if strings.HasPrefix(strings.ToUpper(key), reservedEnvPrefix) {
		return fmt.Errorf("key %q is reserved (%s prefix)", key, reservedEnvPrefix)
	}
	return nil
}

type boardStateResp struct {
	Board    *db.Board    `json:"board"`
	Columns  []db.Column  `json:"columns"`
	Tickets  []db.Ticket  `json:"tickets"`
	Sessions []db.Session `json:"sessions"`
	// DefaultHarness is the harness a session with no harness of its own
	// runs: the user/project default for the board's repo.
	DefaultHarness string      `json:"default_harness"`
	MergeConfig    MergeConfig `json:"merge_config"`
	SyncConfig     SyncConfig  `json:"sync_config"`
}

func (h *handlers) boardState(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	board, err := h.store.GetBoard(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	cols, err := h.store.ListColumns(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	tickets, err := h.store.ListTickets(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.sortTicketsForBoard(board, cols, tickets)
	sessions, err := h.store.ListSessionsByBoard(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	// Decorate tickets from the raw session rows, before the response overlay
	// rewrites their status/activity: sessionNotExited distinguishes stopped and
	// errored sessions by raw status and must not see a review overlay there.
	h.decorateTicketsWithSessions(tickets, sessions)
	if h.sessions != nil {
		for i := range sessions {
			sessions[i].Status = h.sessionViewStatus(&sessions[i])
			sessions[i].Activity = h.sessionActivityInfo(&sessions[i]).State
		}
	}
	h.decorateBoard(board)
	writeJSON(w, 200, boardStateResp{
		Board:          board,
		Columns:        cols,
		Tickets:        tickets,
		Sessions:       sessions,
		DefaultHarness: harness.Resolve(board.RepoPath).ID,
		MergeConfig:    loadMergeConfig(board.RepoPath),
		SyncConfig:     loadSyncConfig(board.RepoPath),
	})
}

// requestActor is who an edit's history names: an explicit body as wins,
// else the X-Kanban-Actor header, else a worker session, else user.
func requestActor(r *http.Request, as string) string {
	if as = strings.TrimSpace(as); as != "" {
		return as
	}
	if a := strings.TrimSpace(r.Header.Get(ActorHeader)); a != "" {
		return a
	}
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return "worker"
	}
	return "user"
}

// Tickets

type createTicketReq struct {
	ColumnID int64    `json:"column_id,omitempty"`
	Column   string   `json:"column,omitempty"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Labels   []string `json:"labels,omitempty"`
	As       string   `json:"as,omitempty"`
}

func (h *handlers) createTicket(w http.ResponseWriter, r *http.Request) {
	bd, err := h.resolveBoardIdent(r.Context(), r.PathValue("id"))
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	req, err := decodeBody[createTicketReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.Title == "" {
		h.httpError(w, errors.New("title required"), 400)
		return
	}
	actor := requestActor(r, req.As)
	var columnID int64
	if req.ColumnID == 0 && strings.TrimSpace(req.Column) == "" {
		columns, err := h.store.ListColumns(r.Context(), bd.ID)
		if err != nil {
			h.httpError(w, err, 500)
			return
		}
		bb := board.Board{}
		for _, c := range columns {
			bb.Columns = append(bb.Columns, c.Name)
		}
		if names := boardStaffNames(bd); len(names) > 0 {
			bb.Director = &board.Director{}
			for _, name := range names {
				bb.Director.Staff = append(bb.Director.Staff, board.StaffAgent{Name: name})
			}
		}
		want := bb.DefaultColumn(actor)
		for _, c := range columns {
			if c.Name == want {
				columnID = c.ID
				break
			}
		}
		if columnID == 0 {
			h.httpError(w, errors.New("board has no columns"), 400)
			return
		}
	} else {
		var err error
		columnID, err = h.resolveColumn(r.Context(), bd.ID, req.ColumnID, req.Column)
		if err != nil {
			h.httpError(w, err, 400)
			return
		}
	}
	t := &db.Ticket{
		BoardID:  bd.ID,
		ColumnID: columnID,
		Title:    req.Title,
		Slug:     slug.Make(req.Title, "x"),
		Body:     req.Body,
		Labels:   board.NormalizeLabels(req.Labels),
		Reporter: actor,
	}
	if err := h.store.CreateTicket(r.Context(), t); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.decorateTicket(r.Context(), t)
	h.bus.Publish(bd.ID, "ticket_created", t)
	h.hooks.Fire(&bd.ID, hooks.EventTicketCreated, map[string]string{
		"ticket_id": strconv.FormatInt(t.ID, 10),
		"board":     bd.Name,
	})
	writeJSON(w, 201, t)
}

// getTicket returns one ticket by id. Unlike the board-scoped listings it
// needs no board context, so callers holding only a ticket id (the CLI's
// `ticket info <id>`) can find the board it lives on.
func (h *handlers) getTicket(w http.ResponseWriter, r *http.Request) {
	t, err := h.store.GetTicket(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	h.decorateTicket(r.Context(), t)
	writeJSON(w, 200, t)
}

type updateTicketReq struct {
	Title *string `json:"title"`
	Body  *string `json:"body"`
}

func (h *handlers) updateTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	req, err := decodeBody[updateTicketReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" {
			h.httpError(w, errors.New("title cannot be empty"), 400)
			return
		}
		t.Title = title
	}
	if req.Body != nil {
		t.Body = *req.Body
	}
	if err := h.store.UpdateTicket(r.Context(), t); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.decorateTicket(r.Context(), t)
	h.bus.Publish(t.BoardID, "ticket_updated", t)
	writeJSON(w, 200, t)
}

// resolveBoardIdent looks up a board by numeric id first, then by slug. The
// numeric path stays the canonical form for back-compat; slug is a fallback
// so programmatic callers don't need to pre-resolve IDs.
func (h *handlers) resolveBoardIdent(ctx context.Context, ident string) (*db.Board, error) {
	if ident == "" {
		return nil, errors.New("board identifier required")
	}
	if id, err := strconv.ParseInt(ident, 10, 64); err == nil {
		if b, err := h.store.GetBoard(ctx, id); err == nil {
			return b, nil
		}
	}
	return h.store.GetBoardBySlug(ctx, ident)
}

// resolveColumn picks a column for a new ticket. Precedence: numeric column_id
// > column (numeric string or case-insensitive name) > leftmost column.
func (h *handlers) resolveColumn(ctx context.Context, boardID int64, columnID int64, column string) (int64, error) {
	cols, err := h.store.ListColumns(ctx, boardID)
	if err != nil {
		return 0, err
	}
	if len(cols) == 0 {
		return 0, errors.New("board has no columns")
	}
	if columnID > 0 {
		for _, c := range cols {
			if c.ID == columnID {
				return c.ID, nil
			}
		}
		return 0, fmt.Errorf("column_id %d not found on this board", columnID)
	}
	if column != "" {
		if id, err := strconv.ParseInt(column, 10, 64); err == nil {
			for _, c := range cols {
				if c.ID == id {
					return c.ID, nil
				}
			}
		}
		for _, c := range cols {
			if strings.EqualFold(c.Name, column) {
				return c.ID, nil
			}
		}
		return 0, fmt.Errorf("column %q not found on this board", column)
	}
	return cols[0].ID, nil
}

type moveTicketReq struct {
	ColumnID int64 `json:"column_id"`
	Position int   `json:"position"`
}

func (h *handlers) moveTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[moveTicketReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	before, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if col, err := h.store.GetColumn(r.Context(), before.ColumnID); err == nil && board.IsUntriaged(col.Name) && req.ColumnID != before.ColumnID {
		if !h.mayMoveTicketFromUntriaged(r.Context(), before, requestActor(r, "")) {
			h.httpError(w, board.ErrUntriaged, http.StatusForbidden)
			return
		}
	}
	if err := h.store.MoveTicket(r.Context(), id, req.ColumnID, req.Position); err != nil {
		h.httpError(w, err, 500)
		return
	}
	t, _ := h.store.GetTicket(r.Context(), id)
	if t != nil {
		h.decorateTicket(r.Context(), t)
		h.bus.Publish(t.BoardID, "ticket_moved", t)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) archiveTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	h.stopSessionForTicket(r.Context(), id)
	if err := h.store.ArchiveTicket(r.Context(), id); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.publishTicketArchived(r.Context(), t)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) unarchiveTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if t.ArchivedAt == nil {
		h.httpError(w, errors.New("ticket is not archived"), 400)
		return
	}
	if err := h.store.UnarchiveTicket(r.Context(), id); err != nil {
		h.httpError(w, err, 500)
		return
	}
	updated, _ := h.store.GetTicket(r.Context(), id)
	if updated != nil {
		h.decorateTicket(r.Context(), updated)
		h.bus.Publish(updated.BoardID, "ticket_unarchived", updated)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) listArchivedTickets(w http.ResponseWriter, r *http.Request) {
	boardID := pathID(r)
	tickets, err := h.store.ListArchivedTickets(r.Context(), boardID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.decorateTickets(r.Context(), boardID, tickets)
	writeJSON(w, 200, tickets)
}

func (h *handlers) deleteTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if t.ArchivedAt == nil {
		h.httpError(w, errors.New("ticket must be archived before deletion"), 400)
		return
	}
	h.destroySessionForTicket(r.Context(), id)
	if err := h.store.DeleteTicket(r.Context(), id); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.decorateTicket(r.Context(), t)
	h.bus.Publish(t.BoardID, "ticket_deleted", t)
	w.WriteHeader(http.StatusNoContent)
}

// archiveColumnTickets archives every non-archived ticket in a column. Mirrors
// archiveTicket per-ticket: stops any running session, archives, then publishes
// a ticket_archived SSE + EventTicketArchived hook for each ticket affected.
func (h *handlers) archiveColumnTickets(w http.ResponseWriter, r *http.Request) {
	columnID := pathID(r)
	tickets, err := h.store.ListTicketsInColumn(r.Context(), columnID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	for _, t := range tickets {
		h.stopSessionForTicket(r.Context(), t.ID)
	}
	if _, err := h.store.ArchiveTicketsInColumn(r.Context(), columnID); err != nil {
		h.httpError(w, err, 500)
		return
	}
	for i := range tickets {
		h.publishTicketArchived(r.Context(), &tickets[i])
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteAllArchived permanently deletes every archived ticket on a board.
// Mirrors deleteTicket per-ticket: destroys any associated session, deletes
// the ticket, then publishes a ticket_deleted SSE for each.
func (h *handlers) deleteAllArchived(w http.ResponseWriter, r *http.Request) {
	boardID := pathID(r)
	tickets, err := h.store.ListArchivedTickets(r.Context(), boardID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	for _, t := range tickets {
		h.destroySessionForTicket(r.Context(), t.ID)
	}
	if _, err := h.store.DeleteAllArchivedTickets(r.Context(), boardID); err != nil {
		h.httpError(w, err, 500)
		return
	}
	for i := range tickets {
		h.decorateTicket(r.Context(), &tickets[i])
		h.bus.Publish(boardID, "ticket_deleted", &tickets[i])
	}
	w.WriteHeader(http.StatusNoContent)
}

type strategyReq struct {
	Strategy string `json:"strategy"`
}

func (h *handlers) syncTicket(w http.ResponseWriter, r *http.Request) {
	h.ticketStrategyAction(w, r,
		[]string{"rebase", "merge"},
		func(string) string { return "rebase" },
		func(repo, strategy string) bool { return loadSyncConfig(repo).allows(strategy) },
		h.sessions.Sync,
		true,
	)
}

func (h *handlers) mergeTicket(w http.ResponseWriter, r *http.Request) {
	h.ticketStrategyAction(w, r,
		kanbantoml.MergeStrategies,
		func(repo string) string { return loadMergeConfig(repo).DefaultStrategy },
		func(repo, strategy string) bool { return loadMergeConfig(repo).allows(strategy) },
		h.sessions.Merge,
		false,
	)
}

// ticketStrategyAction is the shared body of syncTicket and mergeTicket: parse
// strategy, validate against the allowed set and the per-board config, ensure
// a session exists, run the action, optionally publish session_updated.
func (h *handlers) ticketStrategyAction(
	w http.ResponseWriter, r *http.Request,
	allowed []string, defaultFor func(repoPath string) string,
	isAllowed func(repoPath, strategy string) bool,
	action func(ctx context.Context, sessID int64, strategy string) error,
	publishOnSuccess bool,
) {
	id := pathID(r)
	req, err := decodeBody[strategyReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	// Resolve the board before validating: the per-board config decides which
	// of `allowed` the caller can actually pick, and an error that advertises
	// a strategy the next request will reject just costs a round trip.
	_, board, code, err := h.ticketBoard(r.Context(), id)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	enabled := make([]string, 0, len(allowed))
	for _, s := range allowed {
		if isAllowed(board.RepoPath, s) {
			enabled = append(enabled, s)
		}
	}
	if len(enabled) == 0 {
		h.httpError(w, errors.New("every strategy is disabled for this board"), 400)
		return
	}
	explicit := req.Strategy != ""
	if !explicit {
		req.Strategy = defaultFor(board.RepoPath)
		// A default the board disables is worth no more than no default at
		// all, and when there's exactly one way to do it there's nothing for
		// the caller to choose.
		if !slices.Contains(enabled, req.Strategy) && len(enabled) == 1 {
			req.Strategy = enabled[0]
		}
		if req.Strategy == "" {
			h.httpError(w, fmt.Errorf("strategy is required; enabled: %s", joinStrategies(enabled)), 400)
			return
		}
	}
	if !slices.Contains(enabled, req.Strategy) {
		// Three ways to be wrong, and the caller can only act on the right
		// one: their own typo, their own disabled pick, or a configured
		// default that the same config turns off.
		switch {
		case !explicit:
			h.httpError(w, fmt.Errorf("default strategy %s is disabled for this board; enabled: %s",
				req.Strategy, joinStrategies(enabled)), 400)
		case slices.Contains(allowed, req.Strategy):
			h.httpError(w, fmt.Errorf("strategy %s is disabled for this board; enabled: %s",
				req.Strategy, joinStrategies(enabled)), 400)
		default:
			h.httpError(w, fmt.Errorf("strategy must be %s", joinStrategies(enabled)), 400)
		}
		return
	}
	sess, err := h.store.GetSessionByTicket(r.Context(), id)
	if err != nil || sess == nil {
		h.httpError(w, errors.New("no session for ticket"), 404)
		return
	}
	if err := action(r.Context(), sess.ID, req.Strategy); err != nil {
		h.httpError(w, err, 409)
		return
	}
	if publishOnSuccess {
		h.publishSessionUpdated(r.Context(), sess.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// joinStrategies renders an allowed-strategy slice as English ("a or b",
// "a, b, or c") for the strategy-validation error message.
func joinStrategies(s []string) string {
	switch len(s) {
	case 0:
		return ""
	case 1:
		return s[0]
	case 2:
		return s[0] + " or " + s[1]
	default:
		return strings.Join(s[:len(s)-1], ", ") + ", or " + s[len(s)-1]
	}
}

func (h *handlers) doneTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	cols, err := h.store.ListColumns(r.Context(), t.BoardID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	if len(cols) == 0 {
		h.httpError(w, errors.New("board has no columns"), 409)
		return
	}
	if cur, err := h.store.GetColumn(r.Context(), t.ColumnID); err == nil && board.IsUntriaged(cur.Name) && t.ColumnID != cols[len(cols)-1].ID {
		if !h.mayMoveTicketFromUntriaged(r.Context(), t, requestActor(r, "")) {
			h.httpError(w, board.ErrUntriaged, http.StatusForbidden)
			return
		}
	}
	doneCol := cols[len(cols)-1]
	if sess, err := h.store.GetSessionByTicket(r.Context(), id); err == nil && sess != nil {
		h.cancelDeferredFinishForStop(sess.ID)
		if err := h.sessions.Stop(r.Context(), sess.ID); err != nil {
			log.Printf("done: stop session %d: %v", sess.ID, err)
		}
	}
	maxPos, err := h.store.MaxTicketPosition(r.Context(), doneCol.ID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	if err := h.store.MoveTicket(r.Context(), t.ID, doneCol.ID, maxPos+1); err != nil {
		h.httpError(w, err, 500)
		return
	}
	if updated, _ := h.store.GetTicket(r.Context(), id); updated != nil {
		h.decorateTicket(r.Context(), updated)
		h.bus.Publish(updated.BoardID, "ticket_moved", updated)
	}
	w.WriteHeader(http.StatusNoContent)
}

// Sessions

func (h *handlers) ensureSession(w http.ResponseWriter, r *http.Request) {
	req, err := decodeEnsureReq(r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	t, board, code, err := h.ticketBoard(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	h.ensureAndReply(w, r, board, t, req.Harness)
}

// ensureBoardSession is ensureSession for a ticket named by slug or id on a
// board: POST /api/boards/{id}/session.
func (h *handlers) ensureBoardSession(w http.ResponseWriter, r *http.Request) {
	req, err := decodeEnsureReq(r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	board, err := h.store.GetBoard(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	t, err := h.findTicket(r.Context(), board.ID, req.Ticket)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	h.ensureAndReply(w, r, board, t, req.Harness)
}

type ensureSessionReq struct {
	// Ticket is the ticket's slug or id (POST /api/boards/{id}/session only).
	Ticket string `json:"ticket,omitempty"`
	// Harness, when set, is stored as the session's harness before its
	// agent starts.
	Harness string `json:"harness,omitempty"`
}

// decodeEnsureReq reads an ensure request; the body is optional.
func decodeEnsureReq(r *http.Request) (ensureSessionReq, error) {
	req, err := decodeBody[ensureSessionReq](r)
	if err != nil && !errors.Is(err, io.EOF) {
		return req, err
	}
	req.Harness = strings.TrimSpace(req.Harness)
	if req.Harness != "" && !harness.IsKnown(req.Harness) {
		return req, fmt.Errorf("unknown harness %q", req.Harness)
	}
	return req, nil
}

func (h *handlers) ensureAndReply(w http.ResponseWriter, r *http.Request, board *db.Board, t *db.Ticket, harnessID string) {
	sess, err := h.sessions.Ensure(r.Context(), board, t)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	if harnessID != "" {
		if sess, err = h.setSessionHarness(r.Context(), sess, harnessID); err != nil {
			h.httpError(w, err, 500)
			return
		}
	}
	h.publishSessionUpdated(r.Context(), sess.ID)
	writeJSON(w, 201, sess)
}

func (h *handlers) startSession(w http.ResponseWriter, r *http.Request) {
	h.sessionStartOrRestart(w, r, h.sessions.Start, false)
}

func (h *handlers) restartSession(w http.ResponseWriter, r *http.Request) {
	h.sessionStartOrRestart(w, r, h.sessions.Restart, true)
}

func (h *handlers) sessionStartOrRestart(
	w http.ResponseWriter, r *http.Request,
	action func(context.Context, int64) (*db.Session, error),
	cancelDeferred bool,
) {
	id := pathID(r)
	if h.paused() {
		h.httpError(w, director.ErrPaused, http.StatusConflict)
		return
	}
	if err := h.directorMaySession(r, board.ActWorkers); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	if before, err := h.store.GetSession(r.Context(), id); err == nil {
		if h.refuseAgentRunOnUntriaged(w, r, before.TicketID) {
			return
		}
	}
	if cancelDeferred {
		h.cancelDeferredFinishForStop(id)
	}
	sess, err := action(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.publishSessionUpdated(r.Context(), sess.ID)
	h.autoMoveToDoing(r.Context(), sess.TicketID, doingFromEarlier)
	writeJSON(w, 200, sess)
}

func (h *handlers) stopSession(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if err := h.directorMaySession(r, board.ActWorkers); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	if actor := r.Header.Get(ActorHeader); actor != "" {
		h.feed.Attribute(id, actor)
	}
	before, _ := h.store.GetSession(r.Context(), id)
	h.cancelDeferredFinishForStop(id)
	if err := h.sessions.Stop(r.Context(), id); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.publishSessionUpdated(r.Context(), id)
	if before != nil && wasWorking(before.Status) {
		h.autoMoveToReview(r.Context(), before)
	}
	w.WriteHeader(http.StatusNoContent)
}

// stopSessionForTicket best-effort stops any session attached to ticketID.
// No-op when no session exists; lookup or stop errors are swallowed since
// callers use it as fire-and-forget before archiving.
func (h *handlers) stopSessionForTicket(ctx context.Context, ticketID int64) {
	if err := h.stopSessionForTicketErr(ctx, ticketID); err != nil {
		log.Printf("stop session for ticket %d: %v", ticketID, err)
	}
}

func (h *handlers) stopSessionForTicketErr(ctx context.Context, ticketID int64) error {
	sess, err := h.store.GetSessionByTicket(ctx, ticketID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	h.cancelDeferredFinishForStop(sess.ID)
	if h.sessions == nil {
		return nil
	}
	return h.sessions.Stop(ctx, sess.ID)
}

// destroySessionForTicket is the delete-time counterpart of
// stopSessionForTicket: it tears down container + worktree rather than
// just stopping the agent.
func (h *handlers) destroySessionForTicket(ctx context.Context, ticketID int64) {
	if err := h.destroySessionForTicketErr(ctx, ticketID); err != nil {
		log.Printf("destroy session for ticket %d: %v", ticketID, err)
	}
}

func (h *handlers) destroySessionForTicketErr(ctx context.Context, ticketID int64) error {
	sess, err := h.store.GetSessionByTicket(ctx, ticketID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	h.cancelDeferredFinishForStop(sess.ID)
	if h.sessions == nil {
		return nil
	}
	return h.sessions.Destroy(ctx, sess.ID)
}

// sessionLifecycle adapts the handlers' teardown (including deferred finish
// and auto-review cancellation) to filesync's session hook.
type sessionLifecycle struct{ h *handlers }

func (l sessionLifecycle) StopSessionForTicket(ctx context.Context, ticketID int64) error {
	return l.h.stopSessionForTicketErr(ctx, ticketID)
}

func (l sessionLifecycle) DestroySessionForTicket(ctx context.Context, ticketID int64) error {
	return l.h.destroySessionForTicketErr(ctx, ticketID)
}

// publishTicketArchived emits the "ticket_archived" SSE and fires the
// EventTicketArchived hook in one go — the standard pair after any
// archive-ticket store mutation.
func (h *handlers) publishTicketArchived(ctx context.Context, t *db.Ticket) {
	h.decorateTicket(ctx, t)
	h.bus.Publish(t.BoardID, "ticket_archived", t)
	h.hooks.Fire(&t.BoardID, hooks.EventTicketArchived, map[string]string{
		"ticket_id": strconv.FormatInt(t.ID, 10),
	})
}

// publishSessionUpdated emits a "session_updated" event on the board's
// channel. Always refetches the session from the DB before publishing
// so concurrent writes (e.g. the GitHub PR poller writing pr_number /
// pr_url while a handler is mid-mutation) are reflected on the wire.
// Publishing a stale in-memory snapshot is what caused PR fields to
// disappear from the live UI until the page was refreshed.
// Best-effort: silently no-ops if the session or its ticket can't be
// resolved so callers can use it as fire-and-forget.
func (h *handlers) publishSessionUpdated(ctx context.Context, sessionID int64) {
	sess, err := h.store.GetSession(ctx, sessionID)
	if err != nil || sess == nil {
		return
	}
	t, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil || t == nil {
		return
	}
	if h.isSessionReviewing(sess.ID) {
		sess.Status = db.SessionStatusReviewing
		sess.Activity = session.ActivityReviewing
	}
	h.bus.Publish(t.BoardID, "session_updated", sess)
}

// sessionSummaryResp is an instance-wide count of running sessions, broken
// down by status. Running is the sum of the four active states; stopped and
// error sessions are excluded.
type sessionSummaryResp struct {
	Running      int `json:"running"`
	Working      int `json:"working"`
	AwaitingPerm int `json:"awaiting_perm"`
	Idle         int `json:"idle"`
	Starting     int `json:"starting"`
}

// sessionSummary returns the count of currently-running containers across all
// boards, grouped by status. The frontend header polls this for an at-a-glance
// indicator, so it stays a single cheap GROUP BY rather than a per-board scan.
func (h *handlers) sessionSummary(w http.ResponseWriter, r *http.Request) {
	counts, err := h.store.CountSessionsByStatus(r.Context())
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	resp := sessionSummaryResp{
		Working:      counts[db.SessionStatusWorking],
		AwaitingPerm: counts[db.SessionStatusAwaitingPerm],
		Idle:         counts[db.SessionStatusIdle],
		Starting:     counts[db.SessionStatusStarting],
	}
	resp.Running = resp.Working + resp.AwaitingPerm + resp.Idle + resp.Starting
	writeJSON(w, 200, resp)
}

type updateSessionStatusReq struct {
	Status string `json:"status"`
}

// updateSessionStatus is called by Claude Code hooks running inside the session
// container to report the active state of the agent (working/idle/awaiting_perm).
// Other statuses (stopped/starting/error) are owned by the session manager and
// rejected here.
func (h *handlers) updateSessionStatus(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[updateSessionStatusReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	var hookEvent string
	switch req.Status {
	case db.SessionStatusWorking:
		hookEvent = hooks.EventSessionWorking
	case db.SessionStatusIdle:
		hookEvent = hooks.EventSessionIdle
	case db.SessionStatusAwaitingPerm:
		hookEvent = hooks.EventSessionAwaitingPerm
	default:
		h.httpError(w, errors.New("status must be working, idle, or awaiting_perm"), 400)
		return
	}
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if sess.Status == db.SessionStatusStopped || sess.Status == db.SessionStatusError {
		// A late hook must not resurrect a session whose sandbox is gone.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := h.store.UpdateSessionStatus(r.Context(), id, req.Status); err != nil {
		if errors.Is(err, db.ErrSessionInactive) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	h.publishSessionUpdated(r.Context(), sess.ID)
	// sess is the row from before the update, so these fire on a
	// transition: hooks re-report the same status freely and must not
	// re-notify. Claude's Notification hook also reports awaiting_perm when
	// a finished agent has sat idle for a minute, which would follow every
	// "finished" with a bogus permission alert, so idle → awaiting_perm
	// stays quiet. A turn that paused for a permission prompt can still be
	// awaiting_perm when it ends (worktrees without the PostToolUse hook
	// never go back to working), so that counts as finishing too.
	// See REGRESSIONS.md: "Status hooks repeat, so push notifications key off the transition".
	switch {
	case req.Status == db.SessionStatusAwaitingPerm && sess.Status == db.SessionStatusWorking:
		h.push.NotifySession(sess.ID, push.EventAwaitingPerm)
	case req.Status == db.SessionStatusIdle &&
		(sess.Status == db.SessionStatusWorking || sess.Status == db.SessionStatusAwaitingPerm):
		h.push.NotifySession(sess.ID, push.EventFinished)
	}
	if t, _ := h.store.GetTicket(r.Context(), sess.TicketID); t != nil {
		boardID := t.BoardID
		h.hooks.Fire(&boardID, hookEvent, map[string]string{
			"session_id": strconv.FormatInt(sess.ID, 10),
			"ticket_id":  strconv.FormatInt(sess.TicketID, 10),
		})
		if h.director != nil {
			switch {
			case req.Status == db.SessionStatusAwaitingPerm && sess.Status == db.SessionStatusWorking:
				h.notifyWorker(r.Context(), boardID, director.WorkerNotice{
					SessionID: sess.ID,
					Slug:      t.Slug,
					State:     "waiting",
					Summary:   h.sessionSummaryLine(r.Context(), sess, ""),
				})
			case req.Status == db.SessionStatusIdle &&
				(sess.Status == db.SessionStatusWorking || sess.Status == db.SessionStatusAwaitingPerm):
				h.notifyWorker(r.Context(), boardID, director.WorkerNotice{
					SessionID: sess.ID,
					Slug:      t.Slug,
					State:     "finished",
					Summary:   h.sessionSummaryLine(r.Context(), sess, ""),
				})
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

type updateClaudeSessionIDReq struct {
	ClaudeSessionID string `json:"claude_session_id"`
}

// claudeSessionIDPattern matches the UUID format Claude Code writes for its
// per-conversation transcript filenames (`~/.claude/projects/.../<uuid>.jsonl`).
// Strict-ish: hyphenated 8-4-4-4-12 hex, case-insensitive. Anything else is a
// hook misconfiguration and we reject it so we never persist a value we can't
// later pass to `claude --resume`.
var claudeSessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// updateClaudeSessionID is called by the Claude Code SessionStart hook running
// inside the session container to report the UUID of the active conversation.
// Stored so subsequent `claude` launches resume the same transcript across
// container/Kanban restarts. Same trust model as updateSessionStatus — the
// session is identified by URL path, no auth.
func (h *handlers) updateClaudeSessionID(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[updateClaudeSessionIDReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	uuid := strings.TrimSpace(req.ClaudeSessionID)
	if !claudeSessionIDPattern.MatchString(uuid) {
		h.httpError(w, errors.New("claude_session_id must be a UUID"), 400)
		return
	}
	if err := h.store.UpdateClaudeSessionID(r.Context(), id, uuid); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, err, 404)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	// Push the updated session out over SSE so the InfoPanel's "Claude
	// session" row reflects the UUID without a page reload. Without this,
	// stores seeded from a stale boardState fetch keep displaying the
	// pre-UUID session and the "resume" plumbing looks broken to users.
	h.publishSessionUpdated(r.Context(), id)
	w.WriteHeader(http.StatusNoContent)
}

type updateSessionBranchReq struct {
	BranchName string `json:"branch_name"`
}

// updateSessionBranch re-points a session at a different git branch. The use
// case is a session that pivots onto a new branch (the agent pushes a new
// branch and opens a PR from it) — re-pointing makes kanban surface that PR's
// GitHub events on the ticket. This is a metadata-only re-point of
// branch_name, not a git rename; kanban never touches GitHub. Because the
// GitHub poller associates sessions to PRs purely by branch name, the DB layer
// clears the cached pr_* fields so the stale old-branch PR disappears and the
// poller repopulates fresh data for the new branch on its next tick.
func (h *handlers) updateSessionBranch(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[updateSessionBranchReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	branch := strings.TrimSpace(req.BranchName)
	if branch == "" {
		h.httpError(w, errors.New("branch_name cannot be empty"), 400)
		return
	}
	// Lightweight format guard. We don't require the branch to exist locally or
	// remotely (the agent may not have pushed yet), but reject values git would
	// never accept as a ref name so a typo can't wedge the poller's matching.
	if strings.ContainsAny(branch, " \t") || strings.HasPrefix(branch, "-") || strings.Contains(branch, "..") {
		h.httpError(w, errors.New("branch_name is not a valid branch name"), 400)
		return
	}
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	// No-op when unchanged: re-saving the same value shouldn't needlessly clear
	// the cached pr_* fields and trigger a poll round-trip to repopulate them.
	if branch == sess.BranchName {
		writeJSON(w, 200, sess)
		return
	}
	if err := h.store.RepointSessionBranch(r.Context(), id, branch); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, err, 404)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	// Push the re-pointed session out over SSE so other clients' InfoPanels
	// reflect the new branch (and the now-cleared PR section) without a reload.
	h.publishSessionUpdated(r.Context(), id)
	fresh, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, fresh)
}

// Tasks

type taskInfo struct {
	tasks.VSCodeTask
	ContainerPort int  `json:"container_port,omitempty"`
	HasPort       bool `json:"has_port"`
}

type discoverTasksResp struct {
	Tasks    []taskInfo `json:"tasks"`
	Warnings []string   `json:"warnings"`
}

func (h *handlers) discoverTasks(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	projectRoot := h.sessionProjectRoot(r.Context(), sess)
	found, warnings, _ := tasks.Discover(projectRoot)
	out := make([]taskInfo, 0, len(found))
	for _, t := range found {
		info := taskInfo{VSCodeTask: t}
		if port, ok := tasks.PortFor(sess.WorktreePath, projectRoot, t.Label); ok {
			info.ContainerPort = port
			info.HasPort = true
		}
		out = append(out, info)
	}
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, 200, discoverTasksResp{Tasks: out, Warnings: warnings})
}

func (h *handlers) listTaskRuns(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	// Close out runs a previous server process left marked running, so the
	// list doesn't report a task that's long gone.
	if sess, err := h.store.GetSession(r.Context(), id); err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			log.Printf("session %d: load for task-run reconcile: %v", id, err)
		}
	} else if err := h.tasks.Reconcile(r.Context(), sess); err != nil {
		log.Printf("session %d: reconcile task runs: %v", id, err)
	}
	runs, err := h.store.ListTaskRuns(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, runs)
}

type createTaskRunReq struct {
	Label string `json:"label"`
}

func (h *handlers) createTaskRun(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	req, err := decodeBody[createTaskRunReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	projectRoot := h.sessionProjectRoot(r.Context(), sess)
	found, _, err := tasks.Discover(projectRoot)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	var task tasks.VSCodeTask
	for _, t := range found {
		if t.Label == req.Label {
			task = t
			break
		}
	}
	if task.Label == "" {
		h.httpError(w, fmt.Errorf("task %q not found", req.Label), 404)
		return
	}
	tr, err := h.tasks.Start(r.Context(), sess, task)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}

	if port, ok := tasks.PortFor(sess.WorktreePath, projectRoot, task.Label); ok {
		_ = h.ensurePortProxy(r.Context(), sess, task.Label, port)
	}

	writeJSON(w, 201, tr)
}

func (h *handlers) stopTaskRun(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	tr, err := h.store.GetTaskRun(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	sess, err := h.store.GetSession(r.Context(), tr.SessionID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	if err := h.tasks.Stop(r.Context(), sess, tr); err != nil {
		h.httpError(w, err, 500)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) taskRunOutput(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if _, err := h.store.GetTaskRun(r.Context(), id); err != nil {
		h.httpError(w, err, 404)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		h.httpError(w, errors.New("streaming unsupported"), 500)
		return
	}
	writeSSEHeaders(w)

	ch, cancel := h.tasks.Subscribe(id)
	defer cancel()

	for {
		select {
		case <-r.Context().Done():
			return
		case s, ok := <-ch:
			if !ok {
				fmt.Fprintf(w, "event: end\ndata: {}\n\n")
				flusher.Flush()
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", strings.TrimRight(s, "\n"))
			flusher.Flush()
		}
	}
}

// Ports

func (h *handlers) listPorts(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	ports, err := h.store.ListPorts(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, ports)
}

type createPortReq struct {
	Label         string `json:"label"`
	ContainerPort int    `json:"container_port"`
}

func (h *handlers) createPort(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	req, err := decodeBody[createPortReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.ContainerPort <= 0 {
		h.httpError(w, errors.New("container_port required"), 400)
		return
	}
	if err := h.ensurePortProxy(r.Context(), sess, req.Label, req.ContainerPort); err != nil {
		h.httpError(w, err, 500)
		return
	}
	ports, _ := h.store.ListPorts(r.Context(), id)
	writeJSON(w, 201, ports)
}

func (h *handlers) deletePort(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if err := h.store.DeletePort(r.Context(), id); err != nil {
		h.httpError(w, err, 500)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) prDetail(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if sess.PRNumber == nil || *sess.PRNumber == 0 {
		h.httpError(w, errors.New("session has no pull request"), 404)
		return
	}
	board, err := h.boardForSession(r.Context(), sess)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	repoPath := board.RepoPath
	if repoPath == "" {
		h.httpError(w, errors.New("no repo path for session"), 400)
		return
	}
	detail, err := gh.FetchPRDetail(r.Context(), repoPath, *sess.PRNumber)
	if err != nil {
		h.httpError(w, err, 502)
		return
	}
	writeJSON(w, 200, detail)
}

// ensurePortProxy records a port a session's task listens on. Sessions share
// the host's network, so the host port is the task's own port and there is
// nothing to forward.
func (h *handlers) ensurePortProxy(ctx context.Context, sess *db.Session, label string, containerPort int) error {
	existing, _ := h.store.ListPorts(ctx, sess.ID)
	for _, p := range existing {
		if p.ContainerPort == containerPort {
			if !p.ProxyActive {
				return h.startProxy(ctx, sess, p)
			}
			return nil
		}
	}
	p := &db.PortAllocation{SessionID: sess.ID, Label: label, ContainerPort: containerPort, HostPort: containerPort}
	if err := h.store.CreatePort(ctx, p); err != nil {
		return err
	}
	return h.startProxy(ctx, sess, *p)
}

func (h *handlers) startProxy(ctx context.Context, sess *db.Session, p db.PortAllocation) error {
	if sess.ContainerID == nil || *sess.ContainerID == "" {
		return errors.New("session not running")
	}
	if err := h.store.SetPortActive(ctx, p.ID, true); err != nil {
		return err
	}
	board, _ := h.boardForSession(ctx, sess)
	var boardID *int64
	if board != nil {
		boardID = &board.ID
	}
	h.hooks.Fire(boardID, hooks.EventPortExposed, map[string]string{
		"session_id":     strconv.FormatInt(sess.ID, 10),
		"label":          p.Label,
		"container_port": strconv.Itoa(p.ContainerPort),
		"host_port":      strconv.Itoa(p.HostPort),
	})
	return nil
}

func (h *handlers) boardForSession(ctx context.Context, sess *db.Session) (*db.Board, error) {
	_, board, _, err := h.ticketBoard(ctx, sess.TicketID)
	return board, err
}

// sessionProjectRoot is the host directory the agent actually works in: the
// worktree root descended into the board's project_dir. Host-side discovery
// (tasks, plans) has to agree with the container's working directory or it
// reads the wrong tree. Falls back to the worktree root when the board can't
// be loaded, which is what every caller did before project_dir existed.
func (h *handlers) sessionProjectRoot(ctx context.Context, sess *db.Session) string {
	board, err := h.boardForSession(ctx, sess)
	if err != nil {
		return sess.WorktreePath
	}
	return session.ResolvePaths(board, sess).ProjectRoot(sess.WorktreePath)
}

// ticketBoard fetches a ticket and its parent board in one go. The returned
// status is the HTTP code callers should pass to httpError when err != nil:
// 404 if the ticket lookup failed (typically ErrNotFound), 500 otherwise.
func (h *handlers) ticketBoard(ctx context.Context, id int64) (*db.Ticket, *db.Board, int, error) {
	t, err := h.store.GetTicket(ctx, id)
	if err != nil {
		return nil, nil, 404, err
	}
	board, err := h.store.GetBoard(ctx, t.BoardID)
	if err != nil {
		return nil, nil, 500, err
	}
	return t, board, 0, nil
}

// PTY

func (h *handlers) wsPTY(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if h.refuseAgentRunOnUntriaged(w, r, sess.TicketID) {
		return
	}
	// ?attach=existing joins the agent only if one is already running:
	// attaching otherwise launches it, and a client that only opened the
	// ticket must not start an agent. See REGRESSIONS.md: "Opening a ticket
	// starts its agent".
	if r.URL.Query().Get("attach") == "existing" && !h.sessions.AgentRunning(sess.ID) {
		h.httpError(w, errors.New("no agent is running for this session"), http.StatusConflict)
		return
	}
	if h.paused() && !h.sessions.AgentRunning(sess.ID) {
		h.httpError(w, director.ErrPaused, http.StatusConflict)
		return
	}
	harnessID, cmd, err := h.agentCommand(r.Context(), sess)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	if err := h.sessions.AttachAgent(r.Context(), sess, w, r, harnessID, cmd, sess.WorkspaceDir()); err != nil {
		h.reconcileAfterAttach(r.Context(), sess)
	}
}

// boardProjectPath returns the monorepo subproject directory for b, or "".
func boardProjectPath(b *db.Board) string {
	if b == nil || b.RepoPath == "" {
		return ""
	}
	dir, err := session.NormalizeProjectDir(b.ProjectDir)
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(b.RepoPath, filepath.FromSlash(dir))
}

// agentCommand returns the session's harness and the argv that starts its
// agent, resuming its last conversation where it can. cmd[0] is resolved
// against KANBAN_AGENTS_BIN (or [agents].bin_dir) when set, else PATH.
func (h *handlers) agentCommand(ctx context.Context, sess *db.Session) (string, []string, error) {
	repoPath, projectPath := "", ""
	if board, err := h.boardForSession(ctx, sess); err == nil && board != nil {
		repoPath = board.RepoPath
		projectPath = boardProjectPath(board)
	}
	resolved := harness.ForSession(sess.Harness, repoPath)
	cmd, err := harness.ResolveCommand(resolved.PTYCommand)
	if err != nil {
		return "", nil, err
	}
	model := strings.TrimSpace(sess.Model)
	if model == "" {
		model = harness.ModelForFrom(repoPath, projectPath, resolved.ID)
	}
	cmd = resolved.CommandWithModel(cmd, model)
	// Resume the prior Claude Code conversation when we have its UUID. The
	// SessionStart hook in .claude/settings.local.json captures the UUID on
	// every launch, so this preserves the conversation across container
	// restarts. Other harnesses don't have an equivalent flag, so this is
	// gated on the resolved harness ID.
	//
	// SessionStart fires the moment `claude` boots — before any prompt is
	// submitted and before claude flushes a transcript file. If the user
	// restarts the container in that window, the DB holds a UUID that has
	// no matching `~/.claude/projects/*/<uuid>.jsonl`, and `claude --resume`
	// bombs out with "No conversation found with session ID". Verify the
	// transcript exists on disk before resuming; clear the dead UUID so the
	// UI stops advertising it and the next launch starts cleanly.
	if resolved.ID == "claude" && sess.ClaudeSessionID != "" {
		state := h.sessions.SessionSandboxState(ctx, sess)
		if claudeTranscriptExists(state.Home, state.Env, sess.ClaudeSessionID) {
			cmd = append(append([]string(nil), cmd...), "--resume", sess.ClaudeSessionID)
		} else {
			if err := h.store.UpdateClaudeSessionID(ctx, sess.ID, ""); err != nil {
				log.Printf("clear stale claude_session_id for session %d: %v", sess.ID, err)
			} else {
				h.publishSessionUpdated(ctx, sess.ID)
			}
		}
	}
	return resolved.ID, cmd, nil
}

// reconcileAfterAttach runs when attaching to a session's container failed.
// The usual cause is a container that died while the row still claims a live
// session; Reconcile flips such rows to stopped, and the board is told so its
// cards stop advertising a session that isn't there.
func (h *handlers) reconcileAfterAttach(ctx context.Context, sess *db.Session) {
	fresh, err := h.sessions.Reconcile(ctx, sess)
	if err != nil {
		log.Printf("reconcile session %d after attach failure: %v", sess.ID, err)
		return
	}
	if fresh.Status != sess.Status {
		h.publishSessionUpdated(ctx, sess.ID)
	}
}

// claudeTranscriptExists reports whether Claude Code has a persisted JSONL
// transcript for the given session UUID on the host's `~/.claude/projects/`
// tree (bind-mounted into the container by ClaudeConfigMounts). The
// project subdirectory name encodes the cwd Claude saw at launch, which
// from inside the session container is just `/workspace` — but rather
// than couple to that encoding, glob across all project directories
// since the UUID is unique. Returns false on any I/O error so callers
// fall back to launching `claude` fresh.
func claudeTranscriptExists(stateHome string, env map[string]string, uuid string) bool {
	return harness.ClaudeTranscriptFor(stateHome, env, uuid) != ""
}

func (h *handlers) wsShell(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if err := h.sessions.AttachShell(r.Context(), sess, w, r, sess.WorkspaceDir()); err != nil {
		h.reconcileAfterAttach(r.Context(), sess)
	}
}

// Settings — backed by the user-level config file at
// $XDG_CONFIG_HOME/kanban/config.toml. Empty values mean "no user override".

type settingsResp struct {
	Harness               string `json:"harness"`
	WorktreesRoot         string `json:"worktrees_root"`
	WorktreesRootResolved string `json:"worktrees_root_resolved"`
	WorktreesRootLocked   bool   `json:"worktrees_root_locked"`
	SignCommits           bool   `json:"sign_commits"`
}

func (h *handlers) settingsResponse() settingsResp {
	id, _ := harness.ReadUserHarness()
	return settingsResp{
		Harness:               id,
		WorktreesRoot:         readUserWorktreesRoot(),
		WorktreesRootResolved: h.config.WorktreesDir(),
		WorktreesRootLocked:   h.config.HasWorktreesDirOverride(),
		SignCommits:           readUserSignCommits(),
	}
}

// readUserSignCommits reports whether the user opted kanban into commit signing
// ([git].sign_commits in the user config). Defaults false.
func readUserSignCommits() bool {
	g := kanbantoml.Load("").Git
	return g != nil && g.SignCommits != nil && *g.SignCommits
}

func (h *handlers) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, h.settingsResponse())
}

type updateSettingsReq struct {
	Harness       *string `json:"harness"`
	WorktreesRoot *string `json:"worktrees_root"`
	SignCommits   *bool   `json:"sign_commits"`
}

func (h *handlers) updateSettings(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[updateSettingsReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.Harness != nil {
		id := *req.Harness
		if id != "" && !harness.IsKnown(id) {
			h.httpError(w, fmt.Errorf("unknown harness %q", id), 400)
			return
		}
		if err := harness.WriteUserHarness(id); err != nil {
			h.httpError(w, err, 500)
			return
		}
	}
	if req.WorktreesRoot != nil {
		if h.config.HasWorktreesDirOverride() {
			h.httpError(w, errors.New("worktrees root is locked by --worktrees-dir or $KANBAN_WORKTREES_DIR"), http.StatusConflict)
			return
		}
		root := strings.TrimSpace(*req.WorktreesRoot)
		if err := kanbantoml.WriteUserWorktreesRoot(root); err != nil {
			h.httpError(w, err, 500)
			return
		}
	}
	if req.SignCommits != nil {
		if err := kanbantoml.WriteUserSignCommits(*req.SignCommits); err != nil {
			h.httpError(w, err, 500)
			return
		}
		git.SetCommitSigning(*req.SignCommits)
	}
	writeJSON(w, 200, h.settingsResponse())
}

func readUserWorktreesRoot() string {
	f := kanbantoml.Load("")
	if f.Worktrees == nil || f.Worktrees.Root == nil {
		return ""
	}
	return *f.Worktrees.Root
}

// harnessEntry is one row of GET /api/harnesses. Default marks the harness
// a session without its own choice launches for the requested board. Binary,
// Version, and Error report the resolved agent CLI binary and its --version
// output (cached).
type harnessEntry struct {
	harness.Harness
	Default bool   `json:"default,omitempty"`
	Binary  string `json:"binary,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// listHarnesses returns the harness registry. With ?board=<id> the entry the
// board's sessions fall back to (user config, then the repo's .kanban.toml,
// then the built-in default) is flagged "default": true.
func (h *handlers) listHarnesses(w http.ResponseWriter, r *http.Request) {
	defaultID := ""
	if raw := r.URL.Query().Get("board"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			h.httpError(w, errors.New("board must be a numeric id"), 400)
			return
		}
		board, err := h.store.GetBoard(r.Context(), id)
		if err != nil {
			h.httpError(w, err, 404)
			return
		}
		defaultID = harness.Resolve(board.RepoPath).ID
	}
	probed := harness.ProbeAll(r.Context())
	out := make([]harnessEntry, len(harness.Registry))
	for i, hr := range harness.Registry {
		info := probed[hr.ID]
		out[i] = harnessEntry{
			Harness: hr,
			Default: hr.ID == defaultID,
			Binary:  info.Binary,
			Version: info.Version,
			Error:   info.Error,
		}
	}
	writeJSON(w, 200, out)
}

type updateSessionHarnessReq struct {
	Harness string `json:"harness"`
}

// updateSessionHarness picks the agent harness for one session ("" returns
// it to the user/project default). If the session's agent is running a
// different harness than the one it now resolves to, that agent is stopped
// so the next attach starts the new harness; the container, worktree and
// shell stay up.
//
// It does not enforce director.harness_limits because it never starts an
// agent — it only stops a running one when the harness changes, so it can
// never push a harness past its cap. Starting a worker through
// POST /api/boards/{id}/run enforces both max_sessions and harness_limits.
func (h *handlers) updateSessionHarness(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[updateSessionHarnessReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	next := strings.TrimSpace(req.Harness)
	if next != "" && !harness.IsKnown(next) {
		h.httpError(w, fmt.Errorf("unknown harness %q", next), 400)
		return
	}
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	fresh, err := h.setSessionHarness(r.Context(), sess, next)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, err, 404)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, fresh)
}

// setSessionHarness stores a session's harness pick (a known id, or "" for
// the default) and stops its agent if that runs a different harness than
// the session now resolves to. It also clears a Codex model override when
// the new harness does not support model selection. It returns the session
// as stored.
func (h *handlers) setSessionHarness(ctx context.Context, sess *db.Session, next string) (*db.Session, error) {
	repoPath := ""
	if board, err := h.boardForSession(ctx, sess); err == nil && board != nil {
		repoPath = board.RepoPath
	}
	changed := next != sess.Harness
	if changed {
		if err := h.store.UpdateSessionHarness(ctx, sess.ID, next); err != nil {
			return nil, err
		}
	}
	wantHarness := harness.ForSession(next, repoPath).ID
	modelCleared := false
	if !harness.Get(wantHarness).SupportsModel() && sess.Model != "" {
		if err := h.store.UpdateSessionModel(ctx, sess.ID, ""); err != nil {
			return nil, err
		}
		modelCleared = true
	}
	// Compare against the harness the session effectively runs now: the
	// running agent's launch harness if there is one, else the session's
	// configured/default harness. A changed pick cancels any auto-review even
	// when the worker agent isn't running.
	oldHarness := harness.ForSession(sess.Harness, repoPath).ID
	if runningHarness, running := h.sessions.AgentHarness(sess.ID); running && runningHarness != "" {
		oldHarness = runningHarness
	}
	if oldHarness != wantHarness {
		h.cancelDeferredFinishForStop(sess.ID)
	}
	stopped := h.sessions.StopAgentUnless(ctx, sess.ID, wantHarness)
	if changed || modelCleared || stopped {
		h.publishSessionUpdated(ctx, sess.ID)
	}
	return h.store.GetSession(ctx, sess.ID)
}

// sessionModelDefault is the reserved model value that clears a session's
// model override, returning it to the configured Codex worker model.
const sessionModelDefault = "default"

// validateSessionModel rejects a model override that would smuggle extra
// words into the agent's argv as the value of --model: one starting with "-"
// would parse as a flag, and one containing whitespace would split into
// several arguments. The caller has already trimmed surrounding whitespace.
func validateSessionModel(model string) error {
	if strings.HasPrefix(model, "-") {
		return fmt.Errorf("model %q must not start with '-'", model)
	}
	if strings.ContainsFunc(model, unicode.IsSpace) {
		return fmt.Errorf("model %q must not contain whitespace", model)
	}
	return nil
}

// setSessionModel stores a non-empty per-session model override for a Codex
// session, or clears it when next is the reserved word sessionModelDefault.
// If the session's agent is already running, it is stopped rather than left
// running the old model while the row advertises the new one; the caller
// starts the agent again with the requested model.
func (h *handlers) setSessionModel(ctx context.Context, sess *db.Session, next string) (*db.Session, error) {
	next = strings.TrimSpace(next)
	if next == sessionModelDefault {
		next = ""
	}
	if next == sess.Model {
		return sess, nil
	}
	if err := h.store.UpdateSessionModel(ctx, sess.ID, next); err != nil {
		return nil, err
	}
	stopped := false
	if h.sessions.AgentRunning(sess.ID) {
		h.cancelDeferredFinishForStop(sess.ID)
		stopped = h.sessions.StopAgentUnless(ctx, sess.ID, "")
	}
	if stopped {
		h.publishSessionUpdated(ctx, sess.ID)
	}
	return h.store.GetSession(ctx, sess.ID)
}

// helpers

func pathID(r *http.Request) int64 {
	v := r.PathValue("id")
	id, _ := strconv.ParseInt(v, 10, 64)
	return id
}

// decodeBody is the single funnel for JSON request bodies. Centralizing the
// size cap here keeps every handler bounded; h.httpError turns the resulting
// *http.MaxBytesError into 413.
func decodeBody[T any](r *http.Request) (T, error) {
	var v T
	if r.Body == nil {
		return v, io.EOF
	}
	r.Body = http.MaxBytesReader(nil, r.Body, maxJSONBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return v, err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return v, io.EOF
	}
	err = json.Unmarshal(body, &v)
	return v, err
}

// decodeOptionalBody decodes a body when present, treating an empty body as
// the zero value.
func decodeOptionalBody[T any](r *http.Request) (T, error) {
	v, err := decodeBody[T](r)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return v, err
}

// ActorHeader names who is making a request, such as the director, so the
// activity it causes can be told apart from the user's.
const ActorHeader = "X-Kanban-Actor"

// SessionIDHeader identifies a worker session calling back into the server
// (populated by the CLI from $KANBAN_SESSION_ID).
const SessionIDHeader = "X-Kanban-Session-ID"

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeSSEHeaders sets the standard Server-Sent Events response headers.
// Call before the first Flush on any SSE handler.
func writeSSEHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
}

// httpError writes a JSON error response and, for 5xx codes, files a kanban
// ticket via the reporter (a no-op when the reporter is disabled or nil).
// 4xx codes are user/client errors and are not reported.
//
// 502 Bad Gateway is the one 5xx we skip: it means an upstream dependency (the
// GitHub API) was unreachable — a transient outage or the operator being
// offline, not a server bug. Reporting it just spams the errors board with a
// recurring ticket every time GitHub hiccups.
func (h *handlers) httpError(w http.ResponseWriter, err error, code int) {
	// Client disconnected mid-request — nobody to respond to, and not a
	// server bug worth reporting.
	if errors.Is(err, context.Canceled) {
		return
	}
	if maxBytes, ok := errors.AsType[*http.MaxBytesError](err); ok {
		code = http.StatusRequestEntityTooLarge
		err = fmt.Errorf("request body too large (limit %d bytes)", maxBytes.Limit)
	}
	log.Printf("http %d: %v", code, err)
	writeJSON(w, code, map[string]string{"error": err.Error()})
	if code >= 500 && code != http.StatusBadGateway && h.reporter != nil {
		h.reporter.Capture(context.Background(), "http", err)
	}
}

type reportFrontendErrorReq struct {
	Message   string            `json:"message"`
	Stack     string            `json:"stack"`
	Source    string            `json:"source"`
	URL       string            `json:"url"`
	UserAgent string            `json:"user_agent"`
	Meta      map[string]string `json:"meta"`
}

// reportFrontendError accepts error reports from the React app's
// ErrorBoundary, global React Query onError, window error/unhandledrejection
// listeners, and the long-task observer. Always returns 204.
//
// Every accepted report is also logged to the server's default logger so it
// shows up in the server log (journalctl for the systemd unit) regardless of whether the errreport ticket
// reporter is enabled — that's the path operators rely on to see UI errors
// without having to ask the user to open DevTools.
func (h *handlers) reportFrontendError(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[reportFrontendErrorReq](r)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			h.httpError(w, err, http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if req.Message != "" {
		source := strings.TrimSpace(req.Source)
		if source == "" {
			source = "frontend"
		}
		logClientError(source, req)
		if h.reporter != nil {
			meta := map[string]string{
				"url":        req.URL,
				"user_agent": req.UserAgent,
			}
			for k, v := range req.Meta {
				if _, taken := meta[k]; taken {
					continue
				}
				meta[k] = v
			}
			h.reporter.Report(r.Context(), source, req.Message, req.Stack, meta)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// Caps applied before logging so a malicious or runaway client can't fill the
// container's log volume with a single multi-megabyte payload.
const (
	clientLogMessageMax = 1024
	clientLogStackMax   = 8192
	clientLogFieldMax   = 512
)

// logClientError writes a single-line summary plus the (truncated) stack to
// the default logger. Free-text fields are emitted via %q so embedded
// newlines/quotes can't break the one-line-per-event grep contract.
func logClientError(source string, req reportFrontendErrorReq) {
	msg := truncate(req.Message, clientLogMessageMax)
	url := truncate(req.URL, clientLogFieldMax)
	ua := truncate(req.UserAgent, clientLogFieldMax)
	stack := truncate(req.Stack, clientLogStackMax)
	if stack == "" {
		log.Printf("client error: source=%s url=%s ua=%q message=%q", source, url, ua, msg)
		return
	}
	log.Printf("client error: source=%s url=%s ua=%q message=%q\n%s", source, url, ua, msg, stack)
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "...[truncated]"
}

// fsCheck reports whether a host path is visible to the kanban server and, if
// so, whether it looks like a git repo. Paths outside the kanban container's
// mounts return "unknown" — they may still be valid host paths that dockerd
// can mount; we just can't see them from here.
func (h *handlers) fsCheck(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		h.httpError(w, errors.New("path required"), 400)
		return
	}
	state := "unknown"
	if info, err := os.Stat(path); err == nil {
		if info.IsDir() {
			if g, err := os.Stat(filepath.Join(path, ".git")); err == nil && (g.IsDir() || g.Mode().IsRegular()) {
				state = "git"
			} else {
				state = "not_git"
			}
		} else {
			state = "not_git"
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"state": state})
}

// Plans
//
// resolvePlansDir gives a session-scoped absolute path for the configured
// plans directory. An absolute config value (the default `~/.claude/plans`
// post-expansion) is shared globally; a relative one (e.g. `./plans`) is
// joined onto the agent's working directory so each ticket gets its own
// plans — and so a monorepo board finds the plans the agent wrote from
// inside its project_dir rather than looking at the repo root.
func (h *handlers) resolvePlansDir(ctx context.Context, sess *db.Session) string {
	dir := h.config.PlansDir()
	if sess.WorktreePath == "" {
		return dir
	}
	return plansDirUnder(dir, h.sessionProjectRoot(ctx, sess))
}

// plansDirUnder joins a relative plans dir onto root, leaving an absolute one
// (and an empty root) alone.
func plansDirUnder(configured, root string) string {
	if filepath.IsAbs(configured) || root == "" {
		return configured
	}
	return filepath.Join(root, configured)
}

type planMeta struct {
	Name    string    `json:"name"`
	ModTime time.Time `json:"mod_time"`
	Size    int64     `json:"size"`
}

// listSessionPlans returns the markdown files in the session's plans
// directory. A missing directory is treated as "no plans" and returns an
// empty list — the frontend uses an empty response as its "hide the tab"
// signal, so 404-on-missing-dir would be hostile.
func (h *handlers) listSessionPlans(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	dir := h.resolvePlansDir(r.Context(), sess)
	plans := []planMeta{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, 200, plans)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		plans = append(plans, planMeta{
			Name:    e.Name(),
			ModTime: info.ModTime(),
			Size:    info.Size(),
		})
	}
	writeJSON(w, 200, plans)
}

// getSessionPlan returns one plan file's raw markdown bytes. Rejects
// names containing path separators or `..` so the handler can never
// escape resolvePlansDir.
func (h *handlers) getSessionPlan(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	name := r.PathValue("name")
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		h.httpError(w, errors.New("invalid plan name"), 400)
		return
	}
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	full := filepath.Join(h.resolvePlansDir(r.Context(), sess), name)
	data, err := os.ReadFile(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			h.httpError(w, errors.New("plan not found"), 404)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

type sessionDiff struct {
	Base  string `json:"base"`
	Patch string `json:"patch"`
}

// getSessionDiff returns a unified diff of the session worktree against the
// point where its branch diverged from the board's base branch (committed plus
// uncommitted tracked changes — see git.DiffAgainstBase). A session without a
// worktree returns an empty patch rather than an error so the frontend can
// render a "no changes" state.
func (h *handlers) getSessionDiff(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if sess.WorktreePath == "" {
		writeJSON(w, 200, sessionDiff{})
		return
	}
	if _, err := os.Stat(sess.WorktreePath); errors.Is(err, os.ErrNotExist) {
		writeJSON(w, 200, sessionDiff{})
		return
	}
	board, err := h.boardForSession(r.Context(), sess)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	patch, err := git.DiffAgainstBase(sess.WorktreePath, board.BaseBranch)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, sessionDiff{Base: board.BaseBranch, Patch: patch})
}

type sessionFile struct {
	Path     string `json:"path"`
	Contents string `json:"contents"`
}

// getSessionFile returns the current working-tree contents of a single file in
// the session worktree — the "new" side of GET /api/sessions/{id}/diff — so the
// diff viewer can show a whole-file "View file" view (like GitHub's) instead of
// just the hunks. The `path` query parameter must name a file inside the
// worktree; anything missing or outside it returns 404.
func (h *handlers) getSessionFile(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	path := r.URL.Query().Get("path")
	if path == "" {
		h.httpError(w, errors.New("path query parameter is required"), 400)
		return
	}
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if sess.WorktreePath == "" {
		h.httpError(w, errors.New("session has no worktree"), 404)
		return
	}
	contents, err := git.ReadWorktreeFile(sess.WorktreePath, path)
	if err != nil {
		h.httpError(w, fmt.Errorf("file not found: %s", path), 404)
		return
	}
	writeJSON(w, 200, sessionFile{Path: path, Contents: contents})
}

type sessionFileDiff struct {
	Path        string `json:"path"`
	OldContents string `json:"old_contents"`
	NewContents string `json:"new_contents"`
}

// getSessionFileDiff returns both sides of a single changed file — the base
// version (from the merge-base the patch is computed against) and the current
// working-tree version — so the diff viewer can render expandable surrounding
// context (GitHub's "expand up/down") instead of just the patch's few context
// lines. `path` names the current file; `old_path` is the pre-rename path when
// it differs (the diff's `prevName`), defaulting to `path`. A side that doesn't
// exist at its ref comes back empty — an empty `old_contents` means a new file,
// an empty `new_contents` a deleted one. Only when *both* are empty (the path is
// in neither tree) is it a 404.
func (h *handlers) getSessionFileDiff(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	path := r.URL.Query().Get("path")
	if path == "" {
		h.httpError(w, errors.New("path query parameter is required"), 400)
		return
	}
	oldPath := r.URL.Query().Get("old_path")
	if oldPath == "" {
		oldPath = path
	}
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if sess.WorktreePath == "" {
		h.httpError(w, errors.New("session has no worktree"), 404)
		return
	}
	board, err := h.boardForSession(r.Context(), sess)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}

	// A missing side is expected (new/deleted file) and maps to empty contents;
	// only a path present in neither tree is a genuine 404.
	newContents, newErr := git.ReadWorktreeFile(sess.WorktreePath, path)
	oldContents, oldErr := git.ReadBaseFile(sess.WorktreePath, board.BaseBranch, oldPath)
	if newErr != nil && oldErr != nil {
		h.httpError(w, fmt.Errorf("file not found: %s", path), 404)
		return
	}
	writeJSON(w, 200, sessionFileDiff{Path: path, OldContents: oldContents, NewContents: newContents})
}
