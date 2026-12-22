package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
)

// insightsQualityCounts are the quality figures of one group of landed tickets.
type insightsQualityCounts struct {
	LandedTickets            int      `json:"landed_tickets"`
	ReviewedTickets          int      `json:"reviewed_tickets"`
	FirstPassTickets         int      `json:"first_pass_tickets"`
	FirstPassRate            *float64 `json:"first_pass_rate"`
	SendBacks                int      `json:"send_backs"`
	FollowUpTickets          int      `json:"follow_up_tickets"`
	FollowUpFixedTickets     int      `json:"follow_up_fixed_tickets"`
	FollowUpRate             *float64 `json:"follow_up_rate"`
	FollowUpOpenTickets      int      `json:"follow_up_open_tickets"`
	FollowUpOpenFixedTickets int      `json:"follow_up_open_fixed_tickets"`
	Reviewers                []struct {
		Reviewer string `json:"reviewer"`
		Reviews  int    `json:"reviews"`
	} `json:"reviewers"`
}

type insightsQualityReport struct {
	DirectorReviewsSince *time.Time `json:"director_reviews_since"`
	insightsQualityCounts
	Models []struct {
		Model       string   `json:"model"`
		Attribution string   `json:"attribution"`
		Harnesses   []string `json:"harnesses"`
		insightsQualityCounts
	} `json:"models"`
}

type insightsTrendsReport struct {
	Bucket  string `json:"bucket"`
	Buckets []struct {
		Start              string   `json:"start"`
		LandedTickets      int      `json:"landed_tickets"`
		ReviewedTickets    int      `json:"reviewed_tickets"`
		FirstPassTickets   int      `json:"first_pass_tickets"`
		DoneTickets        int      `json:"done_tickets"`
		LandedCommits      int      `json:"landed_commits"`
		WorkerSeconds      int64    `json:"worker_seconds"`
		MedianCycleSeconds *float64 `json:"median_cycle_seconds"`
	} `json:"buckets"`
}

type insightsReport struct {
	GeneratedAt time.Time `json:"generated_at"`
	Window      struct {
		Hours   int       `json:"hours"`
		Since   time.Time `json:"since"`
		Until   time.Time `json:"until"`
		BoardID int64     `json:"board_id,omitempty"`
		Scope   string    `json:"scope,omitempty"`
	} `json:"window"`
	Throughput struct {
		DoneTickets              int      `json:"done_tickets"`
		DonePerHour              float64  `json:"done_per_hour"`
		LandedCommits            int      `json:"landed_commits"`
		DoingToDoneTickets       int      `json:"doing_to_done_tickets"`
		MedianDoingToDoneSeconds *float64 `json:"median_doing_to_done_seconds,omitempty"`
	} `json:"throughput"`
	Spend struct {
		Scope      string `json:"scope,omitempty"`
		WindowDays int    `json:"window_days"`
		Harnesses  []struct {
			ID          string `json:"id"`
			Source      string `json:"source,omitempty"`
			PercentOnly bool   `json:"percent_only,omitempty"`
			Tokens      *struct {
				Total int64 `json:"total"`
			} `json:"tokens,omitempty"`
			CostUSD        *float64   `json:"cost_usd,omitempty"`
			WeeklyPercent  *float64   `json:"weekly_percent,omitempty"`
			SessionPercent *float64   `json:"session_percent,omitempty"`
			MonthlyPercent *float64   `json:"monthly_percent,omitempty"`
			WeeklyResetsAt *time.Time `json:"weekly_resets_at,omitempty"`
			SessionResets  *time.Time `json:"session_resets_at,omitempty"`
			LastSeenAt     *time.Time `json:"last_seen_at,omitempty"`
		} `json:"harnesses"`
	} `json:"spend"`
	Quality    insightsQualityReport `json:"quality"`
	Trends     insightsTrendsReport  `json:"trends"`
	Efficiency struct {
		LandedTickets              int      `json:"landed_tickets"`
		TimeoutTickets             int      `json:"timeout_tickets"`
		TimeoutRate                *float64 `json:"timeout_rate,omitempty"`
		MedianDoingToReviewSeconds *float64 `json:"median_doing_to_review_seconds,omitempty"`
		DoingToReviewTickets       int      `json:"doing_to_review_tickets"`
		MedianReviewToDoneSeconds  *float64 `json:"median_review_to_done_seconds,omitempty"`
		ReviewToDoneTickets        int      `json:"review_to_done_tickets"`
		Exceptions                 []struct {
			Metric      string   `json:"metric"`
			Current     float64  `json:"current"`
			Baseline    float64  `json:"baseline"`
			Delta       float64  `json:"delta"`
			CurrentN    int      `json:"current_n"`
			BaselineN   int      `json:"baseline_n"`
			TicketSlugs []string `json:"ticket_slugs"`
		} `json:"exceptions"`
	} `json:"efficiency"`
	Workforce struct {
		WorkerSeconds   int64   `json:"worker_seconds"`
		WorkerHours     float64 `json:"worker_hours"`
		SessionsStarted int     `json:"sessions_started"`
		SessionsStopped int     `json:"sessions_stopped"`
		Harnesses       []struct {
			ID    string `json:"id"`
			Used  int    `json:"used"`
			Limit *int   `json:"limit,omitempty"`
		} `json:"harnesses"`
	} `json:"workforce"`
	Reliability struct {
		Scope                     string `json:"scope,omitempty"`
		ErrorBoardID              int64  `json:"error_board_id,omitempty"`
		ErrorTicketsFiled         int    `json:"error_tickets_filed"`
		ErrorTicketsClosedAsNoise int    `json:"error_tickets_closed_as_noise"`
	} `json:"reliability"`
	Decision insightsDecisionReport `json:"decision"`
}

