package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// sessionHarnessForBoard resolves the fallback harness at most once per
// board in a poll. Old rows have no stored harness; resolving them one by
// one rereads the same user and project config for every row.
// See REGRESSIONS.md: "Hot session polls must not redo per-row work".
func sessionHarnessForBoard(repoPath string) func(string) string {
	var fallback string
	return func(id string) string {
		if harness.IsKnown(id) {
			return id
		}
		if fallback == "" {
			fallback = harness.Resolve(repoPath).ID
		}
		return fallback
	}
}

// listBoardSessions returns a board's sessions, each with its live agent
// activity and the harness it runs: GET /api/boards/{id}/sessions.
func (h *handlers) listBoardSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := h.store.ListSessionsByBoard(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	repoPath, projectPath := "", ""
	if b, err := h.store.GetBoard(r.Context(), pathID(r)); err == nil {
		repoPath = b.RepoPath
		projectPath = boardProjectPath(b)
	}
	type row struct {
		db.Session
		AgentRunning bool `json:"agent_running"`
		// AgentHarness is the harness its running agent was started with,
		// else the one its agent would start with.
		AgentHarness string `json:"agent_harness"`
		// AgentModel is the requested model override or, for a harness with
		// a model default, the configured model its agent would run.
		AgentModel   string     `json:"agent_model,omitempty"`
		Activity     string     `json:"activity"`
		LastOutputAt *time.Time `json:"last_output_at,omitempty"`
		IdleSeconds  int64      `json:"idle_seconds,omitempty"`
	}
	resolveHarness := sessionHarnessForBoard(repoPath)
	// Load the merged model config once, even on a board with mixed harnesses.
	// See REGRESSIONS.md: "Hot session polls must not redo per-row work".
	var modelConfig *kanbantoml.HarnessSection
	var modelConfigLoaded bool
	out := make([]row, 0, len(sessions))
	for _, s := range sessions {
		id, running := h.sessions.AgentHarness(s.ID)
		if !running {
			id = resolveHarness(s.Harness)
		}
		model := ""
		if harness.Get(id).SupportsModel() {
			model = strings.TrimSpace(s.Model)
			if model == "" {
				if !modelConfigLoaded {
					modelConfig = kanbantoml.LoadFrom(repoPath, projectPath).Harness
					modelConfigLoaded = true
				}
				model = harness.WorkerModelFromConfig(modelConfig, id)
			}
		}
		s.Status = h.sessionViewStatus(&s)
		info := h.sessionActivityInfo(&s)
		s.Activity = info.State
		out = append(out, row{
			Session:      s,
			AgentRunning: info.AgentRunning,
			AgentHarness: id,
			AgentModel:   model,
			Activity:     info.State,
			LastOutputAt: info.LastOutputAt,
			IdleSeconds:  info.IdleSeconds,
		})
	}
	writeJSON(w, 200, out)
}

// sendSession types a message into a session's running agent.
func (h *handlers) sendSession(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[sendReq](r)
	if err != nil || strings.TrimSpace(req.Text) == "" {
		h.httpError(w, errors.New("text is required"), 400)
		return
	}
	if err := h.sessions.SendAgent(pathID(r), req.Text); err != nil {
		h.httpError(w, err, 409)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sessionLog returns the last ?n= messages of a session's Claude Code
// conversation: its prompts and what it said, without tool calls.
func (h *handlers) sessionLog(w http.ResponseWriter, r *http.Request) {
	sess, err := h.store.GetSession(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	state := h.sessions.SessionSandboxState(r.Context(), sess)
	path := harness.ClaudeTranscriptFor(state.Home, state.Env, sess.ClaudeSessionID)
	if path == "" {
		writeJSON(w, 200, []harness.Turn{})
		return
	}
	turns, err := harness.ClaudeTail(path, queryInt(r, "n", 10))
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, turns)
}

// sessionScreen returns a session agent's recent terminal output as readable
// plain text, rendered through a terminal emulator at the PTY's size so
// full-screen TUIs (cursor positioning, alternate screen, redraws) come out as
// the screen a person would see.
// See REGRESSIONS.md: "Session screen text comes from terminal state, not escape stripping"
func (h *handlers) sessionScreen(w http.ResponseWriter, r *http.Request) {
	raw, cols, rows, err := h.sessions.AgentScreenSize(pathID(r))
	h.writeScreen(w, r, raw, cols, rows, err)
}

func (h *handlers) directorScreen(w http.ResponseWriter, r *http.Request) {
	raw, cols, rows, err := h.director.ScreenSize(pathID(r))
	h.writeScreen(w, r, raw, cols, rows, err)
}
