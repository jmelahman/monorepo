package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/resumed"
)

// Activity mirrors activity.Entry: one thing that happened on a board.
type Activity struct {
	Seq int64 `json:"seq"`
	// BoardID is set when the wait covered several boards.
	BoardID   int64     `json:"board_id,omitempty"`
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	Slug      string    `json:"slug,omitempty"`
	TicketID  int64     `json:"ticket_id,omitempty"`
	SessionID int64     `json:"session_id,omitempty"`
	JobID     int64     `json:"job_id,omitempty"`
	Actor     string    `json:"actor,omitempty"`
	Text      string    `json:"text,omitempty"`
	State     string    `json:"state,omitempty"`
}

// WaitArgs says what Wait waits for.
type WaitArgs struct {
	BoardID int64
	// Also adds boards to wait on, for a director that runs several.
	Also []int64
	// Consumer names the waiter: each consumer gets every entry once.
	Consumer  string
	Kinds     []string
	SkipActor string
}

// Wait blocks until something the args match happens on the board, and
// returns everything that did since the consumer's last wait. It returns no
// entries when ctx ends first. It long-polls, so it survives waits longer
// than the server holds one request and rides out a server restart.
func (c *Client) Wait(ctx context.Context, a WaitArgs) ([]Activity, error) {
	q := url.Values{"consumer": {a.Consumer}, "timeout": {"4m"}}
	if len(a.Kinds) > 0 {
		q.Set("kinds", strings.Join(a.Kinds, ","))
	}
	if a.SkipActor != "" {
		q.Set("skip_actor", a.SkipActor)
	}
	if len(a.Also) > 0 {
		ids := make([]string, len(a.Also))
		for i, id := range a.Also {
			ids[i] = strconv.FormatInt(id, 10)
		}
		q.Set("also", strings.Join(ids, ","))
	}
	poll := c.withoutTimeout()
	path := fmt.Sprintf("/api/boards/%d/wait?%s", a.BoardID, q.Encode())
	for {
		var raw json.RawMessage
		err := c.rideOutRestart(ctx, func() (err error) {
			raw, err = poll.do(ctx, http.MethodGet, path, nil, http.StatusOK)
			return err
		})
		if done(ctx) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var out []Activity
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		if len(out) > 0 || done(ctx) {
			return out, nil
		}
	}
}

