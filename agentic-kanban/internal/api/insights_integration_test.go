package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

func TestInsightsEndpointAggregatesLocalData(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{
	  "cachedUsageUtilization": {
	    "fetchedAtMs": 1797466714485,
	    "utilization": {
	      "limits": [
	        {"kind": "session", "percent": 25, "resets_at": "2026-12-17T01:40:00+00:00"},
	        {"kind": "weekly_all", "percent": 80, "resets_at": "2026-12-18T18:00:00+00:00"}
	      ]
	    }
	  }
	}`), 0o644); err != nil {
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

	e := newEnv(t)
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
		{At: at(-2 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Done"},
	}, []board.Note{
		{At: at(-3 * time.Hour), Author: "kanban", Text: "Auto-review (round 1): CHANGES NEEDED — fix edge case"},
		{At: at(-2*time.Hour - 30*time.Minute), Author: "kanban", Text: "Auto-review (round 2): LGTM — looks good"},
		{At: at(-2*time.Hour - 20*time.Minute), Author: "director", Text: "Review: director sign-off"},
		{At: at(-2 * time.Hour), Author: "director", Text: "Landed kanban/insights/feature-one onto master (abcdef123456):\n- 1111111a feat: one\n- abcdef12 fix: two"},
	})
	createFileTicket("Feature Two", []board.Event{
		{At: at(-6 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Ready"},
		{At: at(-1 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Done"},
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
	if got.Throughput.MedianReadyToDoneSeconds == nil || *got.Throughput.MedianReadyToDoneSeconds != 3.5*3600 {
		t.Errorf("median_ready_to_done_seconds = %v, want 12600", got.Throughput.MedianReadyToDoneSeconds)
	}

	spend := map[string]api.InsightsHarnessSpend{}
	for _, h := range got.Spend.Harnesses {
		spend[h.ID] = h
	}
	if h := spend["opencode"]; h.Source != "opencode-db" || h.CostUSD == nil || *h.CostUSD != 0.42 ||
		h.Tokens == nil || h.Tokens.Total != 1125 || h.WindowDays != 1 {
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
		h.PercentOnly || h.Source != "" || h.LastSeenAt != nil {
		t.Errorf("codex spend = %+v (ok=%v); want a zeroed entry", h, ok)
	}

	if got.QualityLoop.AutoReviewRounds != 3 || got.QualityLoop.AutoReviewLGTM != 1 ||
		got.QualityLoop.AutoReviewChangesNeeded != 1 || got.QualityLoop.AutoReviewErrors != 1 ||
		got.QualityLoop.AutoReviewMaxRound != 2 || got.QualityLoop.ReviewNotes != 2 {
		t.Errorf("quality_loop = %+v", got.QualityLoop)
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
			{At: at(-6 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Ready"},
			{At: firstDone, Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Done"},
			{At: at(-2 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Done", To: "Ready"},
			{At: at(-1 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Done"},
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
	if got.Throughput.MedianReadyToDoneSeconds == nil || *got.Throughput.MedianReadyToDoneSeconds != 3*3600 {
		t.Errorf("median_ready_to_done_seconds = %v, want 10800", got.Throughput.MedianReadyToDoneSeconds)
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
