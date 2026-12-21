package main

import (
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
)

// Wilson is a proportion with a 95% Wilson score interval. Rates from the
// fixed task set are small-sample proportions, so every reported rate carries
// its numerator, denominator and interval rather than a bare percentage.
type Wilson struct {
	K, N int
	P    float64
	Low  float64
	High float64
}

// wilson computes the Wilson score interval for k successes out of n trials
// with the normal 95% z value. With n == 0 it returns the zero value.
func wilson(k, n int) Wilson {
	if n <= 0 {
		return Wilson{}
	}
	const z = 1.959963984540054
	p := float64(k) / float64(n)
	z2 := z * z
	denom := 1 + z2/float64(n)
	center := (p + z2/(2*float64(n))) / denom
	half := z * math.Sqrt(p*(1-p)/float64(n)+z2/(4*float64(n)*float64(n))) / denom
	low := center - half
	if low < 0 {
		low = 0
	}
	high := center + half
	if high > 1 {
		high = 1
	}
	return Wilson{K: k, N: n, P: p, Low: low, High: high}
}

func (w Wilson) percent() string {
	if w.N == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f%% [%.1f, %.1f] (%d/%d)", 100*w.P, 100*w.Low, 100*w.High, w.K, w.N)
}

// RouteReport summarises all recorded attempts for one route. Token and
// review fields hold means, with separate seen counts (the denominator for
// each mean), ranges and sums so missing fields stay absent rather than zero.
type RouteReport struct {
	RouteID           string
	Label             string
	Harness           string
	Model             string
	Attempts          int
	Passed            int
	FirstPass         int
	Regression        int
	RegressionSeen    int
	CheckFailed       int
	AgentFailed       int
	Timeouts          int
	Retries           int
	ChecksPassed      int
	ChecksTotal       int
	ActiveMS          int64
	ReviewMS          int64
	ReviewSeen        int
	ReviewMinMS       int64
	ReviewMaxMS       int64
	TotalMS           int64
	InputTokens       int64
	OutputTokens      int64
	TotalTokens       int64
	InputTokensSeen   int
	OutputTokensSeen  int
	TotalTokensSeen   int
	InputMin          int64
	InputMax          int64
	OutputMin         int64
	OutputMax         int64
	TotalMin          int64
	TotalMax          int64
	FirstInputTokens  int64
	FirstOutputTokens int64
	FirstTotalTokens  int64
	FirstInputSeen    int
	FirstOutputSeen   int
	FirstTotalSeen    int
	FirstInputMin     int64
	FirstInputMax     int64
	FirstOutputMin    int64
	FirstOutputMax    int64
	FirstTotalMin     int64
	FirstTotalMax     int64
	inputSum          int64
	outputSum         int64
	totalSum          int64
	firstInputSum     int64
	firstOutputSum    int64
	firstTotalSum     int64
	Pass              Wilson
	FirstPassWilson   Wilson
	Checks            Wilson
}

type ResultsReport struct {
	Routes      []RouteReport
	Total       RouteReport
	BlindItems  int
	BlindLeaks  int
	GeneratedAt string
}

func addStat(v *int64, sum, lo, hi *int64, seen *int) {
	if v == nil {
		return
	}
	n := *v
	*sum += n
	if *seen == 0 || n < *lo {
		*lo = n
	}
	if *seen == 0 || n > *hi {
		*hi = n
	}
	*seen++
}

