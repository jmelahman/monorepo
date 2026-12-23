package api

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

// frictionFixMinWorkerHours is how many recorded worker-hours both the before
// and after periods of a landed fix must have before the fix is judged.
const frictionFixMinWorkerHours = 10.0

// Recording coverage states for a period's worker-turn hours.
const (
	frictionRecordingComplete = "complete"
	frictionRecordingPartial  = "partial"
	frictionRecordingBefore   = "before"
)

// Fix comparison statuses.
const (
	frictionFixBeforeRecording = "before_recording"
	frictionFixTooEarly        = "too_early"
	frictionFixRecurred        = "recurred"
	frictionFixNoRecurrence    = "no_recurrence"
)

// InsightsFrictionCounts holds friction report totals and rates for a period or
// category. Reports without stated minutes are counted in UnestimatedReports
// rather than treated as zero minutes.
type InsightsFrictionCounts struct {
	Reports            int      `json:"reports"`
	Minutes            int      `json:"minutes"`
	UnestimatedReports int      `json:"unestimated_reports"`
	ReportsPerHour     *float64 `json:"reports_per_hour"`
	MinutesPerHour     *float64 `json:"minutes_per_hour"`
}

// InsightsFrictionPeriod holds one period's recorded worker-hours, recording
// coverage and friction counts.
type InsightsFrictionPeriod struct {
	Since         time.Time `json:"since"`
	Until         time.Time `json:"until"`
	WorkerSeconds int64     `json:"worker_seconds"`
	WorkerHours   float64   `json:"worker_hours"`
	Recording     string    `json:"recording"`
	InsightsFrictionCounts
}

// InsightsFrictionCategory is one category's counts within a UTC day.
type InsightsFrictionCategory struct {
	Category string `json:"category"`
	InsightsFrictionCounts
}

// InsightsFrictionDay is one UTC day of friction reports vs recorded worker turns.
type InsightsFrictionDay struct {
	Day           string  `json:"day"`
	WorkerSeconds int64   `json:"worker_seconds"`
	WorkerHours   float64 `json:"worker_hours"`
	Recording     string  `json:"recording"`
	InsightsFrictionCounts
	Categories []InsightsFrictionCategory `json:"categories"`
}

// InsightsFrictionFix compares friction reports linked to a landed fix ticket
// before and after the fix landed.
type InsightsFrictionFix struct {
	BoardID  int64                  `json:"board_id"`
	Board    string                 `json:"board"`
	Ticket   string                 `json:"ticket"`
	Title    string                 `json:"title"`
	LandedAt time.Time              `json:"landed_at"`
	Status   string                 `json:"status"`
	Before   InsightsFrictionPeriod `json:"before"`
	After    InsightsFrictionPeriod `json:"after"`
}

// InsightsFriction is the friction section of GET /api/insights.
type InsightsFriction struct {
	MinWorkerHours float64               `json:"min_worker_hours"`
	RecordedSince  *time.Time            `json:"recorded_since"`
	Days           []InsightsFrictionDay `json:"days"`
	Fixes          []InsightsFrictionFix `json:"fixes"`
}

func (c *InsightsFrictionCounts) addReport(r db.FrictionReport) {
	c.Reports++
	if r.Minutes > 0 {
		c.Minutes += r.Minutes
	} else {
		c.UnestimatedReports++
	}
}

func (c *InsightsFrictionCounts) setRates(workerSeconds int64, recording string) {
	if recording != frictionRecordingComplete || workerSeconds <= 0 {
		c.ReportsPerHour = nil
		c.MinutesPerHour = nil
		return
	}
	hours := float64(workerSeconds) / 3600
	repRate := float64(c.Reports) / hours
	c.ReportsPerHour = &repRate
	// Reports without minutes must not read as zero minutes lost per hour.
	if c.Reports > 0 && c.Minutes == 0 && c.UnestimatedReports == c.Reports {
		c.MinutesPerHour = nil
		return
	}
	minRate := float64(c.Minutes) / hours
	c.MinutesPerHour = &minRate
}

