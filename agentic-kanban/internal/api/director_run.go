package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/session"
)

// runTicket gives a ticket to a worker: POST /api/boards/{id}/run. It makes
// and starts the ticket's session if needed, sets its harness and model when
// asked for, then starts its agent on the prompt, or types the prompt into
// the agent if it's already running. The board's director.max_sessions caps
// the agents running at once and director.harness_limits those running each
// harness.
func (h *handlers) runTicket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	req, err := decodeBody[runTicketReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		h.httpError(w, errors.New("non-empty prompt is required"), http.StatusBadRequest)
		return
	}
	if err := validateRunTicketRequest(&req); err != nil {
		h.httpError(w, err, 400)
		return
	}
	if h.paused() {
		h.httpError(w, director.ErrPaused, http.StatusConflict)
		return
	}
	b, code, err := h.runBoard(ctx, pathID(r))
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	if err := h.directorMay(r, b.ID, board.ActWorkers); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	limits := h.directorLimits(ctx, b.ID)
	if err := applyWorkerHarness(&req, limits); err != nil {
		h.httpError(w, err, 400)
		return
	}
	t, err := h.findTicket(ctx, b.ID, req.Ticket)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if h.refuseAgentRunOnUntriaged(w, r, t.ID) {
		return
	}
	h.budget.Lock()
	defer h.budget.Unlock()
	sessions, err := h.store.ListSessionsByBoard(ctx, b.ID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	want := req.Harness
	var running []string
	var own []db.Session
	for _, s := range sessions {
		if s.TicketID == t.ID {
			own = append(own, s)
			if want == "" {
				want = harness.ForSession(s.Harness, b.RepoPath).ID
			}
			continue
		}
		if id, ok := h.sessions.AgentHarness(s.ID); ok {
			running = append(running, id)
		}
	}
	if want == "" {
		want = harness.Resolve(b.RepoPath).ID
	}
	if err := validateRunModel(want, req.Model); err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	quotas, err := h.usageLimits(ctx, true)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	l := quotas[want]
	if want == "agy" {
		l = l.ForModel(h.agyDispatchModel(b, own, req.Model))
	}
	if !l.Until.IsZero() {
		h.httpError(w, fmt.Errorf("%s %s", want, l.Status()), http.StatusTooManyRequests)
		return
	}
	if err := checkWorkerBudget(limits, running, want); err != nil {
		h.httpError(w, err, http.StatusTooManyRequests)
		return
	}
	if err := h.checkWorkerCaps(ctx, own, want); err != nil {
		h.httpError(w, err, workerCapsStatus(err))
		return
	}
	sess, err := h.sessions.Ensure(ctx, b, t)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	if req.Harness != "" {
		if sess, err = h.setSessionHarness(ctx, sess, req.Harness); err != nil {
			h.httpError(w, err, 500)
			return
		}
	}
	if req.Model != "" {
		if sess, err = h.setSessionModel(ctx, sess, req.Model); err != nil {
			h.httpError(w, err, 500)
			return
		}
	}
	if sess, err = h.sessions.Start(ctx, sess.ID); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.publishSessionUpdated(ctx, sess.ID)
	h.autoMoveToDoing(ctx, t.ID, doingFromAnyOpen)
	dispatchedAt := time.Now().UTC().Truncate(time.Second)
	resp := runTicketResp{Session: sess, Warning: h.storeEstimates(ctx, b, t.Slug)}
	want, resp.Started, err = h.dispatchTicketAgent(ctx, sess, want, req.Prompt)
	if err != nil {
		h.httpError(w, err, runSendStatus(err))
		return
	}
	h.recordWorkerDispatch(b, t, want, dispatchedAt)
	h.director.RecordWorkerStart(b.ID, time.Now())
	writeJSON(w, 200, resp)
}

// agyDispatchModel follows the same override rules as agentCommand and
// setSessionHarness. A prompt to an unchanged live agent uses its launch model.
func (h *handlers) agyDispatchModel(b *db.Board, own []db.Session, requested string) string {
	var override string
	if len(own) > 0 {
		s := &own[0]
		previous := harness.ForSession(s.Harness, b.RepoPath).ID
		if active, running := h.sessions.AgentHarness(s.ID); running {
			previous = active
		}
		if previous == "agy" {
			override = strings.TrimSpace(s.Model)
			next := requested
			if next == sessionModelDefault {
				next = ""
			}
			if requested == "" || next == override {
				if launched, running := h.sessions.AgentModel(s.ID); running {
					return launched
				}
			}
		}
	}
	switch requested {
	case "":
		if override != "" {
			return override
		}
	case sessionModelDefault:
	default:
		return requested
	}
	return harness.ModelForFrom(b.RepoPath, boardProjectPath(b), "agy")
}

