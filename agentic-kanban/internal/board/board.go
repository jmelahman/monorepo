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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/harness"
)

// Dir is the board's folder under a project root.
const Dir = ".board"

// staffHarnesses are the harnesses a board's long-running staff agent can
// run on. Codex is a worker harness only for now, like other known harnesses
// that lack a staff command plan.
var staffHarnesses = []string{"claude", "agy", "opencode"}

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
	// in rank order. Absent keeps the board's rank order.
	ColumnSort map[string]string `json:"column_sort,omitempty"`
}

// ColumnSortNewestFirst is the supported ColumnSort mode: a column shown
// newest-moved-first, derived from ticket history.
const ColumnSortNewestFirst = "newest-first"

// NewestFirst reports whether column is configured newest-first in
// ColumnSort.
func (b *Board) NewestFirst(column string) bool {
	return b != nil && b.ColumnSort[column] == ColumnSortNewestFirst
}

// AutoColumnsEnabled reports whether tickets move between columns on their
// own as their workers run (see Board.AutoColumns). A nil board is on.
func (b *Board) AutoColumnsEnabled() bool {
	return b == nil || b.AutoColumns == nil || *b.AutoColumns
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
	// CheckinProgressingThreshold is the decision-model probability at or
	// above which a long-running worker counts as progressing. When every
	// worker in a check-in does, the line is terser. It only shapes the
	// line, never acts. Zero uses DefaultCheckinProgressingThreshold.
	CheckinProgressingThreshold float64 `json:"checkin_progressing_threshold,omitempty"`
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
	// Forbid lists what the director may not do on its own: ActWorkers,
	// ActJobs or ActLand. The user still may.
	Forbid []string `json:"forbid,omitempty"`
	// Staff are long-running specialist agents the board starts beside the
	// director, such as a scout that scopes Ready tickets.
	Staff []StaffAgent `json:"staff,omitempty"`
}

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

var ticketSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ValidSlug reports whether sl is a valid ticket slug. Slugs become file names
// under .board/tickets, so Store only joins slugs that pass this allowlist.
func ValidSlug(sl string) bool { return ticketSlugRE.MatchString(sl) }

// ErrInvalidSlug is returned when a ticket slug fails ValidSlug.
var ErrInvalidSlug = errors.New("invalid ticket slug")

var staffNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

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
	// MaxRounds caps review rounds, counting the first review. Empty or
	// non-positive uses DefaultAutoReviewMaxRounds (2).
	MaxRounds int `json:"max_rounds,omitempty"`
	// Timeout bounds one reviewer run as a Go duration string such as "10m".
	// Zero or negative uses DefaultAutoReviewTimeout (10m).
	Timeout time.Duration `json:"timeout,omitempty"`
}

// Auto-review defaults and limits.
const (
	DefaultAutoReviewReviewer  = "opencode"
	DefaultAutoReviewMaxRounds = 2
	DefaultAutoReviewTimeout   = 10 * time.Minute
	MaxAutoReviewTimeout       = 60 * time.Minute
)

// UnmarshalJSON accepts timeout as a Go duration string such as "10m".
func (a *AutoReview) UnmarshalJSON(data []byte) error {
	type wire struct {
		Enabled   bool            `json:"enabled,omitempty"`
		For       []string        `json:"for,omitempty"`
		Reviewer  string          `json:"reviewer,omitempty"`
		MaxRounds int             `json:"max_rounds,omitempty"`
		Timeout   json.RawMessage `json:"timeout,omitempty"`
	}
	var w wire
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return err
	}
	var timeout time.Duration
	if len(w.Timeout) > 0 && string(w.Timeout) != "null" {
		var s string
		if err := json.Unmarshal(w.Timeout, &s); err != nil {
			return fmt.Errorf("timeout must be a Go duration string such as \"10m\": %w", err)
		}
		d, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("timeout: %w", err)
		}
		timeout = d
	}
	*a = AutoReview{
		Enabled:   w.Enabled,
		For:       w.For,
		Reviewer:  w.Reviewer,
		MaxRounds: w.MaxRounds,
		Timeout:   timeout,
	}
	return nil
}

