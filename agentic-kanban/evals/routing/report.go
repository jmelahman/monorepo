package main

import (
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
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

// RouteReport summarises all recorded attempts for one route.
type RouteReport struct {
	RouteID           string
	Label             string
	Harness           string
	Model             string
	Attempts          int
	Passed            int
	FirstPass         int
	Regression        int
	CheckFailed       int
	AgentFailed       int
	Timeouts          int
	Retries           int
	ChecksPassed      int
	ChecksTotal       int
	ActiveMS          int64
	ReviewMS          int64
	TotalMS           int64
	InputTokens       int64
	OutputTokens      int64
	InputTokensSeen   int
	OutputTokensSeen  int
	FirstInputTokens  int64
	FirstOutputTokens int64
	FirstInputSeen    int
	FirstOutputSeen   int
	inputSum          int64
	outputSum         int64
	firstInputSum     int64
	firstOutputSum    int64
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

func summarizeResults(results Results) ResultsReport {
	byRoute := map[string]*RouteReport{}
	var order []string
	add := func(dst *RouteReport, a AttemptResult) {
		dst.Attempts++
		dst.Retries += a.Retries
		dst.ActiveMS += a.DurationMS
		dst.ReviewMS += a.ReviewDurationMS
		dst.TotalMS += a.DurationMS + a.ReviewDurationMS
		firstPass := a.FirstPass || (a.State == "passed" && a.Retries == 0)
		if firstPass {
			dst.FirstPass++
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
		if a.Tokens.InputTokens != nil {
			dst.inputSum += *a.Tokens.InputTokens
			dst.InputTokensSeen++
		}
		if a.Tokens.OutputTokens != nil {
			dst.outputSum += *a.Tokens.OutputTokens
			dst.OutputTokensSeen++
		}
		if a.FirstTryTokens.InputTokens != nil {
			dst.firstInputSum += *a.FirstTryTokens.InputTokens
			dst.FirstInputSeen++
		}
		if a.FirstTryTokens.OutputTokens != nil {
			dst.firstOutputSum += *a.FirstTryTokens.OutputTokens
			dst.FirstOutputSeen++
		}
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
		if r.InputTokensSeen > 0 {
			r.InputTokens = r.inputSum / int64(r.InputTokensSeen)
		} else {
			r.InputTokens = 0
		}
		if r.OutputTokensSeen > 0 {
			r.OutputTokens = r.outputSum / int64(r.OutputTokensSeen)
		} else {
			r.OutputTokens = 0
		}
		if r.FirstInputSeen > 0 {
			r.FirstInputTokens = r.firstInputSum / int64(r.FirstInputSeen)
		} else {
			r.FirstInputTokens = 0
		}
		if r.FirstOutputSeen > 0 {
			r.FirstOutputTokens = r.firstOutputSum / int64(r.FirstOutputSeen)
		} else {
			r.FirstOutputTokens = 0
		}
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

func meanMS(r RouteReport) string {
	if r.Attempts == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1fs", float64(r.TotalMS)/float64(r.Attempts)/1000)
}

func meanReviewMS(r RouteReport) string {
	if r.Attempts == 0 || r.ReviewMS == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1fs", float64(r.ReviewMS)/float64(r.Attempts)/1000)
}

func meanTokens(sum int64, seen int) string {
	if seen == 0 {
		return "—"
	}
	return strconv.FormatInt(sum/int64(seen), 10)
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
	fmt.Fprintf(out, "%-10s %-9s %-10s %-4s %-22s %-22s %-5s %-9s %-9s %-6s %-8s %-11s %-11s\n",
		"route", "harness", "model", "n", "first-pass (95% CI)", "final pass (95% CI)",
		"regr", "mean time", "review", "retries", "checks", "tokens in/out", "first-try in/out")
	writeRow := func(r RouteReport) {
		model := r.Model
		if len(model) > 18 {
			model = model[:15] + "..."
		}
		fmt.Fprintf(out, "%-10s %-9s %-10s %-4d %-22s %-22s %-5d %-9s %-9s %-6d %-8s %-11s %-11s\n",
			r.RouteID, r.Harness, model, r.Attempts,
			r.FirstPassWilson.percent(), r.Pass.percent(), r.Regression,
			meanMS(r), meanReviewMS(r), r.Retries, r.Checks.percent(),
			meanTokens(r.InputTokens, r.InputTokensSeen)+"/"+
				meanTokens(r.OutputTokens, r.OutputTokensSeen),
			meanTokens(r.FirstInputTokens, r.FirstInputSeen)+"/"+
				meanTokens(r.FirstOutputTokens, r.FirstOutputSeen))
	}
	for _, r := range rep.Routes {
		writeRow(r)
	}
	fmt.Fprintln(out)
	writeRow(rep.Total)
	fmt.Fprintln(out, "\nFirst-pass is attempts whose checks passed on the first try (no retry); final pass includes retried successes.")
	fmt.Fprintln(out, "Intervals are 95% Wilson. Regressions count failed checks named regression*; no phase-1 task adds one yet.")
	fmt.Fprintln(out, "Time includes each attempt's agent+check duration; review adds recorded blind-review time in mean time and review columns.")
	fmt.Fprintln(out, "Tokens are per-route means over attempts that reported that field (missing fields stay absent, never zero), all tries vs first try.")
	fmt.Fprintln(out, "Blind-review mapping lives in private-mapping.json; share only the blind/ bundle with reviewers.")
	return nil
}