func frictionRecordingState(start, end time.Time, recordedSince time.Time) string {
	if recordedSince.IsZero() {
		return frictionRecordingComplete
	}
	if !end.After(recordedSince) {
		return frictionRecordingBefore
	}
	if start.Before(recordedSince) {
		return frictionRecordingPartial
	}
	return frictionRecordingComplete
}

// latestTurnRecording returns the latest turn_recording start time across all
// harnesses (the instant from which every harness's turns are recorded).
func latestTurnRecording(entries []InsightsRecordedSince) time.Time {
	var latest time.Time
	for _, e := range entries {
		if e.Since.After(latest) {
			latest = e.Since
		}
	}
	return latest.UTC()
}

// completedTurnSpan returns a turn's [start, end] when both are known and the
// turn represents working time (not waiting at a prompt). Open turns with an
// unknown end stay uncounted.
func completedTurnSpan(t db.WorkerTurn) (start, end time.Time, ok bool) {
	if t.Status == turnWaiting || t.StartedAt == nil || t.EndedAt == nil {
		return time.Time{}, time.Time{}, false
	}
	if *t.StartedAt <= 0 || *t.EndedAt <= *t.StartedAt {
		return time.Time{}, time.Time{}, false
	}
	return time.Unix(*t.StartedAt, 0).UTC(), time.Unix(*t.EndedAt, 0).UTC(), true
}

func sumCompletedTurnSeconds(turns []db.WorkerTurn, start, end time.Time) int64 {
	var total int64
	for _, t := range turns {
		ts, te, ok := completedTurnSpan(t)
		if !ok {
			continue
		}
		if ts.Before(start) {
			ts = start
		}
		if te.After(end) {
			te = end
		}
		if te.After(ts) {
			total += int64(te.Sub(ts).Seconds())
		}
	}
	return total
}

func buildFrictionPeriod(reports []db.FrictionReport, turns []db.WorkerTurn, start, end, recordedSince time.Time) InsightsFrictionPeriod {
	secs := sumCompletedTurnSeconds(turns, start, end)
	rec := frictionRecordingState(start, end, recordedSince)
	p := InsightsFrictionPeriod{
		Since:         start,
		Until:         end,
		WorkerSeconds: secs,
		WorkerHours:   float64(secs) / 3600,
		Recording:     rec,
	}
	for _, r := range reports {
		p.addReport(r)
	}
	p.setRates(secs, rec)
	return p
}

func frictionFixStatus(before, after InsightsFrictionPeriod, minWorkerHours float64) string {
	if before.Recording != frictionRecordingComplete || after.Recording != frictionRecordingComplete {
		return frictionFixBeforeRecording
	}
	if before.WorkerHours < minWorkerHours || after.WorkerHours < minWorkerHours {
		return frictionFixTooEarly
	}
	if after.Reports > 0 {
		return frictionFixRecurred
	}
	return frictionFixNoRecurrence
}

type fixTicketInfo struct {
	boardID  int64
	board    string
	slug     string
	title    string
	landedAt time.Time
}

