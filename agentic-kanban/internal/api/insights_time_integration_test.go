package api_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

type timeBoard struct {
	*testEnv
	board *db.Board
	files *board.Store
}

func newTimeBoard(t *testing.T, queued []jobs.Job) *timeBoard {
	t.Helper()
	e := newEnvWith(t, kanbantest.Options{Jobs: queued})
	b := e.seedBoard("Time")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Time", Columns: []string{"Backlog", "Doing", "Review", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	return &timeBoard{testEnv: e, board: b, files: fs}
}

// done records a ticket that went to Doing at start and to Done 100 minutes
// later, with the events between.
func (b *timeBoard) done(title, size string, start time.Time, between ...board.Event) *db.Ticket {
	b.t.Helper()
	tk, err := b.files.Create(board.Ticket{Title: title, Column: "Done"}, "test")
	if err != nil {
		b.t.Fatal(err)
	}
	history := append([]board.Event{{At: start, Kind: board.EventMoved, From: "Backlog", To: "Doing"}}, between...)
	history = append(history, board.Event{At: start.Add(100 * time.Minute), Kind: board.EventMoved, From: "Doing", To: "Done"})
	if _, err := b.files.Update(tk.Slug, "test", func(t *board.Ticket) error {
		t.History = history
		return nil
	}); err != nil {
		b.t.Fatal(err)
	}
	row := b.seedTicket(b.board, title)
	if size != "" {
		if err := b.store.AddEstimates(b.t.Context(), b.board.ID, map[string][]db.Estimate{
			row.Slug: {{Difficulty: size, SetAt: start}},
		}); err != nil {
			b.t.Fatal(err)
		}
	}
	return row
}

func (b *timeBoard) attempt(tk *db.Ticket, run, harness, model string, at time.Time) {
	b.t.Helper()
	if err := b.store.OpenAttempt(b.t.Context(), tk.ID, db.Attempt{
		SessionID: tk.ID, RunID: run, Harness: harness, RequestedModel: model, StartedAt: at,
	}); err != nil {
		b.t.Fatal(err)
	}
}

// turns records completed turns, each a pair of minutes after start.
func (b *timeBoard) turns(tk *db.Ticket, start time.Time, minutes ...[2]int) {
	b.t.Helper()
	rows := make([]db.WorkerTurn, 0, len(minutes))
	for i, m := range minutes {
		from := start.Add(time.Duration(m[0]) * time.Minute).Unix()
		to := start.Add(time.Duration(m[1]) * time.Minute).Unix()
		rows = append(rows, db.WorkerTurn{
			SessionID: tk.ID, BoardID: b.board.ID, TicketSlug: tk.Slug, TurnID: fmt.Sprintf("%s-%d", tk.Slug, i),
			Status: "completed", StartedAt: &from, EndedAt: &to,
		})
	}
	if err := b.store.UpsertWorkerTurns(b.t.Context(), rows); err != nil {
		b.t.Fatal(err)
	}
}

// codex records a ticket one model worked on for the given minutes.
func (b *timeBoard) codex(title, size string, start time.Time, working int) {
	b.t.Helper()
	tk := b.done(title, size, start)
	b.attempt(tk, title, "codex", "openai/model-a#high", start)
	b.turns(tk, start, [2]int{0, working})
}

func job(id, boardID, ticketID int64, start time.Time, created, started, finished int) jobs.Job {
	at := func(m int) time.Time { return start.Add(time.Duration(m) * time.Minute) }
	from, to := at(started), at(finished)
	return jobs.Job{
		ID: id, BoardID: boardID, TicketID: ticketID, State: jobs.Succeeded,
		CreatedAt: at(created), StartedAt: &from, FinishedAt: &to,
	}
}