// MarshalJSON writes timeout as a Go duration string.
func (a AutoReview) MarshalJSON() ([]byte, error) {
	type wire struct {
		Enabled   bool     `json:"enabled,omitempty"`
		For       []string `json:"for,omitempty"`
		Reviewer  string   `json:"reviewer,omitempty"`
		MaxRounds int      `json:"max_rounds,omitempty"`
		Timeout   string   `json:"timeout,omitempty"`
	}
	w := wire{
		Enabled:   a.Enabled,
		For:       a.For,
		Reviewer:  a.Reviewer,
		MaxRounds: a.MaxRounds,
	}
	if a.Timeout != 0 {
		w.Timeout = a.Timeout.String()
	}
	return json.Marshal(w)
}

// AutoReviewSettings returns the board's auto-review settings with defaults
// filled in.
func (d Director) AutoReviewSettings() AutoReview {
	var a AutoReview
	if d.AutoReview != nil {
		a = *d.AutoReview
	}
	if strings.TrimSpace(a.Reviewer) == "" {
		a.Reviewer = DefaultAutoReviewReviewer
	}
	if a.MaxRounds <= 0 {
		a.MaxRounds = DefaultAutoReviewMaxRounds
	}
	if a.Timeout <= 0 {
		a.Timeout = DefaultAutoReviewTimeout
	}
	return a
}

// ShouldAutoReview reports whether auto-review is enabled for harness id.
func (a AutoReview) ShouldAutoReview(harnessID string) bool {
	return a.Enabled && slices.Contains(a.For, harnessID)
}

// What a director may be forbidden to do, in Director.Forbid.
const (
	// ActWorkers is starting, stopping and restarting worker sessions.
	ActWorkers = "workers"
	// ActJobs is submitting jobs and running labs.
	ActJobs = "jobs"
	// ActLand is landing tickets on the base branch.
	ActLand = "land"
)

// Acts are the values Director.Forbid takes.
var Acts = []string{ActWorkers, ActJobs, ActLand}

// May reports whether the director may do act on its own.
func (d Director) May(act string) bool { return !slices.Contains(d.Forbid, act) }

// Director modes.
const (
	ModeInteractive = "interactive"
	ModeOperator    = "operator"
)

// Default director limits.
const (
	DefaultMaxSessions       = 2
	DefaultMaxJobsPerHour    = 6
	DefaultAutocompactTokens = 200000
	MinAutocompactTokens     = 100000
	// DefaultCheckinMinutes is how often the director gets a check-in.
	DefaultCheckinMinutes = 60
	// DefaultCheckinAfterMinutes is how long a worker runs, or a ticket
	// idles, before a check-in lists it.
	DefaultCheckinAfterMinutes = 30
	// DefaultCheckinProgressingThreshold is the probability at or above
	// which a check-in counts a worker as progressing.
	DefaultCheckinProgressingThreshold = 0.8
)

// Limits returns the board's director limits with the defaults filled in.
func (b *Board) Limits() Director {
	var d Director
	if b != nil && b.Director != nil {
		d = *b.Director
	}
	if d.Mode == "" {
		d.Mode = ModeInteractive
	}
	if d.MaxSessions <= 0 {
		d.MaxSessions = DefaultMaxSessions
	}
	if d.MaxJobsPerHour <= 0 {
		d.MaxJobsPerHour = DefaultMaxJobsPerHour
	}
	if d.AutocompactTokens <= 0 {
		d.AutocompactTokens = DefaultAutocompactTokens
	}
	if d.CheckinAfterMinutes <= 0 {
		d.CheckinAfterMinutes = DefaultCheckinAfterMinutes
	}
	return d
}