// aggregateFriction fills resp.Friction and returns the reports since
// trendSince, which the KPIs compare.
func (h *handlers) aggregateFriction(ctx context.Context, resp *InsightsResponse, allBoards []db.Board, files []insightsFileBoard, boardIDs []int64, turns []db.WorkerTurn, trendSince, since, now time.Time) ([]db.FrictionReport, error) {
	out := InsightsFriction{
		MinWorkerHours: frictionFixMinWorkerHours,
		Days:           []InsightsFrictionDay{},
		Fixes:          []InsightsFrictionFix{},
	}
	if h.store == nil {
		resp.Friction = out
		return nil, nil
	}
	recordedSince := latestTurnRecording(resp.Time.RecordedSince)
	if !recordedSince.IsZero() {
		rc := recordedSince
		out.RecordedSince = &rc
	}

	var reportFilter []int64
	if resp.Window.Scope != "server" {
		reportFilter = boardIDs
	}
	reports, err := h.store.ListFrictionReportsInWindow(ctx, reportFilter, trendSince, now)
	if err != nil {
		return nil, err
	}
	windowReports := reportsIn(reports, since, now)
	linkedReports, err := h.store.ListLinkedFrictionReports(ctx, reportFilter)
	if err != nil {
		return nil, err
	}

	// Build daily friction report vs recorded worker-turn hours.
	out.Days = buildFrictionDays(windowReports, turns, since, now, recordedSince)

	// Build landed-fix comparisons. Fixes aggregate reports linked from any
	// board, so their worker-hours must also come from all boards regardless
	// of the requested board scope.
	allBoardIDs := make([]int64, 0, len(allBoards))
	for _, b := range allBoards {
		allBoardIDs = append(allBoardIDs, b.ID)
	}
	fixes, err := h.buildFrictionFixes(ctx, resp.Window.Scope, files, allBoardIDs, linkedReports, turns, since, now, recordedSince)
	if err != nil {
		return nil, err
	}
	out.Fixes = fixes

	resp.Friction = out
	return reports, nil
}

func buildFrictionDays(windowReports []db.FrictionReport, turns []db.WorkerTurn, since, now, recordedSince time.Time) []InsightsFrictionDay {
	daySecs := map[string]int64{}
	for _, t := range turns {
		ts, te, ok := completedTurnSpan(t)
		if !ok {
			continue
		}
		bucketWorkerSeconds(daySecs, ts, te, since, now)
	}
	type dayBucket struct {
		totals     InsightsFrictionCounts
		categories map[string]*InsightsFrictionCounts
	}
	byDay := map[string]*dayBucket{}
	ensureDay := func(day string) *dayBucket {
		b := byDay[day]
		if b == nil {
			b = &dayBucket{categories: map[string]*InsightsFrictionCounts{}}
			byDay[day] = b
		}
		return b
	}
	for day, secs := range daySecs {
		if secs > 0 {
			ensureDay(day)
		}
	}
	for _, r := range windowReports {
		day := r.CreatedAt.UTC().Format("2006-01-02")
		b := ensureDay(day)
		b.totals.addReport(r)
		cat := b.categories[r.Category]
		if cat == nil {
			cat = &InsightsFrictionCounts{}
			b.categories[r.Category] = cat
		}
		cat.addReport(r)
	}
	days := []InsightsFrictionDay{}
	for _, day := range slices.Sorted(maps.Keys(byDay)) {
		b := byDay[day]
		dayStart, err := time.Parse("2006-01-02", day)
		if err != nil {
			continue
		}
		dayEnd := dayStart.AddDate(0, 0, 1)
		secs := daySecs[day]
		rec := frictionRecordingState(dayStart, dayEnd, recordedSince)
		b.totals.setRates(secs, rec)
		cats := make([]InsightsFrictionCategory, 0, len(b.categories))
		for name, c := range b.categories {
			c.setRates(secs, rec)
			cats = append(cats, InsightsFrictionCategory{Category: name, InsightsFrictionCounts: *c})
		}
		slices.SortFunc(cats, func(a, b InsightsFrictionCategory) int {
			return cmp.Or(cmp.Compare(b.Reports, a.Reports), cmp.Compare(b.Minutes, a.Minutes), cmp.Compare(a.Category, b.Category))
		})
		days = append(days, InsightsFrictionDay{
			Day:                    day,
			WorkerSeconds:          secs,
			WorkerHours:            float64(secs) / 3600,
			Recording:              rec,
			InsightsFrictionCounts: b.totals,
			Categories:             cats,
		})
	}
	return days
}

