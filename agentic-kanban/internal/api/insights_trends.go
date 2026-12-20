package api

import (
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

// insightsWeeklyBucketHours is the longest window still charted per day;
// longer windows (up to maxInsightsHours) are bucketed per week.
const insightsWeeklyBucketHours = 31 * 24

// InsightsTrendBucket is one day or week of GET /api/insights trends. Start
// is the bucket's first UTC day; Days is how many UTC days of the window it
// covers (the last weekly bucket can be short). Landed-ticket counts use the
// efficiency cohort's rules: a ticket counts in the bucket of its latest
// landing note.
type InsightsTrendBucket struct {
	Start                string   `json:"start"`
	Days                 int      `json:"days"`
	LandedTickets        int      `json:"landed_tickets"`
	FirstPassLGTMTickets int      `json:"first_pass_lgtm_tickets"`
	ChangesNeededTickets int      `json:"changes_needed_tickets"`
	DoneTickets          int      `json:"done_tickets"`
	LandedCommits        int      `json:"landed_commits"`
	WorkerSeconds        int64    `json:"worker_seconds"`
	CycleTickets         int      `json:"cycle_tickets"`
	MedianCycleSeconds   *float64 `json:"median_cycle_seconds,omitempty"`
}

// InsightsTrendTotals sums the landed-ticket trend metrics over one window.
// Cycle time is Doing → Done for each landed ticket: from its first entry
// into Doing (since any earlier Done) up to the Done move that followed its
// landing.
type InsightsTrendTotals struct {
	LandedTickets        int      `json:"landed_tickets"`
	FirstPassLGTMTickets int      `json:"first_pass_lgtm_tickets"`
	ChangesNeededTickets int      `json:"changes_needed_tickets"`
	CycleTickets         int      `json:"cycle_tickets"`
	MedianCycleSeconds   *float64 `json:"median_cycle_seconds,omitempty"`
}

// InsightsTrends is the trends section of GET /api/insights: the window's
// main metrics as a per-day (windows up to 31 days) or per-week series, and
// the landed-ticket totals for this window and the equal-length one before it.
type InsightsTrends struct {
	Bucket   string                `json:"bucket"`
	Buckets  []InsightsTrendBucket `json:"buckets"`
	Current  InsightsTrendTotals   `json:"current"`
	Previous InsightsTrendTotals   `json:"previous"`
}

// trendTicket is what one landed ticket contributes to the trends.
type trendTicket struct {
	landedAt      time.Time
	firstPassLGTM bool
	changesNeeded bool
	cycle         time.Duration
	hasCycle      bool
}

// aggregateTrends fills resp.Trends from the board files already loaded for
// the report and the per-day series aggregateThroughput and aggregateWorkforce
// computed, so it reads nothing new: one pass over the tickets in memory, never
// a rescan per bucket. See REGRESSIONS.md: "Insights polling must not rescan
// the board".
func aggregateTrends(resp *InsightsResponse, files []insightsFileBoard, hours int, since, now time.Time) {
	step := 1
	resp.Trends.Bucket = "day"
	if hours > insightsWeeklyBucketHours {
		step = 7
		resp.Trends.Bucket = "week"
	}
	first := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.UTC)
	last := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	days := int(last.Sub(first).Hours()/24) + 1
	buckets := make([]InsightsTrendBucket, 0, (days+step-1)/step)
	for d := 0; d < days; d += step {
		buckets = append(buckets, InsightsTrendBucket{
			Start: first.AddDate(0, 0, d).Format("2006-01-02"),
			Days:  min(step, days-d),
		})
	}
	bucketOf := func(t time.Time) int {
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		i := int(day.Sub(first).Hours()/24) / step
		return min(max(i, 0), len(buckets)-1)
	}
	for day, n := range resp.Throughput.DoneTicketsPerDay {
		if t, err := time.Parse("2006-01-02", day); err == nil {
			buckets[bucketOf(t)].DoneTickets += n
		}
	}
	for day, n := range resp.Throughput.LandedCommitsPerDay {
		if t, err := time.Parse("2006-01-02", day); err == nil {
			buckets[bucketOf(t)].LandedCommits += n
		}
	}
	for day, secs := range resp.Workforce.WorkerSecondsPerDay {
		if t, err := time.Parse("2006-01-02", day); err == nil {
			buckets[bucketOf(t)].WorkerSeconds += secs
		}
	}

	prevSince := since.Add(-time.Duration(hours) * time.Hour)
	cycles := make([][]time.Duration, len(buckets))
	var current, previous []time.Duration
	for _, fb := range files {
		for _, t := range fb.tickets {
			if tt, ok := landedTrendTicket(t, since, now); ok {
				i := bucketOf(tt.landedAt)
				addTrendTicket(&buckets[i].LandedTickets, &buckets[i].FirstPassLGTMTickets, &buckets[i].ChangesNeededTickets, tt)
				addTrendTicket(&resp.Trends.Current.LandedTickets, &resp.Trends.Current.FirstPassLGTMTickets, &resp.Trends.Current.ChangesNeededTickets, tt)
				if tt.hasCycle {
					cycles[i] = append(cycles[i], tt.cycle)
					current = append(current, tt.cycle)
				}
			}
			if tt, ok := landedTrendTicket(t, prevSince, since); ok {
				p := &resp.Trends.Previous
				addTrendTicket(&p.LandedTickets, &p.FirstPassLGTMTickets, &p.ChangesNeededTickets, tt)
				if tt.hasCycle {
					previous = append(previous, tt.cycle)
				}
			}
		}
	}
	for i := range buckets {
		buckets[i].CycleTickets, buckets[i].MedianCycleSeconds = medianSeconds(cycles[i])
	}
	resp.Trends.Current.CycleTickets, resp.Trends.Current.MedianCycleSeconds = medianSeconds(current)
	resp.Trends.Previous.CycleTickets, resp.Trends.Previous.MedianCycleSeconds = medianSeconds(previous)
	resp.Trends.Buckets = buckets
}