// HarnessLimit returns the cap on workers running harness id at once, and
// whether the board sets one.
func (d Director) HarnessLimit(id string) (int, bool) {
	n, ok := d.HarnessLimits[id]
	return max(n, 0), ok
}

// AutostartEnabled reports whether the server may resume the director on
// launch. Unset defaults to true.
func (d Director) AutostartEnabled() bool {
	return d.Autostart == nil || *d.Autostart
}

// LeanContextEnabled reports whether supported agents trim fixed context.
func (d Director) LeanContextEnabled() bool {
	return d.LeanContext == nil || *d.LeanContext
}

// NotifyEnabled reports whether worker finish/waiting notices are pushed to
// the director. Unset (nil) defaults to true in operator mode and false in
// interactive mode.
func (d Director) NotifyEnabled() bool {
	if d.Notify != nil {
		return *d.Notify
	}
	return d.Mode == ModeOperator
}

// CheckinInterval is how often the director gets a check-in, or 0 when
// check-ins are off. Unset uses DefaultCheckinMinutes.
func (d Director) CheckinInterval() time.Duration {
	if d.CheckinMinutes == nil {
		return DefaultCheckinMinutes * time.Minute
	}
	return time.Duration(max(*d.CheckinMinutes, 0)) * time.Minute
}

// CheckinAfter is how long a worker runs, or a Review/Doing ticket idles,
// before a check-in lists it. Zero or negative uses
// DefaultCheckinAfterMinutes.
func (d Director) CheckinAfter() time.Duration {
	if d.CheckinAfterMinutes <= 0 {
		return DefaultCheckinAfterMinutes * time.Minute
	}
	return time.Duration(d.CheckinAfterMinutes) * time.Minute
}

// CheckinProgressing is the probability at or above which a check-in counts
// a long-running worker as progressing. Zero or out of range uses
// DefaultCheckinProgressingThreshold.
func (d Director) CheckinProgressing() float64 {
	if d.CheckinProgressingThreshold <= 0 || d.CheckinProgressingThreshold > 1 {
		return DefaultCheckinProgressingThreshold
	}
	return d.CheckinProgressingThreshold
}

// ReviewNotePrefix starts a note that records a review of a ticket's work,
// such as "Review: diff reads correctly, tests pass".
const ReviewNotePrefix = "review:"

// IsReviewNote reports whether n records a review: its text starts with
// ReviewNotePrefix, in any case.
func IsReviewNote(n Note) bool {
	t := strings.TrimSpace(n.Text)
	return len(t) >= len(ReviewNotePrefix) && strings.EqualFold(t[:len(ReviewNotePrefix)], ReviewNotePrefix)
}

// IsDirectorReview distinguishes sign-offs from general review comments.
func IsDirectorReview(n Note) bool { return n.Author == "director" && IsReviewNote(n) }

// HasReview ignores legacy notes without an explicit commit.
func (t *Ticket) HasReview(tip string) bool {
	return tip != "" && slices.ContainsFunc(t.Notes, func(n Note) bool {
		return IsDirectorReview(n) && n.ReviewedSHA == tip
	})
}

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

// DefaultLabels is the small taxonomy suggested for ticket labels.
var DefaultLabels = []string{"feature", "bug", "productivity", "performance", "chore"}

// TicketCategory picks the ticket's category label for dispatch-time evidence:
// the first label in the default taxonomy, otherwise the first label. Labels
// are normalized to lower case so grouping is stable.
func TicketCategory(labels []string) string {
	first := ""
	for _, label := range labels {
		label = strings.ToLower(strings.TrimSpace(label))
		if label == "" {
			continue
		}
		if first == "" {
			first = label
		}
		if slices.Contains(DefaultLabels, label) {
			return label
		}
	}
	return first
}

// ColumnUntriaged is the review column agents file tickets into by default.
const ColumnUntriaged = "Untriaged"

// IsUntriaged reports whether column is the Untriaged review column.
func IsUntriaged(column string) bool {
	return strings.EqualFold(strings.TrimSpace(column), ColumnUntriaged)
}

