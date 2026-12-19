package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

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