func done(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

// RunResult is what RunTicket returns.
type RunResult struct {
	Session Session `json:"session"`
	Started bool    `json:"started"`
	// Warning says what the ticket lacked, such as an estimate.
	Warning string `json:"warning,omitempty"`
}

// RunTicket gives a ticket (slug or id) to a worker session with a prompt.
// A non-empty harnessID sets the session's harness before its agent starts.
// An optional model sets a persisted per-session model override (Claude, Codex and agy).
func (c *Client) RunTicket(ctx context.Context, boardID int64, ticket, prompt, harnessID string, model ...string) (RunResult, error) {
	var out RunResult
	body := map[string]string{"ticket": ticket, "prompt": prompt}
	if harnessID != "" {
		body["harness"] = harnessID
	}
	if len(model) > 0 && strings.TrimSpace(model[0]) != "" {
		body["model"] = strings.TrimSpace(model[0])
	}
	raw, err := c.do(ctx, http.MethodPost, fmt.Sprintf("/api/boards/%d/run", boardID), body, http.StatusOK)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

// BoardSession is a session with its live agent activity and harness.
type BoardSession struct {
	Session
	AgentRunning bool `json:"agent_running"`
	// AgentHarness is the harness its running agent was started with, else
	// the one its agent would start with.
	AgentHarness string `json:"agent_harness"`
	// AgentModel is the requested model override or the harness's configured
	// model default.
	AgentModel   string     `json:"agent_model,omitempty"`
	Activity     string     `json:"activity,omitempty"`
	LastOutputAt *time.Time `json:"last_output_at,omitempty"`
	IdleSeconds  int64      `json:"idle_seconds,omitempty"`
}

// QueueWorker is one worker session in a board's queue summary.
type QueueWorker struct {
	SessionID    int64      `json:"session_id"`
	TicketID     int64      `json:"ticket_id"`
	Slug         string     `json:"slug"`
	Title        string     `json:"title"`
	Harness      string     `json:"harness,omitempty"`
	Activity     string     `json:"activity"`
	IdleSeconds  int64      `json:"idle_seconds,omitempty"`
	LastOutputAt *time.Time `json:"last_output_at,omitempty"`
}

// HarnessSlot reports how many active workers are running a harness and its
// effective cap after usage limits (nil when uncapped beyond
// director.max_sessions).
type HarnessSlot = board.HarnessSlot

// QueueSummary is the response of GET /api/boards/{id}/queue.
type QueueSummary struct {
	BoardID        int64                  `json:"board_id"`
	State          string                 `json:"state"`
	Reason         string                 `json:"reason,omitempty"`
	RunningWorkers int                    `json:"running_workers"`
	WaitingWorkers int                    `json:"waiting_workers"`
	ActiveWorkers  int                    `json:"active_workers"`
	Slots          int                    `json:"slots"`
	HarnessSlots   map[string]HarnessSlot `json:"harness_slots,omitempty"`
	// GlobalUsed and GlobalLimit count workers on all boards; nil without a
	// global total cap.
	GlobalUsed  *int `json:"global_used,omitempty"`
	GlobalLimit *int `json:"global_limit,omitempty"`
	// QueuedCount is nil from a server that predates it; Queued falls back
	// to ReadyCount then.
	QueuedCount *int   `json:"queued_count,omitempty"`
	QueueColumn string `json:"queue_column,omitempty"`
	// ReadyCount is the queued count under its old name.
	//
	// Deprecated: use Queued.
	ReadyCount      int           `json:"ready_count"`
	DoingCount      int           `json:"doing_count"`
	DirectorRunning bool          `json:"director_running"`
	Paused          bool          `json:"paused"`
	DirectorWaiting bool          `json:"director_waiting"`
	StalledSession  *QueueWorker  `json:"stalled_session,omitempty"`
	Workers         []QueueWorker `json:"workers"`
}

// Queue returns the board's queue summary.
func (c *Client) Queue(ctx context.Context, boardID int64) (QueueSummary, error) {
	var out QueueSummary
	raw, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/boards/%d/queue", boardID), nil, http.StatusOK)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

// BoardSessions lists a board's sessions.
func (c *Client) BoardSessions(ctx context.Context, boardID int64) ([]BoardSession, error) {
	raw, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/boards/%d/sessions", boardID), nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var out []BoardSession
	return out, json.Unmarshal(raw, &out)
}

// TicketUsage returns the tokens and estimated cost of a ticket's work.
func (c *Client) TicketUsage(ctx context.Context, id int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/api/tickets/%d/usage", id), nil, http.StatusOK)
}

// SendReport says what became of a message sent to a session.
type SendReport struct {
	// Delivery is "delivered" (the agent was at its prompt), "queued" (behind
	// a running turn) or "unknown".
	Delivery    string `json:"delivery"`
	Detail      string `json:"detail"`
	Interrupted bool   `json:"interrupted"`
}

// SendSession types a message into a session's running agent. interrupt ends
// the agent's running turn first.
func (c *Client) SendSession(ctx context.Context, id int64, text string, interrupt, answer bool) (SendReport, error) {
	body := map[string]any{"text": text}
	if interrupt {
		body["interrupt"] = true
	}
	if answer {
		body["answer"] = true
	}
	req := fmt.Sprintf("/api/sessions/%d/send", id)
	raw, err := c.do(ctx, http.MethodPost, req, body, http.StatusOK)
	var report SendReport
	if err != nil {
		// A server from before delivery reports answers 204: it typed the
		// message, and knows nothing of --interrupt.
		if strings.HasPrefix(err.Error(), "204 ") {
			report = SendReport{Delivery: "unknown", Detail: "the server is too old to report delivery"}
			if interrupt {
				report.Detail = "the server is too old to interrupt; the message was typed without ending the turn"
			}
			return report, nil
		}
		return report, err
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		return report, fmt.Errorf("decode send report: %w", err)
	}
	return report, nil
}

// Turn is one message of an agent's conversation.
type Turn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// SessionLog returns the last n messages of a session's conversation.
func (c *Client) SessionLog(ctx context.Context, id int64, n int) ([]Turn, error) {
	return c.turns(ctx, fmt.Sprintf("/api/sessions/%d/log?n=%d", id, n))
}

// SessionScreen copies the last lines of a session agent's terminal, as
// plain text, to w.
func (c *Client) SessionScreen(ctx context.Context, id int64, lines int, w io.Writer) error {
	return c.text(ctx, fmt.Sprintf("/api/sessions/%d/screen?lines=%d", id, lines), w)
}

// DirectorScreen copies the last lines of a board director's terminal, as
// plain text, to w.
func (c *Client) DirectorScreen(ctx context.Context, boardID int64, lines int, w io.Writer) error {
	return c.text(ctx, fmt.Sprintf("/api/boards/%d/director/screen?lines=%d", boardID, lines), w)
}

func (c *Client) text(ctx context.Context, path string, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return c.readError(resp)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

// ResumedSummary is the all-boards state summary after a restart.
type ResumedSummary = resumed.Summary

// ResumedSummary fetches the compact all-boards resumed state summary:
// GET /api/director/resumed.
func (c *Client) ResumedSummary(ctx context.Context) (ResumedSummary, error) {
	var out ResumedSummary
	raw, err := c.do(ctx, http.MethodGet, "/api/director/resumed", nil, http.StatusOK)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

// DirectorStatus mirrors director.Status.
type DirectorStatus struct {
	BoardID         int64  `json:"board_id"`
	Enabled         bool   `json:"enabled"`
	Running         bool   `json:"running"`
	ClaudeSessionID string `json:"claude_session_id,omitempty"`
	Root            string `json:"root,omitempty"`
	Brief           bool   `json:"brief"`
	Limits          struct {
		MaxSessions    int            `json:"max_sessions"`
		HarnessLimits  map[string]int `json:"harness_limits,omitempty"`
		MaxJobsPerHour int            `json:"max_jobs_per_hour"`
		AllowedTools   []string       `json:"allowed_tools,omitempty"`
	} `json:"limits"`
	Disk *DirectorDiskStatus `json:"disk,omitempty"`
	// WorkerSlots is set only when a global worker cap applies.
	WorkerSlots *WorkerSlots `json:"worker_slots,omitempty"`
}

// WorkerSlots is a board's worker slot use next to the global one.
type WorkerSlots struct {
	Used         int                    `json:"used"`
	Limit        int                    `json:"limit"`
	GlobalUsed   *int                   `json:"global_used,omitempty"`
	GlobalLimit  *int                   `json:"global_limit,omitempty"`
	HarnessSlots map[string]HarnessSlot `json:"harness_slots,omitempty"`
}

// DirectorDiskStatus is the free-space warning shown by director status.
type DirectorDiskStatus struct {
	Path               string     `json:"path,omitempty"`
	FreeBytes          int64      `json:"free_bytes"`
	TotalBytes         int64      `json:"total_bytes"`
	LimitBytes         int64      `json:"limit_bytes"`
	BelowLimit         bool       `json:"below_limit"`
	DoneWorktreesBytes int64      `json:"done_worktrees_bytes"`
	JobLogsBytes       int64      `json:"job_logs_bytes"`
	CachesBytes        int64      `json:"caches_bytes"`
	BreakdownAt        *time.Time `json:"breakdown_at,omitempty"`
}

// Director reports on a board's director.
func (c *Client) Director(ctx context.Context, boardID int64) (DirectorStatus, error) {
	return c.director(ctx, http.MethodGet, boardID, "")
}

// StartDirector starts (or resumes) a board's director.
func (c *Client) StartDirector(ctx context.Context, boardID int64) (DirectorStatus, error) {
	return c.director(ctx, http.MethodPost, boardID, "/start")
}

// StopDirector stops a board's director and turns it off.
func (c *Client) StopDirector(ctx context.Context, boardID int64) (DirectorStatus, error) {
	return c.director(ctx, http.MethodPost, boardID, "/stop")
}

// PauseState is the server-wide pause switch.
type PauseState struct {
	Paused bool `json:"paused"`
}

// PauseState reports whether everything is paused: GET /api/pause.
func (c *Client) PauseState(ctx context.Context) (PauseState, error) {
	var out PauseState
	raw, err := c.do(ctx, http.MethodGet, "/api/pause", nil, http.StatusOK)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

// SetPaused turns the pause-everything switch on or off: PUT /api/pause.
func (c *Client) SetPaused(ctx context.Context, paused bool) (PauseState, error) {
	var out PauseState
	raw, err := c.do(ctx, http.MethodPut, "/api/pause", map[string]bool{"paused": paused}, http.StatusOK)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

// SendDirector types a message to a board's director.
func (c *Client) SendDirector(ctx context.Context, boardID int64, text string) error {
	_, err := c.do(ctx, http.MethodPost, fmt.Sprintf("/api/boards/%d/director/send", boardID), map[string]string{"text": text}, http.StatusNoContent)
	return err
}

// SendStaff types a message into a named staff agent's running terminal.
func (c *Client) SendStaff(ctx context.Context, boardID int64, name, text string) error {
	_, err := c.do(ctx, http.MethodPost, fmt.Sprintf("/api/boards/%d/staff/%s/send", boardID, url.PathEscape(name)), map[string]string{"text": text}, http.StatusNoContent)
	return err
}

// DirectorLog returns the last n messages of a board director's conversation.
func (c *Client) DirectorLog(ctx context.Context, boardID int64, n int) ([]Turn, error) {
	return c.turns(ctx, fmt.Sprintf("/api/boards/%d/director/log?n=%d", boardID, n))
}

func (c *Client) director(ctx context.Context, method string, boardID int64, rest string) (DirectorStatus, error) {
	var st DirectorStatus
	raw, err := c.do(ctx, method, fmt.Sprintf("/api/boards/%d/director%s", boardID, rest), nil, http.StatusOK)
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(raw, &st)
}

func (c *Client) turns(ctx context.Context, path string) ([]Turn, error) {
	raw, err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var out []Turn
	return out, json.Unmarshal(raw, &out)
}

// These edit a board kept as files through the server, for a sandbox that
// can't write its .board/. Each returns the ticket as the server saved it.

// AnswerQuestion settles a ticket's open question.
func (c *Client) AnswerQuestion(ctx context.Context, boardID int64, slug, text, as string) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "answer", map[string]string{"text": text, "as": as})
}

// DismissQuestion closes a ticket's open question for the user, unanswered.
func (c *Client) DismissQuestion(ctx context.Context, boardID int64, slug, reason, as string) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "dismiss", map[string]string{"reason": reason, "as": as})
}

// WithdrawQuestion takes back a ticket's open question.
func (c *Client) WithdrawQuestion(ctx context.Context, boardID int64, slug, reason, as string) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "withdraw", map[string]string{"reason": reason, "as": as})
}

// FileNote is a note for AddFileNote; On, X and Y pin it to an attachment.
type FileNote struct {
	Text string   `json:"text"`
	As   string   `json:"as"`
	On   string   `json:"on,omitempty"`
	X    *float64 `json:"x,omitempty"`
	Y    *float64 `json:"y,omitempty"`
}

// AddFileNote adds a note to a ticket.
func (c *Client) AddFileNote(ctx context.Context, boardID int64, slug string, n FileNote) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "note", n)
}

