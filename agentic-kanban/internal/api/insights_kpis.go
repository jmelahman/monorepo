package api

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// The five KPIs, in the order they are shown.
const (
	kpiCost      = "cost"
	kpiSpeed     = "speed"
	kpiFirstPass = "first_pass"
	kpiFollowUp  = "follow_up"
	kpiFriction  = "friction"
)

// What a KPI's value counts.
const (
	kpiUSD            = "usd"
	kpiSeconds        = "seconds"
	kpiRate           = "rate" // 0 to 1
	kpiMinutesPerHour = "minutes_per_hour"
	kpiMinutes        = "minutes"
)

// How a KPI moved. Early is never a guess: Reason says what is missing.
const (
	verdictBetter = "better"
	verdictWorse  = "worse"
	verdictSteady = "steady"
	verdictEarly  = "too_early"
)

const (
	// kpiMinSample is how many tickets, or work hours, each period needs.
	kpiMinSample = 10
	// kpiMinSizeTickets is how many tickets of a size each period needs for
	// that size to be compared.
	kpiMinSizeTickets = 3
	// kpiMinPointTickets is how few tickets a point of the trend may stand on.
	kpiMinPointTickets = 3
	// kpiCoverageShift is how far the known share may move between the periods
	// before the figures no longer count the same thing.
	kpiCoverageShift = 0.2
	// kpiMixShift is the share of tickets that must have changed model for the
	// card to say so.
	kpiMixShift = 0.3
)

// InsightsKPIs is the kpis section of GET /api/insights: the five numbers the
// board is steered by, each judged against the period before, and what they
// come to in words. Clients draw it and decide nothing.
type InsightsKPIs struct {
	Headline string   `json:"headline"`
	Lines    []string `json:"lines"`
	// Note says why there is no full earlier period, empty when there is one.
	Note   string            `json:"note"`
	Period InsightsKPIPeriod `json:"period"`
	Cards  []InsightsKPI     `json:"cards"`
}

// InsightsKPIPeriod is what the KPIs compare. Compared is false while the
// records don't reach back over the whole earlier period; ReadyAt is then when
// they will.
type InsightsKPIPeriod struct {
	Since             time.Time  `json:"since"`
	Until             time.Time  `json:"until"`
	PreviousSince     time.Time  `json:"previous_since"`
	Compared          bool       `json:"compared"`
	RecordsSince      *time.Time `json:"records_since"`
	ReadyAt           *time.Time `json:"ready_at"`
	DoneTickets       int        `json:"done_tickets"`
	PreviousDone      int        `json:"previous_done_tickets"`
	MinimumPerPeriod  int        `json:"minimum_per_period"`
	MinimumPointCount int        `json:"minimum_per_point"`
}

// InsightsKPI is one number. Value and Previous are as measured. Change
// compares only like with like: the same ticket sizes. It is a fraction of the
// earlier value, or for a rate the difference; null when Verdict is too_early.
type InsightsKPI struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Kind          string   `json:"kind"`
	Unit          string   `json:"unit"`
	LowerIsBetter bool     `json:"lower_is_better"`
	Value         *float64 `json:"value"`
	Previous      *float64 `json:"previous"`
	Target        *float64 `json:"target"`
	// TargetMet is null without a target, a value or enough of a sample.
	TargetMet *bool    `json:"target_met"`
	Verdict   string   `json:"verdict"`
	Direction string   `json:"direction"` // up, down or flat; empty when too early
	Change    *float64 `json:"change"`
	Reason    string   `json:"reason"`
	// ReadyAt is when a full earlier period, counted the same way, exists.
	ReadyAt *time.Time `json:"ready_at"`
	// Sample is the tickets the value stands on, or the work hours. Hits is how
	// many of them a rate counts.
	Sample         float64             `json:"sample"`
	PreviousSample float64             `json:"previous_sample"`
	SampleNeeded   int                 `json:"sample_needed"`
	Hits           *int                `json:"hits"`
	Coverage       InsightsKPICoverage `json:"coverage"`
	// Points is the trend. A day, or week, with too little to go on has a null
	// value.
	Points []InsightsKPIPoint `json:"points"`
}

// InsightsKPICoverage is how much of the period the value rests on: Known of
// Total. Note says what is missing, empty when nothing is.
type InsightsKPICoverage struct {
	Known         int    `json:"known"`
	Total         int    `json:"total"`
	PreviousKnown int    `json:"previous_known"`
	PreviousTotal int    `json:"previous_total"`
	Note          string `json:"note"`
}

type InsightsKPIPoint struct {
	Start  time.Time `json:"start"`
	Value  *float64  `json:"value"`
	Sample float64   `json:"sample"`
}