func addTrendTicket(landed, firstPass, changes *int, tt trendTicket) {
	*landed++
	if tt.firstPassLGTM {
		*firstPass++
	}
	if tt.changesNeeded {
		*changes++
	}
}

func medianSeconds(ds []time.Duration) (int, *float64) {
	if len(ds) == 0 {
		return 0, nil
	}
	v := medianDuration(ds).Seconds()
	return len(ds), &v
}

// landedTrendTicket reports a ticket whose latest landing note at or before
// until falls in [since, until], with the review outcome and cycle time the
// efficiency cohort would give it (efficiencyCohort, fillEfficiencyLatencies).
// It scans notes and history in place rather than sorting copies of them.
func landedTrendTicket(t board.Ticket, since, until time.Time) (trendTicket, bool) {
	landedAt, ok := latestLandingTime(t.Notes, until)
	if !ok || landedAt.Before(since) {
		return trendTicket{}, false
	}
	tt := trendTicket{landedAt: landedAt}

	// The first completed review round (LGTM or CHANGES NEEDED, not a timeout
	// or error) decides first-pass LGTM; any CHANGES NEEDED marks rework.
	var firstAt time.Time
	firstOutcome := ""
	for _, n := range t.Notes {
		if n.At.After(landedAt) {
			continue
		}
		ar, ok := parseAutoReviewNote(n.Text)
		if !ok || ar.timeout || (ar.outcome != "LGTM" && ar.outcome != "CHANGES NEEDED") {
			continue
		}
		if ar.outcome == "CHANGES NEEDED" {
			tt.changesNeeded = true
		}
		if firstOutcome == "" || n.At.Before(firstAt) {
			firstAt, firstOutcome = n.At, ar.outcome
		}
	}
	tt.firstPassLGTM = firstOutcome == "LGTM"

	// Landing records its note just before the Done move, so the landing's
	// Done is the first one at or after the note.
	var doneAt time.Time
	for _, ev := range t.History {
		if ev.Kind == board.EventMoved && strings.EqualFold(ev.To, "Done") && !ev.At.Before(landedAt) &&
			(doneAt.IsZero() || ev.At.Before(doneAt)) {
			doneAt = ev.At
		}
	}
	if doneAt.IsZero() {
		return tt, true
	}
	// The cycle starts at the first entry into Doing since any earlier Done
	// (a reopened ticket starts a new cycle).
	var prevDone time.Time
	for _, ev := range t.History {
		if ev.Kind == board.EventMoved && strings.EqualFold(ev.To, "Done") && ev.At.Before(doneAt) && ev.At.After(prevDone) {
			prevDone = ev.At
		}
	}
	var doingAt time.Time
	for _, ev := range t.History {
		if (ev.Kind == board.EventMoved || ev.Kind == board.EventCreated) && strings.EqualFold(ev.To, "Doing") &&
			!ev.At.After(doneAt) && ev.At.After(prevDone) && (doingAt.IsZero() || ev.At.Before(doingAt)) {
			doingAt = ev.At
		}
	}
	if !doingAt.IsZero() {
		tt.cycle, tt.hasCycle = doneAt.Sub(doingAt), true
	}
	return tt, true
}
