package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/vtscreen"
)

// maxActivityWait bounds one GET /api/boards/{id}/wait; clients loop for
// longer.
const maxActivityWait = 5 * time.Minute

// waitActivity long-polls for what happened on a board since the consumer's
// last wait: GET /api/boards/{id}/wait?consumer=&kinds=a,b&skip_actor=&timeout=.
// It answers with the entries, or an empty list when the timeout passes.
func (h *handlers) waitActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	consumer := q.Get("consumer")
	if consumer == "" {
		h.httpError(w, errors.New("consumer is required"), 400)
		return
	}
	timeout := maxActivityWait
	if v := q.Get("timeout"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			h.httpError(w, fmt.Errorf("timeout: %w", err), 400)
			return
		}
		timeout = min(d, maxActivityWait)
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	// ?also= adds more boards, for a director that runs several.
	boards := []int64{pathID(r)}
	for v := range strings.SplitSeq(q.Get("also"), ",") {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			h.httpError(w, fmt.Errorf("also: %w", err), 400)
			return
		}
		if !slices.Contains(boards, id) {
			boards = append(boards, id)
		}
	}
	out, undo, err := h.feed.Take(ctx, boards, consumer, activityFilter(q.Get("kinds"), q.Get("skip_actor")))
	if len(boards) == 1 {
		for i := range out {
			out[i].BoardID = 0
		}
	}
	if err != nil && r.Context().Err() != nil {
		return // the client went away
	}
	if out == nil {
		out = []activity.Entry{}
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(out); err != nil || r.Context().Err() != nil {
		undo() // not delivered: the next wait returns these again
	}
}

// listActivity returns a board's recent activity after seq ?after=.
func (h *handlers) listActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var after int64
	if v := q.Get("after"); v != "" {
		var err error
		if after, err = strconv.ParseInt(v, 10, 64); err != nil {
			h.httpError(w, fmt.Errorf("after: %w", err), 400)
			return
		}
	}
	writeJSON(w, 200, h.feed.Since(pathID(r), after, activityFilter(q.Get("kinds"), q.Get("skip_actor"))))
}

func activityFilter(kinds, skipActor string) activity.Filter {
	f := activity.Filter{SkipActor: skipActor}
	for k := range strings.SplitSeq(kinds, ",") {
		if k = strings.TrimSpace(k); k != "" {
			f.Kinds = append(f.Kinds, k)
		}
	}
	return f
}

type runTicketReq struct {
	// Ticket is the ticket's slug or database id.
	Ticket string `json:"ticket"`
	Prompt string `json:"prompt"`
	// Harness, when set, is the harness the ticket's session runs from now
	// on (see PUT /api/sessions/{id}/harness); "" keeps its current one.
	Harness string `json:"harness,omitempty"`
	// Model, when set, is a persisted per-session model override. Only
	// harnesses with a model flag (currently Codex) accept it.
	Model string `json:"model,omitempty"`
}

