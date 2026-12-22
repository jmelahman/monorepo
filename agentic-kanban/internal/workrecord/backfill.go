// Package workrecord rebuilds the attempts and review verdicts from before the
// server recorded them, as far as the board files, the sessions and the
// harnesses' own logs prove them.
package workrecord

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
)

// backfillName marks the backfill as done, so it runs once per database.
const backfillName = "attempts-and-verdicts"

// startSlack is how far a dispatch event may lag its worker's start: it is
// recorded once the prompt is handed over.
const startSlack = 2 * time.Minute

// ModelReader returns the models a harness's logs show answering in a session.
type ModelReader func(ctx context.Context, sess *db.Session, harnessID string, since, until time.Time) ([]string, error)

// Result counts what a backfill stored.
type Result struct {
	Attempts, WithModel, HandedOff, Verdicts, Unreadable int
}

// Run does the backfill unless it already ran. It only reads the board files
// and logs. A board or a log it can't read is counted and passed over; a
// failure to store anything leaves the rest for the next start.
func Run(ctx context.Context, store *db.Store, models ModelReader) (Result, error) {
	var res Result
	if done, err := store.WorkBackfillDone(ctx, backfillName); err != nil || done {
		return res, err
	}
	boards, err := store.ListBoards(ctx)
	if err != nil {
		return res, err
	}
	for i := range boards {
		if err := backfillBoard(ctx, store, models, &boards[i], &res); err != nil {
			return res, fmt.Errorf("board %d: %w", boards[i].ID, err)
		}
	}
	return res, store.FinishWorkBackfill(ctx, backfillName)
}

// RunLogged is Run for the server's start: it logs the outcome.
func RunLogged(ctx context.Context, store *db.Store, models ModelReader) {
	res, err := Run(ctx, store, models)
	if err != nil {
		log.Printf("work backfill: %v (tried again at the next start)", err)
	} else if res != (Result{}) {
		log.Printf("work backfill: %+v", res)
	}
}

func backfillBoard(ctx context.Context, store *db.Store, models ModelReader, b *db.Board, res *Result) error {
	tickets, err := store.ListTickets(ctx, b.ID)
	if err != nil {
		return err
	}
	archived, err := store.ListArchivedTickets(ctx, b.ID)
	if err != nil {
		return err
	}
	list, err := store.ListSessionsByBoard(ctx, b.ID)
	if err != nil {
		return err
	}
	sessions := map[int64]*db.Session{}
	for i := range list {
		sessions[list[i].TicketID] = &list[i]
	}
	turns, err := store.ListWorkerTurns(ctx, []int64{b.ID})
	if err != nil {
		return err
	}
	files := map[string]board.Ticket{}
	if root := filesync.Root(b); root != "" {
		if s, err := board.Open(root); err == nil {
			found, _, err := s.List(true)
			if err != nil {
				res.Unreadable++
			}
			for _, t := range found {
				files[t.Slug] = t
			}
		} else if !errors.Is(err, board.ErrNoBoard) {
			res.Unreadable++
		}
	}
	for _, t := range append(tickets, archived...) {
		if err := ctx.Err(); err != nil {
			return err
		}
		uid, err := store.GetTicketUID(ctx, t.ID)
		if err != nil {
			return err
		}
		if uid == "" {
			continue
		}
		file := files[t.Slug]
		h := history{store: store, models: models, ticketID: t.ID, uid: uid, file: &file, sess: sessions[t.ID], turns: turns, res: res}
		if err := h.attempts(ctx); err != nil {
			return fmt.Errorf("attempts of %s: %w", t.Slug, err)
		}
		if err := h.verdicts(ctx); err != nil {
			return fmt.Errorf("verdicts on %s: %w", t.Slug, err)
		}
	}
	return nil
}

// history is what is known about one ticket's past work.
type history struct {
	store    *db.Store
	models   ModelReader
	ticketID int64
	uid      string
	file     *board.Ticket // empty when the ticket has no file
	sess     *db.Session   // nil when it has none
	turns    []db.WorkerTurn
	res      *Result
}

func (h *history) attempts(ctx context.Context) error {
	recorded, err := h.store.TicketAttempts(ctx, h.uid)
	if err != nil {
		return err
	}
	// Work from here on was recorded as it happened.
	var cutoff time.Time
	for _, a := range recorded {
		if !strings.HasPrefix(a.RunID, db.BackfillRunPrefix) {
			cutoff = a.StartedAt.Add(-startSlack)
			break
		}
	}
	past := pastAttempts(h.file.History, h.sess, cutoff)
	for i := range past {
		a := &past[i]
		until := a.EndedAt
		if until.IsZero() {
			if until = cutoff; until.IsZero() {
				until = time.Now()
			}
		}
		a.RunID = fmt.Sprintf("%s%s:%d", db.BackfillRunPrefix, h.uid, i+1)
		a.Backfilled = true
		a.ObservedModels = h.observed(ctx, a.Harness, a.StartedAt.Add(-startSlack), until)
		if n := len(a.ObservedModels); n > 0 {
			a.ObservedModel = a.ObservedModels[n-1]
			h.res.WithModel++
		}
		if err := h.store.OpenAttempt(ctx, h.ticketID, *a); err != nil {
			return err
		}
		h.res.Attempts++
		if a.Ending == db.AttemptHandedOff {
			h.res.HandedOff++
		}
	}
	return nil
}

