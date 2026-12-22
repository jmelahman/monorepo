package api_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/usagetest"
)

func (e *testEnv) ticketUsage(ticketID int64) api.TicketUsage {
	e.t.Helper()
	resp := e.get(fmt.Sprintf("/api/tickets/%d/usage", ticketID))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("usage: %s", resp.Status)
	}
	var u api.TicketUsage
	if err := json.NewDecoder(resp.Body).Decode(&u); err != nil {
		e.t.Fatal(err)
	}
	return u
}

// usageHome gives the harnesses' logs a folder of their own.
func usageHome(t *testing.T) usagetest.Logs {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_DATA_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "OPENCODE_DB"} {
		t.Setenv(name, "")
	}
	return usagetest.Logs{T: t, Home: home}
}

func wantCost(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-9 {
		t.Errorf("%s costs %v, want $%v", what, got, want)
	}
}

func TestTicketUsageAddsUpAttemptsAndKeepsReviewsApart(t *testing.T) {
	e := newEnv(t)
	logs := usageHome(t)
	tk := e.seedTicket(e.seedBoard("Usage"), "work")
	sess := e.seedSession(tk)
	start := time.Now().Add(-5 * time.Hour)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	attempt := func(run, harness string, from, to int) {
		t.Helper()
		if err := e.store.OpenAttempt(t.Context(), tk.ID, db.Attempt{SessionID: sess.ID, RunID: run, Harness: harness, StartedAt: at(from)}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.CloseAttempt(t.Context(), run, db.AttemptFinished, at(to)); err != nil {
			t.Fatal(err)
		}
	}
	verdict := func(minute int) {
		t.Helper()
		if err := e.store.AddVerdict(t.Context(), tk.ID, db.Verdict{At: at(minute), Source: db.VerdictFromAutoReview, Verdict: db.VerdictChanges}); err != nil {
			t.Fatal(err)
		}
	}
	count := func() api.TicketUsage {
		t.Helper()
		if _, err := e.usage.Ticket(t.Context(), tk.ID); err != nil {
			t.Fatal(err)
		}
		return e.ticketUsage(tk.ID)
	}

	if u := e.ticketUsage(tk.ID); u.Known != "unknown" || u.Attempts != 0 || u.Work.CostUSD != nil || u.Work.Models == nil {
		t.Errorf("untouched ticket = %+v, want unknown", u)
	}

	attempt("run-0", "claude", 0, 50)
	verdict(55)
	logs.Claude(sess.WorktreePath, "s1", "", false,
		usagetest.Call{ID: "m1", At: at(1), Model: "claude-opus-5-6", Input: 1_000_000, CacheRead: 1_000_000, Output: 100_000},
		usagetest.Call{ID: "m2", At: at(2), Model: "claude-sonnet-5-6", CacheWrite: 1_000_000, Output: 100_000})
	logs.Claude(sess.WorktreePath, "review", "", true, usagetest.Call{ID: "r1", At: at(52), Model: "claude-sonnet-5-6", Input: 500_000})
	u := count()
	if u.Known != "full" || u.Note != "" || u.Attempts != 1 || len(u.Work.Models) != 2 {
		t.Fatalf("usage = %+v, want one fully known attempt on two models", u)
	}
	wantCost(t, "opus", u.Work.Models[0].CostUSD, 4+0.20+2)
	wantCost(t, "sonnet", u.Work.Models[1].CostUSD, 2.5+1)
	wantCost(t, "work", u.Work.CostUSD, 9.7)
	wantCost(t, "review", u.Reviews.CostUSD, 1)
	wantCost(t, "ticket", u.Total.CostUSD, 10.7)

	// Sent back to a model with no list price, and once more to a worker that
	// left no log.
	attempt("run-1", "opencode", 60, 110)
	logs.Opencode(sess.WorktreePath, "ses_1", "", "build", usagetest.Call{ID: "o1", At: at(61), Model: "space-bunny", Input: 300, Output: 40, Reasoning: 10})
	attempt("run-2", "claude", 120, 170)
	verdict(175)
	u = count()
	if u.Known != "partial" || !strings.Contains(u.Note, "1 of 3 attempts and 1 automatic review") {
		t.Errorf("known = %s, note = %q, want an attempt and a review missing", u.Known, u.Note)
	}
	if u.Work.UnpricedTokens != 340 || len(u.Work.Models) != 3 {
		t.Errorf("work = %+v, want 340 tokens without a price", u.Work)
	}
	if last := u.Work.Models[2]; last.Model != "space-bunny" || last.CostUSD != nil || last.OutputTokens != 40 {
		t.Errorf("unpriced model = %+v, want tokens and no cost", last)
	}
	wantCost(t, "work with an unpriced model", u.Work.CostUSD, 9.7)

	resp := e.get("/api/tickets/9999/usage")
	assertStatus(t, resp, http.StatusNotFound)
}

// The end of a worker's turn has its log read, and tells clients.
func TestTurnEndCountsTokens(t *testing.T) {
	w := newTurnWorker(t, "claude")
	logs := usageHome(t)
	ctx := t.Context()
	stopped := make(chan struct{})
	go func() { defer close(stopped); w.usage.Run(ctx) }()
	t.Cleanup(func() { <-stopped })

	tk, err := w.store.GetTicket(t.Context(), w.sess.TicketID)
	if err != nil {
		t.Fatal(err)
	}
	events := w.subscribeBoardEvents(tk.BoardID)
	defer events.close()
	events.waitReady(t)
	w.report("working")
	logs.Claude(w.sess.WorktreePath, "s1", "", false, usagetest.Call{ID: "m1", At: time.Now(), Model: "claude-opus-5-6", Input: 10, Output: 5})
	w.report("finished")

	// A client that asks again on each of these events ends up with the tokens.
	for ev := events.next(t); ev.Type != "ticket_updated" || w.ticketUsage(tk.ID).Work.InputTokens != 10; {
		ev = events.next(t)
	}
	if u := w.ticketUsage(tk.ID); !u.Running || u.Known != "full" {
		t.Errorf("usage = %+v, want a running attempt", u)
	}
}