// IsAgentActor reports whether actor is one of the built-in agent actors:
// director, worker, auto-review or the server (kanban). Staff agent names
// are passed in separately when the board knows them.
func IsAgentActor(actor string) bool {
	switch strings.ToLower(strings.TrimSpace(actor)) {
	case "director", "staff", "worker", "auto-review", "auto_review", "kanban":
		return true
	}
	return false
}

// IsAgentActorOn reports whether actor is a built-in agent actor or one of
// the board's configured staff agents.
func (b *Board) IsAgentActorOn(actor string) bool {
	if IsAgentActor(actor) {
		return true
	}
	if b != nil && b.Director != nil {
		for _, s := range b.Director.Staff {
			if strings.EqualFold(strings.TrimSpace(s.Name), strings.TrimSpace(actor)) {
				return true
			}
		}
	}
	return false
}

// DefaultColumn is the column a ticket created by actor lands in when no
// column is named. With an Untriaged column, agent actors file there and the
// user's tickets keep the default first non-Untriaged column (Backlog when
// Untriaged is placed before it). Without Untriaged, every actor uses the
// first column.
func (b *Board) DefaultColumn(actor string) string {
	if b == nil || len(b.Columns) == 0 {
		return ""
	}
	firstDefault := ""
	for _, c := range b.Columns {
		if !IsUntriaged(c) {
			firstDefault = c
			break
		}
	}
	if firstDefault == "" {
		firstDefault = b.Columns[0]
	}
	if b.IsAgentActorOn(actor) {
		for _, c := range b.Columns {
			if IsUntriaged(c) {
				return c
			}
		}
	}
	return firstDefault
}

// ReporterKind returns "user" or "agent" for a reporter actor, given staff
// names when known. A known agent actor is an agent; everything else
// (including an empty legacy actor) is the user.
func ReporterKind(reporter string, staff ...string) string {
	if IsAgentActor(reporter) {
		return "agent"
	}
	for _, name := range staff {
		if strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(reporter)) {
			return "agent"
		}
	}
	return "user"
}

// ReporterMatches reports whether a ticket's reporter satisfies a CLI/API
// reporter filter: user, agent, or an actor name (case-insensitive).
func ReporterMatches(reporter, filter string, staff ...string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	switch strings.ToLower(filter) {
	case "user":
		return ReporterKind(reporter, staff...) == "user"
	case "agent":
		return ReporterKind(reporter, staff...) == "agent"
	}
	return strings.EqualFold(strings.TrimSpace(reporter), filter)
}

// AnsweredByUser reports whether the ticket's current question has an answer
// recorded by a user actor rather than an agent.
func (b *Board) AnsweredByUser(t *Ticket) bool {
	if t == nil || t.NeedsUser == nil || strings.TrimSpace(t.NeedsUser.Answer) == "" {
		return false
	}
	for _, ev := range slices.Backward(t.History) {
		if ev.Kind != EventAnswered {
			continue
		}
		actor := strings.TrimSpace(ev.Actor)
		if actor == "" {
			return false
		}
		return !b.IsAgentActorOn(actor)
	}
	return false
}

