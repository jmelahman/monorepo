// Package board keeps a kanban board as plain JSON files inside the project's
// repository, so an agent, the user and the server can all read and edit it
// with ordinary tools, and git records every change.
//
// The layout under a project root:
//
//	.board/board.json            the board: name, columns, lanes
//	.board/tickets/<slug>.json   one file per ticket, named by its slug
//
// Files are written whole and atomically (a temporary file renamed over the
// old one), and every read-modify-write holds an advisory lock on
// .board/.lock, so the server and a CLI never interleave half-edits. A ticket
// file that fails to parse or validate does not take the board down: List
// reports it as a Problem and carries on.
package board

import (
	"errors"
	"math"
	"time"
)

// Dir is the board's folder under a project root.
const Dir = ".board"

// Version is the file format the package reads and writes.
const Version = 1

// Board is .board/board.json.
type Board struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	// Columns are the workflow stages, left to right. A ticket's Column must
	// name one of them.
	Columns []string `json:"columns"`
	// Lanes group tickets by theme on the roadmap (e.g. Environment, Life). A
	// ticket's Lane is "" or one of them.
	Lanes []string `json:"lanes,omitempty"`
	// Director limits the board's director agent. Unset fields take the
	// defaults in Limits.
	Director *Director `json:"director,omitempty"`
	// AutoColumns moves tickets as their workers run: into the Doing column
	// when a worker starts on one, and on to Review when it finishes with
	// commits ahead of the base branch. Unset (nil) is on; false turns it
	// off.
	AutoColumns *bool `json:"auto_columns,omitempty"`
	// ColumnSort sets presentation order per column, keyed by column name.
	// ColumnSortNewestFirst lists a column's tickets by when each last moved
	// into it, newest first, with tickets that have no move event after them
	// in rank order. Done defaults to newest-first when it has no entry;
	// any explicit entry wins.
	ColumnSort map[string]string `json:"column_sort,omitempty"`
	// ResourceMinMemoryGB sets the minimum MemAvailable (from /proc/meminfo),
	// in GB (GiB), required before a job on that resource starts, for example
	// {"unreal": 12}. Unset or 0 disables the check.
	ResourceMinMemoryGB map[string]float64 `json:"resource_min_memory_gb,omitempty"`
	// Clearable declares the places "kanban disk clear" may remove from. An
	// entry counts only once the user has approved that exact entry with
	// "kanban disk allow": the director can write this file, so the file alone
	// permits nothing.
	Clearable []Clearable `json:"clearable,omitempty"`
}

// Clearable is one declared place of rebuildable files.
type Clearable struct {
	// Name says what made the files, such as "Go build cache".
	Name string `json:"name"`
	// Path is a glob (no "**"): absolute, under "~/", or relative to the
	// project root. Each match is one item that is removed whole.
	Path string `json:"path"`
	// KeepNewest keeps the N most recently modified matches.
	KeepNewest int `json:"keep_newest,omitempty"`
	// RebuildCost orders "--until": the lowest is removed first, and high
	// costs (8+) are left alone unless the item is named directly.
	RebuildCost int `json:"rebuild_cost,omitempty"`
	// Busy names processes that use the place without holding its files open
	// all the time, such as "go" for the Go cache.
	Busy []string `json:"busy,omitempty"`
	// ToolMade says a tool writes what is inside each match, so ".keep" and
	// backup names below its first level are not someone's mark or backup.
	ToolMade bool `json:"tool_made,omitempty"`
}

// ResourceMinMemoryBytes returns the minimum MemAvailable in bytes required
// before a job on resource starts, or 0 when no limit is set.
func (b *Board) ResourceMinMemoryBytes(resource string) int64 {
	if b == nil || resource == "" || len(b.ResourceMinMemoryGB) == 0 {
		return 0
	}
	gb := b.ResourceMinMemoryGB[resource]
	if gb <= 0 || math.IsNaN(gb) || math.IsInf(gb, 0) {
		return 0
	}
	return int64(gb * float64(1<<30))
}

