package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
)

// workerLimitView is one global cap (null when unset) and the workers it
// counts now, on all boards.
type workerLimitView struct {
	Used  int  `json:"used"`
	Limit *int `json:"limit"`
}

type workerLimitsView struct {
	Total     workerLimitView            `json:"total"`
	Harnesses map[string]workerLimitView `json:"harnesses"`
}

// workerLimitsReq changes the global caps it names. A null removes a cap; one
// that is left out stays as it is.
type workerLimitsReq struct {
	Total     json.RawMessage `json:"total"`
	Harnesses map[string]*int `json:"harnesses"`
}

// command is the CLI command that makes the same change.
func (req workerLimitsReq) command() string {
	parts := []string{"kanban worker-limits set"}
	if len(req.Total) > 0 {
		total := string(req.Total)
		if total == "null" {
			total = "none"
		}
		parts = append(parts, "--total "+total)
	}
	for _, id := range slices.Sorted(maps.Keys(req.Harnesses)) {
		n := "none"
		if limit := req.Harnesses[id]; limit != nil {
			n = strconv.Itoa(*limit)
		}
		parts = append(parts, "--harness "+id+"="+n)
	}
	return strings.Join(parts, " ")
}

// apply returns caps with the request's changes.
func (req workerLimitsReq) apply(caps board.WorkerCaps) (board.WorkerCaps, error) {
	if len(req.Total) == 0 && len(req.Harnesses) == 0 {
		return caps, errors.New("nothing to change: give total or harnesses")
	}
	if len(req.Total) > 0 {
		var total *int
		if err := json.Unmarshal(req.Total, &total); err != nil {
			return caps, errors.New("total must be a whole number, or null for no limit")
		}
		if total != nil && *total < 0 {
			return caps, errors.New("total can't be negative: use 0 to allow no workers, or null for no limit")
		}
		caps.Total = total
	}
	harnesses := maps.Clone(caps.Harnesses)
	if harnesses == nil {
		harnesses = map[string]int{}
	}
	for id, limit := range req.Harnesses {
		switch {
		case !harness.IsKnown(id):
			return caps, fmt.Errorf("unknown harness %q", id)
		case limit == nil:
			delete(harnesses, id)
		case *limit < 0:
			return caps, fmt.Errorf("the limit for %s can't be negative: use 0 to allow no workers, or null for no limit", id)
		default:
			harnesses[id] = *limit
		}
	}
	caps.Harnesses = harnesses
	return caps, nil
}

func (h *handlers) workerLimits(w http.ResponseWriter, r *http.Request) {
	h.writeWorkerLimits(r.Context(), w)
}

func (h *handlers) writeWorkerLimits(ctx context.Context, w http.ResponseWriter) {
	caps, err := h.store.WorkerCaps(ctx)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	running := h.sessions.WorkersElsewhere(nil)
	v := workerLimitsView{
		Total:     workerLimitView{Used: len(running), Limit: caps.Total},
		Harnesses: map[string]workerLimitView{},
	}
	for _, hn := range harness.Registry {
		v.Harnesses[hn.ID] = workerLimitView{}
	}
	for id, limit := range caps.Harnesses {
		v.Harnesses[id] = workerLimitView{Limit: &limit}
	}
	for _, id := range running {
		view := v.Harnesses[id]
		view.Used++
		v.Harnesses[id] = view
	}
	writeJSON(w, http.StatusOK, v)
}

// setWorkerLimits changes the caps that count across all boards. Only the user
// may, as with a board's own caps.
func (h *handlers) setWorkerLimits(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[workerLimitsReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	req.Total = bytes.TrimSpace(req.Total)
	h.budget.Lock()
	defer h.budget.Unlock()
	caps, err := h.store.WorkerCaps(r.Context())
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	// Validated before the user check so that the command a refusal names
	// would work, and holds nothing but numbers and harness names.
	if caps, err = req.apply(caps); err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if userOnly(r, "change worker limits") != nil {
		h.httpError(w, limitChangeRefusal(r, req.command()), http.StatusForbidden)
		return
	}
	if err := h.store.SetWorkerCaps(r.Context(), caps); err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	h.writeWorkerLimits(r.Context(), w)
}

// agentStartCheck answers 204 when the session can start its agent,
// otherwise the 429 its terminal socket would get: a browser can't
// read why a socket was refused. The socket still decides.
func (h *handlers) agentStartCheck(w http.ResponseWriter, r *http.Request) {
	sess, err := h.store.GetSession(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	repoPath, projectPath := "", ""
	if b, err := h.boardForSession(r.Context(), sess); err == nil && b != nil {
		repoPath, projectPath = b.RepoPath, boardProjectPath(b)
	}
	if !h.sessions.AgentRunning(sess.ID) {
		want := harness.ForSession(sess.Harness, repoPath).ID
		if want == "agy" {
			model := strings.TrimSpace(sess.Model)
			if model == "" {
				model = harness.ModelForFrom(repoPath, projectPath, want)
			}
			if code, err := h.checkAgyQuota(r.Context(), model); err != nil {
				h.httpError(w, err, code)
				return
			}
		}
		if err := h.checkWorkerCaps(r.Context(), []db.Session{*sess}, want); err != nil {
			h.httpError(w, err, workerCapsStatus(err))
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
