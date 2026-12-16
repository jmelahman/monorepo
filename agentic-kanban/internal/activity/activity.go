// Package activity keeps a short feed of what happened on each board, for
// agents to wait on. An agent such as the director runs `kanban wait`, which
// blocks until something it cares about happens (the user answers a
// question, a job ends, a worker goes idle) and then returns everything that
// happened since its last wait, so nothing is missed while it works.
package activity

import (
	"context"
	"encoding/json"
	"fmt"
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
	KindNoted           = "noted"
	KindJobDone         = "job.done"
	KindSessionIdle     = "session.idle"
	KindSessionFinished = "session.finished"
	KindSessionWaiting  = "session.waiting"
	KindSessionError    = "session.error"
	KindSessionStopped  = "session.stopped"
)

// Entry is one thing that happened on a board.
type Entry struct {
	Seq int64 `json:"seq"`
	// BoardID is set on entries a wait over several boards returns.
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
	waiters  map[cursorKey]int
	sessions map[int64]string // session id → last status seen
	actors   map[int64]string // session id → who asked it to stop
	changed  chan struct{}    // closed and replaced on every Add
}

// New returns an empty feed.
func New() *Feed {
	return &Feed{
		boards:   map[int64][]Entry{},
		cursors:  map[cursorKey]int64{},
		waiters:  map[cursorKey]int{},
		sessions: map[int64]string{},
		actors:   map[int64]string{},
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

// Mark starts a consumer's feed now, unless it already has a place in it, so
// its first wait returns what happened since Mark rather than since that wait.
// The server marks the director when it starts it.
func (f *Feed) Mark(boardID int64, consumer string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := cursorKey{boardID, consumer}
	if _, ok := f.cursors[key]; !ok {
		f.cursors[key] = f.seq
	}
}

// Commit records that the consumer has received the entries up to seq. Wait
// doesn't move past entries it returns until they're committed, so a waiter
// that goes away before reading its reply gets them again.
func (f *Feed) Commit(boardID int64, consumer string, seq int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := cursorKey{boardID, consumer}
	if seq > f.cursors[key] {
		f.cursors[key] = seq
	}
}

// Attribute names who stopped a session, for the session.stopped entry that
// follows, so that a waiter skipping its own actions isn't woken by it.
func (f *Feed) Attribute(sessionID int64, actor string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actors[sessionID] = actor
}

// Wait returns the entries the consumer hasn't seen that pass the filter,
// blocking until there is at least one or ctx ends (then it returns none and
// ctx's error). A consumer's first wait starts from Mark, or from now. Entries
// the filter drops count as seen; those it returns count once Commit says so.
func (f *Feed) Wait(ctx context.Context, boardID int64, consumer string, filter Filter) ([]Entry, error) {
	out, err := f.WaitBoards(ctx, []int64{boardID}, consumer, filter)
	for i := range out {
		out[i].BoardID = 0
	}
	return out, err
}

// WaitBoards is Wait over several boards at once, for a director that runs
// more than one: it returns as soon as any has something, each entry naming
// its board, in the order they happened. Commit each board's entries.
//
// Every pass rereads the consumer's committed cursors, so a commit made while
// this wait sleeps (by another wait of the same consumer, say) isn't undone:
// an event already delivered from one board must not come back when another
// board wakes this wait. A board with nothing to return moves straight to now.
// See REGRESSIONS.md: "`kanban wait` cursors are keyed by consumer and board".
func (f *Feed) WaitBoards(ctx context.Context, boardIDs []int64, consumer string, filter Filter) ([]Entry, error) {
	f.mu.Lock()
	for _, b := range boardIDs {
		key := cursorKey{b, consumer}
		if _, ok := f.cursors[key]; !ok {
			f.cursors[key] = f.seq
		}
		f.waiters[key]++
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		for _, b := range boardIDs {
			key := cursorKey{b, consumer}
			if n := f.waiters[key] - 1; n <= 0 {
				delete(f.waiters, key)
			} else {
				f.waiters[key] = n
			}
		}
		f.mu.Unlock()
	}()
	for {
		f.mu.Lock()
		var out []Entry
		has := make(map[int64]bool, len(boardIDs))
		for _, b := range boardIDs {
			cur := f.cursors[cursorKey{b, consumer}]
			for _, e := range f.boards[b] {
				if e.Seq > cur && filter.match(e) {
					e.BoardID = b
					out = append(out, e)
					has[b] = true
				}
			}
		}
		latest := f.seq
		changed := f.changed
		for _, b := range boardIDs {
			if key := (cursorKey{b, consumer}); !has[b] && f.cursors[key] < latest {
				f.cursors[key] = latest
			}
		}
		f.mu.Unlock()
		if len(out) > 0 {
			slices.SortFunc(out, func(a, b Entry) int { return int(a.Seq - b.Seq) })
			return out, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

// Take is WaitBoards for a waiter that delivers its entries over the
// network: it claims what it returns at once, so a second wait by the same
// consumer running alongside (a director that started another background
// wait) gets only what this one didn't. Call undo when the entries were not
// delivered, to hand them to the consumer's next wait.
func (f *Feed) Take(ctx context.Context, boardIDs []int64, consumer string, filter Filter) (out []Entry, undo func(), err error) {
	for {
		got, err := f.WaitBoards(ctx, boardIDs, consumer, filter)
		if err != nil {
			return nil, func() {}, err
		}
		f.mu.Lock()
		prev := map[int64]int64{}
		claimed := map[int64]int64{}
		out = got[:0]
		for _, e := range got {
			key := cursorKey{e.BoardID, consumer}
			if _, ok := prev[e.BoardID]; !ok {
				prev[e.BoardID] = f.cursors[key]
			}
			if e.Seq <= prev[e.BoardID] {
				continue // another wait took it meanwhile
			}
			out = append(out, e)
			claimed[e.BoardID] = max(claimed[e.BoardID], e.Seq)
		}
		for b, seq := range claimed {
			f.cursors[cursorKey{b, consumer}] = seq
		}
		f.mu.Unlock()
		if len(out) == 0 {
			continue
		}
		return out, func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			for b, seq := range claimed {
				// Only if no later wait has moved on since.
				if key := (cursorKey{b, consumer}); f.cursors[key] == seq {
					f.cursors[key] = prev[b]
				}
			}
		}, nil
	}
}

// Consumer is the default name a `kanban wait` consumer goes by: the actor
// and the board it runs for. Every board's director acts as "director", and a
// root director also waits on its project boards, so the actor alone would
// make the directors share, and steal from, one cursor per board.
func Consumer(actor string, boardID int64) string {
	return fmt.Sprintf("%s@%d", actor, boardID)
}

// Waiters returns the sorted list of consumer names currently blocked in Wait
// or WaitBoards on boardID.
func (f *Feed) Waiters(boardID int64) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k, n := range f.waiters {
		if k.board == boardID && n > 0 {
			out = append(out, k.consumer)
		}
	}
	slices.Sort(out)
	return out
}

// HasWaiter reports whether a consumer is currently blocked waiting on boardID.
// Matches either an exact consumer name or a board-scoped Consumer(actor, id)
// name ("<consumer>@<id>"). When consumer is empty, any active waiter matches.
func (f *Feed) HasWaiter(boardID int64, consumer string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := consumer + "@"
	for k, n := range f.waiters {
		if k.board != boardID || n <= 0 {
			continue
		}
		if consumer == "" || k.consumer == consumer || strings.HasPrefix(k.consumer, prefix) {
			return true
		}
	}
	return false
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
	case KindSessionFinished, KindSessionWaiting:
		var s struct {
			SessionID int64  `json:"session_id"`
			TicketID  int64  `json:"ticket_id"`
			Slug      string `json:"slug"`
			State     string `json:"state"`
			Summary   string `json:"summary"`
		}
		if !decode(data, &s) {
			return
		}
		if typ == KindSessionWaiting && s.SessionID != 0 {
			// Record awaiting_perm so the accompanying session_updated
			// event doesn't emit a duplicate session.waiting entry.
			f.mu.Lock()
			f.sessions[s.SessionID] = "awaiting_perm"
			f.mu.Unlock()
		}
		f.Add(boardID, Entry{
			Kind:      typ,
			SessionID: s.SessionID,
			TicketID:  s.TicketID,
			Slug:      s.Slug,
			State:     s.State,
			Text:      s.Summary,
		})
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
		actor := ""
		if s.Status == "stopped" {
			actor = f.actors[s.ID]
			delete(f.actors, s.ID)
		}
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
		f.Add(boardID, Entry{Kind: kind, SessionID: s.ID, TicketID: s.TicketID, State: s.Status, Actor: actor})
	}
}

func decode(data any, v any) bool {
	b, err := json.Marshal(data)
	return err == nil && json.Unmarshal(b, v) == nil
}
