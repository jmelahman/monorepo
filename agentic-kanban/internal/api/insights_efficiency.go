package api

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

func aggregateThroughput(resp *InsightsResponse, files []insightsFileBoard, hours int, since, now time.Time) []doneEvent {
	var ages []time.Duration
	var events []doneEvent
	done := map[string]int{}
	landed := map[string]int{}
	totalLanded := 0

	for _, fb := range files {
		for _, t := range fb.tickets {
			var readyAt time.Time
			doneRecorded := false
			harnesses := map[string]bool{}
			for _, ev := range t.History {
				switch {
				case ev.Kind == board.EventDispatched && !doneRecorded:
					if h := strings.TrimSpace(ev.Harness); h != "" {
						harnesses[h] = true
					}
				case (ev.Kind == board.EventMoved || ev.Kind == board.EventCreated) && strings.EqualFold(ev.To, "Ready"):
					readyAt = ev.At
				case ev.Kind == board.EventMoved && strings.EqualFold(ev.To, "Done"):
					if doneRecorded || !inWindow(ev.At, since, now) {
						continue
					}
					// Count each ticket once per window. A ticket moved to Done
					// again after reopening is the same completed ticket; use
					// its first in-window completion for throughput and age.
					doneRecorded = true
					resp.Throughput.DoneTickets++
					done[ev.At.UTC().Format("2006-01-02")]++
					events = append(events, doneEvent{boardID: fb.id, slug: t.Slug, at: ev.At, harness: breakdownIdentity(harnesses)})
					if !readyAt.IsZero() && !ev.At.Before(readyAt) {
						ages = append(ages, ev.At.Sub(readyAt))
					}
				}
			}
			for _, n := range t.Notes {
				if !inWindow(n.At, since, now) || !isLandedNote(n.Text) {
					continue
				}
				commits := parseLandedCommits(n.Text)
				if len(commits) == 0 {
					continue
				}
				day := n.At.UTC().Format("2006-01-02")
				landed[day] += len(commits)
				totalLanded += len(commits)
			}
		}
	}

	if hours > 0 {
		resp.Throughput.DonePerHour = float64(resp.Throughput.DoneTickets) / float64(hours)
	}
	resp.Throughput.LandedCommits = totalLanded
	start := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.UTC)
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		day := d.Format("2006-01-02")
		resp.Throughput.DoneTicketsPerDay[day] = 0
		resp.Throughput.LandedCommitsPerDay[day] = 0
	}
	maps.Copy(resp.Throughput.DoneTicketsPerDay, done)
	maps.Copy(resp.Throughput.LandedCommitsPerDay, landed)
	resp.Throughput.ReadyToDoneTickets = len(ages)
	if len(ages) > 0 {
		median := medianDuration(ages).Seconds()
		resp.Throughput.MedianReadyToDoneSeconds = &median
	}
	return events
}

func isLandedNote(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	return strings.HasPrefix(t, "landed ") && strings.Contains(t, " onto ")
}