// Director limits what the board's director agent may do on its own.
type Director struct {
	// Mode controls how much the director acts on its own: "interactive"
	// (the default, waits for instructions) or "operator" (runs the board
	// continuously within its limits).
	Mode string `json:"mode,omitempty"`
	// Autostart lets the server resume the director by itself when it
	// launches, if it was running before a restart or redeploy. It never
	// starts a director that wasn't running. Unset (nil) defaults to true;
	// false leaves it to a manual start.
	Autostart *bool `json:"autostart,omitempty"`
	// MaxSessions caps the worker sessions it runs at once.
	MaxSessions int `json:"max_sessions,omitempty"`
	// HarnessLimits caps the worker sessions running each harness at once,
	// keyed by harness id, such as {"claude": 2, "agy": 2}. A harness left
	// out is bounded only by MaxSessions; 0 allows none.
	HarnessLimits map[string]int `json:"harness_limits,omitempty"`
	// MaxJobsPerHour caps the jobs it submits in any hour.
	MaxJobsPerHour int `json:"max_jobs_per_hour,omitempty"`
	// AutocompactTokens sets the live compaction threshold for Claude Code,
	// Codex and OpenCode agents, and the resume handover threshold for
	// Antigravity directors and staff. The minimum is 100000; 0 uses 200000.
	AutocompactTokens int `json:"autocompact_tokens,omitempty"`
	// AllowedTools are Claude Code permission rules it may use without
	// asking, on top of the kanban CLI and reading the project, such as
	// "Bash(scripts/gemini_review.sh:*)".
	AllowedTools []string `json:"allowed_tools,omitempty"`
	// LeanContext trims fixed context for Claude Code directors and staff
	// and for Codex and OpenCode agents. Unset (nil) defaults to true.
	LeanContext *bool `json:"lean_context,omitempty"`
	// Notify pushes one-line notices into the running director's terminal
	// when a worker finishes a turn or waits for input. Unset (nil)
	// defaults to true in operator mode and false in interactive mode.
	Notify *bool `json:"notify,omitempty"`
	// CheckinMinutes is how often, in minutes, the server types a check-in
	// line into the running director listing workers running longer than
	// CheckinAfterMinutes and idle Review/Doing tickets. It is sent only
	// while notices are on (see Notify) and only when there is something to
	// list. Unset (nil) uses DefaultCheckinMinutes; 0 turns it off.
	CheckinMinutes *int `json:"checkin_minutes,omitempty"`
	// CheckinAfterMinutes is how long, in minutes, a worker must have been
	// running, or a Review/Doing ticket idle, before a check-in lists it.
	// Zero uses DefaultCheckinAfterMinutes.
	CheckinAfterMinutes int `json:"checkin_after_minutes,omitempty"`
	// WorkerHarness is the harness every worker runs, such as "claude",
	// "agy" or "opencode". Empty lets the director pick one per ticket.
	WorkerHarness string `json:"worker_harness,omitempty"`
	// ReviewRequiredFor lists harness ids, such as ["opencode"], whose work
	// may not land until someone has reviewed it: landing a ticket whose
	// worker ran one of them is refused until the ticket has a review note
	// (see IsReviewNote).
	ReviewRequiredFor []string `json:"review_required_for,omitempty"`
	// AutoReview runs a fresh-context reviewer before notifying the director
	// that a worker finished. Unset means no automatic review.
	AutoReview *AutoReview `json:"auto_review,omitempty"`
	// MetaReview opts in to a model-assisted review of flagged worker session
	// traces. Unset means off: no model is called.
	MetaReview *MetaReview `json:"meta_review,omitempty"`
	// Forbid lists what the director may not do on its own: ActWorkers,
	// ActJobs or ActLand. The user still may.
	Forbid []string `json:"forbid,omitempty"`
	// Check is the command (or list of commands run in order) that
	// `kanban ticket check` runs on a rebased temporary checkout.
	Check CheckCommands `json:"check,omitempty"`
	// Staff are long-running specialist agents the board starts beside the
	// director, such as a scout that scopes Ready tickets.
	Staff []StaffAgent `json:"staff,omitempty"`
}

