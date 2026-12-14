// Package activity keeps a short feed of what happened on each board, for
// agents to wait on. An agent such as the director runs `kanban wait`, which
// blocks until something it cares about happens (the user answers a
// question, a job ends, a worker goes idle) and then returns everything that
// happened since its last wait, so nothing is missed while it works.
package activity

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
)

// EventType is the event bus type that carries an Entry, for publishers
// (such as filesync) that see board activity first.
const EventType = "activity"

// Entry kinds besides the board history kinds (created, moved, archived,
// asked, answered).
const (
	KindNoted          = "noted"
	KindJobDone        = "job.done"
	KindSessionIdle    = "session.idle"
	KindSessionWaiting = "session.waiting"
	KindSessionError   = "session.error"
	KindSessionStopped = "session.stopped"
)

// Entry is one thing that happened on a board.
type Entry struct {
	Seq       int64     `json:"seq"`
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

// keep bounds each board's feed. A waiter that falls further behind than this
// misses the oldest entries; it rereads the board anyway when it wakes.
const keep = 1000

// Filter picks the entries a waiter wants. Empty Kinds means every kind.
type Filter struct {
	Kinds []string
	// SkipActor drops the waiter's own changes, so it isn't woken by them.
	SkipActor string
}

func (f Filter) match(e Entry) bool {
	if f.SkipActor != "" && strings.EqualFold(e.Actor, f.SkipActor) {
		return false
	}
	return len(f.Kinds) == 0 || slices.Contains(f.Kinds, e.Kind)
}

type cursorKey struct {
	board    int64
	consumer string
}

// Feed holds the recent entries of every board.
type Feed struct {
	// Slug names the ticket with a database id, for entries that come from
	// sessions and jobs. Optional.
	Slug func(ticketID int64) string

	mu       sync.Mutex
	seq      int64
	boards   map[int64][]Entry
	cursors  map[cursorKey]int64
	sessions map[int64]string // session id → last status seen
	changed  chan struct{}    // closed and replaced on every Add
}

// New returns an empty feed.
func New() *Feed {
	return &Feed{
		boards:   map[int64][]Entry{},
		cursors:  map[cursorKey]int64{},
		sessions: map[int64]string{},
		changed:  make(chan struct{}),
	}
}

// Add appends an entry to a board's feed and wakes its waiters.
func (f *Feed) Add(boardID int64, e Entry) {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	if e.Slug == "" && e.TicketID != 0 && f.Slug != nil {
		e.Slug = f.Slug(e.TicketID)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	e.Seq = f.seq
	list := append(f.boards[boardID], e)
	if len(list) > keep {
		list = slices.Clone(list[len(list)-keep:])
	}
	f.boards[boardID] = list
	close(f.changed)
	f.changed = make(chan struct{})
}

// Since returns a board's entries after seq that pass the filter.
func (f *Feed) Since(boardID, seq int64, filter Filter) []Entry {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Entry{}
	for _, e := range f.boards[boardID] {
		if e.Seq > seq && filter.match(e) {
			out = append(out, e)
		}
	}
	return out
}

// Wait returns the entries the consumer hasn't seen that pass the filter,
// blocking until there is at least one or ctx ends (then it returns none and
// ctx's error). A consumer's first wait starts from now. Entries the filter
// drops count as seen.
func (f *Feed) Wait(ctx context.Context, boardID int64, consumer string, filter Filter) ([]Entry, error) {
	key := cursorKey{boardID, consumer}
	f.mu.Lock()
	cur, ok := f.cursors[key]
	if !ok {
		cur = f.seq
		f.cursors[key] = cur
	}
	f.mu.Unlock()
	for {
		f.mu.Lock()
		var out []Entry
		for _, e := range f.boards[boardID] {
			if e.Seq > cur && filter.match(e) {
				out = append(out, e)
			}
		}
		latest := f.seq
		changed := f.changed
		if len(out) > 0 {
			f.cursors[key] = latest
			f.mu.Unlock()
			return out, nil
		}
		cur = latest
		f.cursors[key] = latest
		f.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

// Observe turns event bus events into entries: filesync's activity, jobs
// that end, and sessions that go idle, wait for permission, fail or stop.
// Register it with the bus's OnEvent.
func (f *Feed) Observe(boardID int64, typ string, data any) {
	switch typ {
	case EventType:
		if e, ok := data.(Entry); ok {
			f.Add(boardID, e)
		}
	case "job_updated":
		var j struct {
			ID       int64  `json:"id"`
			Name     string `json:"name"`
			TicketID int64  `json:"ticket_id"`
			State    string `json:"state"`
		}
		if !decode(data, &j) {
			return
		}
		switch j.State {
		case "queued", "running":
			return
		}
		f.Add(boardID, Entry{Kind: KindJobDone, JobID: j.ID, TicketID: j.TicketID, State: j.State, Text: j.Name})
	case "session_updated":
		var s struct {
			ID       int64  `json:"id"`
			TicketID int64  `json:"ticket_id"`
			Status   string `json:"status"`
		}
		if !decode(data, &s) {
			return
		}
		f.mu.Lock()
		prev := f.sessions[s.ID]
		f.sessions[s.ID] = s.Status
		f.mu.Unlock()
		if prev == s.Status {
			return
		}
		kind := map[string]string{
			"idle":          KindSessionIdle,
			"awaiting_perm": KindSessionWaiting,
			"error":         KindSessionError,
			"stopped":       KindSessionStopped,
		}[s.Status]
		if kind == "" || (kind == KindSessionIdle && prev != "working") {
			return // working, or idle without having worked: a fresh start
		}
		f.Add(boardID, Entry{Kind: kind, SessionID: s.ID, TicketID: s.TicketID, State: s.Status})
	}
}

func decode(data any, v any) bool {
	b, err := json.Marshal(data)
	return err == nil && json.Unmarshal(b, v) == nil
}