// FileAttachment points a ticket at a file, for AttachFile.
type FileAttachment struct {
	Path    string `json:"path"`
	Kind    string `json:"kind,omitempty"`
	Caption string `json:"caption,omitempty"`
	Group   string `json:"group,omitempty"`
	As      string `json:"as"`
}

// AttachFile points a ticket at a file; the server keeps a durable copy of an
// image.
func (c *Client) AttachFile(ctx context.Context, boardID int64, slug string, a FileAttachment) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "attach", a)
}

// AttachFileUpload streams image or video bytes directly to the server so
// sandboxed workers can attach screenshots or clips from their private /tmp or
// agent scratch folders without the server opening a client-supplied host path.
func (c *Client) AttachFileUpload(ctx context.Context, boardID int64, slug string, a FileAttachment, r io.Reader, size int64) (json.RawMessage, error) {
	name := filepath.Base(a.Path)
	q := url.Values{}
	q.Set("name", name)
	if a.Path != "" {
		q.Set("source", a.Path)
	}
	if a.Kind != "" {
		q.Set("kind", a.Kind)
	}
	if a.Caption != "" {
		q.Set("caption", a.Caption)
	}
	if a.Group != "" {
		q.Set("group", a.Group)
	}
	if a.As != "" {
		q.Set("as", a.As)
	}
	path := fmt.Sprintf("/api/boards/%d/files/%s/attach/upload?%s", boardID, url.PathEscape(slug), q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, r)
	if err != nil {
		return nil, err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Content-Type", attachMediaContentType(name))
	if actor := os.Getenv("KANBAN_ACTOR"); actor != "" {
		req.Header.Set("X-Kanban-Actor", actor) // api.ActorHeader
	}
	if sid := os.Getenv("KANBAN_SESSION_ID"); sid != "" {
		req.Header.Set("X-Kanban-Session-ID", sid) // api.SessionIDHeader
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.readError(resp)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, brokenBodyError{err}
	}
	return raw, nil
}

func attachMediaContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	default:
		return "application/octet-stream"
	}
}

