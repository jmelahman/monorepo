package api_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/db"
)

// worked records a finished attempt from start and what it used. Each of the
// models gets the same number of input tokens.
func (b *timeBoard) worked(tk *db.Ticket, run string, start time.Time, input int64, models ...string) {
	b.t.Helper()
	b.attempt(tk, run, "claude", models[0], start)
	if _, err := b.store.CloseAttempt(b.t.Context(), run, db.AttemptFinished, start.Add(time.Hour)); err != nil {
		b.t.Fatal(err)
	}
	usage := make([]db.TokenUsage, 0, len(models))
	for _, m := range models {
		usage = append(usage, db.TokenUsage{
			Role: db.UsageWorker, Harness: "claude", Conversation: run, RunID: run, Model: m,
			Day: db.UsageDay(start), Calls: 1, Input: input, FirstAt: start, LastAt: start.Add(time.Minute),
		})
	}
	b.use(tk, usage...)
}

func (b *timeBoard) use(tk *db.Ticket, usage ...db.TokenUsage) {
	b.t.Helper()
	if _, err := b.store.ReplaceTicketUsage(b.t.Context(), tk.ID, usage); err != nil {
		b.t.Fatal(err)
	}
}

func TestInsightsCostCountsOnlyFullyKnownTickets(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	b := newTimeBoard(t, nil)
	ctx := t.Context()
	start, before := now.Add(-24*time.Hour), now.Add(-10*24*time.Hour)
	const opus, sonnet = "claude-opus-5-6", "claude-sonnet-5-6" // $4 and $2 per million input tokens

	for i := range 5 {
		b.worked(b.done(fmt.Sprintf("m%d", i), "M", start), fmt.Sprintf("m%d", i), start, int64(i+1)*1_000_000, opus)
		b.worked(b.done(fmt.Sprintf("was%d", i), "M", before), fmt.Sprintf("was%d", i), before, 5_000_000, opus)
	}
	// Sent back once, and reviewed: both attempts and the review count.
	big := b.done("big", "L", start)
	b.worked(big, "big-1", start, 1_000_000, opus)
	b.worked(big, "big-2", start.Add(time.Hour), 2_000_000, opus)
	// A small helper doesn't make it a ticket of several models.
	b.use(big, db.TokenUsage{
		Role: db.UsageWorker, Harness: "claude", Conversation: "helper", RunID: "big-2", Model: sonnet, Day: db.UsageDay(start),
		Calls: 1, Input: 100_000, FirstAt: start, LastAt: start,
	}, db.TokenUsage{
		Role: db.UsageReview, Harness: "claude", Conversation: "review", Model: sonnet, Day: db.UsageDay(start),
		Calls: 1, Input: 500_000, FirstAt: start, LastAt: start,
	})
	// One attempt's log is gone: it must not read as a cheap ticket.
	partial := b.done("partial", "M", start)
	b.worked(partial, "p1", start, 1000, opus)
	b.attempt(partial, "p2", "claude", opus, start)
	if _, err := b.store.CloseAttempt(ctx, "p2", db.AttemptFinished, start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	b.worked(b.done("no price", "S", start), "np", start, 700, "space-bunny")
	b.worked(b.done("switched", "", start), "sw", start, 1_000_000, opus, sonnet)
	b.done("nobody", "S", start)
	// Reopened, so still being paid for.
	again := b.done("again", "S", start)
	b.worked(again, "again", start, 9_000_000, opus)
	if _, err := b.files.Move(again.Slug, "Doing", "", "test"); err != nil {
		t.Fatal(err)
	}
	for conversation, at := range map[string]time.Time{"now": start, "earlier": before} {
		if _, err := b.store.ReplaceAgentUsage(ctx, b.board.ID, []db.TokenUsage{{
			Role: db.UsageDirector, Harness: "claude", Conversation: conversation, Model: opus,
			Day: db.UsageDay(at), Calls: 1, Input: 1_000_000, FirstAt: at, LastAt: at,
		}}); err != nil {
			t.Fatal(err)
		}
	}

	got := getInsights(t, b.testEnv, "hours=168").Cost

	all := got.All
	if all.Tickets != 10 || all.PricedTickets != 7 || all.PartialTickets != 1 || all.UnpricedTickets != 1 || all.UnknownTickets != 1 {
		t.Errorf("tickets = %+v, want 7 of 10 priced and one each partial, unpriced and unknown", all)
	}
	// 4, 8, 12, 16, 20, 12+1+0.2 and 4+2.
	wantCost(t, "median ticket", all.MedianUSD, 12)
	wantCost(t, "all", &all.TotalUSD, 60+13.2+6)
	wantCost(t, "reviews", &all.ReviewsUSD, 1)
	wantCost(t, "median before", got.Previous.MedianUSD, 20)

	type row struct {
		model, size     string
		tickets, priced int
	}
	want := []row{{opus, "M", 6, 5}, {opus, "L", 1, 1}, {"space-bunny", "S", 1, 0}, {"several models", "unsized", 1, 1}, {"unknown", "S", 1, 0}}
	rows := make([]row, 0, len(got.Groups))
	for _, g := range got.Groups {
		rows = append(rows, row{g.Model, g.Size, g.Tickets, g.PricedTickets})
	}
	if fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Fatalf("groups = %v, want %v", rows, want)
	}
	if was := got.Groups[0].Previous; was == nil || was.PricedTickets != 5 {
		t.Errorf("previous M = %+v, want 5 tickets", was)
	}
	if got.Groups[1].Previous != nil {
		t.Errorf("previous L = %+v, want none", got.Groups[1].Previous)
	}
	if g := got.Groups[2]; g.MedianUSD != nil || g.MedianNewTokens == nil || *g.MedianNewTokens != 700 {
		t.Errorf("unpriced group = %+v, want tokens and no dollars", g)
	}

	if len(got.Weeks) != 2 || got.Weeks[0].Tickets != 5 || got.Weeks[1].Tickets != 10 {
		t.Fatalf("weeks = %+v, want 5 tickets, then 10", got.Weeks)
	}
	wantSizes := []api.InsightsCostSize{{Size: "S"}, {Size: "M", PricedTickets: 5}, {Size: "L", PricedTickets: 1}}
	for i, s := range got.Weeks[1].Sizes {
		if s.Size != wantSizes[i].Size || s.PricedTickets != wantSizes[i].PricedTickets {
			t.Errorf("last week's sizes = %+v, want %+v", got.Weeks[1].Sizes, wantSizes)
		}
	}
	wantCost(t, "directors", got.Agents.CostUSD, 4)
	// This server only started recording now, so the window before isn't whole.
	if got.Agents.RecordedSince == nil || got.Agents.Previous != nil {
		t.Errorf("agents = %+v, want a recording date and no previous window", got.Agents)
	}
}
