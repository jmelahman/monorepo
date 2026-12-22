package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/usagetest"
)

func TestInsightsEndpointAggregatesLocalData(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	fetchedAt := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	weeklyReset := fetchedAt.Add(48 * time.Hour)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), fmt.Appendf(nil, `{
	  "cachedUsageUtilization": {
	    "fetchedAtMs": %d,
	    "utilization": {
	      "limits": [
	        {"kind": "session", "percent": 25, "resets_at": %q},
	        {"kind": "weekly_all", "percent": 80, "resets_at": %q}
	      ]
	    }
	  }
	}`, fetchedAt.UnixMilli(), fetchedAt.Add(3*time.Hour).Format(time.RFC3339), weeklyReset.Format(time.RFC3339)), 0o644); err != nil {
		t.Fatal(err)
	}
	opencodeDir := filepath.Join(dataHome, "opencode")
	if err := os.MkdirAll(opencodeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	odb, err := sql.Open("sqlite", "file:"+filepath.Join(opencodeDir, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := odb.Exec(`CREATE TABLE session_v2 (
		id text PRIMARY KEY, cost real DEFAULT 0 NOT NULL,
		tokens_input integer DEFAULT 0 NOT NULL, tokens_output integer DEFAULT 0 NOT NULL,
		tokens_reasoning integer DEFAULT 0 NOT NULL, tokens_cache_read integer DEFAULT 0 NOT NULL,
		tokens_cache_write integer DEFAULT 0 NOT NULL,
		time_created integer NOT NULL, time_updated integer NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := odb.Exec(`INSERT INTO session_v2 VALUES ('s1', 0.42, 100, 20, 5, 1000, 0, ?, ?)`,
		now.Add(-time.Hour).UnixMilli(), now.Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := odb.Close(); err != nil {
		t.Fatal(err)
	}
	seedAgyConversation(t, home, "a1b2c3d4.db",
		agyGenRecord([]uint64{1, 1533, 2, 1000, 5, 5000, 6, 24, 9, 50, 10, 200}, nil),
		agyGenRecord([]uint64{1, 1533, 2, 800, 5, 9000, 6, 24, 9, 30, 10, 120}, nil),
	)
	// Codex's newest rate_limits snapshot: the secondary window is weekly.
	codexWeeklyReset := now.Add(96 * time.Hour).Truncate(time.Second)
	codexDay := filepath.Join(home, ".codex", "sessions", now.Format("2006"), now.Format("01"), now.Format("02"))
	if err := os.MkdirAll(codexDay, 0o755); err != nil {
		t.Fatal(err)
	}
	codexRollout := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":40.0,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":34.0,"window_minutes":10080,"resets_at":%d}}}}
`, now.Add(-5*time.Minute).Format(time.RFC3339Nano), now.Add(2*time.Hour).Unix(), codexWeeklyReset.Unix())
	if err := os.WriteFile(filepath.Join(codexDay, "rollout-insights.jsonl"), []byte(codexRollout), 0o644); err != nil {
		t.Fatal(err)
	}

	e := newEnv(t)
	if err := os.WriteFile(filepath.Join(e.dir, "usage-opencode-screen.json"), []byte(fmt.Sprintf(`{
	  "source": "opencode-screen",
	  "last_seen_at": %q,
	  "session_percent": 21,
	  "weekly_percent": 20,
	  "monthly_percent": 77
	}`, now.Format(time.RFC3339))), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	b := e.seedBoard("Insights")
	fs, err := board.Init(e.repoPath, board.Board{
		Name:    "Insights",
		Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
		Director: &board.Director{
			MaxSessions:   4,
			HarnessLimits: map[string]int{"claude": 2, "opencode": 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	createFileTicket := func(title string, history []board.Event, notes []board.Note) {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.History = history
			t.Notes = notes
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	at := func(d time.Duration) time.Time { return now.Add(d) }
	createFileTicket("Feature One", []board.Event{
		{At: at(-5 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
		{At: at(-4 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Backlog", To: "Ready"},
		{At: at(-3*time.Hour - 30*time.Minute), Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Doing"},
		{At: at(-2 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Done"},
	}, []board.Note{
		{At: at(-3 * time.Hour), Author: "kanban", Text: "Auto-review (round 1): CHANGES NEEDED — fix edge case"},
		{At: at(-2*time.Hour - 30*time.Minute), Author: "kanban", Text: "Auto-review (round 2): LGTM — looks good"},
		{At: at(-2*time.Hour - 20*time.Minute), Author: "director", Text: "Review: director sign-off"},
		{At: at(-2 * time.Hour), Author: "director", Text: "Landed kanban/insights/feature-one onto master (abcdef123456):\n- 1111111a feat: one\n- abcdef12 fix: two"},
	})
	createFileTicket("Feature Two", []board.Event{
		{At: at(-6 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Ready"},
		{At: at(-4 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Doing"},
		{At: at(-1 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Done"},
	}, []board.Note{
		{At: at(-90 * time.Minute), Author: "kanban", Text: "Auto-review (round 1): error — reviewer timed out"},
		{At: at(-1 * time.Hour), Author: "director", Text: "Review: direct review"},
		{At: at(-1 * time.Hour), Author: "director", Text: "Landed kanban/insights/feature-two onto master (22222222):\n- 22222222 feat: two"},
	})

	// Sessions: one 3h run inside the window, plus a stale open row (no
	// stopped stamp and no running agent) that contributes no worker time.
	tk1 := e.seedTicket(b, "Session one")
	tk2 := e.seedTicket(b, "Session two")
	start1, stop1 := at(-5*time.Hour).Unix(), at(-2*time.Hour).Unix()
	if err := e.store.UpsertSession(ctx, &db.Session{
		TicketID: tk1.ID, WorktreePath: filepath.Join(e.dir, "wt1"), BranchName: "kanban/s1",
		Status: db.SessionStatusStopped, StartedAt: &start1, StoppedAt: &stop1,
	}); err != nil {
		t.Fatal(err)
	}
	start2 := at(-1 * time.Hour).Unix()
	if err := e.store.UpsertSession(ctx, &db.Session{
		TicketID: tk2.ID, WorktreePath: filepath.Join(e.dir, "wt2"), BranchName: "kanban/s2",
		Status: db.SessionStatusWorking, StartedAt: &start2,
	}); err != nil {
		t.Fatal(err)
	}

	// Errors board: two current tickets (one noise) and one old noise ticket.
	errBoard := &db.Board{Name: "Errors", Slug: "errors", Kind: db.BoardKindErrors, BaseBranch: "main"}
	if err := e.store.CreateBoard(ctx, errBoard); err != nil {
		t.Fatal(err)
	}
	errCols, err := e.store.ListColumns(ctx, errBoard.ID)
	if err != nil || len(errCols) == 0 {
		t.Fatalf("errors board columns: %v, %v", errCols, err)
	}
	addErr := func(title, body string, created int64) {
		t.Helper()
		tk := &db.Ticket{BoardID: errBoard.ID, ColumnID: errCols[0].ID, Title: title, Slug: title, Body: body}
		if err := e.store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		if created > 0 {
			if _, err := e.store.DB().ExecContext(ctx, `UPDATE tickets SET created_at=? WHERE id=?`, created, tk.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	addErr("noise-now", "Boom\nNoise: duplicate transient", 0)
	addErr("bug-now", "Real bug", 0)
	addErr("noise-old", "Boom\nNoise: stale noise", at(-48*time.Hour).Unix())

	resp := e.get("/api/insights?hours=24")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if got.Window.Hours != 24 || got.Window.Until.IsZero() || !got.Window.Since.Before(got.Window.Until) {
		t.Errorf("window = %+v", got.Window)
	}
	if got.Throughput.DoneTickets != 2 {
		t.Errorf("done_tickets = %d, want 2", got.Throughput.DoneTickets)
	}
	if diff := got.Throughput.DonePerHour - 2.0/24.0; diff < -1e-9 || diff > 1e-9 {
		t.Errorf("done_per_hour = %v, want %v", got.Throughput.DonePerHour, 2.0/24.0)
	}
	if got.Throughput.LandedCommits != 3 {
		t.Errorf("landed_commits = %d, want 3", got.Throughput.LandedCommits)
	}
	dayTotal := 0
	for _, n := range got.Throughput.LandedCommitsPerDay {
		dayTotal += n
	}
	if dayTotal != 3 {
		t.Errorf("landed_commits_per_day = %v, want total 3", got.Throughput.LandedCommitsPerDay)
	}
	wantDoneDays := map[string]int{}
	for _, d := range []time.Duration{-2 * time.Hour, -time.Hour} {
		wantDoneDays[at(d).UTC().Format("2006-01-02")]++
	}
	doneDayTotal := 0
	for _, n := range got.Throughput.DoneTicketsPerDay {
		doneDayTotal += n
	}
	if doneDayTotal != 2 {
		t.Errorf("done_tickets_per_day = %v, want total 2", got.Throughput.DoneTicketsPerDay)
	}
	for day, want := range wantDoneDays {
		if got.Throughput.DoneTicketsPerDay[day] != want {
			t.Errorf("done_tickets_per_day[%s] = %d, want %d (%v)", day, got.Throughput.DoneTicketsPerDay[day], want, got.Throughput.DoneTicketsPerDay)
		}
	}
	startDay := got.Window.Since.UTC().Format("2006-01-02")
	if _, ok := got.Throughput.DoneTicketsPerDay[startDay]; !ok {
		t.Errorf("done_tickets_per_day = %v, missing zero-filled start day %s", got.Throughput.DoneTicketsPerDay, startDay)
	}
	// Doing → Done: 1.5h and 3h. Time waiting in Ready does not count.
	if got.Throughput.MedianDoingToDoneSeconds == nil || *got.Throughput.MedianDoingToDoneSeconds != 2.25*3600 {
		t.Errorf("median_doing_to_done_seconds = %v, want 8100", got.Throughput.MedianDoingToDoneSeconds)
	}
	if got.Throughput.DoingToDoneTickets != 2 {
		t.Errorf("doing_to_done_tickets = %d, want 2", got.Throughput.DoingToDoneTickets)
	}
	if got.Window.Scope != "server" || got.Spend.Scope != "machine-wide" || got.Reliability.Scope != "server-wide" {
		t.Errorf("scopes = window %q spend %q reliability %q", got.Window.Scope, got.Spend.Scope, got.Reliability.Scope)
	}

	spend := map[string]api.InsightsHarnessSpend{}
	for _, h := range got.Spend.Harnesses {
		spend[h.ID] = h
	}
	if h := spend["opencode"]; h.Source != "opencode-db" || h.CostUSD == nil || *h.CostUSD != 0.42 ||
		h.Tokens == nil || h.Tokens.Total != 1125 || h.WindowDays != 1 ||
		h.SessionPercent == nil || *h.SessionPercent != 21 ||
		h.WeeklyPercent == nil || *h.WeeklyPercent != 20 ||
		h.MonthlyPercent == nil || *h.MonthlyPercent != 77 {
		t.Errorf("opencode spend = %+v", h)
	}
	if h := spend["agy"]; h.Source != "agy-db" || h.Tokens == nil || h.Tokens.Total != 19314 {
		t.Errorf("agy spend = %+v", h)
	}
	if h := spend["claude"]; !h.PercentOnly || h.Tokens != nil || h.CostUSD != nil ||
		h.WeeklyPercent == nil || *h.WeeklyPercent != 80 || h.SessionPercent == nil || *h.SessionPercent != 25 {
		t.Errorf("claude spend = %+v", h)
	}
	if h, ok := spend["codex"]; !ok || h.Label != "Codex" || h.Tokens != nil || h.CostUSD != nil ||
		h.WeeklyPercent == nil || *h.WeeklyPercent != 34 ||
		h.WeeklyResetsAt == nil || !h.WeeklyResetsAt.Equal(codexWeeklyReset) ||
		h.SessionPercent == nil || *h.SessionPercent != 40 || !h.PercentOnly {
		t.Errorf("codex spend = %+v (ok=%v); want the rollout's weekly and session percents", h, ok)
	}

	if got.Workforce.WorkerSeconds != 3*3600 || got.Workforce.WorkerHours != 3 ||
		got.Workforce.SessionsStarted != 2 || got.Workforce.SessionsStopped != 1 {
		t.Errorf("workforce = %+v", got.Workforce)
	}
	wantSecondsPerDay := map[string]int64{}
	sessionStart := time.Unix(start1, 0).UTC()
	sessionStop := time.Unix(stop1, 0).UTC()
	for cursor := sessionStart; cursor.Before(sessionStop); {
		dayEnd := time.Date(cursor.Year(), cursor.Month(), cursor.Day()+1, 0, 0, 0, 0, time.UTC)
		segmentEnd := sessionStop
		if dayEnd.Before(segmentEnd) {
			segmentEnd = dayEnd
		}
		wantSecondsPerDay[cursor.Format("2006-01-02")] += int64(segmentEnd.Sub(cursor).Seconds())
		cursor = segmentEnd
	}
	var perDayTotal int64
	for day, secs := range got.Workforce.WorkerSecondsPerDay {
		perDayTotal += secs
		if want := wantSecondsPerDay[day]; secs != want {
			t.Errorf("worker_seconds_per_day[%s] = %d, want %d (%v)", day, secs, want, got.Workforce.WorkerSecondsPerDay)
		}
	}
	if perDayTotal != got.Workforce.WorkerSeconds {
		t.Errorf("worker_seconds_per_day sums to %d, want worker_seconds %d", perDayTotal, got.Workforce.WorkerSeconds)
	}
	for _, day := range []string{got.Window.Since.UTC().Format("2006-01-02"), got.Window.Until.UTC().Format("2006-01-02")} {
		if _, ok := got.Workforce.WorkerSecondsPerDay[day]; !ok {
			t.Errorf("worker_seconds_per_day = %v, missing zero-filled day %s", got.Workforce.WorkerSecondsPerDay, day)
		}
	}
	wfHarness := map[string]api.InsightsHarnessWorkforce{}
	for _, h := range got.Workforce.Harnesses {
		wfHarness[h.ID] = h
	}
	if h := wfHarness["claude"]; h.Limit == nil || *h.Limit != 2 {
		t.Errorf("claude workforce = %+v", h)
	}
	if h := wfHarness["opencode"]; h.Limit == nil || *h.Limit != 1 {
		t.Errorf("opencode workforce = %+v", h)
	}
	if h, ok := wfHarness["codex"]; !ok || h.Label != "Codex" || h.Used != 0 || h.Limit != nil {
		t.Errorf("codex workforce = %+v (ok=%v); want zeroed and uncapped", h, ok)
	}

	if got.Reliability.ErrorBoardID != errBoard.ID || got.Reliability.ErrorTicketsFiled != 2 ||
		got.Reliability.ErrorTicketsClosedAsNoise != 1 || got.Reliability.ErrorTicketsNoiseTotal != 2 {
		t.Errorf("reliability = %+v", got.Reliability)
	}
}

// TestInsightsWorkerHoursCountOnlyDoingTime reproduces the inflated worker
// hours seen on the live board (millions of worker seconds a day): sessions
// stay open and idle for days after their ticket leaves Doing and are only
// stopped by a bulk cleanup. A session whose ticket has file history counts
// only the time that ticket sat in Doing, clipped to the session's span.
func TestInsightsWorkerHoursCountOnlyDoingTime(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	b := e.seedBoard("Idle")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Idle", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	cleanup := at(-30 * time.Minute).Unix() // every session stopped together
	cols, err := e.store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	seed := func(title string, started time.Time, history []board.Event) {
		t.Helper()
		ft, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Update(ft.Slug, "test", func(t *board.Ticket) error {
			t.History = history
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: title, Slug: ft.Slug}
		if err := e.store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		start := started.Unix()
		if err := e.store.UpsertSession(ctx, &db.Session{
			TicketID: tk.ID, WorktreePath: filepath.Join(e.dir, ft.Slug), BranchName: "kanban/" + ft.Slug,
			Status: db.SessionStatusStopped, StartedAt: &start, StoppedAt: &cleanup,
		}); err != nil {
			t.Fatal(err)
		}
	}
	moved := func(d time.Duration, from, to string) board.Event {
		return board.Event{At: at(d), Actor: "director", Kind: board.EventMoved, From: from, To: to}
	}
	// 90h-old sessions: 1h in Doing, then idle in Review/Done until cleanup.
	for i := range 20 {
		started := at(-90 * time.Hour)
		seed(fmt.Sprintf("Idle %d", i), started, []board.Event{
			{At: started.Add(-time.Hour), Actor: "director", Kind: board.EventCreated, To: "Ready"},
			moved(-90*time.Hour, "Ready", "Doing"),
			moved(-89*time.Hour, "Doing", "Review"),
			moved(-88*time.Hour, "Review", "Done"),
		})
	}
	// Sent back to Doing for 30 more minutes after review.
	seed("Reworked", at(-10*time.Hour), []board.Event{
		moved(-10*time.Hour, "Ready", "Doing"),
		moved(-9*time.Hour, "Doing", "Review"),
		moved(-8*time.Hour, "Review", "Doing"),
		moved(-8*time.Hour+30*time.Minute, "Doing", "Done"),
	})
	// History from before Doing was recorded: no evidence of work, so no time.
	seed("Legacy", at(-20*time.Hour), []board.Event{{At: at(-20 * time.Hour), Kind: board.EventCreated, To: "Done"}})

	got := getInsights(t, e, "hours=168")
	want := int64(20*3600 + 90*60)
	if got.Workforce.WorkerSeconds != want {
		t.Errorf("worker_seconds = %d, want %d (Doing time only; idle lifetime would be ~%d)",
			got.Workforce.WorkerSeconds, want, 22*90*3600)
	}
	var perDay int64
	for _, secs := range got.Workforce.WorkerSecondsPerDay {
		if secs > 86400*int64(len(got.Workforce.Harnesses)+20) {
			t.Errorf("worker_seconds_per_day = %v, implausible", got.Workforce.WorkerSecondsPerDay)
		}
		perDay += secs
	}
	if perDay != want {
		t.Errorf("worker_seconds_per_day sums to %d, want %d", perDay, want)
	}
}

func TestInsightsWorkerHoursClampToWindowIntersection(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b := e.seedBoard("Clamped")

	seed := func(title string, started int64, stopped *int64, status string) {
		t.Helper()
		tk := e.seedTicket(b, title)
		if err := e.store.UpsertSession(ctx, &db.Session{
			TicketID: tk.ID, WorktreePath: filepath.Join(e.dir, title), BranchName: "kanban/" + title,
			Status: status, StartedAt: &started, StoppedAt: stopped,
		}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	at := func(d time.Duration) int64 { return now.Add(d).Unix() }
	stoppedBefore := at(-30 * time.Hour)
	stoppedInside := at(-2 * time.Hour)
	// (a) Started and stopped before the window: no worker time.
	seed("before-window", at(-48*time.Hour), &stoppedBefore, db.SessionStatusStopped)
	// (b) Started before the window, never stopped, and no live agent: stale
	// row contributes nothing.
	seed("stale-open", at(-48*time.Hour), nil, db.SessionStatusWorking)
	// (c) Started and stopped inside the window: exact 2h span.
	seed("in-window", at(-4*time.Hour), &stoppedInside, db.SessionStatusStopped)

	// SQL must actually prune the historical row, not just ignore it in
	// aggregation, and must retain the rows that can overlap the window.
	rows, err := e.store.ListSessionsByBoardSince(ctx, b.ID, at(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	all, err := e.store.ListSessionsByBoard(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(all)-1 {
		t.Fatalf("sessions since cutoff = %d, all sessions = %d; want only the old terminal row excluded", len(rows), len(all))
	}
	for _, row := range rows {
		if row.BranchName == "kanban/before-window" {
			t.Fatal("historical terminal session was not pruned by SQL")
		}
	}

	resp := e.get("/api/insights?hours=24")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if got.Workforce.WorkerSeconds != 2*3600 || got.Workforce.WorkerHours != 2 {
		t.Errorf("worker time = %d sec / %v h, want 7200 / 2", got.Workforce.WorkerSeconds, got.Workforce.WorkerHours)
	}
	if got.Workforce.SessionsStarted != 1 || got.Workforce.SessionsStopped != 1 {
		t.Errorf("started/stopped = %d/%d, want 1/1", got.Workforce.SessionsStarted, got.Workforce.SessionsStopped)
	}
	if got.Workforce.WorkerHours >= float64(got.Window.Hours) {
		t.Errorf("worker_hours = %v, not plausible for a %dh window with no running agents", got.Workforce.WorkerHours, got.Window.Hours)
	}
	var perDayTotal int64
	for _, secs := range got.Workforce.WorkerSecondsPerDay {
		perDayTotal += secs
	}
	if perDayTotal != got.Workforce.WorkerSeconds || perDayTotal != 2*3600 {
		t.Errorf("worker_seconds_per_day = %v (total %d), want total 7200", got.Workforce.WorkerSecondsPerDay, perDayTotal)
	}
}

func TestInsightsCountsTicketDoneTwiceOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	e.seedBoard("DoneTwice")
	fs, err := board.Init(e.repoPath, board.Board{
		Name:    "DoneTwice",
		Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	at := func(d time.Duration) time.Time { return now.Add(d) }
	firstDone := at(-3 * time.Hour)
	tk, err := fs.Create(board.Ticket{Title: "Reopened and done again", Column: "Done"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
		t.History = []board.Event{
			{At: at(-6 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Doing"},
			{At: firstDone, Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Done"},
			{At: at(-2 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Done", To: "Doing"},
			{At: at(-1 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Done"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	resp := e.get("/api/insights?hours=24")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if got.Throughput.DoneTickets != 1 {
		t.Errorf("done_tickets = %d, want 1", got.Throughput.DoneTickets)
	}
	dayTotal := 0
	for _, n := range got.Throughput.DoneTicketsPerDay {
		dayTotal += n
	}
	if dayTotal != 1 {
		t.Errorf("done_tickets_per_day = %v, want total 1", got.Throughput.DoneTicketsPerDay)
	}
	if got := got.Throughput.DoneTicketsPerDay[firstDone.Format("2006-01-02")]; got != 1 {
		t.Errorf("done_tickets_per_day[%s] = %d, want 1 (first in-window Done)", firstDone.Format("2006-01-02"), got)
	}
	if got.Throughput.MedianDoingToDoneSeconds == nil || *got.Throughput.MedianDoingToDoneSeconds != 3*3600 {
		t.Errorf("median_doing_to_done_seconds = %v, want 10800", got.Throughput.MedianDoingToDoneSeconds)
	}
}

func TestInsightsRejectsHoursAboveMaximum(t *testing.T) {
	e := newEnv(t)
	for _, hours := range []int{2161, 99999999} {
		resp := e.get(fmt.Sprintf("/api/insights?hours=%d", hours))
		if body := readBody(t, resp); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("hours=%d: status=%d, want 400: %s", hours, resp.StatusCode, body)
		}
	}
	resp := e.get("/api/insights?hours=2160")
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK {
		t.Fatalf("hours=2160: status=%d, want 200: %s", resp.StatusCode, body)
	}
}

func TestInsightsCachesSpendReadsByScopeAndHours(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	b := e.seedBoard("Cached")
	tk := e.seedTicket(b, "Cached ticket")
	data := t.TempDir()
	count := usagetest.CountScreenReads(t, data)
	bus := api.NewEventBus()
	h := api.NewMux(api.Deps{Store: e.store, Bus: bus, Config: &config.Config{DataDir: data}})
	get := func(q string, wantReads int64) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/api/insights"+q, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: status=%d: %s", q, w.Code, w.Body)
		}
		if got := count(); got != wantReads {
			t.Errorf("GET %s: %d spend cache file opens, want %d", q, got, wantReads)
		}
		return w.Body.String()
	}

	scoped := fmt.Sprintf("?board_id=%d", b.ID)
	first := get(scoped, 2) // one read of each harness's screen cache
	if second := get(fmt.Sprintf("?hours=24&board_ids=%d,%d", b.ID, b.ID), 0); first != second {
		t.Error("equivalent board scopes did not reuse the same report")
	}
	get(scoped+"&hours=6", 2)
	get("", 2)
	get(scoped, 0)

	wide := get("", 0)

	// A real ticket mutation publishes an SSE event, marking both scopes stale.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("http://localhost/api/tickets/%d", tk.ID),
		strings.NewReader(`{"body":"Updated body"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH ticket: status=%d: %s", w.Code, w.Body)
	}
	// Each scope still answers with its last report while one rebuild, reading
	// each harness's screen cache once, replaces it.
	for q, last := range map[string]string{scoped: first, "": wide} {
		var reads int64
		deadline := time.Now().Add(10 * time.Second)
		for body := last; body == last; {
			if time.Now().After(deadline) {
				t.Fatalf("GET %s: report was not rebuilt after an edit", q)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/api/insights"+q, nil))
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s: status=%d: %s", q, w.Code, w.Body)
			}
			body = w.Body.String()
			reads += count()
			time.Sleep(10 * time.Millisecond)
		}
		if reads != 2 {
			t.Errorf("GET %s: %d spend cache file opens after an edit, want 2", q, reads)
		}
	}
}

func TestInsightsInvalidatedByFileOnlyEdit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	b := e.seedBoard("Watched")
	fs, err := board.Init(e.repoPath, board.Board{Name: b.Name, Columns: []string{"Backlog"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Review", Column: "Backlog"}, "worker")
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"Auto-review (round 1): error — reviewer timed out", "Landed kanban/x onto main (abcdef1)"} {
		if _, err := fs.AddNote(tk.Slug, board.Note{Author: "worker", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	bus := api.NewEventBus()
	syncer := filesync.New(e.store, bus, filesync.Options{Settle: 20 * time.Millisecond})
	h := api.NewMux(api.Deps{Store: e.store, Bus: bus, Syncer: syncer, Config: e.cfg})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := syncer.Run(ctx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })

	// Wait for the syncer's initial pass (the file ticket appears in SQL).
	until := time.Now().Add(5 * time.Second)
	for {
		ts, err := e.store.ListTickets(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(ts) == 1 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("timed out waiting for filesync")
		}
		time.Sleep(10 * time.Millisecond)
	}
	get := func() api.InsightsEfficiency {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/api/insights", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("insights status=%d: %s", w.Code, w.Body)
		}
		var got api.InsightsResponse
		if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		return got.Efficiency
	}
	if got := get(); got.LandedTickets != 1 || got.TimeoutTickets != 1 {
		t.Fatalf("initial review counts: %+v", got)
	}
	// Edit in place: no new note, nor a DB-visible title/body change.
	if _, err := fs.Update(tk.Slug, "worker", func(t *board.Ticket) error {
		t.Notes[0].Text = "Auto-review (round 1): LGTM"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	until = time.Now().Add(5 * time.Second)
	for {
		if got := get(); got.LandedTickets == 1 && got.TimeoutTickets == 0 {
			break
		} else if time.Now().After(until) {
			t.Fatalf("file edit did not invalidate cached review counts: %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestInsightsEndpointValidationAndBoardScope(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Scoped")
	for _, path := range []string{
		"/api/insights?hours=0",
		"/api/insights?hours=nope",
		"/api/insights?board_id=0",
		"/api/insights?board_id=999999",
		"/api/insights?board_ids=abc",
		"/api/insights?board_ids=999999",
	} {
		resp := e.get(path)
		body := readBody(t, resp)
		if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s status=%d body=%s, want 400 or 404", path, resp.StatusCode, body)
		}
	}
	resp := e.get("/api/insights?hours=6&board_id=" + strconv.FormatInt(b.ID, 10))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights?board_id status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got.Window.Hours != 6 || got.Window.BoardID != b.ID {
		t.Errorf("window = %+v", got.Window)
	}
}

func TestInsightsEfficiencyRatesAndExceptions(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Efficiency")
	fs, err := board.Init(e.repoPath, board.Board{
		Name:    "Efficiency",
		Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	at := func(d time.Duration) time.Time { return now.Add(d) }

	slug := map[string]string{}
	createTicket := func(title string, doneAt time.Time, readyWait, workDur, reviewDur time.Duration, noteTexts []string) {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		eventDoneAt := doneAt.Add(time.Second)
		readyAt := eventDoneAt.Add(-(readyWait + workDur + reviewDur))
		doingAt := readyAt.Add(readyWait)
		reviewAt := doingAt.Add(workDur)
		notes := make([]board.Note, 0, len(noteTexts)+1)
		for i, text := range noteTexts {
			notes = append(notes, board.Note{
				At:     eventDoneAt.Add(-time.Duration(len(noteTexts)-i) * time.Minute),
				Author: "kanban",
				Text:   text,
			})
		}
		// Mirror the real land flow: markTicketLandedDone appends this note
		// before moving the ticket to Done, so the Done event can follow the
		// landing note timestamp (and board stamps are whole seconds).
		notes = append(notes, board.Note{
			At:     doneAt,
			Author: "director",
			Text:   "Landed branch onto master (abcdef123456)",
		})
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.History = []board.Event{
				{At: readyAt, Actor: "director", Kind: board.EventCreated, To: "Ready"},
				{At: doingAt, Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Doing"},
				{At: reviewAt, Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Review"},
				{At: eventDoneAt, Actor: "director", Kind: board.EventMoved, From: "Review", To: "Done"},
			}
			t.Notes = notes
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		slug[title] = tk.Slug
		row := e.seedTicket(b, title)
		for i, text := range noteTexts {
			verdict := db.VerdictApproved
			switch {
			case strings.Contains(text, "CHANGES NEEDED"):
				verdict = db.VerdictChanges
			case strings.Contains(text, "error"):
				verdict = db.VerdictError
			}
			if err := e.store.AddVerdict(t.Context(), row.ID, db.Verdict{Source: db.VerdictFromAutoReview, Verdict: verdict, At: notes[i].At}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Current 7-day cohort: 11 landed tickets, one of them never reviewed.
	createTicket("cur-timeout", at(-24*time.Hour), time.Hour, 2*time.Hour, 3*time.Hour, []string{
		"Auto-review (round 1): error — reviewer timed out after 10m",
		"Auto-review (round 1): LGTM — answered on retry",
	})
	createTicket("cur-changes", at(-26*time.Hour), time.Hour, 2*time.Hour, 3*time.Hour, []string{
		"Auto-review (round 1): CHANGES NEEDED — fix the edge case",
		"Auto-review (round 2): LGTM",
	})
	createTicket("cur-first", at(-28*time.Hour), time.Hour, 2*time.Hour, 3*time.Hour, []string{
		"Auto-review (round 1): LGTM",
	})
	createTicket("cur-noreview", at(-30*time.Hour), time.Hour, 2*time.Hour, 3*time.Hour, nil)
	createTicket("cur-extra-0", at(-32*time.Hour), time.Hour, 2*time.Hour, 3*time.Hour, []string{
		"Auto-review (round 1): error — reviewer timed out after 10m",
		"Auto-review (round 1): LGTM",
	})
	for i := 1; i < 7; i++ {
		createTicket(fmt.Sprintf("cur-extra-%d", i), at(time.Duration(-32-2*i)*time.Hour), time.Hour, 2*time.Hour, 3*time.Hour, []string{
			"Auto-review (round 1): LGTM",
		})
	}

	// Previous 28-day baseline: 10 landed tickets, all first-pass LGTM with a
	// shorter review-to-done latency.
	for i := range 10 {
		createTicket(fmt.Sprintf("base-%d", i), at(time.Duration(-10*24-2*i)*time.Hour), time.Hour, 2*time.Hour, time.Hour, []string{
			"Auto-review (round 1): LGTM",
		})
	}

	resp := e.get("/api/insights?hours=168&board_id=" + strconv.FormatInt(b.ID, 10))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	eff := got.Efficiency
	if eff.LandedTickets != 11 || eff.TimeoutTickets != 2 {
		t.Fatalf("efficiency counts = %+v, want landed=11 timeout=2", eff)
	}
	near := func(name string, p *float64, want float64) {
		t.Helper()
		if p == nil {
			t.Errorf("%s = nil, want %v", name, want)
			return
		}
		if math.Abs(*p-want) > 1e-9 {
			t.Errorf("%s = %v, want %v", name, *p, want)
		}
	}
	near("timeout_rate", eff.TimeoutRate, 2.0/11)
	near("median_doing_to_review_seconds", eff.MedianDoingToReviewSeconds, 7200)
	near("median_review_to_done_seconds", eff.MedianReviewToDoneSeconds, 10800)
	if eff.DoingToReviewTickets != 11 || eff.ReviewToDoneTickets != 11 {
		t.Errorf("latency denominators = %d/%d, want 11/11",
			eff.DoingToReviewTickets, eff.ReviewToDoneTickets)
	}

	if len(eff.Exceptions) != 3 {
		t.Fatalf("exceptions = %+v, want 3", eff.Exceptions)
	}
	allCurrentSlugs := make([]string, 0, 11)
	for _, title := range []string{"cur-changes", "cur-extra-0", "cur-extra-1", "cur-extra-2", "cur-extra-3", "cur-extra-4", "cur-extra-5", "cur-extra-6", "cur-first", "cur-noreview", "cur-timeout"} {
		allCurrentSlugs = append(allCurrentSlugs, slug[title])
	}
	sort.Strings(allCurrentSlugs)

	byMetric := map[string]api.InsightsEfficiencyException{}
	for _, ex := range eff.Exceptions {
		byMetric[ex.Metric] = ex
	}
	checkException := func(metric string, cur, base float64, n int, slugs []string) {
		t.Helper()
		ex, ok := byMetric[metric]
		if !ok {
			t.Fatalf("missing exception %q in %+v", metric, eff.Exceptions)
		}
		if math.Abs(ex.Current-cur) > 1e-9 || math.Abs(ex.Baseline-base) > 1e-9 ||
			math.Abs(ex.Delta-(cur-base)) > 1e-9 {
			t.Errorf("%s = current %v baseline %v delta %v, want %v/%v/%v",
				metric, ex.Current, ex.Baseline, ex.Delta, cur, base, cur-base)
		}
		if ex.CurrentN != n || ex.BaselineN != 10 {
			t.Errorf("%s n = %d/%d, want %d/10", metric, ex.CurrentN, ex.BaselineN, n)
		}
		if !reflect.DeepEqual(ex.TicketSlugs, slugs) {
			t.Errorf("%s ticket_slugs = %v, want %v", metric, ex.TicketSlugs, slugs)
		}
	}
	checkException("timeout_rate", 2.0/11, 0, 11, []string{slug["cur-extra-0"], slug["cur-timeout"]})
	checkException("first_pass_rate", 0.9, 1.0, 10, []string{slug["cur-changes"]})
	checkException("review_to_done_seconds", 10800, 3600, 11, allCurrentSlugs)
}

func TestInsightsScopeServerWideAndExplicitBoards(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	seedDone := func(b *db.Board, root, title string) {
		t.Helper()
		fs, err := board.Init(root, board.Board{
			Name:    b.Name,
			Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
		})
		if err != nil {
			t.Fatal(err)
		}
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		doneAt := now.Add(-time.Hour)
		if _, err := fs.Update(tk.Slug, "test", func(tk *board.Ticket) error {
			tk.History = []board.Event{
				{At: now.Add(-3 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Ready"},
				{At: doneAt, Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Done"},
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	visible := e.seedBoard("Visible")
	seedDone(visible, e.repoPath, "Visible done")

	otherRepo := filepath.Join(e.dir, "unrelated-repo")
	unrelated := &db.Board{
		Name:       "Unrelated",
		Slug:       "unrelated",
		RepoPath:   otherRepo,
		BaseBranch: "main",
	}
	if err := e.store.CreateBoard(ctx, unrelated); err != nil {
		t.Fatal(err)
	}
	seedDone(unrelated, otherRepo, "Unrelated done")

	get := func(path string) api.InsightsResponse {
		t.Helper()
		resp := e.get(path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d: %s", path, resp.StatusCode, readBody(t, resp))
		}
		var got api.InsightsResponse
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return got
	}

	single := get("/api/insights?hours=24&board_ids=" + strconv.FormatInt(visible.ID, 10))
	if single.Throughput.DoneTickets != 1 || single.Window.BoardID != visible.ID ||
		single.Window.Scope != "boards" || len(single.Window.BoardIDs) != 0 {
		t.Errorf("single scope = throughput %d window %+v, want only visible board", single.Throughput.DoneTickets, single.Window)
	}
	if single.Spend.Scope != "machine-wide" || single.Reliability.Scope != "server-wide" {
		t.Errorf("single scopes = spend %q reliability %q", single.Spend.Scope, single.Reliability.Scope)
	}

	both := get(fmt.Sprintf("/api/insights?hours=24&board_ids=%d,%d", visible.ID, unrelated.ID))
	if both.Throughput.DoneTickets != 2 || both.Window.BoardID != 0 ||
		both.Window.Scope != "boards" || len(both.Window.BoardIDs) != 2 {
		t.Errorf("multi scope = throughput %d window %+v, want both boards listed", both.Throughput.DoneTickets, both.Window)
	}

	server := get("/api/insights?hours=24")
	if server.Throughput.DoneTickets != 2 || server.Window.Scope != "server" ||
		len(server.Window.BoardIDs) != 0 || server.Window.BoardID != 0 {
		t.Errorf("server scope = throughput %d window %+v, want explicit server-wide scope", server.Throughput.DoneTickets, server.Window)
	}
}

func TestInsightsReliabilityResolvesErrorsByIdentityNotBoardID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	ctx := context.Background()
	// An ordinary board occupying ID 29 must never be treated as the Errors board.
	if _, err := e.store.DB().ExecContext(ctx,
		`INSERT INTO boards (id, name, slug, repo_path, base_branch, created_at, position) VALUES (29, 'Ordinary 29', 'ordinary-29', ?, 'main', 0, 0)`,
		e.repoPath); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.DB().ExecContext(ctx,
		`INSERT INTO columns (board_id, name, position) VALUES (29, 'Backlog', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.DB().ExecContext(ctx,
		`INSERT INTO tickets (board_id, column_id, title, slug, body, position, created_at)
		 SELECT 29, id, 'Ordinary ticket', 'ordinary-ticket', '', 0, ? FROM columns WHERE board_id = 29 LIMIT 1`,
		time.Now().UTC().Unix()); err != nil {
		t.Fatal(err)
	}

	errBoard := &db.Board{Name: "Errors", Slug: "errors", Kind: db.BoardKindErrors, BaseBranch: "main"}
	if err := e.store.CreateBoard(ctx, errBoard); err != nil {
		t.Fatal(err)
	}
	if errBoard.ID == 29 {
		t.Fatal("Errors board unexpectedly reused ordinary board ID 29")
	}
	errCols, err := e.store.ListColumns(ctx, errBoard.ID)
	if err != nil || len(errCols) == 0 {
		t.Fatalf("errors columns: %v, %v", errCols, err)
	}
	if err := e.store.CreateTicket(ctx, &db.Ticket{
		BoardID: errBoard.ID, ColumnID: errCols[0].ID,
		Title: "Real error", Slug: "real-error", Body: "boom",
	}); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"/api/insights?hours=24",
		"/api/insights?hours=24&board_id=29",
	} {
		resp := e.get(path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d: %s", path, resp.StatusCode, readBody(t, resp))
		}
		var got api.InsightsResponse
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got.Reliability.ErrorBoardID != errBoard.ID ||
			got.Reliability.ErrorBoardID == 29 ||
			got.Reliability.ErrorTicketsFiled != 1 {
			t.Errorf("GET %s reliability = %+v, want Errors board %d with 1 filed", path, got.Reliability, errBoard.ID)
		}
	}
}

func TestInsightsLegacyErrorsBoardIncludesArchivedFileNotes(t *testing.T) {
	e := newEnv(t)
	errBoard := e.seedBoard("Errors")
	tk := e.seedTicket(errBoard, "Noisy error")
	fs, err := board.Init(e.repoPath, board.Board{Name: errBoard.Name, Columns: []string{"Backlog"}})
	if err != nil {
		t.Fatal(err)
	}
	ft, err := fs.Create(board.Ticket{Title: tk.Title, Column: "Backlog"}, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if ft.Slug != tk.Slug {
		t.Fatalf("file ticket slug = %q, DB slug = %q", ft.Slug, tk.Slug)
	}
	if _, err := fs.Update(ft.Slug, "worker", func(t *board.Ticket) error {
		t.Archived = true
		t.Notes = []board.Note{{At: time.Now().UTC().Add(-time.Hour), Author: "worker", Text: "Noise: duplicate"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.store.ArchiveTicket(t.Context(), tk.ID); err != nil {
		t.Fatal(err)
	}

	other := &db.Board{Name: "Other", Slug: "other", RepoPath: t.TempDir(), BaseBranch: "main"}
	if err := e.store.CreateBoard(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", fmt.Sprintf("?board_id=%d", other.ID)} {
		resp := e.get("/api/insights" + query)
		body := readBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("insights status=%d: %s", resp.StatusCode, body)
		}
		var got api.InsightsResponse
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if got.Reliability.ErrorBoardID != errBoard.ID || got.Reliability.ErrorTicketsNoiseTotal != 1 ||
			got.Reliability.ErrorTicketsClosedAsNoise != 1 {
			t.Errorf("scope %q: reliability = %+v, want one archived noise ticket", query, got.Reliability)
		}
	}
}

func TestInsightsWorkforceDistinguishesZeroAndUncappedCaps(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	b := e.seedBoard("Mixed Caps")
	if _, err := board.Init(e.repoPath, board.Board{
		Name:    "Mixed Caps",
		Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
		Director: &board.Director{
			MaxSessions:   4,
			HarnessLimits: map[string]int{"claude": 0, "opencode": 2},
		},
	}); err != nil {
		t.Fatal(err)
	}

	resp := e.get("/api/insights?hours=24&board_id=" + strconv.FormatInt(b.ID, 10))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	body := readBody(t, resp)
	if !strings.Contains(string(body), `"limit":0`) {
		t.Errorf("JSON does not preserve zero capacity: %s", body)
	}
	var got api.InsightsResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	byID := map[string]api.InsightsHarnessWorkforce{}
	for _, h := range got.Workforce.Harnesses {
		byID[h.ID] = h
	}
	if h := byID["claude"]; h.Limit == nil || *h.Limit != 0 {
		t.Errorf("claude workforce = %+v, want non-nil zero limit", h)
	}
	if h := byID["opencode"]; h.Limit == nil || *h.Limit != 2 {
		t.Errorf("opencode workforce = %+v, want limit 2", h)
	}
	for _, id := range []string{"agy", "codex"} {
		if h := byID[id]; h.Limit != nil {
			t.Errorf("%s workforce = %+v, want uncapped (nil limit)", id, h)
		}
	}
}