func (h *handlers) buildFrictionFixes(
	ctx context.Context, scope string, files []insightsFileBoard, allBoardIDs []int64,
	linkedReports []db.FrictionReport, turns []db.WorkerTurn,
	since, now, recordedSince time.Time,
) ([]InsightsFrictionFix, error) {
	if len(linkedReports) == 0 || len(files) == 0 {
		return []InsightsFrictionFix{}, nil
	}
	grouped := map[db.TicketKey][]db.FrictionReport{}
	for _, r := range linkedReports {
		key := db.TicketKey{BoardID: r.FixBoardID, Slug: r.FixTicket}
		grouped[key] = append(grouped[key], r)
	}
	var fixes []fixTicketInfo
	var fixReports [][]db.FrictionReport
	earliest := since
	for _, fb := range files {
		for _, t := range fb.tickets {
			key := db.TicketKey{BoardID: fb.id, Slug: t.Slug}
			reps := grouped[key]
			if len(reps) == 0 {
				continue
			}
			landedAt, ok := latestLandingTime(t.Notes, now)
			if !ok {
				continue
			}
			if !inWindow(landedAt, since, now) && !anyReportInWindow(reps, since, now) {
				continue
			}
			if landedAt.Before(earliest) {
				earliest = landedAt.UTC()
			}
			for _, r := range reps {
				if r.CreatedAt.Before(earliest) {
					earliest = r.CreatedAt.UTC()
				}
			}
			fixes = append(fixes, fixTicketInfo{
				boardID: fb.id, board: fb.name, slug: t.Slug, title: t.Title, landedAt: landedAt.UTC(),
			})
			fixReports = append(fixReports, reps)
		}
	}
	if len(fixes) == 0 {
		return []InsightsFrictionFix{}, nil
	}
	fixTurns := turns
	if (scope != "server" || earliest.Before(since)) && len(allBoardIDs) > 0 {
		loaded, err := h.store.ListWorkerTurnsInWindow(ctx, allBoardIDs, earliest.Unix(), now.Unix(), nil)
		if err != nil {
			return nil, err
		}
		fixTurns = loaded
	}
	out := make([]InsightsFrictionFix, 0, len(fixes))
	for i, info := range fixes {
		beforeStart := since
		var beforeReps, afterReps []db.FrictionReport
		for _, r := range fixReports[i] {
			if r.CreatedAt.After(info.landedAt) {
				afterReps = append(afterReps, r)
			} else {
				beforeReps = append(beforeReps, r)
				if r.CreatedAt.Before(beforeStart) {
					beforeStart = r.CreatedAt.UTC()
				}
			}
		}
		before := buildFrictionPeriod(beforeReps, fixTurns, beforeStart, info.landedAt, recordedSince)
		after := buildFrictionPeriod(afterReps, fixTurns, info.landedAt, now, recordedSince)
		out = append(out, InsightsFrictionFix{
			BoardID: info.boardID, Board: info.board, Ticket: info.slug, Title: info.title,
			LandedAt: info.landedAt, Status: frictionFixStatus(before, after, frictionFixMinWorkerHours),
			Before: before, After: after,
		})
	}
	slices.SortFunc(out, func(a, b InsightsFrictionFix) int {
		return cmp.Or(b.LandedAt.Compare(a.LandedAt), cmp.Compare(a.Board, b.Board), cmp.Compare(a.Ticket, b.Ticket))
	})
	return out, nil
}

func anyReportInWindow(reps []db.FrictionReport, since, now time.Time) bool {
	for _, r := range reps {
		if inWindow(r.CreatedAt, since, now) {
			return true
		}
	}
	return false
}

func reportsIn(reports []db.FrictionReport, since, until time.Time) []db.FrictionReport {
	var out []db.FrictionReport
	for _, r := range reports {
		if inWindow(r.CreatedAt, since, until) {
			out = append(out, r)
		}
	}
	return out
}