type insightsDecisionReport struct {
	Scope        string   `json:"scope,omitempty"`
	Calls        int      `json:"calls"`
	Errors       int      `json:"errors"`
	Applied      int      `json:"applied"`
	HitRate      *float64 `json:"hit_rate,omitempty"`
	LatencyP95MS *int64   `json:"latency_p95_ms,omitempty"`
	Sites        []struct {
		CallSite     string   `json:"call_site"`
		Calls        int      `json:"calls"`
		Errors       int      `json:"errors"`
		Applied      int      `json:"applied"`
		HitRate      *float64 `json:"hit_rate,omitempty"`
		LatencyP95MS *int64   `json:"latency_p95_ms,omitempty"`
	} `json:"sites"`
	QueueDepth struct {
		Samples int      `json:"samples"`
		Mean    *float64 `json:"mean,omitempty"`
		Max     int      `json:"max"`
	} `json:"queue_depth"`
	Outcomes struct {
		SkimCalls             int      `json:"skim_calls"`
		SkimChangesNeeded     int      `json:"skim_changes_needed"`
		SkimChangesNeededRate *float64 `json:"skim_changes_needed_rate,omitempty"`
		WakeCalls             int      `json:"wake_calls"`
		WakeNoise             int      `json:"wake_noise"`
		WakeNoiseRate         *float64 `json:"wake_noise_rate,omitempty"`
	} `json:"outcomes"`
}