// DetachFile removes a ticket's attachment n.
func (c *Client) DetachFile(ctx context.Context, boardID int64, slug string, n int, as string) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "detach", map[string]any{"index": n, "as": as})
}

// DeleteFileAttachment removes a ticket's attachment n and deletes the
// server's stored copy of it, if it has one that nothing else uses.
func (c *Client) DeleteFileAttachment(ctx context.Context, boardID int64, slug string, n int, as string) (json.RawMessage, error) {
	path := fmt.Sprintf("/api/boards/%d/files/%s/attachments/%d", boardID, url.PathEscape(slug), n)
	if as != "" {
		path += "?as=" + url.QueryEscape(as)
	}
	return c.do(ctx, http.MethodDelete, path, nil, http.StatusOK)
}

// AskFileQuestion puts a question to the user on a ticket.
func (c *Client) AskFileQuestion(ctx context.Context, boardID int64, slug, question string, options []string, as string) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "ask", map[string]any{"text": question, "options": options, "as": as})
}

// SetFileLabels replaces a ticket's labels.
func (c *Client) SetFileLabels(ctx context.Context, boardID int64, slug string, labels []string, as string) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "labels", map[string]any{"labels": labels, "as": as})
}

// SetFileDifficulty records a ticket's difficulty estimate: S, M or L.
func (c *Client) SetFileDifficulty(ctx context.Context, boardID int64, slug, difficulty, as string) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "difficulty", map[string]any{"difficulty": difficulty, "as": as})
}

