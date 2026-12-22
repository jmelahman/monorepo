package usagerecord

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

const (
	// settle is how long a log gets to be written out after the event that
	// says it changed. Events of one ticket within it cause one read.
	settle = 3 * time.Second
	// agentsEvery is how often the directors' and staff's logs are read. They
	// run for days, and Insights only shows their total.
	agentsEvery = 30 * time.Minute

	backfillName = "token-usage"
)

// Recorder reads the logs of tickets whose workers did something, one ticket
// at a time and behind everything else.
type Recorder struct {
	store     *db.Store
	homes     StateHomes
	onChanged func(ticketID int64)

	since  time.Time         // when recording began; older usage is backfilled
	stamps map[string]string // the directors' logs as last read, by path

	mu      sync.Mutex
	pending map[int64]bool // sessions
	wake    chan struct{}
}

// New returns a recorder that does nothing until Run.
func New(store *db.Store, homes StateHomes) *Recorder {
	return &Recorder{
		store: store, homes: homes, onChanged: func(int64) {},
		stamps: map[string]string{}, pending: map[int64]bool{}, wake: make(chan struct{}, 1),
	}
}

// SetChangedNotifier registers fn to be told of a ticket whose usage changed,
// or of ticket 0 for a change to many tickets or to directors and staff. Call
// it before Run.
func (r *Recorder) SetChangedNotifier(fn func(ticketID int64)) { r.onChanged = fn }

// Session says that a session's worker, or the reviewer of its work, did
// something. It never blocks.
func (r *Recorder) Session(sessionID int64) {
	r.mu.Lock()
	r.pending[sessionID] = true
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run records until ctx ends. The first time ever, it begins with the tickets
// from before there was a recorder.
func (r *Recorder) Run(ctx context.Context) {
	if err := r.Backfill(ctx); err != nil && ctx.Err() == nil {
		log.Printf("token usage: backfill: %v", err)
	}
	r.agents(ctx)
	tick := time.NewTicker(agentsEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			r.agents(ctx)
		case <-r.wake:
			select {
			case <-time.After(settle):
			case <-ctx.Done():
				return
			}
			r.mu.Lock()
			sessions := r.pending
			r.pending = map[int64]bool{}
			r.mu.Unlock()
			for id := range sessions {
				// Without its session, nothing says where a ticket's logs are.
				if sess, err := r.store.GetSession(ctx, id); err == nil {
					r.ticket(ctx, sess.TicketID)
				}
			}
		}
	}
}

func (r *Recorder) ticket(ctx context.Context, id int64) {
	changed, err := r.Ticket(ctx, id)
	if err != nil && ctx.Err() == nil && !errors.Is(err, db.ErrNotFound) {
		log.Printf("token usage: ticket %d: %v", id, err)
	}
	if changed {
		r.onChanged(id)
	}
}

func (r *Recorder) agents(ctx context.Context) {
	changed, err := r.Agents(ctx)
	if err != nil && ctx.Err() == nil {
		log.Printf("token usage: directors: %v", err)
	}
	if changed {
		r.onChanged(0)
	}
}

// Backfill reads the logs of every ticket the first time it runs on a
// database, and does nothing after that. Tickets whose worker stopped while no
// server was watching are read on every start.
func (r *Recorder) Backfill(ctx context.Context) error {
	var err error
	if r.since, err = r.store.UsageSince(ctx); err != nil {
		return err
	}
	done, err := r.store.WorkBackfillDone(ctx, backfillName)
	if err != nil {
		return err
	}
	boards, err := r.store.ListBoards(ctx)
	if err != nil {
		return err
	}
	changed, failed := 0, 0
	for _, b := range boards {
		tickets, err := r.store.ListTickets(ctx, b.ID)
		if err != nil {
			return err
		}
		archived, err := r.store.ListArchivedTickets(ctx, b.ID)
		if err != nil {
			return err
		}
		var recent map[int64]bool
		if done {
			if recent, err = r.recentlyWorked(ctx, b.ID); err != nil {
				return err
			}
		}
		for _, t := range append(tickets, archived...) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if done && !recent[t.ID] {
				continue
			}
			n, err := r.Ticket(ctx, t.ID)
			if err != nil {
				failed++
				log.Printf("token usage: ticket %d: %v", t.ID, err)
			}
			if n {
				changed++
			}
		}
	}
	if changed > 0 {
		r.onChanged(0)
	}
	if done {
		return nil
	}
	log.Printf("token usage: backfilled %d tickets, %d with a log that can't be read", changed, failed)
	return r.store.FinishWorkBackfill(ctx, backfillName)
}

// recentlyWorked names the board's tickets whose session is running or stopped
// in the last day.
func (r *Recorder) recentlyWorked(ctx context.Context, boardID int64) (map[int64]bool, error) {
	sessions, err := r.store.ListSessionsByBoard(ctx, boardID)
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	since := time.Now().Add(-24 * time.Hour).Unix()
	for _, s := range sessions {
		if s.StartedAt != nil && (s.StoppedAt == nil || *s.StoppedAt >= since) {
			out[s.TicketID] = true
		}
	}
	return out, nil
}

// fileStamp changes whenever a log does. SQLite writes land in the -wal file
// first. It is empty when there is no log.
func fileStamp(path string) string {
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	stamp := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
	if wal, err := os.Stat(path + "-wal"); err == nil {
		stamp += fmt.Sprintf(":%d:%d", wal.Size(), wal.ModTime().UnixNano())
	}
	return stamp
}