func TestInsightsTimeSplitsOverlappingJobsAndTurns(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-24 * time.Hour)
	at := func(m int) time.Time { return start.Add(time.Duration(m) * time.Minute) }
	// The first board and ticket of a fresh server are both 1. The two jobs
	// queue and run over each other and over the turns.
	b := newTimeBoard(t, []jobs.Job{
		job(1, 1, 1, start, 25, 35, 60),
		job(2, 1, 1, start, 30, 55, 65),
	})

	mixed := b.done("overlap", "M", start,
		board.Event{At: at(68), Kind: board.EventAsked},
		board.Event{At: at(80), Kind: board.EventAnswered},
		board.Event{At: at(90), Kind: board.EventMoved, From: "Doing", To: "Review"},
	)
	if b.board.ID != 1 || mixed.ID != 1 {
		t.Fatalf("board %d ticket %d, want the ids the jobs name", b.board.ID, mixed.ID)
	}
	b.attempt(mixed, "first", "codex", "model-a", at(0))
	if _, err := b.store.CloseAttempt(t.Context(), "first", db.AttemptLimit, at(80)); err != nil {
		t.Fatal(err)
	}
	b.attempt(mixed, "second", "codex", "model-a", at(85))
	b.turns(mixed, start, [2]int{0, 30}, [2]int{20, 40}, [2]int{50, 70})

	for i := range 4 {
		b.codex(fmt.Sprintf("m%d", i), "M", start, 60)
		b.codex(fmt.Sprintf("large%d", i), "L", start, 60)
	}
	for i := range 5 {
		b.codex(fmt.Sprintf("before%d", i), "M", now.Add(-10*24*time.Hour), 20)
	}
	b.codex("unsized", "", start, 60)
	// No attempt says which model did it.
	b.done("nobody", "M", start)

	got := getInsights(t, b.testEnv, "hours=168").Time

	if len(got.Groups) != 1 {
		t.Fatalf("groups = %+v, want the M group alone", got.Groups)
	}
	g := got.Groups[0]
	if g.BoardID != b.board.ID || g.Model != "model-a" || g.Size != "M" || g.Tickets != 5 || g.WorkingTickets != 5 {
		t.Fatalf("group = %+v", g)
	}
	// The overlapping ticket: 30 working, 10 queued, 30 job, 15 waiting, 10
	// review and 5 unknown of its 100 minutes. The other four worked 60 of
	// theirs and left 40 unrecorded.
	want := api.InsightsTimeParts{
		WorkingSeconds: (30 + 4*60) * 60,
		QueuedSeconds:  10 * 60,
		JobSeconds:     30 * 60,
		WaitingSeconds: 15 * 60,
		ReviewSeconds:  10 * 60,
		UnknownSeconds: (5 + 4*40) * 60,
	}
	if g.Parts != want {
		t.Errorf("parts = %+v, want %+v", g.Parts, want)
	}
	if g.TotalSeconds != 500*60 {
		t.Errorf("total_seconds = %d, want %d", g.TotalSeconds, 500*60)
	}
	if rate(g.MedianSeconds) != 100*60 || rate(g.MedianWorkingSeconds) != 60*60 {
		t.Errorf("medians = %v / %v, want 6000 / 3600", rate(g.MedianSeconds), rate(g.MedianWorkingSeconds))
	}
	if g.Previous == nil || g.Previous.Tickets != 5 || rate(g.Previous.MedianWorkingSeconds) != 20*60 {
		t.Errorf("previous = %+v, want 5 tickets with 20m median working", g.Previous)
	}
	if got.HiddenTickets != 4 || got.UnsizedTickets != 1 || got.UnknownModelTickets != 1 || got.MixedModelTickets != 0 {
		t.Errorf("hidden/unsized/unknown/mixed = %d/%d/%d/%d, want 4/1/1/0",
			got.HiddenTickets, got.UnsizedTickets, got.UnknownModelTickets, got.MixedModelTickets)
	}
	all := got.All
	sum := all.Parts.WorkingSeconds + all.Parts.QueuedSeconds + all.Parts.JobSeconds +
		all.Parts.WaitingSeconds + all.Parts.ReviewSeconds + all.Parts.UnknownSeconds
	if all.Tickets != 11 || sum != all.TotalSeconds || all.TotalSeconds != 1100*60 {
		t.Errorf("all = %d tickets, parts %d of total %d", all.Tickets, sum, all.TotalSeconds)
	}
	wantMix := []api.InsightsTimeModel{{Model: "model-a", Tickets: 10}, {Model: "unknown", Tickets: 1}}
	if fmt.Sprint(all.Mix) != fmt.Sprint(wantMix) {
		t.Errorf("mix = %+v, want %+v", all.Mix, wantMix)
	}
	wantSizes := []api.InsightsTimeSize{{Size: "M", Tickets: 6}, {Size: "L", Tickets: 4}, {Size: "unsized", Tickets: 1}}
	if fmt.Sprint(all.Sizes) != fmt.Sprint(wantSizes) {
		t.Errorf("sizes = %+v, want %+v", all.Sizes, wantSizes)
	}
	if got.Previous.Tickets != 5 {
		t.Errorf("previous tickets = %d, want 5", got.Previous.Tickets)
	}
}

// A worker whose harness records no turns leaves its working time unknown, and
// so does one whose job waits may have been dropped from the queue's history.
func TestInsightsTimeLeavesUnrecordedWorkUnknown(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-24 * time.Hour)
	// A full history of finished jobs means older ones were dropped, the
	// oldest of those kept ending 30 minutes into the tickets.
	kept := make([]jobs.Job, 0, 500)
	for i := range int64(500) {
		kept = append(kept, job(i+1, 99, 99, start, 20, 25, 30))
	}
	b := newTimeBoard(t, kept)
	for i := range 5 {
		b.codex(fmt.Sprintf("old%d", i), "S", start, 60)
		title := fmt.Sprintf("claude%d", i)
		tk := b.done(title, "M", start.Add(time.Hour))
		b.attempt(tk, title, "claude", "model-c", start.Add(time.Hour))
	}

	got := getInsights(t, b.testEnv, "hours=168").Time

	if len(got.Groups) != 2 {
		t.Fatalf("groups = %+v, want two", got.Groups)
	}
	claude, codex := got.Groups[1], got.Groups[0]
	if claude.Model != "model-c" {
		claude, codex = codex, claude
	}
	if claude.WorkingTickets != 0 || claude.MedianWorkingSeconds != nil ||
		claude.Parts.UnknownSeconds != claude.TotalSeconds {
		t.Errorf("claude = %+v, want all unknown", claude)
	}
	if codex.WorkingTickets != 0 || codex.MedianWorkingSeconds != nil ||
		codex.Parts.WorkingSeconds != 5*30*60 || codex.Parts.UnknownSeconds != 5*70*60 {
		t.Errorf("codex = %+v, want only the turn time after the kept history", codex)
	}
}