func summarizeResults(results Results) ResultsReport {
	byRoute := map[string]*RouteReport{}
	var order []string
	add := func(dst *RouteReport, a AttemptResult) {
		dst.Attempts++
		dst.Retries += a.Retries
		dst.ActiveMS += a.DurationMS
		dst.ReviewMS += a.ReviewDurationMS
		if a.ReviewDurationMS > 0 {
			if dst.ReviewSeen == 0 || a.ReviewDurationMS < dst.ReviewMinMS {
				dst.ReviewMinMS = a.ReviewDurationMS
			}
			if dst.ReviewSeen == 0 || a.ReviewDurationMS > dst.ReviewMaxMS {
				dst.ReviewMaxMS = a.ReviewDurationMS
			}
			dst.ReviewSeen++
		}
		dst.TotalMS += a.DurationMS + a.ReviewDurationMS
		firstPass := a.FirstPass || (a.State == "passed" && a.Retries == 0)
		if firstPass {
			dst.FirstPass++
		}
		if slices.ContainsFunc(a.Checks, func(c CheckResult) bool { return strings.HasPrefix(c.Name, "regression") }) {
			dst.RegressionSeen++
		}
		if a.Regression {
			dst.Regression++
		}
		switch a.State {
		case "passed":
			dst.Passed++
		case "check_failed":
			dst.CheckFailed++
		case "timeout":
			dst.Timeouts++
		default:
			dst.AgentFailed++
		}
		for _, c := range a.Checks {
			dst.ChecksTotal++
			if c.Passed {
				dst.ChecksPassed++
			}
		}
		addStat(a.Tokens.InputTokens, &dst.inputSum, &dst.InputMin, &dst.InputMax, &dst.InputTokensSeen)
		addStat(a.Tokens.OutputTokens, &dst.outputSum, &dst.OutputMin, &dst.OutputMax, &dst.OutputTokensSeen)
		addStat(a.Tokens.TotalTokens, &dst.totalSum, &dst.TotalMin, &dst.TotalMax, &dst.TotalTokensSeen)
		addStat(a.FirstTryTokens.InputTokens, &dst.firstInputSum, &dst.FirstInputMin, &dst.FirstInputMax, &dst.FirstInputSeen)
		addStat(a.FirstTryTokens.OutputTokens, &dst.firstOutputSum, &dst.FirstOutputMin, &dst.FirstOutputMax, &dst.FirstOutputSeen)
		addStat(a.FirstTryTokens.TotalTokens, &dst.firstTotalSum, &dst.FirstTotalMin, &dst.FirstTotalMax, &dst.FirstTotalSeen)
	}
	for _, a := range results.Attempts {
		r := byRoute[a.RouteID]
		if r == nil {
			r = &RouteReport{RouteID: a.RouteID, Label: a.RouteLabel, Harness: a.Harness, Model: a.Model}
			byRoute[a.RouteID] = r
			order = append(order, a.RouteID)
		}
		add(r, a)
	}
	total := RouteReport{RouteID: "all", Label: "All routes"}
	// Compute the total from each attempt directly so it is independent of
	// per-route rows.
	for _, a := range results.Attempts {
		add(&total, a)
	}
	finalizeRoute := func(r *RouteReport) {
		r.Pass = wilson(r.Passed, r.Attempts)
		r.FirstPassWilson = wilson(r.FirstPass, r.Attempts)
		r.Checks = wilson(r.ChecksPassed, r.ChecksTotal)
		mean := func(sum int64, seen int) int64 {
			if seen == 0 {
				return 0
			}
			return sum / int64(seen)
		}
		r.InputTokens = mean(r.inputSum, r.InputTokensSeen)
		r.OutputTokens = mean(r.outputSum, r.OutputTokensSeen)
		r.TotalTokens = mean(r.totalSum, r.TotalTokensSeen)
		r.FirstInputTokens = mean(r.firstInputSum, r.FirstInputSeen)
		r.FirstOutputTokens = mean(r.firstOutputSum, r.FirstOutputSeen)
		r.FirstTotalTokens = mean(r.firstTotalSum, r.FirstTotalSeen)
	}
	out := ResultsReport{Total: total, GeneratedAt: results.GeneratedAt}
	slices.Sort(order)
	for _, id := range order {
		r := *byRoute[id]
		finalizeRoute(&r)
		out.Routes = append(out.Routes, r)
	}
	finalizeRoute(&out.Total)
	out.BlindItems = len(results.Attempts)
	return out
}

func meanTime(r RouteReport) string {
	if r.Attempts == 0 {
		return "— (0/0)"
	}
	return fmt.Sprintf("%.1fs (n=%d)", float64(r.TotalMS)/float64(r.Attempts)/1000, r.Attempts)
}

