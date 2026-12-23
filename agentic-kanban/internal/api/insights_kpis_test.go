package api

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

var (
	kpiNow  = time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)
	kpiWeek = kpiWindow{
		trendSince: kpiNow.AddDate(0, 0, -14).Truncate(24 * time.Hour), previousSince: kpiNow.AddDate(0, 0, -14),
		since: kpiNow.AddDate(0, 0, -7), until: kpiNow, recordsSince: kpiNow.AddDate(0, 0, -30),
	}
)

func TestJudgeKPI(t *testing.T) {
	base := kpiComparison{
		lowerIsBetter: true, needs: "tickets", threshold: 0.1,
		previousSince: kpiWeek.previousSince, recordsSince: kpiWeek.recordsSince,
		sample: 20, previousSample: 20, change: new(-0.3), noChange: "No sizes.",
	}
	for _, tc := range []struct {
		name               string
		edit               func(*kpiComparison)
		verdict, direction string
		reason             string
	}{
		{"down is good", func(*kpiComparison) {}, verdictBetter, "down", ""},
		{"up is bad when down is good", func(c *kpiComparison) { c.change = new(0.3) }, verdictWorse, "up", ""},
		{"up is good", func(c *kpiComparison) { c.lowerIsBetter, c.change = false, new(0.3) }, verdictBetter, "up", ""},
		{"down is bad when up is good", func(c *kpiComparison) { c.lowerIsBetter = false }, verdictWorse, "down", ""},
		{"small change", func(c *kpiComparison) { c.change = new(-0.09) }, verdictSteady, "flat", ""},
		{"change at the threshold", func(c *kpiComparison) { c.change = new(0.6 - 0.7) }, verdictBetter, "down", ""},
		{"too few now", func(c *kpiComparison) { c.sample = 9.9 }, verdictEarly, "", "9 of the 10 tickets needed."},
		{"too few before", func(c *kpiComparison) { c.previousSample = 4 }, verdictEarly, "", "The earlier period has 4 of the 10 tickets needed."},
		{"no records", func(c *kpiComparison) { c.recordsSince = time.Time{} }, verdictEarly, "", "There is no full earlier period to compare with yet."},
		{"earlier window half recorded", func(c *kpiComparison) { c.recordsSince = c.previousSince.Add(time.Hour) }, verdictEarly, "", "There is no full earlier period to compare with yet."},
		{"counting changed in the earlier window", func(c *kpiComparison) {
			c.countedSince, c.counted = c.previousSince.Add(time.Hour), "Reviews count"
		}, verdictEarly, "", "Reviews count only since 1 Jan, so the two periods weren't counted the same way."},
		{"counting changed in this window", func(c *kpiComparison) {
			c.countedSince, c.counted = kpiNow.Add(-time.Hour), "Reviews count"
		}, verdictEarly, "", "Reviews count only since 15 Jan, so the two periods weren't counted the same way."},
		{"counting changed long ago", func(c *kpiComparison) { c.countedSince = c.previousSince }, verdictBetter, "down", ""},
		{"uneven coverage", func(c *kpiComparison) { c.unevenCoverage = "Uneven." }, verdictEarly, "", "Uneven."},
		{"nothing alike to compare", func(c *kpiComparison) { c.change = nil }, verdictEarly, "", "No sizes."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.edit(&c)
			if got, want := judgeKPI(c), (kpiJudgement{tc.verdict, tc.direction, tc.reason}); got != want {
				t.Errorf("judgeKPI = %+v, want %+v", got, want)
			}
		})
	}
}

// ofSize is n tickets of a size worth v each, done a day before until.
func ofSize(n int, size string, v float64, until time.Time) []kpiSample {
	return slices.Repeat([]kpiSample{{at: until.AddDate(0, 0, -1), size: size, model: "m", value: v}}, n)
}

func TestSameSizeChange(t *testing.T) {
	// Each size got 20% slower, but there are many more small ones now.
	previous := slices.Concat(ofSize(5, "S", 10, kpiWeek.since), ofSize(20, "L", 100, kpiWeek.since))
	current := slices.Concat(ofSize(20, "S", 12, kpiNow), ofSize(5, "L", 120, kpiNow))
	got := sameSizeChange(current, previous, kpiMedian, true)
	if got == nil || math.Abs(*got-0.2) > 1e-9 {
		t.Fatalf("change = %v, want 0.2", got)
	}

	card := ticketKPI(InsightsKPI{Kind: kpiSeconds}, kpiComparison{lowerIsBetter: true, needs: "tickets", threshold: 0.1},
		slices.Concat(previous, current), kpiWeek)
	if card.Verdict != verdictWorse || card.Direction != "up" || *card.Value != 12 || *card.Previous != 100 {
		t.Errorf("card = %+v, want worse and up although the median fell from 100 to 12", card)
	}
	if !strings.Contains(card.Reason, "moved the other way") {
		t.Errorf("reason %q doesn't explain why the number fell", card.Reason)
	}

	for name, tc := range map[string]struct {
		current, previous []kpiSample
		reason            string
	}{
		"earlier unsized": {ofSize(20, "S", 1, kpiNow), ofSize(20, timeUnsized, 1, kpiWeek.since), "Too few earlier tickets have a size, so the two periods can't be compared fairly."},
		"now unsized":     {ofSize(20, "", 1, kpiNow), ofSize(20, "S", 1, kpiWeek.since), "Too few of this period's tickets have a size, so the two periods can't be compared fairly."},
		"never sized":     {ofSize(20, "", 1, kpiNow), ofSize(20, "", 1, kpiWeek.since), "Too few tickets have a size, so the two periods can't be compared fairly."},
		"other sizes":     {ofSize(20, "S", 1, kpiNow), ofSize(20, "L", 1, kpiWeek.since), "The two periods have too few tickets of the same size to compare."},
	} {
		if got := sameSizeChange(tc.current, tc.previous, kpiMedian, true); got != nil {
			t.Errorf("%s: change = %v, want none", name, *got)
		}
		if got := noSizesReason(tc.current, tc.previous); got != tc.reason {
			t.Errorf("%s: reason = %q, want %q", name, got, tc.reason)
		}
	}
}