// kpiSample is one ticket's part in a KPI.
type kpiSample struct {
	at          time.Time
	size, model string
	value       float64
}

// kpiComparison is all that decides one KPI's verdict.
type kpiComparison struct {
	lowerIsBetter bool
	needs         string // what the sample counts: "tickets"
	// threshold is the least change that counts as one, as InsightsKPI.Change.
	threshold float64

	previousSince, recordsSince time.Time // no record is zero
	// countedSince is when the present way of counting began, zero when it
	// always was so; counted says what began then.
	countedSince time.Time
	counted      string

	sample, previousSample float64
	// unevenCoverage is why the two periods' known shares can't be compared,
	// empty when they can.
	unevenCoverage string
	// noChange is why change is nil though both samples are big enough.
	noChange string
	change   *float64
}

// kpiJudgement is a verdict with its reason. The reason of a real verdict is
// left to the caller, who knows what was compared.
type kpiJudgement struct {
	verdict, direction, reason string
}

// judgeKPI decides whether a KPI got better or worse. It says neither unless
// both periods are fully recorded, counted the same way and big enough: a
// change in what is counted looks just like a change in the work.
func judgeKPI(c kpiComparison) kpiJudgement {
	early := func(format string, args ...any) kpiJudgement {
		return kpiJudgement{verdict: verdictEarly, reason: fmt.Sprintf(format, args...)}
	}
	switch {
	case c.sample < kpiMinSample:
		return early("%d of the %d %s needed.", int(c.sample), kpiMinSample, c.needs)
	case c.recordsSince.IsZero() || c.recordsSince.After(c.previousSince):
		return early("There is no full earlier period to compare with yet.")
	case c.countedSince.After(c.previousSince):
		return early("%s only since %s, so the two periods weren't counted the same way.", c.counted, kpiDay(c.countedSince))
	case c.previousSample < kpiMinSample:
		return early("The earlier period has %d of the %d %s needed.", int(c.previousSample), kpiMinSample, c.needs)
	case c.unevenCoverage != "":
		return early("%s", c.unevenCoverage)
	case c.change == nil:
		return early("%s", c.noChange)
	}
	j := kpiJudgement{verdict: verdictSteady, direction: "flat"}
	// The slack is for rates that land on the threshold: 0.7 - 0.6 is a hair
	// under 0.1.
	if math.Abs(*c.change) < c.threshold-1e-9 {
		return j
	}
	j.verdict, j.direction = verdictWorse, "up"
	if *c.change < 0 {
		j.direction = "down"
	}
	if (*c.change < 0) == c.lowerIsBetter {
		j.verdict = verdictBetter
	}
	return j
}

func kpiDay(t time.Time) string { return t.UTC().Format("2 Jan") }

// kpiTrendSince is where the KPIs' records begin: the earlier period, and at
// least a week so a short period still has a trend. It is a day's start.
func kpiTrendSince(prevSince, now time.Time) time.Time {
	from := prevSince
	if w := now.AddDate(0, 0, -6); w.Before(from) {
		from = w
	}
	return from.UTC().Truncate(24 * time.Hour)
}

// kpiBuckets are the starts of the trend's days, or weeks past a month.
func kpiBuckets(from, until time.Time) (starts []time.Time, step time.Duration) {
	step = 24 * time.Hour
	if until.Sub(from) > 32*step {
		step = week
	}
	for at := from; !at.After(until); at = at.Add(step) {
		starts = append(starts, at)
	}
	return starts, step
}

// trimPoints drops the points before the first with a value.
func trimPoints(points []InsightsKPIPoint) []InsightsKPIPoint {
	i := slices.IndexFunc(points, func(p InsightsKPIPoint) bool { return p.Value != nil })
	if i < 0 {
		return []InsightsKPIPoint{}
	}
	return points[i:]
}

func samplesIn(samples []kpiSample, since, until time.Time) []kpiSample {
	var out []kpiSample
	for _, s := range samples {
		if inWindow(s.at, since, until) {
			out = append(out, s)
		}
	}
	return out
}

func kpiMedian(samples []kpiSample) *float64 {
	v := make([]float64, 0, len(samples))
	for _, s := range samples {
		v = append(v, s.value)
	}
	return median(v)
}

func kpiMean(samples []kpiSample) *float64 {
	if len(samples) == 0 {
		return nil
	}
	sum := 0.0
	for _, s := range samples {
		sum += s.value
	}
	sum /= float64(len(samples))
	return &sum
}