// AddFileVerdict records the director's review verdict, "approve" or
// "changes", and writes its note. Only changes takes a reason, and needs one.
func (c *Client) AddFileVerdict(ctx context.Context, boardID int64, slug, verdict, reason, text string) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "verdict", map[string]string{"verdict": verdict, "reason": reason, "text": text})
}

// MoveFileTicket moves a ticket to column, at its bottom or above before.
func (c *Client) MoveFileTicket(ctx context.Context, boardID int64, slug, column, before, as string) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "move", map[string]string{"column": column, "before": before, "as": as})
}

// FileTicketEdit holds the fields EditFileTicket replaces when non-nil.
type FileTicketEdit struct {
	Title      *string `json:"title,omitempty"`
	Body       *string `json:"body,omitempty"`
	Lane       *string `json:"lane,omitempty"`
	Difficulty *string `json:"difficulty,omitempty"`
	As         string  `json:"as"`
}

// EditFileTicket corrects an existing ticket's title, body, lane or difficulty in place.
func (c *Client) EditFileTicket(ctx context.Context, boardID int64, slug string, edit FileTicketEdit) (json.RawMessage, error) {
	return c.fileEdit(ctx, boardID, slug, "edit", edit)
}

// FileTicket is a new ticket for CreateFileTicket.
type FileTicket struct {
	Title      string   `json:"title"`
	Column     string   `json:"column,omitempty"`
	Lane       string   `json:"lane,omitempty"`
	Body       string   `json:"body,omitempty"`
	Parent     string   `json:"parent,omitempty"`
	Labels     []string `json:"labels,omitempty"`
	Difficulty string   `json:"difficulty,omitempty"`
	As         string   `json:"as"`
}

// GetFileTicket gets a ticket from the board's .board/ files, including its
// notes, history, attachments and needs_user: GET /api/boards/{id}/files/{slug}.
func (c *Client) GetFileTicket(ctx context.Context, boardID int64, slug string) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/api/boards/%d/files/%s", boardID, url.PathEscape(slug)), nil, http.StatusOK)
}

// ListFileTickets lists a board's .board/ tickets and broken files, restoring
// a missing mirror from the database first: GET /api/boards/{id}/files.
func (c *Client) ListFileTickets(ctx context.Context, boardID int64, all bool) (json.RawMessage, error) {
	return c.ListFileTicketsQuery(ctx, boardID, FileListQuery{All: all})
}

// ListFileTicketsSummary is ListFileTickets with summary=1, omitting each
// ticket's body, notes and history from the response.
func (c *Client) ListFileTicketsSummary(ctx context.Context, boardID int64, all bool) (json.RawMessage, error) {
	return c.ListFileTicketsQuery(ctx, boardID, FileListQuery{All: all, Summary: true})
}

// FileListQuery selects the filters and shape of GET /api/boards/{id}/files.
type FileListQuery struct {
	All      bool
	Summary  bool
	Column   string
	Lane     string
	Reporter string
	Labels   []string
	Inbox    bool
}