// NormalizeLabels trims labels, drops empties and duplicates, and preserves
// their first-seen order.
func NormalizeLabels(labels []string) []string {
	if len(labels) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(labels))
	out := make([]string, 0, len(labels))
	for _, l := range labels {
		l = strings.TrimSpace(l)
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// deriveReporter fills Reporter from the creation history entry when it
// isn't already set on the ticket.
func (t *Ticket) deriveReporter() {
	if strings.TrimSpace(t.Reporter) != "" {
		return
	}
	for _, ev := range t.History {
		if ev.Kind == EventCreated {
			if strings.TrimSpace(ev.Actor) != "" {
				t.Reporter = ev.Actor
			}
			return
		}
	}
	if len(t.History) > 0 {
		t.Reporter = t.History[0].Actor
	}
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
	Path    string    `json:"path"`
	Kind    string    `json:"kind,omitempty"`
	Caption string    `json:"caption,omitempty"`
	Group   string    `json:"group,omitempty"`
	Added   time.Time `json:"added"`
}

// Event is one line of a ticket's history.
type Event struct {
	At    time.Time `json:"at"`
	Actor string    `json:"actor"`
	Kind  string    `json:"kind"`
	From  string    `json:"from,omitempty"`
	To    string    `json:"to,omitempty"`
}

// History event kinds.
const (
	EventCreated  = "created"
	EventMoved    = "moved"
	EventArchived = "archived"
	EventAsked    = "asked"
	EventAnswered = "answered"
)

// ErrNotFound is returned for a slug with no ticket file.
var ErrNotFound = errors.New("ticket not found")

// ErrNoBoard is returned when a project has no .board/board.json.
var ErrNoBoard = errors.New("no board: run init first")

func (b *Board) validate(root string) error {
	if b.Version != Version {
		return fmt.Errorf("version %d, want %d", b.Version, Version)
	}
	if strings.TrimSpace(b.Name) == "" {
		return errors.New("name is empty")
	}
	if len(b.Columns) == 0 {
		return errors.New("no columns")
	}
	if err := uniqueNames("column", b.Columns); err != nil {
		return err
	}
	if err := uniqueNames("lane", b.Lanes); err != nil {
		return err
	}
	for column, mode := range b.ColumnSort {
		if !slices.Contains(b.Columns, column) {
			return fmt.Errorf("column_sort %q is not a column", column)
		}
		if mode != ColumnSortNewestFirst {
			return fmt.Errorf("column_sort %q mode %q is not %q", column, mode, ColumnSortNewestFirst)
		}
	}
	if b.Director != nil {
		if b.Director.Mode != "" {
			switch b.Director.Mode {
			case ModeInteractive, ModeOperator:
			default:
				return fmt.Errorf("director mode %q is not one of %q, %q", b.Director.Mode, ModeInteractive, ModeOperator)
			}
		}
		for id, limit := range b.Director.HarnessLimits {
			if strings.TrimSpace(id) == "" {
				return errors.New("director harness_limits has empty harness name")
			}
			if limit < 0 {
				return fmt.Errorf("director harness_limits[%q] must be >= 0, got %d", id, limit)
			}
		}
		if m := b.Director.CheckinMinutes; m != nil && *m < 0 {
			return fmt.Errorf("director checkin_minutes must be >= 0, got %d", *m)
		}
		if b.Director.CheckinAfterMinutes < 0 {
			return fmt.Errorf("director checkin_after_minutes must be >= 0, got %d", b.Director.CheckinAfterMinutes)
		}
		if t := b.Director.CheckinProgressingThreshold; t < 0 || t > 1 {
			return fmt.Errorf("director checkin_progressing_threshold must be between 0 and 1, got %g", t)
		}
		if a := b.Director.AutoReview; a != nil {
			if a.MaxRounds < 0 {
				return fmt.Errorf("director auto_review.max_rounds must be >= 0, got %d", a.MaxRounds)
			}
			if a.Timeout < 0 {
				return fmt.Errorf("director auto_review.timeout must be >= 0, got %s", a.Timeout)
			}
			if a.Timeout > MaxAutoReviewTimeout {
				return fmt.Errorf("director auto_review.timeout must be at most %s, got %s", MaxAutoReviewTimeout, a.Timeout)
			}
			for _, id := range a.For {
				if strings.TrimSpace(id) == "" {
					return errors.New("director auto_review.for has empty harness name")
				}
			}
		}
		if err := validateStaff(root, b.Director.Staff); err != nil {
			return err
		}
	}
	return nil
}

func validateStaff(root string, staff []StaffAgent) error {
	seen := map[string]bool{}
	for i, s := range staff {
		if !staffNameRE.MatchString(s.Name) {
			return fmt.Errorf("director staff[%d] name %q must match %s", i, s.Name, staffNameRE)
		}
		if seen[s.Name] {
			return fmt.Errorf("director staff name %q twice", s.Name)
		}
		seen[s.Name] = true
		if s.Harness == "" || !harness.IsKnown(s.Harness) {
			return fmt.Errorf("director staff %q has unknown harness %q", s.Name, s.Harness)
		}
		if !slices.Contains(staffHarnesses, s.Harness) {
			return fmt.Errorf("director staff %q harness %q is not supported for staff agents (use %s)", s.Name, s.Harness, strings.Join(staffHarnesses, ", "))
		}
		if strings.TrimSpace(s.BriefFile) == "" {
			return fmt.Errorf("director staff %q has empty brief_file", s.Name)
		}
		if _, err := StaffBriefPath(root, s.BriefFile); err != nil {
			return fmt.Errorf("director staff %q %w", s.Name, err)
		}
	}
	return nil
}

// StaffBriefPath resolves a staff agent's brief_file under root. Brief files
// come from board.json, so reject absolute paths, paths that escape root,
// symlinks at any component, and targets that resolve outside root.
//
// See REGRESSIONS.md: "Staff brief files must not follow symlinks".
func StaffBriefPath(root, rel string) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", errors.New("brief_file is empty")
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("brief_file %q must be relative to the board root", rel)
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("brief_file %q must stay under the board root", rel)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("brief_file %q: resolve board root: %w", rel, err)
	}
	cur := root
	parts := strings.Split(clean, string(filepath.Separator))
	var fi os.FileInfo
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return "", fmt.Errorf("brief_file %q: %w", rel, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("brief_file %q: %s is a symlink", rel, cur)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return "", fmt.Errorf("brief_file %q: %s is not a directory", rel, cur)
		}
		fi = info
	}
	realPath, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return "", fmt.Errorf("brief_file %q: %w", rel, err)
	}
	if !pathWithin(realRoot, realPath) {
		return "", fmt.Errorf("brief_file %q resolves outside the board root", rel)
	}
	if fi.IsDir() {
		return "", fmt.Errorf("brief_file %q is a directory", rel)
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("brief_file %q is not a regular file", rel)
	}
	return cur, nil
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func uniqueNames(what string, names []string) error {
	seen := map[string]bool{}
	for _, n := range names {
		if strings.TrimSpace(n) == "" {
			return fmt.Errorf("empty %s name", what)
		}
		if seen[n] {
			return fmt.Errorf("%s %q twice", what, n)
		}
		seen[n] = true
	}
	return nil
}

