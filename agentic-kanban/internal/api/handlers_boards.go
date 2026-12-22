package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/slug"
)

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
	// Adopt existing files now, while the board has no tickets. Left to the
	// next rescan, tickets created meanwhile read as deleted from the files.
	// A repo without files waits for it: the rescan writes them from the
	// database. See REGRESSIONS.md: "A new board is mirrored before it has tickets".
	if h.reboard != nil && hasBoardFiles(board) {
		if err := h.reboard(r.Context(), board); err != nil {
			log.Printf("create board %d: adopt in filesync: %v", board.ID, err)
		}
	}
	h.invalidateInsights()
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
	// MaxSessions and HarnessLimits change director.max_sessions and merge
	// into director.harness_limits in .board/board.json.
	MaxSessions   *int            `json:"max_sessions"`
	HarnessLimits *map[string]int `json:"harness_limits"`
	// ResourceMinMemoryGB merges into resource_min_memory_gb in
	// .board/board.json; 0 removes a resource.
	ResourceMinMemoryGB map[string]float64 `json:"resource_min_memory_gb"`
}

func (h *handlers) updateBoard(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	row, err := h.store.GetBoard(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	oldRoot := filesync.Root(row)
	req, err := decodeBody[updateBoardReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.MaxSessions != nil || req.HarnessLimits != nil {
		limitReq := director.Settings{MaxSessions: req.MaxSessions, HarnessLimits: req.HarnessLimits}
		if err := limitChangeUserOnly(r, id, limitReq); err != nil {
			h.httpError(w, err, http.StatusForbidden)
			return
		}
	}
	// The job memory guard is checked here, ahead of every change, so that a
	// refused request changes nothing.
	var memoryFiles *board.Store
	if len(req.ResourceMinMemoryGB) > 0 {
		if err := memoryGuardChangeAllowed(r); err != nil {
			h.httpError(w, err, http.StatusForbidden)
			return
		}
		memoryFiles, err = openForMemoryGuard(oldRoot, req.ResourceMinMemoryGB)
		if err != nil {
			h.httpError(w, err, 400)
			return
		}
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			h.httpError(w, errors.New("name cannot be empty"), 400)
			return
		}
		row.Name = name
	}
	if req.RepoPath != nil {
		row.RepoPath = strings.TrimSpace(*req.RepoPath)
	}
	if req.MountPath != nil {
		row.MountPath = strings.TrimSpace(*req.MountPath)
	}
	if row.RepoPath == "" && row.MountPath == "" {
		h.httpError(w, errors.New("at least one of repo_path or mount_path required"), 400)
		return
	}
	if req.ProjectDir != nil {
		row.ProjectDir = strings.TrimSpace(*req.ProjectDir)
	}
	// Re-validate on every update, not just when project_dir itself changes:
	// setting mount_path on a board that already has a project_dir is the
	// same invalid pair arrived at from the other side.
	projectDir, err := session.ValidateProjectDir(row.ProjectDir, row.RepoPath, row.MountPath)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	row.ProjectDir = projectDir
	if req.WorktreeRoot != nil {
		row.WorktreeRoot = strings.TrimSpace(*req.WorktreeRoot)
	}
	if req.BaseBranch != nil {
		base := strings.TrimSpace(*req.BaseBranch)
		if base == "" {
			h.httpError(w, errors.New("base_branch cannot be empty"), 400)
			return
		}
		row.BaseBranch = base
	}
	if req.BranchPrefix != nil {
		row.BranchPrefix = strings.TrimSpace(*req.BranchPrefix)
	}
	if req.GitAuthorName != nil {
		row.GitAuthorName = strings.TrimSpace(*req.GitAuthorName)
	}
	if req.GitAuthorEmail != nil {
		row.GitAuthorEmail = strings.TrimSpace(*req.GitAuthorEmail)
	}
	if req.MaxSessions != nil || (req.HarnessLimits != nil && len(*req.HarnessLimits) > 0) {
		if h.director == nil {
			h.httpError(w, errors.New("director is not available"), http.StatusServiceUnavailable)
			return
		}
		limits := director.Settings{MaxSessions: req.MaxSessions, HarnessLimitChanges: req.HarnessLimits}
		if _, err := h.director.SetLimits(r.Context(), id, limits); err != nil {
			h.httpError(w, err, 400)
			return
		}
	}
	if memoryFiles != nil {
		if err := memoryFiles.SetResourceMinMemory(req.ResourceMinMemoryGB); err != nil {
			h.httpError(w, err, 400)
			return
		}
	}
	if err := h.store.UpdateBoard(r.Context(), row); err != nil {
		h.httpError(w, err, 500)
		return
	}
	if filesync.Root(row) != oldRoot && h.reboard != nil {
		if err := h.reboard(r.Context(), row); err != nil {
			log.Printf("update board %d: reboard: %v", id, err)
		}
	}
	h.invalidateInsights()
	writeJSON(w, 200, h.decorateBoard(row))
}

// openForMemoryGuard opens the board files under root for a change to
// resource_min_memory_gb, refusing bad values and files that don't load.
func openForMemoryGuard(root string, changes map[string]float64) (*board.Store, error) {
	if err := board.ValidateResourceMinMemory(changes); err != nil {
		return nil, err
	}
	if root == "" {
		return nil, errors.New("board has no directory to keep board.json in")
	}
	return board.Open(root)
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
	h.invalidateInsights()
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
	byTicket := h.decorateTicketsWithSessions(tickets, sessions)
	h.decorateTicketsWithProgress(r.Context(), board, cols, tickets, sessions, byTicket, h.liveAutoReviewSnapshots())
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

// hasBoardFiles reports whether b's root already holds a .board/ directory.
func hasBoardFiles(b *db.Board) bool {
	root := filesync.Root(b)
	if root == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(root, board.Dir))
	return err == nil
}