// sameSizeChange compares each ticket size with itself and averages the
// changes by how many tickets of the size there are now, so that a period of
// small tickets doesn't read as a faster or cheaper one. It is nil when too few
// tickets have a size that both periods hold.
func sameSizeChange(current, previous []kpiSample, stat func([]kpiSample) *float64, relative bool) *float64 {
	bySize := func(samples []kpiSample) map[string][]kpiSample {
		out := map[string][]kpiSample{}
		for _, s := range samples {
			if s.size != "" && s.size != timeUnsized {
				out[s.size] = append(out[s.size], s)
			}
		}
		return out
	}
	now, before := bySize(current), bySize(previous)
	var tickets, earlier int
	var sum float64
	for size, cur := range now {
		prev := before[size]
		if len(cur) < kpiMinSizeTickets || len(prev) < kpiMinSizeTickets {
			continue
		}
		a, b := *stat(cur), *stat(prev)
		change := a - b
		if relative {
			if a <= 0 || b <= 0 {
				continue
			}
			change = math.Log(a / b)
		}
		tickets += len(cur)
		earlier += len(prev)
		sum += change * float64(len(cur))
	}
	if tickets < kpiMinSample || earlier < kpiMinSample {
		return nil
	}
	sum /= float64(tickets)
	if relative {
		sum = math.Expm1(sum)
	}
	return &sum
}

// noSizesReason says why sameSizeChange had nothing to compare.
func noSizesReason(current, previous []kpiSample) string {
	sized := func(samples []kpiSample) (n int) {
		for _, s := range samples {
			if s.size != "" && s.size != timeUnsized {
				n++
			}
		}
		return n
	}
	now, before := sized(current), sized(previous)
	switch {
	case now < kpiMinSample && before < kpiMinSample:
		return "Too few tickets have a size, so the two periods can't be compared fairly."
	case before < kpiMinSample:
		return "Too few earlier tickets have a size, so the two periods can't be compared fairly."
	case now < kpiMinSample:
		return "Too few of this period's tickets have a size, so the two periods can't be compared fairly."
	}
	return "The two periods have too few tickets of the same size to compare."
}

// modelsChanged is whether different models did the work: more than kpiMixShift
// of the tickets would have to change model to make the periods alike.
func modelsChanged(current, previous []kpiSample) bool {
	if len(current) == 0 || len(previous) == 0 {
		return false
	}
	share := map[string]float64{}
	for _, s := range current {
		share[s.model] += 1 / float64(len(current))
	}
	for _, s := range previous {
		share[s.model] -= 1 / float64(len(previous))
	}
	moved := 0.0
	for _, d := range share {
		moved += math.Abs(d) / 2
	}
	return moved > kpiMixShift
}

// kpiWindow is the period a report judges and the records behind it.
type kpiWindow struct {
	trendSince, previousSince, since, until time.Time
	recordsSince                            time.Time
}

// back is the window d earlier, for a KPI that is known only after a while.
func (w kpiWindow) back(d time.Duration) kpiWindow {
	w.trendSince, w.previousSince = w.trendSince.Add(-d), w.previousSince.Add(-d)
	w.since, w.until = w.since.Add(-d), w.until.Add(-d)
	return w
}

func (w kpiWindow) length() time.Duration { return w.since.Sub(w.previousSince) }

// readyAt is when two whole periods will lie after from.
func (w kpiWindow) readyAt(from time.Time) *time.Time {
	if from.IsZero() || !from.After(w.previousSince) {
		return nil
	}
	at := from.Add(2 * w.length()).UTC()
	return &at
}

// uneven says whether the known share of the two periods is too different.
func (c InsightsKPICoverage) uneven() bool {
	if c.Total == 0 || c.PreviousTotal == 0 {
		return false
	}
	now, before := float64(c.Known)/float64(c.Total), float64(c.PreviousKnown)/float64(c.PreviousTotal)
	return math.Abs(now-before) > kpiCoverageShift
}