func insightsCmd() *cobra.Command {
	var (
		serverURL string
		hours     int
		boardID   int64
		asJSON    bool
	)
	cmd := &cobra.Command{
		Use:   "insights",
		Short: "Show throughput, spend, quality, workforce, reliability, and decision-model metrics",
		Long: `Show a business-insights report computed from local kanban data.

Aggregates ticket moves, landed commits, review verdicts, session time, local
harness usage, Errors-board tickets, and recorded decision-model calls. Two
tables follow: quality by the model that did the work, and the trend per day
(per week for windows over 31 days). Read-only. --board limits board-derived
metrics to one board; local spend, reliability and decision calls are always
global.

In the quality table, "first pass" is the reviewed tickets that were never sent
back, by the auto-review or the director. "Follow-up fix" is the tickets where a
fix commit from another ticket changed at least 5 of their lines within 7 days
of landing. Tickets younger than that are counted apart, "so far".`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := client.New(resolveURL(cmd, serverURL), nil).Insights(cmd.Context(), hours, boardID)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				var v any
				if err := json.Unmarshal(raw, &v); err != nil {
					return err
				}
				return writeJSONOut(out, v)
			}
			var report insightsReport
			if err := json.Unmarshal(raw, &report); err != nil {
				return err
			}
			formatInsights(out, report)
			return nil
		},
	}
	addServerFlag(cmd, &serverURL)
	cmd.Flags().IntVar(&hours, "hours", 24, "Window in hours")
	cmd.Flags().Int64Var(&boardID, "board", 0, "Limit board-derived metrics to this board id (default: all boards)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

func formatInsights(w io.Writer, r insightsReport) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	win := fmt.Sprintf("%dh (%s → %s)", r.Window.Hours, r.Window.Since.Format(time.RFC3339), r.Window.Until.Format(time.RFC3339))
	if r.Window.BoardID != 0 {
		win += fmt.Sprintf(" board %d", r.Window.BoardID)
	} else if r.Window.Scope == "server" || r.Window.Scope == "" {
		win += " server-wide (all boards)"
	}
	fmt.Fprintf(tw, "Window\t%s\n", win)
	fmt.Fprintf(tw, "Tickets done\t%d (%.2f/hour)\n", r.Throughput.DoneTickets, r.Throughput.DonePerHour)

	fmt.Fprintf(tw, "Landed commits\t%d\n", r.Throughput.LandedCommits)
	median := "n/a"
	if r.Throughput.MedianDoingToDoneSeconds != nil {
		median = fmt.Sprintf("%s (n=%d)", formatSeconds(*r.Throughput.MedianDoingToDoneSeconds), r.Throughput.DoingToDoneTickets)
	}
	fmt.Fprintf(tw, "Median Doing→Done\t%s\n", median)

	spendScope := r.Spend.Scope
	if spendScope == "" {
		spendScope = "machine-wide"
	}
	fmt.Fprintf(tw, "Spend scope\tglobal (%s)\n", spendScope)
	for _, h := range r.Spend.Harnesses {
		label := "Spend " + h.ID
		if h.PercentOnly {
			pct := make([]string, 0, 2)
			if h.WeeklyPercent != nil {
				pct = append(pct, fmt.Sprintf("weekly %.1f%%", *h.WeeklyPercent))
			}
			if h.SessionPercent != nil {
				pct = append(pct, fmt.Sprintf("session %.1f%%", *h.SessionPercent))
			}
			if h.MonthlyPercent != nil {
				pct = append(pct, fmt.Sprintf("monthly %.1f%%", *h.MonthlyPercent))
			}
			if len(pct) == 0 {
				fmt.Fprintf(tw, "%s\tunavailable (percent-only, no tokens)\n", label)
			} else {
				fmt.Fprintf(tw, "%s\t%s (percent-only, no tokens)\n", label, strings.Join(pct, ", "))
			}
			continue
		}
		parts := make([]string, 0, 3)
		if h.Tokens != nil {
			parts = append(parts, formatTokens(h.Tokens.Total)+" tokens")
		}
		if h.CostUSD != nil {
			parts = append(parts, fmt.Sprintf("$%.2f", *h.CostUSD))
		}
		if h.Source != "" {
			parts = append(parts, "source "+h.Source)
		}
		if len(parts) == 0 {
			parts = append(parts, "unavailable")
		}
		fmt.Fprintf(tw, "%s\t%s\n", label, strings.Join(parts, ", "))
	}

	eff := r.Efficiency
	rate := func(p *float64) string {
		if p == nil {
			return "n/a"
		}
		return fmt.Sprintf("%.1f%%", *p*100)
	}
	medianText := func(sec *float64, n int) string {
		if sec == nil {
			return "n/a"
		}
		return fmt.Sprintf("%s (n=%d)", formatSeconds(*sec), n)
	}
	fmt.Fprintf(tw, "Efficiency\t%d landed tickets\n", eff.LandedTickets)
	fmt.Fprintf(tw, "Review timeout\t%s (%d/%d)\n", rate(eff.TimeoutRate), eff.TimeoutTickets, eff.LandedTickets)
	fmt.Fprintf(tw, "Doing→Review\t%s\n", medianText(eff.MedianDoingToReviewSeconds, eff.DoingToReviewTickets))
	fmt.Fprintf(tw, "Review→Done\t%s\n", medianText(eff.MedianReviewToDoneSeconds, eff.ReviewToDoneTickets))
	for _, ex := range eff.Exceptions {
		slugs := strings.Join(ex.TicketSlugs, ", ")
		fmt.Fprintf(tw, "Exception %s\t%s → %s (n %d → %d; delta %s; %s)\n",
			ex.Metric, formatEfficiencyValue(ex.Metric, ex.Baseline), formatEfficiencyValue(ex.Metric, ex.Current),
			ex.BaselineN, ex.CurrentN, formatEfficiencyValue(ex.Metric, ex.Delta), slugs)
	}
	fmt.Fprintf(tw, "Worker-hours\t%.2fh (%d started, %d stopped)\n",
		r.Workforce.WorkerHours, r.Workforce.SessionsStarted, r.Workforce.SessionsStopped)
	for _, h := range r.Workforce.Harnesses {
		if h.Limit != nil && *h.Limit == 0 {
			fmt.Fprintf(tw, "Harness %s\t%d used (0 capacity)\n", h.ID, h.Used)
		} else if h.Limit != nil {
			fmt.Fprintf(tw, "Harness %s\t%d/%d used/cap\n", h.ID, h.Used, *h.Limit)
		} else {
			fmt.Fprintf(tw, "Harness %s\t%d used (uncapped)\n", h.ID, h.Used)
		}
	}
	relScope := r.Reliability.Scope
	if relScope == "" {
		relScope = "server-wide"
	}
	rel := fmt.Sprintf("%d filed, %d closed as noise (global (%s", r.Reliability.ErrorTicketsFiled, r.Reliability.ErrorTicketsClosedAsNoise, relScope)
	if r.Reliability.ErrorBoardID != 0 {
		rel += fmt.Sprintf(", board %d", r.Reliability.ErrorBoardID)
	}
	rel += ")"
	fmt.Fprintf(tw, "Reliability\t%s\n", rel)
	formatDecision(tw, r.Decision, rate)
	_ = tw.Flush()
	formatQuality(w, r.Quality)
	formatTrends(w, r.Trends)
}