func reviewTime(r RouteReport) string {
	if r.ReviewSeen == 0 || r.Attempts == 0 {
		return fmt.Sprintf("— (0/%d)", r.Attempts)
	}
	mean := float64(r.ReviewMS) / float64(r.ReviewSeen) / 1000
	return fmt.Sprintf("%.1fs (%d/%d) [%.1fs-%.1fs]", mean, r.ReviewSeen, r.Attempts,
		float64(r.ReviewMinMS)/1000, float64(r.ReviewMaxMS)/1000)
}

func tokenStat(mean, lo, hi int64, seen, attempts int) string {
	if seen == 0 {
		return fmt.Sprintf("— (0/%d)", attempts)
	}
	return fmt.Sprintf("%d (%d/%d) [%d-%d]", mean, seen, attempts, lo, hi)
}

func renderRoute(out io.Writer, r RouteReport) {
	fmt.Fprintf(out, "%s (%s) — %s/%s\n", r.RouteID, r.Label, r.Harness, r.Model)
	fmt.Fprintf(out, "  attempts: %d; first-pass: %s; final pass: %s; regressions: %s; retries: %d\n",
		r.Attempts, r.FirstPassWilson.percent(), r.Pass.percent(), wilson(r.Regression, r.RegressionSeen).percent(), r.Retries)
	fmt.Fprintf(out, "  checks: %s; active+review time: mean %s; review: mean %s\n",
		r.Checks.percent(), meanTime(r), reviewTime(r))
	fmt.Fprintf(out, "  tokens all tries: in %s, out %s, total %s; sums: in=%d out=%d total=%d\n",
		tokenStat(r.InputTokens, r.InputMin, r.InputMax, r.InputTokensSeen, r.Attempts),
		tokenStat(r.OutputTokens, r.OutputMin, r.OutputMax, r.OutputTokensSeen, r.Attempts),
		tokenStat(r.TotalTokens, r.TotalMin, r.TotalMax, r.TotalTokensSeen, r.Attempts),
		r.inputSum, r.outputSum, r.totalSum)
	fmt.Fprintf(out, "  tokens first try: in %s, out %s, total %s; sums: in=%d out=%d total=%d\n",
		tokenStat(r.FirstInputTokens, r.FirstInputMin, r.FirstInputMax, r.FirstInputSeen, r.Attempts),
		tokenStat(r.FirstOutputTokens, r.FirstOutputMin, r.FirstOutputMax, r.FirstOutputSeen, r.Attempts),
		tokenStat(r.FirstTotalTokens, r.FirstTotalMin, r.FirstTotalMax, r.FirstTotalSeen, r.Attempts),
		r.firstInputSum, r.firstOutputSum, r.firstTotalSum)
}

func renderReport(out io.Writer, results Results) error {
	rep := summarizeResults(results)
	fmt.Fprintln(out, "Worker routing evaluation — recorded results")
	fmt.Fprintln(out, strings.Repeat("=", 64))
	if rep.GeneratedAt == "" {
		fmt.Fprintln(out, "No recorded attempts.")
		return nil
	}
	fmt.Fprintf(out, "Generated: %s  Attempts: %d\n\n", rep.GeneratedAt, rep.Total.Attempts)
	for _, r := range rep.Routes {
		renderRoute(out, r)
		fmt.Fprintln(out)
	}
	renderRoute(out, rep.Total)
	fmt.Fprintln(out, "\nFirst-pass is attempts whose checks passed on the first try (no retry); final pass includes retried successes.")
	fmt.Fprintln(out, "Intervals are 95% Wilson. Regressions count attempts with a failed regression* check among attempts that ran such checks.")
	fmt.Fprintln(out, "Time includes each attempt's agent+check duration plus recorded review time.")
	fmt.Fprintln(out, "Token/review means show (seen/attempts) and [min-max] over reporting attempts; missing fields stay absent, never zero.")
	fmt.Fprintln(out, "Blind-review mapping lives in private-mapping.json; share only the blind/ bundle with reviewers.")
	return nil
}