// ListFileTicketsQuery lists a board's .board/ tickets with the query's
// filters, restoring a missing mirror from the database first.
func (c *Client) ListFileTicketsQuery(ctx context.Context, boardID int64, opts FileListQuery) (json.RawMessage, error) {
	path := fmt.Sprintf("/api/boards/%d/files", boardID)
	q := url.Values{}
	if opts.All {
		q.Set("all", "1")
	}
	if opts.Summary {
		q.Set("summary", "1")
	}
	if opts.Column != "" {
		q.Set("column", opts.Column)
	}
	if opts.Lane != "" {
		q.Set("lane", opts.Lane)
	}
	if opts.Reporter != "" {
		q.Set("reporter", opts.Reporter)
	}
	for _, l := range opts.Labels {
		q.Add("label", l)
	}
	if opts.Inbox {
		q.Set("inbox", "1")
	}
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	return c.do(ctx, http.MethodGet, path, nil, http.StatusOK)
}

// CreateFileTicket adds a ticket.
func (c *Client) CreateFileTicket(ctx context.Context, boardID int64, t FileTicket) (json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/api/boards/%d/files", boardID), t, http.StatusCreated)
}

func (c *Client) fileEdit(ctx context.Context, boardID int64, slug, verb string, body any) (json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/api/boards/%d/files/%s/%s", boardID, url.PathEscape(slug), verb), body, http.StatusOK)
}

// Queued is how many tickets wait in the board's queue: the top of Backlog
// that isn't waiting on a question, or Ready on a board that still has it.
func (q QueueSummary) Queued() int {
	if q.QueuedCount != nil {
		return *q.QueuedCount
	}
	return q.ReadyCount
}

func (c *Client) HarnessLimits(ctx context.Context) (map[string]time.Time, error) {
	raw, err := c.do(ctx, http.MethodGet, "/api/harness-limits", nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var limits map[string]time.Time
	err = json.Unmarshal(raw, &limits)
	return limits, err
}

// WorkerLimit is one global worker cap (nil when unset) and the workers it
// counts now, on all boards.
type WorkerLimit struct {
	Used  int  `json:"used"`
	Limit *int `json:"limit"`
}

// WorkerLimits are the worker caps that count across all boards.
type WorkerLimits struct {
	Total     WorkerLimit            `json:"total"`
	Harnesses map[string]WorkerLimit `json:"harnesses"`
}

// WorkerLimits returns the global worker caps and their current use.
func (c *Client) WorkerLimits(ctx context.Context) (WorkerLimits, error) {
	var out WorkerLimits
	raw, err := c.do(ctx, http.MethodGet, "/api/worker-limits", nil, http.StatusOK)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

// SetWorkerLimits changes the global worker caps named in patch: "total", and
// "harnesses" by harness id. A nil value removes that cap.
func (c *Client) SetWorkerLimits(ctx context.Context, patch map[string]any) (WorkerLimits, error) {
	var out WorkerLimits
	raw, err := c.do(ctx, http.MethodPatch, "/api/worker-limits", patch, http.StatusOK)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

// KPITargets returns the targets of the Insights KPIs by id, nil when unset.
func (c *Client) KPITargets(ctx context.Context) (map[string]*float64, error) {
	return c.kpiTargets(ctx, http.MethodGet, nil)
}

// SetKPITargets changes the targets named in changes; a nil removes one.
func (c *Client) SetKPITargets(ctx context.Context, changes map[string]*float64) (map[string]*float64, error) {
	return c.kpiTargets(ctx, http.MethodPatch, map[string]any{"targets": changes})
}

func (c *Client) kpiTargets(ctx context.Context, method string, body any) (map[string]*float64, error) {
	raw, err := c.do(ctx, method, "/api/insights/targets", body, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var out struct {
		Targets map[string]*float64 `json:"targets"`
	}
	return out.Targets, json.Unmarshal(raw, &out)
}

func (c *Client) SetHarnessLimit(ctx context.Context, id string, until time.Time) error {
	path := "/api/harness-limits/" + url.PathEscape(id)
	if until.IsZero() {
		_, err := c.do(ctx, http.MethodDelete, path, nil, http.StatusNoContent)
		return err
	}
	_, err := c.do(ctx, http.MethodPut, path, map[string]time.Time{"until": until}, http.StatusNoContent)
	return err
}
