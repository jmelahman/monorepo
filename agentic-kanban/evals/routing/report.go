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

// RouteReport summarises all recorded attempts for one route.
type RouteReport struct {
	RouteID      string
	Label        string
	Harness      string
	Model        string
	Attempts     int
	Passed       int
	CheckFailed  int
	AgentFailed  int
	Timeouts     int
	Retries      int
	ChecksPassed int
	ChecksTotal  int
	TotalMS      int64
	InputTokens  int64
	OutputTokens int64
	TokensSeen   int
	Pass         Wilson
	Checks       Wilson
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
		dst.TotalMS += a.DurationMS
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
			dst.InputTokens += *a.Tokens.InputTokens
			dst.TokensSeen++
		}
		if a.Tokens.OutputTokens != nil {
			dst.OutputTokens += *a.Tokens.OutputTokens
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
	out := ResultsReport{Total: total, GeneratedAt: results.GeneratedAt}
	slices.Sort(order)
	for _, id := range order {
		r := *byRoute[id]
		r.Pass = wilson(r.Passed, r.Attempts)
		r.Checks = wilson(r.ChecksPassed, r.ChecksTotal)
		out.Routes = append(out.Routes, r)
	}
	total.Pass = wilson(total.Passed, total.Attempts)
	total.Checks = wilson(total.ChecksPassed, total.ChecksTotal)
	if total.TokensSeen > 0 {
		total.InputTokens /= int64(total.TokensSeen)
		total.OutputTokens /= int64(total.TokensSeen)
	}
	out.BlindItems = len(results.Attempts)
	return out
}

func meanMS(r RouteReport) string {
	if r.Attempts == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1fs", float64(r.TotalMS)/float64(r.Attempts)/1000)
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
	fmt.Fprintf(out, "%-10s %-9s %-10s %-6s %-22s %-9s %-9s %-8s %-8s\n",
		"route", "harness", "model", "n", "task pass (95% CI)", "mean time", "retries", "checks", "tokens in/out")
	for _, r := range rep.Routes {
		model := r.Model
		if len(model) > 18 {
			model = model[:15] + "..."
		}
		fmt.Fprintf(out, "%-10s %-9s %-10s %-6d %-22s %-9s %-9d %-8s %-12s\n",
			r.RouteID, r.Harness, model, r.Attempts, r.Pass.percent(), meanMS(r), r.Retries,
			r.Checks.percent(), fmt.Sprintf("%d/%d", r.InputTokens, r.OutputTokens))
	}
	fmt.Fprintf(out, "\n%-10s %-9s %-10s %-6d %-22s %-9s %-9d %-8s %-12s\n",
		rep.Total.RouteID, "", "", rep.Total.Attempts, rep.Total.Pass.percent(), meanMS(rep.Total), rep.Total.Retries,
		rep.Total.Checks.percent(), fmt.Sprintf("%d/%d", rep.Total.InputTokens, rep.Total.OutputTokens))
	fmt.Fprintln(out, "\nPass is the fraction of attempts whose scripted checks all passed; intervals are 95% Wilson.")
	fmt.Fprintln(out, "Tokens are means per attempt where the harness reported usage (—/0 means unavailable).")
	fmt.Fprintln(out, "Blind-review mapping lives in private-mapping.json; share only the blind/ bundle with reviewers.")
	return nil
}