func TestTicketKPIRate(t *testing.T) {
	rate := func(hits, n, prevHits, prevN int) InsightsKPI {
		return ticketKPI(InsightsKPI{Kind: kpiRate}, kpiComparison{needs: "tickets", threshold: 0.1}, slices.Concat(
			ofSize(hits, "S", 1, kpiNow), ofSize(n-hits, "S", 0, kpiNow),
			ofSize(prevHits, "S", 1, kpiWeek.since), ofSize(prevN-prevHits, "S", 0, kpiWeek.since)), kpiWeek)
	}
	if got := rate(6, 10, 7, 10); got.Verdict != verdictSteady {
		t.Errorf("one ticket of ten turned the rate: %s", got.Verdict)
	}
	if got := rate(5, 10, 7, 10); got.Verdict != verdictWorse || *got.Hits != 5 {
		t.Errorf("two tickets of ten: %s with %d hits, want worse with 5", got.Verdict, *got.Hits)
	}
	if got := rate(80, 100, 70, 100); got.Verdict != verdictBetter || !strings.HasPrefix(got.Reason, "Same sizes compared.") {
		t.Errorf("70%% to 80%%: %s, %q", got.Verdict, got.Reason)
	}
	if got := rate(80, 100, 70, 100); len(got.Points) != 9 {
		t.Errorf("points = %+v, want 7 Jan to today", got.Points)
	}
}

// A new target changes only whether it is met, never the verdict.
func TestKPITargetLeavesTheVerdict(t *testing.T) {
	samples := slices.Concat(ofSize(20, "S", 50, kpiNow), ofSize(20, "S", 100, kpiWeek.since))
	for _, tc := range []struct {
		target float64
		met    bool
	}{{60, true}, {50, true}, {40, false}} {
		card := ticketKPI(InsightsKPI{Kind: kpiSeconds, Target: &tc.target},
			kpiComparison{lowerIsBetter: true, needs: "tickets", threshold: 0.1}, samples, kpiWeek)
		if card.TargetMet == nil || *card.TargetMet != tc.met || card.Verdict != verdictBetter {
			t.Errorf("target %v: met %v, verdict %s; want %v and better", tc.target, card.TargetMet, card.Verdict, tc.met)
		}
	}
	card := ticketKPI(InsightsKPI{Kind: kpiSeconds, Target: new(60.0)},
		kpiComparison{lowerIsBetter: true, needs: "tickets", threshold: 0.1}, ofSize(3, "S", 50, kpiNow), kpiWeek)
	if card.TargetMet != nil {
		t.Error("three tickets were enough to judge a target")
	}
}

func TestModelsChanged(t *testing.T) {
	mix := func(a, b int) []kpiSample {
		return slices.Concat(slices.Repeat([]kpiSample{{model: "a"}}, a), slices.Repeat([]kpiSample{{model: "b"}}, b))
	}
	if modelsChanged(mix(7, 3), mix(8, 2)) {
		t.Error("a tenth of the tickets changed model")
	}
	if !modelsChanged(mix(2, 8), mix(8, 2)) {
		t.Error("most tickets changed model")
	}
}

func frictionResponse(recorded time.Time) *InsightsResponse {
	resp := &InsightsResponse{}
	resp.Time.RecordedSince = []InsightsRecordedSince{{Harness: "claude", Since: recorded}}
	return resp
}