type runTicketResp struct {
	Session *db.Session `json:"session"`
	// Started is true when the agent was started with the prompt, false when
	// it was already running and the prompt was typed into it.
	Started bool `json:"started"`
}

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
	b, err := h.store.GetBoard(ctx, pathID(r))
	if err != nil {
		h.httpError(w, err, 404)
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
	for _, s := range sessions {
		if s.TicketID == t.ID {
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
	if req.Model != "" && !harness.Get(want).SupportsModel() {
		h.httpError(w, fmt.Errorf("harness %s does not support --model; model overrides are only available on harnesses with a model flag, such as codex", want), 400)
		return
	}
	if err := checkWorkerBudget(limits, running, want); err != nil {
		h.httpError(w, err, http.StatusTooManyRequests)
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
	// Snapshot the ticket's task category at dispatch. Turn evidence records
	// this snapshot, so later relabeling doesn't rewrite history.
	if sess, err = h.snapshotTaskCategory(ctx, sess, t); err != nil {
		h.httpError(w, err, 500)
		return
	}
	if sess, err = h.sessions.Start(ctx, sess.ID); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.publishSessionUpdated(ctx, sess.ID)
	h.autoMoveToDoing(ctx, t.ID, doingFromAnyOpen)
	resp := runTicketResp{Session: sess}
	if h.sessions.AgentRunning(sess.ID) {
		err = h.sessions.SendAgent(sess.ID, req.Prompt)
	} else {
		var harnessID string
		var cmd []string
		harnessID, cmd, err = h.agentCommand(ctx, sess)
		if err == nil {
			// On the command line when the harness takes it there, else typed
			// in once the agent is ready (SendAgent waits for its ReadyMarker).
			var inArgv bool
			cmd, inArgv = harness.Get(harnessID).CommandWithPrompt(cmd, req.Prompt)
			resp.Started, err = h.sessions.StartAgent(ctx, sess, harnessID, cmd, sess.WorkspaceDir())
			// Started false: another request started the agent first, without it.
			if err == nil && (!inArgv || !resp.Started) {
				err = h.sessions.SendAgent(sess.ID, req.Prompt)
			}
		}
	}
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, resp)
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

var numeric = regexp.MustCompile(`^[0-9]+$`)

// findTicket finds a board's ticket by slug or database id. A ticket file
// written moments ago may not be in the database yet, so a miss syncs the
// board's files and looks once more.
func (h *handlers) findTicket(ctx context.Context, boardID int64, ref string) (*db.Ticket, error) {
	t, err := h.lookupTicket(ctx, boardID, ref)
	if err != nil && errors.Is(err, errNoTicket) && h.sync != nil {
		if serr := h.sync(ctx, boardID); serr != nil {
			return nil, errors.Join(err, serr)
		}
		return h.lookupTicket(ctx, boardID, ref)
	}
	return t, err
}

var errNoTicket = errors.New("no such ticket")

func (h *handlers) lookupTicket(ctx context.Context, boardID int64, ref string) (*db.Ticket, error) {
	if numeric.MatchString(ref) {
		id, _ := strconv.ParseInt(ref, 10, 64)
		if t, err := h.store.GetTicket(ctx, id); err == nil && t.BoardID == boardID {
			return t, nil
		}
	}
	tickets, err := h.store.ListTickets(ctx, boardID)
	if err != nil {
		return nil, err
	}
	for i := range tickets {
		if tickets[i].Slug == ref {
			return &tickets[i], nil
		}
	}
	return nil, fmt.Errorf("%w: %q on board %d", errNoTicket, ref, boardID)
}

func (h *handlers) directorLimits(ctx context.Context, boardID int64) board.Director {
	if h.director != nil {
		return h.director.Limits(ctx, boardID)
	}
	if b, err := h.store.GetBoard(ctx, boardID); err == nil {
		if root := filesync.Root(b); root != "" {
			if fs, err := board.Open(root); err == nil {
				if fb, err := fs.Board(); err == nil {
					return fb.Limits()
				}
			}
		}
	}
	return (*board.Board)(nil).Limits()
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
	out := make([]row, 0, len(sessions))
	for _, s := range sessions {
		id, running := h.sessions.AgentHarness(s.ID)
		if !running {
			id = harness.ForSession(s.Harness, repoPath).ID
		}
		model := ""
		if harness.Get(id).SupportsModel() {
			model = strings.TrimSpace(s.Model)
			if model == "" {
				model = harness.ModelForFrom(repoPath, projectPath, id)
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

type sendReq struct {
	Text string `json:"text"`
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

func (h *handlers) writeScreen(w http.ResponseWriter, r *http.Request, raw []byte, cols, rows uint, err error) {
	if err != nil {
		h.httpError(w, err, 409)
		return
	}
	text := vtscreen.Render(raw, int(cols), int(rows))
	if n := queryInt(r, "lines", 60); n > 0 {
		lines := strings.Split(text, "\n")
		if len(lines) > n {
			text = strings.Join(lines[len(lines)-n:], "\n")
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(text))
}

var (
	ansiSeq = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)
	// cursorMove matches the sequences that move the cursor to another
	// row; each one starts a new line of plain text.
	cursorMove  = regexp.MustCompile(`^\x1b\[[0-9;]*[ABEFHJdf]$`)
	cursorRight = regexp.MustCompile(`^\x1b\[([0-9]*)C$`)
	blankLines  = regexp.MustCompile(`\n[ \t]*(\n[ \t]*)+\n`)
)

// plainText strips terminal control sequences from output, roughly: a TUI's
// cursor moves are lost, so lines can run together, but the words survive.
func plainText(raw []byte) string {
	s := ansiSeq.ReplaceAllStringFunc(string(raw), func(seq string) string {
		if cursorMove.MatchString(seq) {
			return "\n"
		}
		// Terminal UIs draw runs of spaces as cursor-forward moves.
		if m := cursorRight.FindStringSubmatch(seq); m != nil {
			n, _ := strconv.Atoi(m[1])
			return strings.Repeat(" ", max(n, 1))
		}
		return ""
	})
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= ' ' {
			return r
		}
		if r == '\r' {
			return '\n'
		}
		return -1
	}, s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.TrimSpace(blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

func queryInt(r *http.Request, key string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(key)); err == nil {
		return v
	}
	return def
}

// Director routes.

// directorView is a director's status with what it's running: the board's
// live workers and its unfinished jobs.
type directorView struct {
	*director.Status
	Waiting bool         `json:"waiting"`
	Workers []workerView `json:"workers"`
	Jobs    []jobs.Job   `json:"jobs"`
}

type workerView struct {
	SessionID   int64  `json:"session_id"`
	TicketID    int64  `json:"ticket_id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Activity    string `json:"activity"`
	IdleSeconds int64  `json:"idle_seconds,omitempty"`
}

func (h *handlers) directorView(ctx context.Context, st *director.Status) directorView {
	v := directorView{
		Status:  st,
		Waiting: h.feed != nil && h.feed.HasWaiter(st.BoardID, director.Actor),
		Workers: []workerView{},
		Jobs:    []jobs.Job{},
	}
	if sessions, err := h.store.ListSessionsByBoard(ctx, st.BoardID); err == nil {
		for _, s := range sessions {
			status := h.sessionViewStatus(&s)
			s.Status = status
			info := h.sessionActivityInfo(&s)
			if !info.AgentRunning && status != db.SessionStatusReviewing {
				continue
			}
			wv := workerView{
				SessionID:   s.ID,
				TicketID:    s.TicketID,
				Status:      status,
				Activity:    info.State,
				IdleSeconds: info.IdleSeconds,
			}
			if t, err := h.store.GetTicket(ctx, s.TicketID); err == nil {
				wv.Slug, wv.Title = t.Slug, t.Title
			}
			v.Workers = append(v.Workers, wv)
		}
	}
	for _, j := range h.jobs.List(jobs.Filter{BoardID: st.BoardID}) {
		if j.State == jobs.Queued || j.State == jobs.Running {
			v.Jobs = append(v.Jobs, j)
		}
	}
	return v
}

func (h *handlers) directorStatus(w http.ResponseWriter, r *http.Request) {
	st, err := h.director.Status(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}

func (h *handlers) directorStart(w http.ResponseWriter, r *http.Request) {
	h.feed.Mark(pathID(r), activity.Consumer(director.Actor, pathID(r)))
	st, err := h.director.Start(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}

func (h *handlers) directorStop(w http.ResponseWriter, r *http.Request) {
	st, err := h.director.Stop(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}

type pauseReq struct {
	Paused bool `json:"paused"`
}

// pauseStatus returns the server-wide pause switch: GET /api/pause.
func (h *handlers) pauseStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, h.director.PauseState())
}

// setPause turns the pause-everything switch on or off:
// PUT/PATCH/POST /api/pause with {"paused": true|false}.
func (h *handlers) setPause(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[pauseReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.applyPause(w, r, req.Paused)
}

// postPause accepts an optional {"paused": ...} body; no body turns the pause
// on.
func (h *handlers) postPause(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[pauseReq](r)
	if errors.Is(err, io.EOF) {
		h.applyPause(w, r, true)
		return
	}
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.applyPause(w, r, req.Paused)
}

// deletePause resumes everything: DELETE /api/pause.
func (h *handlers) deletePause(w http.ResponseWriter, r *http.Request) {
	h.applyPause(w, r, false)
}

// resumeEverything is POST /api/resume, a shorthand for clearing the pause.
func (h *handlers) resumeEverything(w http.ResponseWriter, r *http.Request) {
	h.applyPause(w, r, false)
}

func (h *handlers) applyPause(w http.ResponseWriter, r *http.Request, paused bool) {
	st, err := h.director.SetPaused(r.Context(), paused)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, st)
}

type directorAgentReq struct {
	Agent string `json:"agent"`
}

// directorAgent switches the harness a board's director runs on.
func (h *handlers) directorAgent(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[directorAgentReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.feed.Mark(pathID(r), activity.Consumer(director.Actor, pathID(r)))
	st, err := h.director.SetAgent(r.Context(), pathID(r), req.Agent)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}

// directorSetLimits updates the board's director settings in
// .board/board.json: PATCH /api/boards/{id}/director/limits. Fields left out
// keep their values.
func (h *handlers) directorSetLimits(w http.ResponseWriter, r *http.Request) {
	if err := userOnly(r, "change the director's settings"); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	req, err := decodeBody[director.Settings](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	st, err := h.director.SetLimits(r.Context(), pathID(r), req)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}

// directorBrief is the board's director brief, .board/director.md.
type directorBrief struct {
	Path   string `json:"path"`
	Text   string `json:"text"`
	Exists bool   `json:"exists"`
}

// directorGetBrief returns the brief: GET /api/boards/{id}/director/brief.
func (h *handlers) directorGetBrief(w http.ResponseWriter, r *http.Request) {
	text, ok, err := h.director.ReadBrief(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	writeJSON(w, 200, directorBrief{Path: director.Brief, Text: text, Exists: ok})
}

// directorPutBrief replaces the brief: PUT /api/boards/{id}/director/brief
// with {"text": "..."}. It answers with the brief as written.
func (h *handlers) directorPutBrief(w http.ResponseWriter, r *http.Request) {
	if err := userOnly(r, "edit the director's brief"); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	req, err := decodeBody[sendReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if _, err := h.director.WriteBrief(r.Context(), pathID(r), req.Text); err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.directorGetBrief(w, r)
}

// userOnly refuses a request from a worker session or the director: the
// settings that steer the director are the user's to change.
func userOnly(r *http.Request, what string) error {
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return fmt.Errorf("worker sessions may not %s", what)
	}
	if actor := strings.TrimSpace(r.Header.Get(ActorHeader)); actor != "" && actor != "user" {
		return fmt.Errorf("%s may not %s; only the user may", actor, what)
	}
	return nil
}

// actWords says in words what each board.Act is, for refusals.
var actWords = map[string]string{
	board.ActWorkers: "start or stop workers",
	board.ActJobs:    "submit jobs",
	board.ActLand:    "land tickets",
}

// directorMay refuses act when the request is the board's director's own
// (X-Kanban-Actor: director, no worker session) and the board's
// director.forbid lists it. The user, and worker sessions, aren't affected.
// paused reports whether the server-wide pause switch is on.
func (h *handlers) paused() bool { return h.director != nil && h.director.Paused() }

func (h *handlers) directorMay(r *http.Request, boardID int64, act string) error {
	if strings.TrimSpace(r.Header.Get(ActorHeader)) != director.Actor || strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return nil
	}
	if h.directorLimits(r.Context(), boardID).May(act) {
		return nil
	}
	return fmt.Errorf("the director may not %s on this board (director.forbid in board.json): ask the user to", actWords[act])
}

// sessionBoard returns the id of the board a session's ticket is on.
func (h *handlers) sessionBoard(ctx context.Context, sessionID int64) (int64, error) {
	sess, err := h.store.GetSession(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	t, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return 0, err
	}
	return t.BoardID, nil
}

// directorMaySession is directorMay for a route on a session.
func (h *handlers) directorMaySession(r *http.Request, act string) error {
	if strings.TrimSpace(r.Header.Get(ActorHeader)) != director.Actor {
		return nil
	}
	boardID, err := h.sessionBoard(r.Context(), pathID(r))
	if err != nil {
		return nil //nolint:nilerr // the route itself reports a missing session
	}
	return h.directorMay(r, boardID, act)
}

func (h *handlers) directorSend(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[sendReq](r)
	if err != nil || strings.TrimSpace(req.Text) == "" {
		h.httpError(w, errors.New("text is required"), 400)
		return
	}
	if err := h.director.Send(pathID(r), req.Text); err != nil {
		h.httpError(w, err, 409)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) staffSend(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[sendReq](r)
	if err != nil || strings.TrimSpace(req.Text) == "" {
		h.httpError(w, errors.New("text is required"), 400)
		return
	}
	if err := h.director.SendStaff(r.Context(), pathID(r), r.PathValue("name"), req.Text); err != nil {
		code := http.StatusConflict
		if errors.Is(err, director.ErrStaffNotFound) {
			code = http.StatusNotFound
		}
		h.httpError(w, err, code)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) staffScreen(w http.ResponseWriter, r *http.Request) {
	raw, cols, rows, err := h.director.ScreenStaff(r.Context(), pathID(r), r.PathValue("name"))
	if errors.Is(err, director.ErrStaffNotFound) {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	h.writeScreen(w, r, raw, cols, rows, err)
}

func (h *handlers) staffLog(w http.ResponseWriter, r *http.Request) {
	turns, err := h.director.LogStaff(r.Context(), pathID(r), r.PathValue("name"), queryInt(r, "n", 10))
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, director.ErrStaffNotFound) {
			code = http.StatusNotFound
		}
		h.httpError(w, err, code)
		return
	}
	writeJSON(w, 200, turns)
}

func (h *handlers) wsStaff(w http.ResponseWriter, r *http.Request) {
	_ = h.director.AttachStaff(r.Context(), pathID(r), r.PathValue("name"), w, r)
}

func (h *handlers) directorLog(w http.ResponseWriter, r *http.Request) {
	turns, err := h.director.Log(pathID(r), queryInt(r, "n", 10))
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, turns)
}

func (h *handlers) wsDirector(w http.ResponseWriter, r *http.Request) {
	_ = h.director.Attach(pathID(r), w, r)
}

func (h *handlers) wsBoardShell(w http.ResponseWriter, r *http.Request) {
	_ = h.director.AttachShell(r.Context(), pathID(r), w, r)
}

// checkJobBudget enforces director.max_jobs_per_hour across director jobs and
// lab runs on a board. Hold h.budget from this check until the job is
// submitted. Workers' non-lab jobs don't count: max_sessions bounds them, and
// a resource's queue runs its jobs one at a time.
func (h *handlers) checkJobBudget(ctx context.Context, boardID int64) error {
	limit := h.directorLimits(ctx, boardID).MaxJobsPerHour
	since := time.Now().Add(-time.Hour)
	n := 0
	for _, j := range h.jobs.List(jobs.Filter{BoardID: boardID}) {
		if j.CreatedAt.After(since) && (j.SessionID == 0 || strings.HasPrefix(j.Name, "lab:")) {
			n++
		}
	}
	if n >= limit {
		return fmt.Errorf("%d board jobs have been submitted in the last hour, the board's limit (director.max_jobs_per_hour in board.json)", n)
	}
	return nil
}

// directorJobSandbox picks the sandbox for a job the board's director
// submits, enforcing director.max_jobs_per_hour. Hold h.budget from this
// check until the job is submitted.
func (h *handlers) directorJobSandbox(ctx context.Context, boardID int64) (*sandbox.Sandbox, int, error) {
	if h.director == nil {
		return nil, 400, errors.New("session_id is required")
	}
	if !h.directorLimits(ctx, boardID).May(board.ActJobs) {
		return nil, http.StatusForbidden, fmt.Errorf("the director may not %s on this board (director.forbid in board.json): ask the user to", actWords[board.ActJobs])
	}
	sb := h.director.SandboxFor(ctx, boardID)
	if sb == nil {
		return nil, 409, director.ErrNotRunning
	}
	if err := h.checkJobBudget(ctx, boardID); err != nil {
		return nil, http.StatusTooManyRequests, err
	}
	return sb, 0, nil
}

// ticketTaskCategory picks the ticket's category label for dispatch-time
// evidence: the first label in the board's default taxonomy, otherwise the
// first label. Labels are normalized to lower case so grouping is stable.
func ticketTaskCategory(labels []string) string {
	first := ""
	for _, label := range labels {
		label = strings.ToLower(strings.TrimSpace(label))
		if label == "" {
			continue
		}
		if first == "" {
			first = label
		}
		if slices.Contains(board.DefaultLabels, label) {
			return label
		}
	}
	return first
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

// snapshotTaskCategory records the ticket's current category label on the
// session when it changes at dispatch time.
func (h *handlers) snapshotTaskCategory(ctx context.Context, sess *db.Session, t *db.Ticket) (*db.Session, error) {
	category := ticketTaskCategory(t.Labels)
	if sess.TaskCategory == category {
		return sess, nil
	}
	if err := h.store.UpdateSessionTaskCategory(ctx, sess.ID, category); err != nil {
		return nil, err
	}
	sess.TaskCategory = category
	return sess, nil
}
