package api_test

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/errreport"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemonetest"
	"github.com/jmelahman/kanban/internal/testenv"
)

// TestRequestWatchSlowRouteUsesPreTriage pins that the new slow-route ticket
// kind goes through the existing reporter alert + decision-model pre-triage
// path: the new ticket is scored before waking the SRE staff agent.
func TestRequestWatchSlowRouteUsesPreTriage(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hookRunner := hooks.NewRunner(store)
	sessionMgr := session.NewManager(store, hookRunner)
	reporter := errreport.New(store, errreport.Config{
		Enabled: true, BoardName: "Errors", NotifyStaff: "sre", NotifyBatch: 5 * time.Second,
	})
	staff := &kanbantest.StaffRecorder{}
	reporter.SetStaffSender(staff)
	decision := &systemonetest.Decision{WakeProbability: 0.95}
	reporter.SetDecisionModel(decision)

	base := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	reads := 0
	now := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		reads++
		return base.Add(time.Duration(reads) * 6 * time.Second)
	}
	handler := api.NewMux(api.Deps{
		Store: store, Sessions: sessionMgr, Hooks: hookRunner,
		Config: &config.Config{DataDir: dir}, Reporter: reporter,
		Build: api.BuildInfo{Version: "test", Commit: "abc1234"}, Now: now,
	})
	srv := testenv.NewServer(t, handler)
	t.Cleanup(srv.Close)

	for i := range 3 {
		resp, err := http.Get(srv.URL + "/api/insights?hours=24")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/insights #%d status = %d", i+1, resp.StatusCode)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for (len(decision.Calls()) == 0 || len(staff.Messages()) == 0) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	calls := decision.Calls()
	if len(calls) != 1 {
		t.Fatalf("decision calls = %d; want 1", len(calls))
	}
	for _, want := range []string{"Slow route: GET /api/insights", "source: slow-route", "occurrences: 1"} {
		if !strings.Contains(calls[0].State, want) {
			t.Errorf("pre-triage state missing %q:\n%s", want, calls[0].State)
		}
	}
	msgs := staff.Messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "error ticket #") ||
		!strings.Contains(msgs[0].Text, "Slow route: GET /api/insights") {
		t.Fatalf("staff alerts = %+v; want one slow-route alert", msgs)
	}
	board, err := store.GetBoardBySlug(context.Background(), "errors")
	if err != nil {
		t.Fatal(err)
	}
	tickets, err := store.ListTickets(context.Background(), board.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tickets) != 1 || !strings.Contains(tickets[0].Body, "**route:** GET /api/insights") {
		t.Fatalf("tickets = %+v; want one slow-route ticket", tickets)
	}
}
