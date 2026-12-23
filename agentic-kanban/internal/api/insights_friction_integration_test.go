package api_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func seedInsightsBoardWithLandedFixes(t *testing.T, e *testEnv, now time.Time) (*db.Board, map[string]time.Time) {
	t.Helper()
	repo := t.TempDir()
	b := &db.Board{Name: "Friction", Slug: "friction", RepoPath: repo, BaseBranch: "main"}
	if err := e.store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(repo, board.Board{Name: "Friction", Columns: []string{"Ready", "Doing", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	landed := map[string]time.Time{
		"fix-worked":   now.Add(-48 * time.Hour),
		"fix-recurred": now.Add(-36 * time.Hour),
		"fix-recent":   now.Add(-2 * time.Hour),
	}
	cols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for slug, at := range landed {
		tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: slug, Slug: slug}
		if err := e.store.CreateTicket(t.Context(), tk); err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Create(board.Ticket{Slug: slug, Title: slug, Column: "Done"}, "director"); err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Update(slug, "director", func(t *board.Ticket) error {
			t.Notes = []board.Note{{
				At:     at,
				Author: "director",
				Text:   "Landed branch onto main (abcdef123456)",
			}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	return b, landed
}

func addTurn(t *testing.T, e *testEnv, boardID, sessionID int64, turnID, status string, start time.Time, end *time.Time) {
	t.Helper()
	s := start.Unix()
	var endPtr *int64
	if end != nil {
		v := end.Unix()
		endPtr = &v
	}
	if err := e.store.UpsertWorkerTurns(t.Context(), []db.WorkerTurn{{
		SessionID: sessionID,
		BoardID:   boardID,
		TurnID:    turnID,
		Status:    status,
		StartedAt: &s,
		EndedAt:   endPtr,
	}}); err != nil {
		t.Fatal(err)
	}
}

func TestInsightsFrictionFixesAndCoverage(t *testing.T) {
	// Days are UTC, so the hour matters: around UTC midnight, and around
	// midnight five hours west of it.
	for _, clock := range []string{"00:00", "00:59", "01:00", "04:59", "05:00", "12:00", "23:00", "23:59"} {
		t.Run(clock, func(t *testing.T) {
			now, err := time.Parse(time.DateTime, "2026-03-10 "+clock+":00")
			if err != nil {
				t.Fatal(err)
			}
			checkFrictionFixesAndCoverage(t, now)
		})
	}
}

func checkFrictionFixesAndCoverage(t *testing.T, now time.Time) {
	e := newEnvWith(t, kanbantest.Options{InsightsNow: func() time.Time { return now }})
	ctx := t.Context()
	now = now.Truncate(time.Hour)
	// Put recording start 5 days ago so we can test both before-recording and
	// fully recorded periods inside a 7-day window. The half hour keeps it off
	// midnight, so the partial report a minute earlier is on the same UTC day.
	recStart := now.Add(-120*time.Hour + 30*time.Minute)
	if _, err := e.store.DB().ExecContext(ctx, `UPDATE turn_recording SET since = ?`, recStart.Unix()); err != nil {
		t.Fatal(err)
	}
	b, landed := seedInsightsBoardWithLandedFixes(t, e, now)
	tk := e.seedTicket(b, "Helper")
	sess := e.seedSession(tk)

	// Completed turns giving:
	// - > 10h before fix-worked (now-48h) and > 10h after fix-worked
	// - > 10h before fix-recurred (now-36h) and > 10h after fix-recurred
	// - < 10h after fix-recent (now-2h)
	addTurn(t, e, b.ID, sess.ID, "t-before-1", "ended", now.Add(-72*time.Hour), new(now.Add(-58*time.Hour))) // 14h
	addTurn(t, e, b.ID, sess.ID, "t-mid-1", "ended", now.Add(-46*time.Hour), new(now.Add(-38*time.Hour)))    // 8h (after worked, before recurred)
	addTurn(t, e, b.ID, sess.ID, "t-after-1", "ended", now.Add(-34*time.Hour), new(now.Add(-20*time.Hour)))  // 14h
	// Open turn with unknown end MUST stay uncounted.
	addTurn(t, e, b.ID, sess.ID, "t-open", "working", now.Add(-1*time.Hour), nil)
	// Waiting turn MUST stay uncounted.
	addTurn(t, e, b.ID, sess.ID, "t-wait", "waiting", now.Add(-18*time.Hour), new(now.Add(-10*time.Hour)))

	addRep := func(at time.Time, cat string, mins int, text, fix string) db.FrictionReport {
		t.Helper()
		r, err := e.store.AddFrictionReport(ctx, db.FrictionReport{
			BoardID: b.ID, Category: cat, Minutes: mins, Text: text,
			FixBoardID: b.ID, FixTicket: fix, CreatedAt: at,
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// Pre-recording report (a full UTC day before recStart) — must say "before" and never show a rate.
	preAt := recStart.Add(-24 * time.Hour)
	addRep(preAt, "environment", 10, "before recording", "")
	// Partial transition-day report (same UTC day as recStart, before it).
	partialAt := recStart.Add(-time.Minute)
	addRep(partialAt, "environment", 5, "partial day", "")
	// fix-worked: 2 pre-fix reports (1 with minutes, 1 without), 0 after.
	addRep(landed["fix-worked"].Add(-18*time.Hour), "tooling", 15, "worked-1", "fix-worked")
	addRep(landed["fix-worked"].Add(-12*time.Hour), "tooling", 0, "worked-no-min", "fix-worked")
	// fix-recurred: 1 pre-fix report, 1 post-fix recurrence (without minutes).
	addRep(landed["fix-recurred"].Add(-12*time.Hour), "tests", 20, "recur-before", "fix-recurred")
	addRep(landed["fix-recurred"].Add(4*time.Hour), "tests", 0, "recur-after", "fix-recurred")
	// fix-recent: 1 pre-fix report, only 0h recorded after fix landed -> too_early.
	addRep(landed["fix-recent"].Add(-2*time.Hour), "flaky", 5, "recent-before", "fix-recent")

	resp := e.get(fmt.Sprintf("/api/insights?hours=168&board_id=%d", b.ID))
	assertStatus(t, resp, http.StatusOK)
	got := decodeJSON[api.InsightsResponse](t, resp)

	if got.Friction.MinWorkerHours <= 0 {
		t.Fatalf("min_worker_hours = %v, want positive constant", got.Friction.MinWorkerHours)
	}
	if got.Friction.RecordedSince == nil {
		t.Fatalf("recorded_since is nil, want %v", recStart)
	}

	// Pre-recording day must say "before" and have nil rates.
	preDay := preAt.UTC().Format("2006-01-02")
	partialDay := partialAt.UTC().Format("2006-01-02")
	var sawPre, sawPartial bool
	for _, d := range got.Friction.Days {
		if d.Day == preDay {
			sawPre = true
			if d.Recording != "before" {
				t.Errorf("day %s recording = %q, want before", d.Day, d.Recording)
			}
			if d.ReportsPerHour != nil || d.MinutesPerHour != nil {
				t.Errorf("day %s should not compute rates before recording: %+v", d.Day, d)
			}
			if d.Reports != 1 || d.Minutes != 10 || d.UnestimatedReports != 0 {
				t.Errorf("day %s counts = %+v", d.Day, d)
			}
		}
		if d.Day == partialDay {
			sawPartial = true
			if d.Recording != "partial" {
				t.Errorf("day %s recording = %q, want partial", d.Day, d.Recording)
			}
			if d.ReportsPerHour != nil || d.MinutesPerHour != nil {
				t.Errorf("day %s should not compute rates on partial recording day: %+v", d.Day, d)
			}
		}
	}
	if !sawPre {
		t.Fatalf("missing pre-recording day %s in %+v", preDay, got.Friction.Days)
	}
	if !sawPartial {
		t.Fatalf("missing partial recording day %s in %+v", partialDay, got.Friction.Days)
	}

	byFix := map[string]api.InsightsFrictionFix{}
	for _, f := range got.Friction.Fixes {
		byFix[f.Ticket] = f
	}
	if len(byFix) != 3 {
		t.Fatalf("fixes = %+v, want 3", got.Friction.Fixes)
	}

	worked := byFix["fix-worked"]
	if worked.Before.Reports != 2 || worked.Before.Minutes != 15 || worked.Before.UnestimatedReports != 1 {
		t.Errorf("fix-worked before counts = %+v", worked.Before)
	}
	if worked.After.Reports != 0 {
		t.Errorf("fix-worked after reports = %d, want 0", worked.After.Reports)
	}
	// Since beforeStart reaches back to now-168h (< recStart), check recording flag.
	if worked.Before.Recording != "partial" || worked.Status != "before_recording" {
		t.Errorf("fix-worked spanning recStart should report partial/before_recording, got before=%q status=%q", worked.Before.Recording, worked.Status)
	}

	// Move turn_recording before the 7d window to verify complete worked / recurred / too_early judgments.
	oldRec := now.Add(-240 * time.Hour)
	if _, err := e.store.DB().ExecContext(ctx, `UPDATE turn_recording SET since = ?`, oldRec.Unix()); err != nil {
		t.Fatal(err)
	}
	// Trigger a fresh report via a new board query parameter (cache key differs on hours=167).
	resp = e.get(fmt.Sprintf("/api/insights?hours=167&board_id=%d", b.ID))
	assertStatus(t, resp, http.StatusOK)
	got = decodeJSON[api.InsightsResponse](t, resp)
	byFix = map[string]api.InsightsFrictionFix{}
	for _, f := range got.Friction.Fixes {
		byFix[f.Ticket] = f
	}

	worked = byFix["fix-worked"]
	if worked.Status != "no_recurrence" {
		t.Errorf("fix-worked status = %q, want no_recurrence (before=%.1fh after=%.1fh)", worked.Status, worked.Before.WorkerHours, worked.After.WorkerHours)
	}
	if worked.Before.WorkerSeconds != 14*3600 || worked.After.WorkerSeconds != 22*3600 {
		t.Errorf("fix-worked hours: before=%ds after=%ds (open and waiting turns must be uncounted)", worked.Before.WorkerSeconds, worked.After.WorkerSeconds)
	}
	if worked.Before.ReportsPerHour == nil || worked.After.ReportsPerHour == nil {
		t.Errorf("fix-worked rates should be set when fully recorded: %+v / %+v", worked.Before, worked.After)
	}

	recurred := byFix["fix-recurred"]
	if recurred.Status != "recurred" {
		t.Errorf("fix-recurred status = %q, want recurred (before=%.1fh after=%.1fh)", recurred.Status, recurred.Before.WorkerHours, recurred.After.WorkerHours)
	}
	if recurred.After.Reports != 1 || recurred.After.Minutes != 0 || recurred.After.UnestimatedReports != 1 {
		t.Errorf("fix-recurred after = %+v, want 1 unestimated report", recurred.After)
	}
	if recurred.After.MinutesPerHour != nil {
		t.Errorf("fix-recurred after minutes_per_hour = %v, want nil when all reports lack minutes", *recurred.After.MinutesPerHour)
	}

	recent := byFix["fix-recent"]
	if recent.Status != "too_early" {
		t.Errorf("fix-recent status = %q, want too_early (before=%.1fh after=%.1fh)", recent.Status, recent.Before.WorkerHours, recent.After.WorkerHours)
	}
	if recent.After.WorkerSeconds != 0 {
		t.Errorf("fix-recent after seconds = %d, want 0 (open turn must stay uncounted)", recent.After.WorkerSeconds)
	}
}

// TestInsightsFrictionFixScopeParity checks that a fix on board A with reports
// from board B and recorded turns on both boards reports the exact same
// before/after hours, rates and status in ?board_id=A and server-wide reports.
func TestInsightsFrictionFixScopeParity(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Hour)
	recStart := now.Add(-240 * time.Hour)
	if _, err := e.store.DB().ExecContext(ctx, `UPDATE turn_recording SET since = ?`, recStart.Unix()); err != nil {
		t.Fatal(err)
	}

	// Board A hosts the landed fix ticket.
	repoA := t.TempDir()
	boardA := &db.Board{Name: "Board A", Slug: "board-a", RepoPath: repoA, BaseBranch: "main"}
	if err := e.store.CreateBoard(ctx, boardA); err != nil {
		t.Fatal(err)
	}
	fsA, err := board.Init(repoA, board.Board{Name: "Board A", Columns: []string{"Ready", "Doing", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	colsA, err := e.store.ListColumns(ctx, boardA.ID)
	if err != nil {
		t.Fatal(err)
	}
	landedAt := now.Add(-36 * time.Hour)
	if err := e.store.CreateTicket(ctx, &db.Ticket{BoardID: boardA.ID, ColumnID: colsA[0].ID, Title: "fix-shared", Slug: "fix-shared"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fsA.Create(board.Ticket{Title: "fix-shared", Column: "Done"}, "director"); err != nil {
		t.Fatal(err)
	}
	if _, err := fsA.Update("fix-shared", "director", func(tk *board.Ticket) error {
		tk.Notes = []board.Note{{At: landedAt, Author: "director", Text: "Landed branch onto main (abcdef123456)"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sessA := e.seedSession(e.seedTicket(boardA, "Work A"))

	// Board B hosts the friction reports linked to board A's fix.
	boardB := e.seedBoard("Board B")
	sessB := e.seedSession(e.seedTicket(boardB, "Work B"))

	// Each board contributes 6h before and 6h after landing: 12h total per period.
	// Scoped to board A alone, each period would only have 6h (< 10h -> too_early)
	// and double the rate.
	addTurn(t, e, boardA.ID, sessA.ID, "a-before", "ended", landedAt.Add(-12*time.Hour), new(landedAt.Add(-6*time.Hour)))
	addTurn(t, e, boardA.ID, sessA.ID, "a-after", "ended", landedAt.Add(2*time.Hour), new(landedAt.Add(8*time.Hour)))
	addTurn(t, e, boardB.ID, sessB.ID, "b-before", "ended", landedAt.Add(-10*time.Hour), new(landedAt.Add(-4*time.Hour)))
	addTurn(t, e, boardB.ID, sessB.ID, "b-after", "ended", landedAt.Add(4*time.Hour), new(landedAt.Add(10*time.Hour)))

	if _, err := e.store.AddFrictionReport(ctx, db.FrictionReport{
		BoardID: boardB.ID, Category: "tooling", Minutes: 12, Text: "seen on B before fix",
		FixBoardID: boardA.ID, FixTicket: "fix-shared", CreatedAt: landedAt.Add(-8 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	respScoped := e.get(fmt.Sprintf("/api/insights?hours=168&board_id=%d", boardA.ID))
	assertStatus(t, respScoped, http.StatusOK)
	scoped := decodeJSON[api.InsightsResponse](t, respScoped)

	respServer := e.get("/api/insights?hours=168")
	assertStatus(t, respServer, http.StatusOK)
	server := decodeJSON[api.InsightsResponse](t, respServer)

	if len(scoped.Friction.Fixes) != 1 || len(server.Friction.Fixes) != 1 {
		t.Fatalf("fixes count: scoped=%d server=%d, want 1 each", len(scoped.Friction.Fixes), len(server.Friction.Fixes))
	}
	sf, wf := scoped.Friction.Fixes[0], server.Friction.Fixes[0]
	if sf.Status != "no_recurrence" || wf.Status != "no_recurrence" {
		t.Fatalf("status: scoped=%q server=%q, want no_recurrence (12h each period across boards)", sf.Status, wf.Status)
	}
	if sf.Before.WorkerSeconds != 12*3600 || sf.After.WorkerSeconds != 12*3600 {
		t.Fatalf("scoped fix seconds: before=%d after=%d, want %d each", sf.Before.WorkerSeconds, sf.After.WorkerSeconds, 12*3600)
	}
	// Compare rates/counts/hours/status directly (ignore sub-second window `since`/`until` timestamps).
	if sf.Status != wf.Status ||
		sf.Before.WorkerSeconds != wf.Before.WorkerSeconds ||
		sf.After.WorkerSeconds != wf.After.WorkerSeconds ||
		sf.Before.Reports != wf.Before.Reports ||
		sf.Before.Minutes != wf.Before.Minutes ||
		sf.After.Reports != wf.After.Reports ||
		sf.After.Minutes != wf.After.Minutes ||
		*sf.Before.ReportsPerHour != *wf.Before.ReportsPerHour ||
		*sf.Before.MinutesPerHour != *wf.Before.MinutesPerHour {
		t.Fatalf("scoped and server-wide fix rows differ:\nscoped=%+v\nserver=%+v", sf, wf)
	}

	// Day table stays scoped to board A (only board A's 12h, not board B's 12h or board B's report).
	var scopedDaySecs int64
	var scopedDayReports int
	for _, d := range scoped.Friction.Days {
		scopedDaySecs += d.WorkerSeconds
		scopedDayReports += d.Reports
	}
	if scopedDaySecs != 12*3600 || scopedDayReports != 0 {
		t.Fatalf("scoped day table: seconds=%d reports=%d, want 12h and 0 reports from board A only", scopedDaySecs, scopedDayReports)
	}
}