// CheckCommands holds one or more shell commands from board.json's
// director.check field. It decodes either a JSON string or a JSON array of
// strings.
type CheckCommands []string

// StaffAgent configures one long-running staff agent beside the board's
// director.
type StaffAgent struct {
	// Name identifies the staff agent in config and on the API and CLI. It
	// uses lowercase letters, digits and dashes, starting with a letter or
	// digit, such as "scout".
	Name string `json:"name"`
	// Harness is the agent CLI it runs, such as "claude", "agy" or "opencode".
	Harness string `json:"harness"`
	// BriefFile is the markdown brief that tells it how to do its job,
	// relative to the board root, such as ".board/scout.md".
	BriefFile string `json:"brief_file"`
}

// AutoReview configures the first-pass peer review run when a worker finishes.
type AutoReview struct {
	// Enabled turns the automatic review loop on.
	Enabled bool `json:"enabled,omitempty"`
	// For lists worker harnesses whose work is auto-reviewed, such as
	// ["opencode"].
	For []string `json:"for,omitempty"`
	// Reviewer is the harness run as the fresh-context reviewer. Empty uses
	// DefaultAutoReviewReviewer ("opencode").
	Reviewer string `json:"reviewer,omitempty"`
	// Model is the model the reviewer runs, in the harness's own syntax such
	// as "provider/model" or "provider/model#variant". Empty uses the reviewer
	// harness's default.
	Model string `json:"model,omitempty"`
	// FallbackReviewer is the reviewer harness used when the primary reviewer
	// shares the worker's model or model family. Empty defaults to Reviewer
	// when FallbackModel is set.
	FallbackReviewer string `json:"fallback_reviewer,omitempty"`
	// FallbackModel is the reviewer model used with FallbackReviewer when the
	// primary reviewer shares the worker's model or model family.
	FallbackModel string `json:"fallback_model,omitempty"`
	// MaxRounds caps review rounds, counting the first review. Empty or
	// non-positive uses DefaultAutoReviewMaxRounds (2).
	MaxRounds int `json:"max_rounds,omitempty"`
	// Timeout bounds one reviewer run as a Go duration string such as "10m".
	// Zero or negative uses DefaultAutoReviewTimeout (10m).
	Timeout time.Duration `json:"timeout,omitempty"`
}

// MetaReview configures the opt-in decision-model review of flagged worker
// sessions. It is off by default because it spends model quota.
type MetaReview struct {
	// Enabled turns the meta-review on. Board files default to false.
	Enabled bool `json:"enabled,omitempty"`
	// Harness is the agent harness run headlessly as the reviewer. Empty uses
	// DefaultMetaReviewHarness ("opencode").
	Harness string `json:"harness,omitempty"`
	// Model is the model passed to the harness, in its own syntax. Empty uses
	// the harness default.
	Model string `json:"model,omitempty"`
	// MaxPerDay caps how many sessions a board may meta-review per UTC day.
	// Zero uses DefaultMetaReviewMaxPerDay.
	MaxPerDay int `json:"max_per_day,omitempty"`
}

// Meta-review defaults.
const (
	DefaultMetaReviewHarness   = "opencode"
	DefaultMetaReviewMaxPerDay = 5
)

// Auto-review defaults and limits.
const (
	DefaultAutoReviewReviewer  = "opencode"
	DefaultAutoReviewMaxRounds = 2
	DefaultAutoReviewTimeout   = 10 * time.Minute
	MaxAutoReviewTimeout       = 60 * time.Minute
)

