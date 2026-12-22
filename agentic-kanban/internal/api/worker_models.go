package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/jsonc"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// See REGRESSIONS.md: "Turnaround needs dispatch and observed intervals".
func (h *handlers) recordWorkerDispatch(b *db.Board, t *db.Ticket, driver string, at time.Time) {
	root := filesync.Root(b)
	if root == "" {
		return
	}
	fs, err := board.Open(root)
	if err != nil {
		return
	}
	_, err = fs.Update(t.Slug, filesync.Actor, func(ft *board.Ticket) error {
		ft.History = append(ft.History, board.Event{
			At: at, Kind: board.EventDispatched, Actor: filesync.Actor,
			Harness: driver, TaskCategory: board.TicketCategory(t.Labels),
		})
		return nil
	})
	if err != nil {
		log.Printf("record worker dispatch for ticket %d: %v", t.ID, err)
		return
	}
	h.invalidateInsights()
}

type workerModelsResponse struct {
	Harness        string   `json:"harness"`
	RequestedModel string   `json:"requested_model,omitempty"`
	ObservedModels []string `json:"observed_models"`
}

func (h *handlers) workerModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sess, err := h.store.GetSession(ctx, pathID(r))
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	b, err := h.boardForSession(ctx, sess)
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	driver := harness.ForSession(sess.Harness, b.RepoPath).ID
	if h.sessions != nil {
		if active, ok := h.sessions.AgentHarness(sess.ID); ok {
			driver = active
		}
	}
	result := workerModelsResponse{Harness: driver, ObservedModels: []string{}}
	if harness.Get(driver).SupportsModel() {
		result.RequestedModel = strings.TrimSpace(sess.Model)
		if result.RequestedModel == "" {
			result.RequestedModel = harness.ModelForFrom(b.RepoPath, boardProjectPath(b), driver)
		}
	}
	if driver == "codex" || driver == "opencode" {
		evidence, err := h.store.SessionModelEvidence(ctx, sess.ID)
		if err != nil {
			h.httpError(w, err, http.StatusInternalServerError)
			return
		}
		for _, row := range evidence {
			for _, model := range turnObservedModels(row) {
				if !slices.Contains(result.ObservedModels, model) {
					result.ObservedModels = append(result.ObservedModels, model)
				}
			}
		}
		slices.Sort(result.ObservedModels)
	}
	if driver == "opencode" {
		result.RequestedModel, err = h.requestedOpencodeModelForSession(ctx, sess, b)
		if err != nil {
			h.httpError(w, err, http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusOK, result)
}

// The requested OpenCode model comes from the inline config when it is
// supplied; return only the model field, never the surrounding config.
func (h *handlers) requestedOpenCodeModel(ctx context.Context, b *db.Board) (string, error) {
	file := kanbantoml.LoadFrom(b.RepoPath, boardProjectPath(b))
	vars, err := h.store.GetBoardEnvVars(ctx, b.ID)
	if err != nil {
		return "", err
	}
	inline, overridden := vars[harness.OpencodeConfigEnv]
	if !overridden && file.Sandbox != nil {
		inline, overridden = file.Sandbox.Env[harness.OpencodeConfigEnv]
	}
	if overridden {
		var cfg struct {
			Model string `json:"model"`
		}
		if json.Unmarshal(jsonc.Strip([]byte(inline)), &cfg) == nil {
			return cfg.Model, nil
		}
		return "", nil
	}
	if file.Harness != nil && file.Harness.OpencodeModel != nil && *file.Harness.OpencodeModel != "" {
		return *file.Harness.OpencodeModel, nil
	}
	return harness.OpencodeDefaultModel, nil
}