// parseLandedCommits extracts the commit SHAs a landing note records: the
// bulleted commits when present, otherwise the parenthesized base-tip SHA.
func parseLandedCommits(text string) []string {
	var raw []string
	for _, m := range landedBulletRE.FindAllStringSubmatch(text, -1) {
		raw = append(raw, m[1])
	}
	if len(raw) == 0 {
		for _, m := range landedParenRE.FindAllStringSubmatch(text, -1) {
			raw = append(raw, m[1])
		}
	}
	if len(raw) == 0 {
		for _, m := range landedAnySHARe.FindAllStringSubmatch(text, -1) {
			raw = append(raw, m[1])
		}
		if len(raw) > 1 {
			// A branch name or repository path can look hex-ish; keep only
			// the first SHA when the note has no structured commit list.
			raw = raw[:1]
		}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		s = strings.ToLower(s)
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func medianDuration(ds []time.Duration) time.Duration {
	cp := append([]time.Duration(nil), ds...)
	slices.Sort(cp)
	n := len(cp)
	if n%2 == 1 {
		return cp[n/2]
	}
	return (cp[n/2-1] + cp[n/2]) / 2
}

func aggregateQuality(resp *InsightsResponse, files []insightsFileBoard, since, now time.Time) {
	for _, fb := range files {
		for _, t := range fb.tickets {
			for _, n := range t.Notes {
				if !inWindow(n.At, since, now) {
					continue
				}
				text := strings.TrimSpace(n.Text)
				if m := autoReviewRE.FindStringSubmatch(text); m != nil {
					resp.QualityLoop.AutoReviewRounds++
					if round, err := strconv.Atoi(m[1]); err == nil && round > resp.QualityLoop.AutoReviewMaxRound {
						resp.QualityLoop.AutoReviewMaxRound = round
					}
					switch strings.ToUpper(strings.Join(strings.Fields(m[2]), " ")) {
					case "LGTM":
						resp.QualityLoop.AutoReviewLGTM++
					case "CHANGES NEEDED":
						resp.QualityLoop.AutoReviewChangesNeeded++
					case "ERROR":
						resp.QualityLoop.AutoReviewErrors++
					}
					continue
				}
				if board.IsReviewNote(n) {
					resp.QualityLoop.ReviewNotes++
				}
			}
		}
	}
}

type autoReviewNote struct {
	outcome string
	timeout bool
}

func parseAutoReviewNote(text string) (autoReviewNote, bool) {
	m := autoReviewRE.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return autoReviewNote{}, false
	}
	outcome := strings.ToUpper(strings.Join(strings.Fields(m[2]), " "))
	return autoReviewNote{
		outcome: outcome,
		timeout: outcome == "ERROR" && reviewTimeoutRE.MatchString(text),
	}, true
}

type efficiencyTicket struct {
	slug             string
	boardID          int64
	landedAt         time.Time
	firstDispatch    time.Time
	dispatchCategory string
	dispatchHarness  string
	mixedHarness     bool
	timeout          bool
	changesNeeded    bool
	firstPassLGTM    bool
	reviewed         bool
	rounds           int
	readyToDoing     time.Duration
	hasReadyToDoing  bool
	doingToReview    time.Duration
	hasDoingToReview bool
	reviewToDone     time.Duration
	hasReviewToDone  bool
}

// latestLandingTime returns the most recent landing note at or before until.
func latestLandingTime(notes []board.Note, until time.Time) (time.Time, bool) {
	var latest time.Time
	ok := false
	for _, n := range notes {
		if !isLandedNote(n.Text) || len(parseLandedCommits(n.Text)) == 0 || n.At.After(until) {
			continue
		}
		if !ok || n.At.After(latest) {
			latest = n.At
			ok = true
		}
	}
	return latest, ok
}

func fillEfficiencyLatencies(et *efficiencyTicket, history []board.Event, landedAt time.Time) {
	events := append([]board.Event(nil), history...)
	slices.SortFunc(events, func(a, b board.Event) int { return a.At.Compare(b.At) })
	// Landing records its note before moving the ticket to Done (internal/api/land.go),
	// and board timestamps are whole seconds, so the matching Done event can land
	// just after the landing note. Include the first Done event at or after the
	// landing note as the transition associated with this landing.
	cutoff := landedAt
	for _, ev := range events {
		if ev.Kind == board.EventMoved && strings.EqualFold(ev.To, "Done") && !ev.At.Before(landedAt) {
			cutoff = ev.At
			break
		}
	}
	var lastReady, lastDoing, lastReview time.Time
	hasReady, hasDoing, hasReview := false, false, false
	for _, ev := range events {
		if ev.At.After(cutoff) {
			break
		}
		if ev.Kind == board.EventDispatched && !ev.At.After(landedAt) {
			if et.firstDispatch.IsZero() {
				et.firstDispatch, et.dispatchCategory, et.dispatchHarness = ev.At, ev.TaskCategory, ev.Harness
			} else if ev.Harness != et.dispatchHarness {
				et.mixedHarness = true
			}
		}
		if ev.Kind != board.EventMoved && ev.Kind != board.EventCreated {
			continue
		}
		switch {
		case strings.EqualFold(ev.To, "Ready"):
			lastReady, hasReady = ev.At, true
		case strings.EqualFold(ev.To, "Doing"):
			if hasReady && !et.hasReadyToDoing && !ev.At.Before(lastReady) {
				et.readyToDoing, et.hasReadyToDoing = ev.At.Sub(lastReady), true
			}
			lastDoing, hasDoing = ev.At, true
		case strings.EqualFold(ev.To, "Review"):
			if hasDoing && !et.hasDoingToReview && !ev.At.Before(lastDoing) {
				et.doingToReview, et.hasDoingToReview = ev.At.Sub(lastDoing), true
			}
			lastReview, hasReview = ev.At, true
		case strings.EqualFold(ev.To, "Done"):
			if hasReview && !ev.At.Before(lastReview) {
				et.reviewToDone, et.hasReviewToDone = ev.At.Sub(lastReview), true
			}
		}
	}
}

// efficiencyCohort collects the landed tickets in [since, until]. A ticket's
// landing note places it in the cohort; its review-loop and latency metrics
// come from notes and history up to that landing.
func efficiencyCohort(files []insightsFileBoard, since, until time.Time) []efficiencyTicket {
	var out []efficiencyTicket
	for _, fb := range files {
		for _, t := range fb.tickets {
			landedAt, ok := latestLandingTime(t.Notes, until)
			if !ok || landedAt.Before(since) {
				continue
			}
			et := efficiencyTicket{slug: t.Slug, boardID: fb.id, landedAt: landedAt}
			notes := append([]board.Note(nil), t.Notes...)
			slices.SortFunc(notes, func(a, b board.Note) int { return a.At.Compare(b.At) })
			firstCompleted := false
			for _, n := range notes {
				if n.At.After(landedAt) {
					break
				}
				ar, ok := parseAutoReviewNote(n.Text)
				if !ok {
					continue
				}
				et.reviewed = true
				if ar.timeout {
					// A timeout is not rework: it does not add a completed
					// review round or disqualify a later first-pass LGTM.
					et.timeout = true
					continue
				}
				switch ar.outcome {
				case "LGTM":
					et.rounds++
					if !firstCompleted {
						et.firstPassLGTM = true
						firstCompleted = true
					}
				case "CHANGES NEEDED":
					et.rounds++
					et.changesNeeded = true
					firstCompleted = true
				}
			}
			fillEfficiencyLatencies(&et, t.History, landedAt)
			out = append(out, et)
		}
	}
	return out
}

func summarizeEfficiency(tickets []efficiencyTicket) InsightsEfficiency {
	e := InsightsEfficiency{
		LandedTickets: len(tickets),
		Exceptions:    []InsightsEfficiencyException{},
	}
	var readyToDoing, doingToReview, reviewToDone []time.Duration
	for _, t := range tickets {
		if t.timeout {
			e.TimeoutTickets++
		}
		if t.changesNeeded {
			e.ChangesNeededTickets++
		}
		if t.firstPassLGTM {
			e.FirstPassLGTMTickets++
		}
		e.Rounds += t.rounds
		if t.hasReadyToDoing {
			readyToDoing = append(readyToDoing, t.readyToDoing)
		}
		if t.hasDoingToReview {
			doingToReview = append(doingToReview, t.doingToReview)
		}
		if t.hasReviewToDone {
			reviewToDone = append(reviewToDone, t.reviewToDone)
		}
	}
	if e.LandedTickets > 0 {
		n := float64(e.LandedTickets)
		timeoutRate := float64(e.TimeoutTickets) / n
		e.TimeoutRate = &timeoutRate
		changesRate := float64(e.ChangesNeededTickets) / n
		e.ChangesNeededRate = &changesRate
		firstPassRate := float64(e.FirstPassLGTMTickets) / n
		e.FirstPassLGTMRate = &firstPassRate
		roundsPerTicket := float64(e.Rounds) / n
		e.RoundsPerTicket = &roundsPerTicket
	}
	if len(readyToDoing) > 0 {
		v := medianDuration(readyToDoing).Seconds()
		e.MedianReadyToDoingSeconds = &v
		e.ReadyToDoingTickets = len(readyToDoing)
	}
	if len(doingToReview) > 0 {
		v := medianDuration(doingToReview).Seconds()
		e.MedianDoingToReviewSeconds = &v
		e.DoingToReviewTickets = len(doingToReview)
	}
	if len(reviewToDone) > 0 {
		v := medianDuration(reviewToDone).Seconds()
		e.MedianReviewToDoneSeconds = &v
		e.ReviewToDoneTickets = len(reviewToDone)
	}
	return e
}

const (
	efficiencyExceptionMinSample     = 10
	efficiencyRateDeltaThreshold     = 0.10
	efficiencyRelativeDeltaThreshold = 0.25
)

func efficiencySlugs(tickets []efficiencyTicket, pred func(efficiencyTicket) bool) []string {
	slugs := make([]string, 0)
	for _, t := range tickets {
		if pred(t) {
			slugs = append(slugs, t.slug)
		}
	}
	slices.Sort(slugs)
	return slugs
}

func efficiencyRelativeChange(current, baseline float64) bool {
	if baseline == 0 {
		return current != 0
	}
	return math.Abs(current-baseline)/math.Abs(baseline) >= efficiencyRelativeDeltaThreshold-1e-9
}

func efficiencyExceptions(current, baseline []efficiencyTicket) []InsightsEfficiencyException {
	out := []InsightsEfficiencyException{}
	addRate := func(metric string, counts func(efficiencyTicket) bool, drill func(efficiencyTicket) bool) {
		curN, baseN := len(current), len(baseline)
		if curN < efficiencyExceptionMinSample || baseN < efficiencyExceptionMinSample {
			return
		}
		curCount, baseCount := 0, 0
		for _, t := range current {
			if counts(t) {
				curCount++
			}
		}
		for _, t := range baseline {
			if counts(t) {
				baseCount++
			}
		}
		cur := float64(curCount) / float64(curN)
		base := float64(baseCount) / float64(baseN)
		if math.Abs(cur-base) < efficiencyRateDeltaThreshold-1e-9 {
			return
		}
		out = append(out, InsightsEfficiencyException{
			Metric:      metric,
			Current:     cur,
			Baseline:    base,
			Delta:       cur - base,
			CurrentN:    curN,
			BaselineN:   baseN,
			TicketSlugs: efficiencySlugs(current, drill),
		})
	}
	addRate("timeout_rate", func(t efficiencyTicket) bool { return t.timeout }, func(t efficiencyTicket) bool { return t.timeout })
	addRate("changes_needed_rate", func(t efficiencyTicket) bool { return t.changesNeeded }, func(t efficiencyTicket) bool { return t.changesNeeded })
	addRate("first_pass_lgtm_rate", func(t efficiencyTicket) bool { return t.firstPassLGTM }, func(t efficiencyTicket) bool { return !t.firstPassLGTM })

	{
		curN, baseN := len(current), len(baseline)
		if curN >= efficiencyExceptionMinSample && baseN >= efficiencyExceptionMinSample {
			curRounds, baseRounds := 0, 0
			for _, t := range current {
				curRounds += t.rounds
			}
			for _, t := range baseline {
				baseRounds += t.rounds
			}
			cur := float64(curRounds) / float64(curN)
			base := float64(baseRounds) / float64(baseN)
			if efficiencyRelativeChange(cur, base) {
				out = append(out, InsightsEfficiencyException{
					Metric:      "rounds_per_ticket",
					Current:     cur,
					Baseline:    base,
					Delta:       cur - base,
					CurrentN:    curN,
					BaselineN:   baseN,
					TicketSlugs: efficiencySlugs(current, func(t efficiencyTicket) bool { return t.rounds > 0 }),
				})
			}
		}
	}

	addDuration := func(metric string, get func(efficiencyTicket) (time.Duration, bool)) {
		var curDur, baseDur []time.Duration
		var curSlugs []string
		for _, t := range current {
			if d, ok := get(t); ok {
				curDur = append(curDur, d)
				curSlugs = append(curSlugs, t.slug)
			}
		}
		for _, t := range baseline {
			if d, ok := get(t); ok {
				baseDur = append(baseDur, d)
			}
		}
		if len(curDur) < efficiencyExceptionMinSample || len(baseDur) < efficiencyExceptionMinSample {
			return
		}
		cur := medianDuration(curDur).Seconds()
		base := medianDuration(baseDur).Seconds()
		if !efficiencyRelativeChange(cur, base) {
			return
		}
		slices.Sort(curSlugs)
		out = append(out, InsightsEfficiencyException{
			Metric:      metric,
			Current:     cur,
			Baseline:    base,
			Delta:       cur - base,
			CurrentN:    len(curDur),
			BaselineN:   len(baseDur),
			TicketSlugs: curSlugs,
		})
	}
	addDuration("ready_to_doing_seconds", func(t efficiencyTicket) (time.Duration, bool) { return t.readyToDoing, t.hasReadyToDoing })
	addDuration("doing_to_review_seconds", func(t efficiencyTicket) (time.Duration, bool) { return t.doingToReview, t.hasDoingToReview })
	addDuration("review_to_done_seconds", func(t efficiencyTicket) (time.Duration, bool) { return t.reviewToDone, t.hasReviewToDone })
	return out
}

func aggregateEfficiency(resp *InsightsResponse, files []insightsFileBoard, since, now time.Time) []efficiencyTicket {
	cohort := efficiencyCohort(files, since, now)
	resp.Efficiency = summarizeEfficiency(cohort)
	weekStart := now.Add(-7 * 24 * time.Hour)
	baselineStart := now.Add(-35 * 24 * time.Hour)
	week := efficiencyCohort(files, weekStart, now)
	baseline := efficiencyCohort(files, baselineStart, weekStart)
	resp.Efficiency.Exceptions = efficiencyExceptions(week, baseline)
	return cohort
}