// formatQuality prints one row per model that did the work, then the total.
func formatQuality(w io.Writer, q insightsQualityReport) {
	if q.LandedTickets == 0 {
		return
	}
	fmt.Fprintln(w, "\nQuality by model, over landed tickets")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Model\tLanded\tFirst pass\tSent back\tFollow-up fix\tReviewed by")
	row := func(name string, c insightsQualityCounts) {
		firstPass, sentBack := "not reviewed", "-"
		if c.FirstPassRate != nil {
			firstPass = rateOf(*c.FirstPassRate, c.FirstPassTickets, c.ReviewedTickets)
			sentBack = fmt.Sprintf("%d×", c.SendBacks)
		}
		var fixes []string
		if c.FollowUpRate != nil {
			fixes = append(fixes, rateOf(*c.FollowUpRate, c.FollowUpFixedTickets, c.FollowUpTickets))
		}
		if c.FollowUpOpenTickets > 0 {
			fixes = append(fixes, fmt.Sprintf("%d/%d so far", c.FollowUpOpenFixedTickets, c.FollowUpOpenTickets))
		}
		if len(fixes) == 0 {
			fixes = []string{"unknown"}
		}
		reviewers := make([]string, 0, len(c.Reviewers))
		for _, v := range c.Reviewers {
			reviewers = append(reviewers, fmt.Sprintf("%s %d", cmp.Or(v.Reviewer, "unknown model"), v.Reviews))
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\t%s\n", name, c.LandedTickets, firstPass, sentBack,
			strings.Join(fixes, ", "), cmp.Or(strings.Join(reviewers, ", "), "-"))
	}
	for _, m := range q.Models {
		name := m.Model
		switch m.Attribution {
		case "requested":
			name += " (requested)"
		case "mixed":
			name = "Several models"
		case "unknown":
			name = "Unknown"
			if len(m.Harnesses) > 0 {
				name += " (" + strings.Join(m.Harnesses, ", ") + ")"
			}
		}
		row(name, m.insightsQualityCounts)
	}
	row("All", q.insightsQualityCounts)
	_ = tw.Flush()
	if q.DirectorReviewsSince != nil {
		fmt.Fprintf(w, "Director reviews count from %s.\n", q.DirectorReviewsSince.Format(time.DateOnly))
	}
}