// Ticket is .board/tickets/<slug>.json. The slug is the file's name and is
// not stored in the file.
type Ticket struct {
	Slug   string   `json:"-"`
	Title  string   `json:"title"`
	Column string   `json:"column"`
	Rank   float64  `json:"rank"`
	Lane   string   `json:"lane,omitempty"`
	Labels []string `json:"labels,omitempty"`
	// Reporter is the actor of the ticket's creation history entry (for
	// example user, director, worker or a staff agent's name). It is derived
	// from History and kept in sync when the ticket is read or written.
	Reporter string `json:"reporter,omitempty"`
	// Difficulty is the current estimate: S, M, L or "" for none. It is
	// derived from History (see difficulty.go) and is never written to the
	// ticket file, where an older server would refuse the unknown key.
	Difficulty string `json:"difficulty,omitempty"`
	// Parent is the slug of the ticket this one was split from.
	Parent string `json:"parent,omitempty"`
	// Body is markdown: the what and why, kept current rather than appended to.
	Body string `json:"body,omitempty"`
	// NeedsUser holds a decision only the user can make. While it is set and
	// unanswered the ticket shows in their inbox.
	NeedsUser   *Question    `json:"needs_user,omitempty"`
	Notes       []Note       `json:"notes,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	History     []Event      `json:"history,omitempty"`
	Created     time.Time    `json:"created"`
	Updated     time.Time    `json:"updated"`
	Archived    bool         `json:"archived,omitempty"`
}

// Question is a decision put to the user.
type Question struct {
	Question    string    `json:"question"`
	Options     []string  `json:"options,omitempty"`
	Recommended string    `json:"recommended,omitempty"`
	Answer      string    `json:"answer,omitempty"`
	Asked       time.Time `json:"asked"`
}

// Note is a comment on a ticket. A note pinned to a picture names the
// attachment and the point on it, in 0..1 of its width and height.
type Note struct {
	ReviewedSHA string    `json:"reviewed_sha,omitempty"`
	At          time.Time `json:"at"`
	Author      string    `json:"author"`
	Text        string    `json:"text"`
	On          string    `json:"on,omitempty"`
	X           *float64  `json:"x,omitempty"`
	Y           *float64  `json:"y,omitempty"`
}

// Attachment points at a file outside git, such as a still from a build. Group
// ties attachments of one version together for before/after views.
type Attachment struct {
	Path string `json:"path"`
	// Source is where the file was attached from, when Path is the durable
	// copy kept in the server's attachment store.
	Source  string    `json:"source,omitempty"`
	Kind    string    `json:"kind,omitempty"`
	Caption string    `json:"caption,omitempty"`
	Group   string    `json:"group,omitempty"`
	Added   time.Time `json:"added"`
}

// Event is one line of a ticket's history.
type Event struct {
	At           time.Time `json:"at"`
	Actor        string    `json:"actor"`
	Kind         string    `json:"kind"`
	From         string    `json:"from,omitempty"`
	To           string    `json:"to,omitempty"`
	Harness      string    `json:"harness,omitempty"`
	TaskCategory string    `json:"task_category,omitempty"`
}

// History event kinds.
const (
	EventCreated  = "created"
	EventMoved    = "moved"
	EventArchived = "archived"
	EventAsked    = "asked"
	EventAnswered = "answered"
	// EventDismissed records the user closing a question without answering it,
	// and EventWithdrawn an actor taking one back. From is the question and To
	// the reason, if any.
	EventDismissed = "dismissed"
	EventWithdrawn = "withdrawn"
	// EventDispatched records a successful run handoff, independent of columns.
	EventDispatched = "dispatched"
	// EventEstimated records a difficulty estimate, From the one before.
	EventEstimated = "estimated"
	// EventEdited records an in-place ticket correction; To lists the changed fields.
	EventEdited = "edited"
	// EventDetached records an attachment removed; From is its path.
	EventDetached = "detached"
	// EventRepointed records an attachment moved to a durable copy; From is
	// the old path and To the new one.
	EventRepointed = "repointed"
)

// ErrNotFound is returned for a slug with no ticket file.
var ErrNotFound = errors.New("ticket not found")

// ErrNoBoard is returned when a project has no .board/board.json.
var ErrNoBoard = errors.New("no board: run init first")