// dispatchTicketAgent sends prompt to an already-running worker agent (marking
// any prior auto-review stale) or starts a fresh agent run on sess.
func (h *handlers) dispatchTicketAgent(ctx context.Context, sess *db.Session, want, prompt string) (string, bool, error) {
	if active, running := h.sessions.AgentHarness(sess.ID); running {
		if err := h.sessions.SendAgent(sess.ID, prompt); err != nil {
			return active, false, err
		}
		h.cancelReviewForNewTurn(sess.ID)
		return active, false, nil
	}
	harnessID, cmd, err := h.agentCommand(ctx, sess)
	if err != nil {
		return want, false, err
	}
	want = harnessID
	// On the command line when the harness takes it there, else typed in once
	// the agent is ready (SendAgent waits for its ReadyMarker).
	hn := harness.Get(harnessID)
	cmd, startPrompt := hn.WorkerStart(cmd, prompt)
	cmd, inArgv := hn.CommandWithPrompt(cmd, startPrompt)
	started, err := h.sessions.StartAgent(ctx, sess, harnessID, cmd, sess.WorkspaceDir())
	if err != nil {
		return want, false, err
	}
	if started {
		newRunID, _ := h.sessions.AgentMarker(sess.ID)
		h.cancelDeferredFinishForNewRun(sess.ID, newRunID)
		if !inArgv {
			return want, true, h.sessions.SendAgent(sess.ID, startPrompt)
		}
		return want, true, nil
	}
	// Started false: another request started the agent first, without the
	// prompt, and already carries the standing instruction or never will.
	if err := h.sessions.SendAgent(sess.ID, prompt); err != nil {
		return want, false, err
	}
	h.cancelReviewForNewTurn(sess.ID)
	return want, false, nil
}

// runBoard loads the board a run request targets, naming an unknown board and
// keeping storage failures as 500 rather than a bare 404.
func (h *handlers) runBoard(ctx context.Context, boardID int64) (*db.Board, int, error) {
	b, err := h.store.GetBoard(ctx, boardID)
	if err == nil {
		return b, 0, nil
	}
	if errors.Is(err, db.ErrNotFound) {
		return nil, 404, fmt.Errorf("board %d is not known yet (no such board in the database)", boardID)
	}
	return nil, 500, fmt.Errorf("load board %d: %w", boardID, err)
}

// applyWorkerHarness validates a run's requested harness against the
// board's fixed director.worker_harness, if any, and adopts it.
func applyWorkerHarness(req *runTicketReq, limits board.Director) error {
	fixed := limits.WorkerHarness
	if fixed == "" {
		return nil
	}
	if req.Harness != "" && req.Harness != fixed {
		return fmt.Errorf("workers on this board run %s (director.worker_harness in board.json), not %s", fixed, req.Harness)
	}
	req.Harness = fixed
	return nil
}

// checkWorkerBudget says whether one more worker running harness want fits
// the board's limits, given the harnesses of the other workers whose agents
// are running now. Sessions whose agent has exited aren't in running.
func checkWorkerBudget(limits board.Director, running []string, want string) error {
	if len(running) >= limits.MaxSessions {
		return fmt.Errorf("%d workers are running, the board's limit (director.max_sessions in board.json): wait for one to finish or stop one", len(running))
	}
	limit, ok := limits.HarnessLimit(want)
	if !ok {
		return nil
	}
	n := 0
	for _, id := range running {
		if id == want {
			n++
		}
	}
	if n >= limit {
		return fmt.Errorf("%d %s workers are running, the board's limit for %s (director.harness_limits in board.json): wait for one to finish, stop one, or pick another harness", n, want, want)
	}
	return nil
}

// workerCapError is a start refused by a global worker cap.
type workerCapError struct{ error }

func workerCapsStatus(err error) int {
	if _, ok := errors.AsType[workerCapError](err); ok {
		return http.StatusTooManyRequests
	}
	return http.StatusInternalServerError
}

// checkWorkerCaps says whether one more worker running harness want fits the
// caps that count across all boards. own is the session(s) it would run in:
// they don't count against it, and one already running want takes no new slot.
// The caller holds h.budget until the agent has started, so two boards can't
// both take the last slot.
func (h *handlers) checkWorkerCaps(ctx context.Context, own []db.Session, want string) error {
	caps, err := h.store.WorkerCaps(ctx)
	if err != nil {
		return fmt.Errorf("read global worker limits: %w", err)
	}
	if caps.Empty() {
		return nil
	}
	for i := range own {
		if id, ok := h.sessions.AgentHarness(own[i].ID); ok && id == want {
			return nil
		}
	}
	if err := caps.Refusal(h.sessions.WorkersElsewhere(own), want); err != nil {
		return workerCapError{err}
	}
	return nil
}

func validateRunModel(harnessID, model string) error {
	if model == "" {
		return nil
	}
	if !harness.Get(harnessID).SupportsModel() {
		return fmt.Errorf("harness %s does not support --model", harnessID)
	}
	if model != sessionModelDefault && harnessID == "opencode" {
		return harness.ValidateOpencodeModel(model)
	}
	return nil
}

func validateRunTicketRequest(req *runTicketReq) error {
	req.Harness = strings.TrimSpace(req.Harness)
	req.Model = strings.TrimSpace(req.Model)
	if req.Model != "" {
		if err := validateSessionModel(req.Model); err != nil {
			return err
		}
	}
	if req.Harness != "" && !harness.IsKnown(req.Harness) {
		return fmt.Errorf("unknown harness %q", req.Harness)
	}
	return nil
}

// runSendStatus is the HTTP status for a failure to start or prompt a worker.
func runSendStatus(err error) int {
	if errors.Is(err, session.ErrPermissionPrompt) {
		return 409
	}
	return 500
}