func TestFrictionKPI(t *testing.T) {
	turn := func(until time.Time, hours int) db.WorkerTurn {
		end := until.Add(-time.Hour)
		from, to := end.Add(-time.Duration(hours)*time.Hour).Unix(), end.Unix()
		return db.WorkerTurn{StartedAt: &from, EndedAt: &to, Status: "completed"}
	}
	report := func(until time.Time, category string, minutes int) db.FrictionReport {
		return db.FrictionReport{CreatedAt: until.Add(-2 * time.Hour), Category: category, Minutes: minutes}
	}
	r := kpiRecords{
		turns:   []db.WorkerTurn{turn(kpiNow, 20), turn(kpiWeek.since, 20)},
		reports: []db.FrictionReport{report(kpiNow, "tooling", 100), report(kpiNow, "spec", 20), report(kpiWeek.since, "tooling", 80)},
	}
	card := frictionKPI(frictionResponse(kpiWeek.previousSince), r, kpiWeek)
	if card.Verdict != verdictWorse || *card.Value != 6 || *card.Previous != 4 || card.Reason != "Most of it: tools." {
		t.Errorf("card = %+v, want worse, 6 minutes an hour up from 4", card)
	}

	// Hours recorded for only part of the earlier period.
	card = frictionKPI(frictionResponse(kpiWeek.previousSince.Add(time.Hour)), r, kpiWeek)
	if card.Verdict != verdictEarly || card.Kind != kpiMinutesPerHour || !strings.HasPrefix(card.Reason, "Work hours are recorded only since 1 Jan") {
		t.Errorf("card = %+v, want too early", card)
	}

	// Hours recorded for only part of this one: just the sum is known.
	r.targets = map[string]float64{kpiFriction: 5}
	card = frictionKPI(frictionResponse(kpiNow.Add(-24*time.Hour)), r, kpiWeek)
	if card.Verdict != verdictEarly || card.Kind != kpiMinutes || *card.Value != 120 || card.TargetMet != nil {
		t.Errorf("card = %+v, want 120 minutes with no verdict", card)
	}
}

func TestKPIHeadline(t *testing.T) {
	kpis := func(done, prev int, compared bool, verdicts ...string) InsightsKPIs {
		k := InsightsKPIs{Period: InsightsKPIPeriod{DoneTickets: done, PreviousDone: prev, Compared: compared}}
		if !compared {
			k.Period.RecordsSince, k.Period.ReadyAt = &kpiWeek.since, &kpiNow
		}
		for i, id := range []string{kpiCost, kpiSpeed, kpiFirstPass, kpiFollowUp, kpiFriction} {
			c := InsightsKPI{ID: id, Verdict: verdictEarly}
			if i < len(verdicts) {
				c.Verdict = verdicts[i]
			}
			if id == kpiFirstPass {
				c.Value, c.Previous, c.Sample, c.Direction = new(0.6), new(0.82), float64(done), "down"
			}
			k.Cards = append(k.Cards, c)
		}
		return k
	}
	const b, w, s, e = verdictBetter, verdictWorse, verdictSteady, verdictEarly
	for _, tc := range []struct {
		name     string
		k        InsightsKPIs
		way      []string
		headline string
		lines    []string
		note     string
	}{
		{"mixed", kpis(40, 30, true, b, b, w, s, s), nil,
			"Mixed: cheaper and faster, but fewer tickets right the first time.",
			[]string{"40 done, up from 30. 60% right the first time, down from 82%."}, ""},
		{"all better", kpis(30, 30, true, b, b, s, b, b), nil,
			"Better: cheaper, faster, fewer later fixes and less time lost to tools.",
			[]string{"30 done, as many as before. 60% right the first time."}, ""},
		{"worse with gaps", kpis(20, 30, true, e, w, e, s, w), []string{"waiting for review"},
			"Worse: slower and more time lost to tools.",
			[]string{"20 done, down from 30. 60% right the first time.", "In the way: waiting for review.", "Too early to tell: cost and right the first time."}, ""},
		{"steady", kpis(30, 30, true, s, s, s, s, s), nil, "Steady: nothing moved much.",
			[]string{"30 done, as many as before. 60% right the first time."}, ""},
		{"counting changed, more done", kpis(169, 126, true), nil,
			"More tickets done, but it is too early to tell if the work got better.",
			[]string{"169 done, up from 126. 60% right the first time."}, ""},
		{"fewer done", kpis(20, 40, true), nil,
			"Fewer tickets done, and it is too early to tell if the work got better.",
			[]string{"20 done, down from 40. 60% right the first time."}, ""},
		{"no earlier period", kpis(40, 12, false), nil,
			"Too early to tell if the work is getting better.",
			[]string{"40 done. 60% right the first time."},
			"Records start on 8 Jan, so there is no full earlier period yet. The comparison is ready on 15 Jan."},
		{"few tickets", kpis(3, 0, true), nil,
			"Too early to tell: only 3 tickets done so far.",
			[]string{"3 done.", "Better or worse shows up here after 10 done tickets in each of two periods."}, ""},
		{"none", kpis(0, 0, true), nil,
			"Too early to tell: no tickets done in this period.",
			[]string{"Better or worse shows up here after 10 done tickets in each of two periods."}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.k.describe(tc.way)
			if tc.k.Headline != tc.headline || !slices.Equal(tc.k.Lines, tc.lines) || tc.k.Note != tc.note {
				t.Errorf("got  %q\n     %q\n     %q\nwant %q\n     %q\n     %q", tc.k.Headline, tc.k.Lines, tc.k.Note, tc.headline, tc.lines, tc.note)
			}
		})
	}
}