// ticketKPI judges a KPI that is the median or the rate of some tickets.
// card holds what the caller knows: its texts, coverage and target.
func ticketKPI(card InsightsKPI, c kpiComparison, samples []kpiSample, w kpiWindow) InsightsKPI {
	stat, relative := kpiMedian, true
	if card.Kind == kpiRate {
		stat, relative = kpiMean, false
	}
	current := samplesIn(samples, w.since, w.until)
	previous := samplesIn(samples, w.previousSince, w.since.Add(-time.Nanosecond))
	card.Value, card.Previous = stat(current), stat(previous)
	card.Sample, card.PreviousSample = float64(len(current)), float64(len(previous))
	if card.Kind == kpiRate {
		hits := 0
		for _, s := range current {
			hits += int(s.value)
		}
		card.Hits = &hits
	}
	c.sample, c.previousSample = card.Sample, card.PreviousSample
	c.previousSince, c.recordsSince = w.previousSince, w.recordsSince
	c.change = sameSizeChange(current, previous, stat, relative)
	c.noChange = noSizesReason(current, previous)
	if !relative && len(current) > 0 && len(previous) > 0 {
		// One ticket must not turn a rate.
		c.threshold = max(c.threshold, 2/float64(min(len(current), len(previous))))
	}
	card = card.judged(c, w)
	if card.Verdict != verdictEarly {
		reasons := []string{"Same sizes compared."}
		if raw := *card.Value - *card.Previous; raw**card.Change < 0 && card.Verdict != verdictSteady {
			reasons = []string{"Same sizes compared: the number moved the other way because the mix of sizes changed."}
		}
		if modelsChanged(current, previous) {
			reasons = append(reasons, "Different models did the work.")
		}
		card.Reason = strings.TrimSpace(strings.Join(append(reasons, card.Reason), " "))
	}
	starts, step := kpiBuckets(w.trendSince, w.until)
	for _, start := range starts {
		in := samplesIn(samples, start, minTime(start.Add(step-time.Nanosecond), w.until))
		p := InsightsKPIPoint{Start: start, Sample: float64(len(in))}
		if len(in) >= kpiMinPointTickets {
			p.Value = stat(in)
		}
		card.Points = append(card.Points, p)
	}
	card.Points = trimPoints(card.Points)
	return card
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// judged fills in the verdict. A card's own Reason stays for real verdicts.
func (card InsightsKPI) judged(c kpiComparison, w kpiWindow) InsightsKPI {
	card.LowerIsBetter, card.SampleNeeded = c.lowerIsBetter, kpiMinSample
	j := judgeKPI(c)
	card.Verdict, card.Direction = j.verdict, j.direction
	if j.verdict == verdictEarly {
		card.Reason = j.reason
		from := c.recordsSince
		if c.countedSince.After(from) {
			from = c.countedSince
		}
		card.ReadyAt = w.readyAt(from)
	} else {
		card.Change = c.change
	}
	if card.Target != nil && card.Value != nil && card.Sample >= kpiMinSample {
		met := *card.Value >= *card.Target
		if c.lowerIsBetter {
			met = *card.Value <= *card.Target
		}
		card.TargetMet = &met
	}
	return card
}

// kpiRecords are the records a report already loaded, from the trend's start.
type kpiRecords struct {
	files    []insightsFileBoard
	attempts map[db.TicketKey][]db.Attempt
	sizes    map[db.TicketKey]string
	landed   []efficiencyTicket // from a follow-up window before the trend
	fixed    map[db.TicketKey]followUp
	costed   []costedTicket
	reports  []db.FrictionReport
	turns    []db.WorkerTurn
	targets  map[string]float64
}

func (r kpiRecords) target(id string) *float64 {
	if v, ok := r.targets[id]; ok {
		return &v
	}
	return nil
}

// recordsSince is the first thing any ticket's history tells.
func (r kpiRecords) recordsSince() time.Time {
	var first time.Time
	for _, fb := range r.files {
		for _, t := range fb.tickets {
			for _, ev := range t.History {
				if !ev.At.IsZero() && (first.IsZero() || ev.At.Before(first)) {
					first = ev.At
				}
			}
		}
	}
	return first.UTC()
}

// doneIn counts the tickets with a move to Done in the window, each once.
func (r kpiRecords) doneIn(since, until time.Time) int {
	n := 0
	for _, fb := range r.files {
		for _, t := range fb.tickets {
			if slices.ContainsFunc(t.History, func(ev board.Event) bool {
				return ev.Kind == board.EventMoved && strings.EqualFold(ev.To, "Done") && inWindow(ev.At, since, until)
			}) {
				n++
			}
		}
	}
	return n
}

// aggregateKPIs fills resp.KPIs. It asks for no records of its own, and reads
// the sections already in resp, so it runs last.
func aggregateKPIs(resp *InsightsResponse, r kpiRecords, trendSince time.Time) {
	since, until := resp.Window.Since, resp.Window.Until
	w := kpiWindow{
		trendSince: trendSince, previousSince: since.Add(-until.Sub(since)), since: since, until: until,
		recordsSince: r.recordsSince(),
	}
	k := InsightsKPIs{
		Period: InsightsKPIPeriod{
			Since: since, Until: until, PreviousSince: w.previousSince,
			Compared:    !w.recordsSince.IsZero() && !w.recordsSince.After(w.previousSince),
			ReadyAt:     w.readyAt(w.recordsSince),
			DoneTickets: r.doneIn(since, until), PreviousDone: r.doneIn(w.previousSince, since.Add(-time.Nanosecond)),
			MinimumPerPeriod: kpiMinSample, MinimumPointCount: kpiMinPointTickets,
		},
		Cards: []InsightsKPI{
			costKPI(resp, r, w), speedKPI(r, w), firstPassKPI(resp, r, w), followUpKPI(r, w), frictionKPI(resp, r, w),
		},
	}
	if !w.recordsSince.IsZero() {
		k.Period.RecordsSince = &w.recordsSince
	}
	k.describe(kpiInTheWay(resp))
	resp.KPIs = k
}

func costKPI(resp *InsightsResponse, r kpiRecords, w kpiWindow) InsightsKPI {
	var samples []kpiSample
	for _, c := range r.costed {
		if c.priced {
			samples = append(samples, kpiSample{at: c.doneAt, size: c.group.size, model: c.group.model, value: c.usd})
		}
	}
	cur, prev := resp.Cost.All, resp.Cost.Previous
	cov := InsightsKPICoverage{
		Known: cur.PricedTickets, Total: cur.Tickets, PreviousKnown: prev.PricedTickets, PreviousTotal: prev.Tickets,
		Note: "At list prices, which is not what you pay.",
	}
	if n := cov.Total - cov.Known; n > 0 {
		cov.Note += fmt.Sprintf(" Left out: %d of %s whose cost is not fully known.", n, count(cov.Total, "ticket"))
	}
	c := kpiComparison{lowerIsBetter: true, needs: "tickets with a known cost", threshold: 0.1}
	if cov.uneven() {
		c.unevenCoverage = fmt.Sprintf("The cost is fully known for %d%% of tickets now and %d%% before, so the two periods can't be compared fairly.",
			percent(cov.Known, cov.Total), percent(cov.PreviousKnown, cov.PreviousTotal))
	}
	return ticketKPI(InsightsKPI{
		ID: kpiCost, Title: "Getting cheaper?", Kind: kpiUSD, Unit: "per done ticket", Target: r.target(kpiCost), Coverage: cov,
	}, c, samples, w)
}

func speedKPI(r kpiRecords, w kpiWindow) InsightsKPI {
	var samples []kpiSample
	// Each window takes a ticket's first Done in it, as the time section does.
	for _, span := range [][2]time.Time{
		{w.trendSince, w.previousSince.Add(-time.Nanosecond)}, {w.previousSince, w.since.Add(-time.Nanosecond)}, {w.since, w.until},
	} {
		for _, fb := range r.files {
			for _, t := range fb.tickets {
				start, done, ok := cycleSpan(t.History, span[0], span[1])
				if !ok {
					continue
				}
				key := db.TicketKey{BoardID: fb.id, Slug: t.Slug}
				m := ticketModel(r.attempts[key], done, "")
				samples = append(samples, kpiSample{
					at: done, size: r.sizes[key], model: cmp.Or(m.Model, m.Attribution), value: float64(done.Unix() - start.Unix()),
				})
			}
		}
	}
	cov := InsightsKPICoverage{
		Known: len(samplesIn(samples, w.since, w.until)), Total: r.doneIn(w.since, w.until),
		PreviousKnown: len(samplesIn(samples, w.previousSince, w.since.Add(-time.Nanosecond))),
		PreviousTotal: r.doneIn(w.previousSince, w.since.Add(-time.Nanosecond)),
	}
	if n := cov.Total - cov.Known; n > 0 {
		cov.Note = fmt.Sprintf("Left out: %d of %s that never were in Doing.", n, count(cov.Total, "ticket"))
	}
	c := kpiComparison{lowerIsBetter: true, needs: "tickets", threshold: 0.1}
	if cov.uneven() {
		c.unevenCoverage = "Far more tickets skipped Doing in one period than in the other, so they can't be compared fairly."
	}
	return ticketKPI(InsightsKPI{
		ID: kpiSpeed, Title: "Getting faster?", Kind: kpiSeconds, Unit: "typical Doing to Done", Target: r.target(kpiSpeed), Coverage: cov,
	}, c, samples, w)
}

func (r kpiRecords) landedSample(et efficiencyTicket, hit bool) kpiSample {
	m := ticketModel(r.attempts[et.key()], et.landedAt, et.dispatchHarness)
	s := kpiSample{at: et.landedAt, size: r.sizes[et.key()], model: cmp.Or(m.Model, m.Attribution)}
	if hit {
		s.value = 1
	}
	return s
}

func firstPassKPI(resp *InsightsResponse, r kpiRecords, w kpiWindow) InsightsKPI {
	var samples []kpiSample
	cov := InsightsKPICoverage{}
	for _, et := range r.landed {
		if inWindow(et.landedAt, w.since, w.until) {
			cov.Total++
		} else if inWindow(et.landedAt, w.previousSince, w.since) {
			cov.PreviousTotal++
		}
		if et.review.reviewed() {
			samples = append(samples, r.landedSample(et, et.review.firstPass()))
		}
	}
	cov.Known = len(samplesIn(samples, w.since, w.until))
	cov.PreviousKnown = len(samplesIn(samples, w.previousSince, w.since.Add(-time.Nanosecond)))
	if n := cov.Total - cov.Known; n > 0 {
		cov.Note = fmt.Sprintf("Left out: %d of %s that landed without a recorded review.", n, count(cov.Total, "ticket"))
	}
	c := kpiComparison{needs: "reviewed tickets", threshold: 0.1, counted: "Director reviews count"}
	if at := resp.Quality.DirectorReviewsSince; at != nil {
		c.countedSince = *at
	}
	if cov.uneven() {
		c.unevenCoverage = "Far more tickets were reviewed in one period than in the other, so they can't be compared fairly."
	}
	return ticketKPI(InsightsKPI{
		ID: kpiFirstPass, Title: "Right the first time?", Kind: kpiRate, Unit: "passed review first time", Target: r.target(kpiFirstPass), Coverage: cov,
	}, c, samples, w)
}

// followUpKPI looks at the tickets that landed a week before the period: by
// now each had its seven days to need a fix. The points are where they landed.
func followUpKPI(r kpiRecords, w kpiWindow) InsightsKPI {
	w = w.back(insightsFollowUpWindow)
	var samples []kpiSample
	cov := InsightsKPICoverage{}
	for _, et := range r.landed {
		if et.landedAt.After(w.until) {
			continue // not a week old
		}
		now, before := inWindow(et.landedAt, w.since, w.until), inWindow(et.landedAt, w.previousSince, w.since.Add(-time.Nanosecond))
		if now {
			cov.Total++
		} else if before {
			cov.PreviousTotal++
		}
		if fix := r.fixed[et.key()]; fix != followUpUnknown {
			samples = append(samples, r.landedSample(et, fix == followUpFixed))
			if now {
				cov.Known++
			} else if before {
				cov.PreviousKnown++
			}
		}
	}
	if n := cov.Total - cov.Known; n > 0 {
		cov.Note = fmt.Sprintf("Left out: %d of %s that git could not answer for.", n, count(cov.Total, "ticket"))
	}
	c := kpiComparison{lowerIsBetter: true, needs: "tickets", threshold: 0.05}
	if cov.uneven() {
		c.unevenCoverage = "Git could answer for far more tickets of one period than of the other, so they can't be compared fairly."
	}
	card := ticketKPI(InsightsKPI{
		ID: kpiFollowUp, Title: "Does it stay right?", Kind: kpiRate, Unit: "needed a later fix",
		Target: r.target(kpiFollowUp), Reason: "Tickets at least 7 days old.", Coverage: cov,
	}, c, samples, w)
	if card.ReadyAt != nil {
		at := card.ReadyAt.Add(insightsFollowUpWindow)
		card.ReadyAt = &at
	}
	if card.Sample < kpiMinSample {
		if cov.Total == 0 {
			card.Reason = "A ticket counts once it is 7 days old. None are yet."
		} else {
			card.Reason = "A ticket counts once it is 7 days old. " + card.Reason
		}
	}
	return card
}

// kpiCauses names the friction categories for people.
var kpiCauses = map[string]string{
	"environment": "machine and setup",
	"tooling":     "tools",
	"flaky":       "random test failures",
	"tests":       "other test trouble",
	"spec":        "unclear tickets",
	"permissions": "permissions",
	"review":      "reviews",
	"other":       "other causes",
}

func frictionKPI(resp *InsightsResponse, r kpiRecords, w kpiWindow) InsightsKPI {
	recorded := latestTurnRecording(resp.Time.RecordedSince)
	period := func(since, until time.Time) InsightsFrictionPeriod {
		return buildFrictionPeriod(reportsIn(r.reports, since, until), r.turns, since, until, recorded)
	}
	reports := reportsIn(r.reports, w.since, w.until)
	cur, prev := period(w.since, w.until), period(w.previousSince, w.since.Add(-time.Nanosecond))
	card := InsightsKPI{
		ID: kpiFriction, Title: "Tools in the way?", Kind: kpiMinutesPerHour, Unit: "lost per hour worked",
		Value: cur.MinutesPerHour, Previous: prev.MinutesPerHour, Target: r.target(kpiFriction),
		Sample: cur.WorkerHours, PreviousSample: prev.WorkerHours, Points: []InsightsKPIPoint{},
		Coverage: InsightsKPICoverage{
			Known: cur.Reports - cur.UnestimatedReports, Total: cur.Reports,
			PreviousKnown: prev.Reports - prev.UnestimatedReports, PreviousTotal: prev.Reports,
		},
	}
	if cur.UnestimatedReports > 0 {
		card.Coverage.Note = fmt.Sprintf("%d of %s gave no time, so the real loss is higher.", cur.UnestimatedReports, count(cur.Reports, "report"))
	}
	c := kpiComparison{
		lowerIsBetter: true, needs: "work hours", threshold: 0.1,
		previousSince: w.previousSince, recordsSince: w.recordsSince,
		sample: cur.WorkerHours, previousSample: prev.WorkerHours,
		countedSince: recorded, counted: "Work hours are recorded",
		noChange: "Neither period has a time lost to compare.",
	}
	if card.Coverage.uneven() {
		c.unevenCoverage = "Far more reports gave a time in one period than in the other, so they can't be compared fairly."
	}
	if cur.MinutesPerHour != nil && prev.MinutesPerHour != nil {
		switch a, b := *cur.MinutesPerHour, *prev.MinutesPerHour; {
		case b > 0:
			change := a/b - 1
			c.change = &change
		case a == 0:
			c.change = new(float64)
		default:
			one := 1.0 // from nothing to something
			c.change = &one
		}
	}
	card = card.judged(c, w)
	if cur.Recording != frictionRecordingComplete {
		// The hours don't cover the period, so only the sum can be given.
		card.Kind, card.Unit, card.TargetMet = kpiMinutes, "lost, as reported", nil
		if cur.Reports > cur.UnestimatedReports || cur.Reports == 0 {
			total := float64(cur.Minutes)
			card.Value = &total
		}
		card.Reason = fmt.Sprintf("Will show minutes lost per hour worked. Work hours are recorded only since %s.", kpiDay(recorded))
	} else if card.Verdict != verdictEarly {
		card.Reason = topCause(reports)
	}
	starts, step := kpiBuckets(w.trendSince, w.until)
	for _, start := range starts {
		b := period(start, minTime(start.Add(step-time.Nanosecond), w.until))
		p := InsightsKPIPoint{Start: start, Sample: b.WorkerHours}
		if b.WorkerHours >= 1 {
			p.Value = b.MinutesPerHour
		}
		card.Points = append(card.Points, p)
	}
	card.Points = trimPoints(card.Points)
	return card
}

// topCause names the cause that took the most reported time.
func topCause(reports []db.FrictionReport) string {
	minutes := map[string]int{}
	total := 0
	for _, r := range reports {
		minutes[r.Category] += r.Minutes
		total += r.Minutes
	}
	if total == 0 {
		return ""
	}
	top := ""
	for _, c := range db.FrictionCategories {
		if minutes[c] > minutes[top] {
			top = c
		}
	}
	lead := "Most of it"
	if minutes[top]*2 <= total {
		lead = "The biggest part"
	}
	return fmt.Sprintf("%s: %s.", lead, kpiCauses[top])
}

func percent(n, of int) int {
	if of == 0 {
		return 0
	}
	return int(math.Round(100 * float64(n) / float64(of)))
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// kpiInTheWay names what holds tickets up now: the longest recorded wait, and
// quotas that are about used up.
func kpiInTheWay(resp *InsightsResponse) []string {
	var out []string
	p := resp.Time.All.Parts
	wait, longest := "", resp.Time.All.TotalSeconds/10 // less than a tenth is no obstacle
	for _, part := range []struct {
		name    string
		seconds int64
	}{
		{"waiting for review", p.ReviewSeconds},
		{"waiting in the job queue", p.QueuedSeconds},
		{"waiting for you", p.WaitingSeconds},
	} {
		if part.seconds > longest {
			wait, longest = part.name, part.seconds
		}
	}
	if wait != "" && resp.Time.All.Tickets >= kpiMinPointTickets {
		out = append(out, wait)
	}
	for _, h := range resp.Spend.Harnesses {
		if h.WeeklyPercent == nil || *h.WeeklyPercent < 90 || (h.WeeklyResetsAt != nil && !h.WeeklyResetsAt.After(resp.GeneratedAt)) {
			continue
		}
		state := "nearly used up"
		if *h.WeeklyPercent >= 100 {
			state = "used up"
		}
		out = append(out, fmt.Sprintf("%s's weekly quota is %s", h.Label, state))
	}
	return out
}

// kpiWords are what a better and a worse KPI are called in the headline.
var kpiWords = map[string][2]string{
	kpiCost:      {"cheaper", "more expensive"},
	kpiSpeed:     {"faster", "slower"},
	kpiFirstPass: {"more tickets right the first time", "fewer tickets right the first time"},
	kpiFollowUp:  {"fewer later fixes", "more later fixes"},
	kpiFriction:  {"less time lost to tools", "more time lost to tools"},
}

var kpiNames = map[string]string{
	kpiCost: "cost", kpiSpeed: "speed", kpiFirstPass: "right the first time", kpiFollowUp: "staying right", kpiFriction: "time lost to tools",
}

// describe writes the sentence at the top from the cards alone, so that it can
// claim nothing they don't.
func (k *InsightsKPIs) describe(inTheWay []string) {
	var better, worse, early []string
	steady := 0
	for _, c := range k.Cards {
		switch c.Verdict {
		case verdictBetter:
			better = append(better, kpiWords[c.ID][0])
		case verdictWorse:
			worse = append(worse, kpiWords[c.ID][1])
		case verdictSteady:
			steady++
		default:
			early = append(early, kpiNames[c.ID])
		}
	}
	p := k.Period
	countable := p.Compared && p.DoneTickets >= kpiMinSample && p.PreviousDone >= kpiMinSample
	judged := len(better)+len(worse)+steady > 0
	k.Headline = p.headline(better, worse, steady, countable)
	k.Lines = []string{}
	if p.DoneTickets > 0 {
		k.Lines = append(k.Lines, k.doneLine(countable))
	}
	if len(inTheWay) > 0 {
		k.Lines = append(k.Lines, "In the way: "+wordList(inTheWay)+".")
	}
	switch {
	case judged && len(early) > 0:
		k.Lines = append(k.Lines, "Too early to tell: "+wordList(early)+".")
	case p.DoneTickets < kpiMinSample:
		k.Lines = append(k.Lines, fmt.Sprintf("Better or worse shows up here after %d done tickets in each of two periods.", kpiMinSample))
	}
	if !p.Compared && p.RecordsSince != nil {
		k.Note = fmt.Sprintf("Records start on %s, so there is no full earlier period yet.", kpiDay(*p.RecordsSince))
		if p.ReadyAt != nil {
			k.Note += fmt.Sprintf(" The comparison is ready on %s.", kpiDay(*p.ReadyAt))
		}
	}
}

func (p InsightsKPIPeriod) headline(better, worse []string, steady int, countable bool) string {
	switch {
	case len(better) > 0 && len(worse) > 0:
		return fmt.Sprintf("Mixed: %s, but %s.", wordList(better), wordList(worse))
	case len(better) > 0:
		return fmt.Sprintf("Better: %s.", wordList(better))
	case len(worse) > 0:
		return fmt.Sprintf("Worse: %s.", wordList(worse))
	case steady > 0:
		return "Steady: nothing moved much."
	case p.DoneTickets == 0:
		return "Too early to tell: no tickets done in this period."
	case p.DoneTickets < kpiMinSample:
		return fmt.Sprintf("Too early to tell: only %s done so far.", count(p.DoneTickets, "ticket"))
	case countable && float64(p.DoneTickets) >= 1.1*float64(p.PreviousDone):
		return "More tickets done, but it is too early to tell if the work got better."
	case countable && float64(p.DoneTickets) <= 0.9*float64(p.PreviousDone):
		return "Fewer tickets done, and it is too early to tell if the work got better."
	default:
		return "Too early to tell if the work is getting better."
	}
}

func (k *InsightsKPIs) doneLine(countable bool) string {
	p := k.Period
	line := fmt.Sprintf("%d done", p.DoneTickets)
	if countable {
		switch {
		case p.DoneTickets > p.PreviousDone:
			line += fmt.Sprintf(", up from %d", p.PreviousDone)
		case p.DoneTickets < p.PreviousDone:
			line += fmt.Sprintf(", down from %d", p.PreviousDone)
		default:
			line += ", as many as before"
		}
	}
	line += "."
	i := slices.IndexFunc(k.Cards, func(c InsightsKPI) bool { return c.ID == kpiFirstPass })
	if i < 0 || k.Cards[i].Value == nil || k.Cards[i].Sample < kpiMinSample {
		return line
	}
	c := k.Cards[i]
	line += fmt.Sprintf(" %.0f%% right the first time", *c.Value*100)
	if c.Verdict == verdictBetter || c.Verdict == verdictWorse {
		line += fmt.Sprintf(", %s from %.0f%%", c.Direction, *c.Previous*100)
	}
	return line + "."
}

// wordList joins phrases as "a, b and c".
func wordList(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