// pastAttempts rebuilds the attempts from before cutoff (zero: all of them).
// Dispatches in a row to one harness count as one attempt, as a message to a
// running worker is recorded like a new start. A session without a dispatch
// event proves one attempt. How the last one ended was never recorded.
func pastAttempts(events []board.Event, sess *db.Session, cutoff time.Time) []db.Attempt {
	past := func(at time.Time) bool { return cutoff.IsZero() || at.Before(cutoff) }
	var out []db.Attempt
	var lastDispatch time.Time
	for _, ev := range events {
		if ev.Kind != board.EventDispatched || !past(ev.At) {
			continue
		}
		lastDispatch = ev.At
		if n := len(out); n > 0 {
			if out[n-1].Harness == ev.Harness {
				continue
			}
			out[n-1].EndedAt, out[n-1].Ending = ev.At, db.AttemptHandedOff
		}
		out = append(out, db.Attempt{Harness: ev.Harness, StartedAt: ev.At})
	}
	if sess == nil {
		return out
	}
	if len(out) == 0 {
		if sess.StartedAt == nil || !past(time.Unix(*sess.StartedAt, 0)) {
			return nil
		}
		lastDispatch = time.Unix(*sess.StartedAt, 0)
		out = []db.Attempt{{Harness: sess.Harness, StartedAt: lastDispatch}}
	}
	last := &out[len(out)-1]
	for i := range out {
		out[i].SessionID = sess.ID
	}
	// The session row holds what its latest run was asked for and when it
	// stopped, so with a later run recorded it says nothing about this one.
	if cutoff.IsZero() {
		if sess.Harness == last.Harness {
			last.RequestedModel = strings.TrimSpace(sess.Model)
		}
		if sess.StoppedAt != nil {
			if at := time.Unix(*sess.StoppedAt, 0); !at.Before(lastDispatch) {
				last.EndedAt = at
			}
		}
	}
	return out
}

// observed returns the models seen answering in the session, oldest first.
func (h *history) observed(ctx context.Context, harnessID string, since, until time.Time) []string {
	if h.sess == nil {
		return nil
	}
	if harnessID == "codex" {
		var out []string
		seen := map[string]bool{}
		for _, t := range h.turns {
			if t.SessionID != h.sess.ID || t.TicketUID != h.uid || t.StartedAt == nil || t.ObservedModel == "" ||
				*t.StartedAt < since.Unix() || *t.StartedAt > until.Unix() || seen[t.ObservedModel] {
				continue
			}
			seen[t.ObservedModel] = true
			out = append(out, t.ObservedModel)
		}
		return out
	}
	models, err := h.models(ctx, h.sess, harnessID, since, until)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("work backfill: session %d models: %v", h.sess.ID, err)
		}
		h.res.Unreadable++
		return nil
	}
	return models
}

var (
	autoReviewNote = regexp.MustCompile(`(?i)^Auto-review \(round (\d+)\):\s*(LGTM|CHANGES NEEDED|error)\b`)
	reviewedCommit = regexp.MustCompile(`\(reviewed ([0-9a-f]{40})\)\s*$`)
	reviewFallback = regexp.MustCompile(`\[fallback: ([a-z0-9-]+)(?:/([^\]]+))?\]`)
)

// verdicts stores the auto-review verdicts the ticket's notes state. The reason
// was never written down, and the reviewer only when it was a fallback. The
// director's reviews were free text, so they stay notes.
func (h *history) verdicts(ctx context.Context) error {
	stored, err := h.store.TicketVerdicts(ctx, h.uid)
	if err != nil {
		return err
	}
	// Notes and verdicts are written together, so from the first one recorded
	// live, or left by an earlier try, every note has its verdict.
	have := map[int64]bool{}
	var live time.Time
	for _, v := range stored {
		if v.Backfilled {
			have[v.At.Unix()] = true
		} else if v.Source == db.VerdictFromAutoReview && live.IsZero() {
			live = v.At
		}
	}
	for _, n := range h.file.Notes {
		v, ok := noteVerdict(n)
		if !ok || have[n.At.Unix()] || (!live.IsZero() && !n.At.Before(live.Add(-time.Second))) {
			continue
		}
		if h.sess != nil {
			v.SessionID = h.sess.ID
		}
		if err := h.store.AddVerdict(ctx, h.ticketID, v); err != nil {
			return err
		}
		h.res.Verdicts++
	}
	return nil
}

func noteVerdict(n board.Note) (db.Verdict, bool) {
	text := strings.TrimSpace(n.Text)
	m := autoReviewNote.FindStringSubmatch(text)
	if m == nil || n.Author != db.VerdictFromAutoReview {
		return db.Verdict{}, false
	}
	round, err := strconv.Atoi(m[1])
	if err != nil {
		return db.Verdict{}, false
	}
	v := db.Verdict{Round: round, Source: db.VerdictFromAutoReview, At: n.At, Backfilled: true}
	switch strings.ToUpper(m[2]) {
	case "LGTM":
		v.Verdict = db.VerdictApproved
	case "ERROR":
		v.Verdict = db.VerdictError
	default:
		v.Verdict = db.VerdictChanges
	}
	if m := reviewedCommit.FindStringSubmatch(text); m != nil {
		v.Commit = m[1]
	}
	if m := reviewFallback.FindStringSubmatch(text); m != nil {
		v.ReviewerHarness, v.ReviewerModel = m[1], m[2]
	}
	return v, true
}
