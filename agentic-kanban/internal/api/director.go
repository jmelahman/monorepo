package api

import (
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/jobs"
)

type runTicketReq struct {
	// Ticket is the ticket's slug or database id.
	Ticket string `json:"ticket"`
	Prompt string `json:"prompt"`
	// Harness, when set, is the harness the ticket's session runs from now
	// on (see PUT /api/sessions/{id}/harness); "" keeps its current one.
	Harness string `json:"harness,omitempty"`
	// Model, when set, is a persisted per-session model override. Only
	// harnesses with a model flag (currently Claude, Codex and agy) accept it.
	Model string `json:"model,omitempty"`
}

type runTicketResp struct {
	Session *db.Session `json:"session"`
	// Started is true when the agent was started with the prompt, false when
	// it was already running and the prompt was typed into it.
	Started bool `json:"started"`
	// Warning says what the ticket lacked. The worker was sent all the same.
	Warning string `json:"warning,omitempty"`
}

type sendReq struct {
	Text string `json:"text"`
}

// Director routes.

// directorView is a director's status with what it's running: the board's
// live workers and its unfinished jobs.
type directorView struct {
	*director.Status
	Waiting bool         `json:"waiting"`
	Workers []workerView `json:"workers"`
	Jobs    []jobs.Job   `json:"jobs"`
	// Slots is the board's worker slots as the queue reports them, set only
	// when a global worker cap applies.
	Slots *workerSlotsView `json:"worker_slots,omitempty"`
}

type workerSlotsView struct {
	Used         int                    `json:"used"`
	Limit        int                    `json:"limit"`
	GlobalUsed   *int                   `json:"global_used,omitempty"`
	GlobalLimit  *int                   `json:"global_limit,omitempty"`
	HarnessSlots map[string]HarnessSlot `json:"harness_slots,omitempty"`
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

type pauseReq struct {
	Paused bool `json:"paused"`
}

type directorAgentReq struct {
	Agent string `json:"agent"`
}

// directorBrief is the board's director brief, .board/director.md.
type directorBrief struct {
	Path   string `json:"path"`
	Text   string `json:"text"`
	Exists bool   `json:"exists"`
}