// validate checks a ticket against its board. It doesn't check Parent: a
// dangling parent is a stale link, not a broken ticket.
func (t *Ticket) validate(b *Board) error {
	if strings.TrimSpace(t.Title) == "" {
		return errors.New("title is empty")
	}
	if !slices.Contains(b.Columns, t.Column) {
		return fmt.Errorf("column %q is not one of %q", t.Column, b.Columns)
	}
	if t.Lane != "" && !slices.Contains(b.Lanes, t.Lane) {
		return fmt.Errorf("lane %q is not one of %q", t.Lane, b.Lanes)
	}
	for i, n := range t.Notes {
		if (n.X == nil) != (n.Y == nil) {
			return fmt.Errorf("note %d has only one of x and y", i)
		}
		if n.X != nil && (*n.X < 0 || *n.X > 1 || *n.Y < 0 || *n.Y > 1) {
			return fmt.Errorf("note %d is pinned outside its picture", i)
		}
	}
	if t.NeedsUser != nil && strings.TrimSpace(t.NeedsUser.Question) == "" {
		return errors.New("needs_user has no question")
	}
	return nil
}

// Waiting reports whether the ticket holds an unanswered question for the user.
func (t *Ticket) Waiting() bool {
	return t.NeedsUser != nil && t.NeedsUser.Answer == ""
}
