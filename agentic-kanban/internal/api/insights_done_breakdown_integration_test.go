package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// TestInsightsDoneBreakdownByHarnessAndModel checks that done_breakdown
// splits exactly the Done events done_tickets counts, attributes harness from
// dispatches (else the session row) and model from turns up to the counted
// Done move only, marks Mixed per dimension, and leaves out tickets whose
// harness cannot be attributed.
func TestInsightsDoneBreakdownByHarnessAndModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	ctx := t.Context()
	// Pin times to noon UTC yesterday so every event falls on known UTC days.
	now := time.Now().UTC()
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	if noon.After(now.Add(-2 * time.Hour)) {
		noon = noon.AddDate(0, 0, -1)
	}
	dayA := noon.AddDate(0, 0, -1)
	dayB := noon

	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b := &db.Board{
		Name: "breakdown", Slug: "breakdown",
		RepoPath: dir, WorktreeRoot: filepath.Join(e.dir, "worktrees", "breakdown"), BaseBranch: "main",
	}
	if err := e.store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(dir, board.Board{Name: "breakdown", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	create := func(title string, history []board.Event) string {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.History = history
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return tk.Slug
	}
	dispatch := func(at time.Time, harness string) board.Event {
		return board.Event{At: at, Actor: "kanban", Kind: board.EventDispatched, Harness: harness}
	}
	done := func(at time.Time) board.Event {
		return board.Event{At: at, Actor: "director", Kind: board.EventMoved, From: "Review", To: "Done"}
	}
	reopen := func(at time.Time) board.Event {
		return board.Event{At: at, Actor: "director", Kind: board.EventMoved, From: "Done", To: "Ready"}
	}

	// claude/model-a on dayA, twice.
	claudeA1 := create("Claude one", []board.Event{dispatch(dayA.Add(-time.Hour), "claude"), done(dayA)})
	claudeA2 := create("Claude two", []board.Event{dispatch(dayA.Add(-time.Hour), "claude"), done(dayA.Add(time.Minute))})
	// Mixed harness; reopened later and finished by codex, but the first
	// in-window Done is the counted one and later dispatches never change it.
	mixed := create("Mixed harness", []board.Event{
		dispatch(dayB.Add(-3*time.Hour), "claude"),
		dispatch(dayB.Add(-2*time.Hour), "codex"),
		done(dayB),
		reopen(dayB.Add(time.Hour)),
		dispatch(dayB.Add(2*time.Hour), "opencode"),
		done(dayB.Add(3 * time.Hour)),
	})
	// No dispatch and no session: harness unknown, left out.
	create("No evidence", []board.Event{done(dayB)})
	// No dispatch event, but its session row records the harness.
	sessionOnly := create("Session only", []board.Event{done(dayA)})
	cols, err := e.store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	sessionTicket := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Session only", Slug: sessionOnly}
	if err := e.store.CreateTicket(ctx, sessionTicket); err != nil {
		t.Fatal(err)
	}
	sessionStart, sessionStop := dayA.Add(-time.Hour).Unix(), dayA.Unix()
	sess := &db.Session{
		TicketID: sessionTicket.ID, WorktreePath: filepath.Join(e.dir, "session-only"), BranchName: "kanban/session-only",
		Status: db.SessionStatusStopped, StartedAt: &sessionStart, StoppedAt: &sessionStop,
	}
	if err := e.store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := e.store.UpdateSessionHarness(ctx, sess.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	// Done before the window: never counted.
	create("Too old", []board.Event{dispatch(now.Add(-60*24*time.Hour), "claude"), done(now.Add(-59 * 24 * time.Hour))})

	ptr := func(v int64) *int64 { return &v }
	turn := func(slug, id, model string, models []string, start time.Time) db.WorkerTurn {
		return db.WorkerTurn{
			SessionID: 1, BoardID: b.ID, TicketSlug: slug, TurnID: id,
			ObservedModel: model, ObservedModels: models, Status: "completed",
			StartedAt: ptr(start.Unix()), EndedAt: ptr(start.Add(time.Minute).Unix()),
		}
	}
	if err := e.store.UpsertWorkerTurns(ctx, []db.WorkerTurn{
		// Started long before the window: still attributes the ticket.
		turn(claudeA1, "a1-t1", "model-a", []string{"model-a"}, now.Add(-40*24*time.Hour)),
		turn(claudeA2, "a2-t1", "model-a", []string{"model-a"}, dayA.Add(-30*time.Minute)),
		turn(mixed, "m-t1", "model-a", []string{"model-a"}, dayB.Add(-3*time.Hour)),
		turn(mixed, "m-t2", "model-b", []string{"model-b"}, dayB.Add(-2*time.Hour)),
		// After the counted Done: later work, ignored.
		turn(claudeA2, "a2-t2", "model-z", []string{"model-z"}, dayA.Add(2*time.Hour)),
	}); err != nil {
		t.Fatal(err)
	}

	resp := e.get("/api/insights?hours=168")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	day := func(t time.Time) string { return t.Format("2006-01-02") }
	want := []api.InsightsDoneBreakdownRow{
		{DayUTC: day(dayA), Harness: "claude", ObservedModel: "model-a", Count: 2},
		{DayUTC: day(dayA), Harness: "codex", ObservedModel: "Unknown", Count: 1},
		{DayUTC: day(dayB), Harness: "Mixed", ObservedModel: "Mixed", Count: 1},
	}
	if !reflect.DeepEqual(got.Throughput.DoneBreakdown, want) {
		t.Errorf("done_breakdown = %+v, want %+v", got.Throughput.DoneBreakdown, want)
	}
	total := 0
	perDay := map[string]int{}
	for _, r := range got.Throughput.DoneBreakdown {
		total += r.Count
		perDay[r.DayUTC] += r.Count
	}
	// Only the unattributable ticket is missing from the breakdown.
	if total != got.Throughput.DoneTickets-1 {
		t.Errorf("done_breakdown total = %d, done_tickets = %d, want one fewer", total, got.Throughput.DoneTickets)
	}
	for d, n := range got.Throughput.DoneTicketsPerDay {
		if d == day(dayB) {
			n--
		}
		if perDay[d] != n {
			t.Errorf("done_breakdown on %s = %d, done_tickets_per_day less unattributed = %d", d, perDay[d], n)
		}
	}
}

// TestInsightsDoneBreakdownEmptyIsArray keeps the field a JSON array, never
// null, so clients can read it without a nil check.
func TestInsightsDoneBreakdownEmptyIsArray(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	resp := e.get("/api/insights?hours=24")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var raw struct {
		Throughput map[string]json.RawMessage `json:"throughput"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := string(raw.Throughput["done_breakdown"]); got != "[]" {
		t.Errorf("done_breakdown = %s, want []", got)
	}
}