func rateOf(rate float64, n, of int) string {
	return fmt.Sprintf("%.0f%% (%d/%d)", rate*100, n, of)
}

// formatTrends prints the trend, one row per day or week.
func formatTrends(w io.Writer, t insightsTrendsReport) {
	if len(t.Buckets) == 0 {
		return
	}
	heading, column := "Daily trend", "Day (UTC)"
	if t.Bucket == "week" {
		heading, column = "Weekly trend", "Week from (UTC)"
	}
	fmt.Fprintln(w, "\n"+heading)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, column+"\tDone\tLanded\tCommits\tFirst pass\tDoing→Done\tWorker-hours")
	for _, b := range t.Buckets {
		firstPass, cycle := "-", "-"
		if b.ReviewedTickets > 0 {
			firstPass = rateOf(float64(b.FirstPassTickets)/float64(b.ReviewedTickets), b.FirstPassTickets, b.ReviewedTickets)
		}
		if b.MedianCycleSeconds != nil {
			cycle = formatSeconds(*b.MedianCycleSeconds)
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\t%s\t%.1f\n",
			b.Start, b.DoneTickets, b.LandedTickets, b.LandedCommits, firstPass, cycle, float64(b.WorkerSeconds)/3600)
	}
	_ = tw.Flush()
}

// formatDecision prints the decision-model section: hit rate and p95 latency
// overall and per call site, notice-queue depth at scoring time, and the
// skim → CHANGES NEEDED and wake → noise outcome joins.
func formatDecision(tw io.Writer, d insightsDecisionReport, rate func(*float64) string) {
	scope := d.Scope
	if scope == "" {
		scope = "server-wide"
	}
	p95 := func(ms *int64) string {
		if ms == nil {
			return "n/a"
		}
		return (time.Duration(*ms) * time.Millisecond).String()
	}
	fmt.Fprintf(tw, "Decision calls\t%d, %d applied (hit rate %s), %d errors, p95 %s (global (%s))\n",
		d.Calls, d.Applied, rate(d.HitRate), d.Errors, p95(d.LatencyP95MS), scope)
	for _, s := range d.Sites {
		fmt.Fprintf(tw, "Decision %s\t%d, %d applied (hit rate %s), %d errors, p95 %s\n",
			s.CallSite, s.Calls, s.Applied, rate(s.HitRate), s.Errors, p95(s.LatencyP95MS))
	}
	if q := d.QueueDepth; q.Samples > 0 && q.Mean != nil {
		fmt.Fprintf(tw, "Decision queue depth\tmean %.1f, max %d (n=%d)\n", *q.Mean, q.Max, q.Samples)
	}
	o := d.Outcomes
	fmt.Fprintf(tw, "Skim → changes needed\t%s (%d/%d)\n", rate(o.SkimChangesNeededRate), o.SkimChangesNeeded, o.SkimCalls)
	fmt.Fprintf(tw, "Wake → noise\t%s (%d/%d)\n", rate(o.WakeNoiseRate), o.WakeNoise, o.WakeCalls)
}

func formatEfficiencyValue(metric string, value float64) string {
	switch {
	case strings.HasSuffix(metric, "_rate"):
		return fmt.Sprintf("%.1f%%", value*100)
	case strings.HasSuffix(metric, "_seconds"):
		return formatSeconds(value)
	default:
		return strconv.FormatFloat(value, 'f', 2, 64)
	}
}

func formatSeconds(sec float64) string {
	d := time.Duration(sec * float64(time.Second)).Round(time.Second)
	if d <= 0 {
		return "0s"
	}
	return d.String()
}

func formatTokens(n int64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	}
	return strconv.FormatInt(n, 10)
}
