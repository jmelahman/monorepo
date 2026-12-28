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

	"github.com/jmelahman/kanban/internal/api"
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
		Start            string `json:"start"`
		LandedTickets    int    `json:"landed_tickets"`
		ReviewedTickets  int    `json:"reviewed_tickets"`
		FirstPassTickets int    `json:"first_pass_tickets"`
		DoneTickets      int    `json:"done_tickets"`
		LandedCommits    int    `json:"landed_commits"`
		WorkerSeconds    int64  `json:"worker_seconds"`
	} `json:"buckets"`
}

type insightsTimeSummary struct {
	Tickets              int      `json:"tickets"`
	MedianSeconds        *float64 `json:"median_seconds"`
	WorkingTickets       int      `json:"working_tickets"`
	MedianWorkingSeconds *float64 `json:"median_working_seconds"`
	TotalSeconds         int64    `json:"total_seconds"`
	Parts                struct {
		WorkingSeconds int64 `json:"working_seconds"`
		QueuedSeconds  int64 `json:"queued_seconds"`
		JobSeconds     int64 `json:"job_seconds"`
		WaitingSeconds int64 `json:"waiting_seconds"`
		ReviewSeconds  int64 `json:"review_seconds"`
		UnknownSeconds int64 `json:"unknown_seconds"`
	} `json:"parts"`
}

type insightsTimeOverall struct {
	insightsTimeSummary
	Mix []struct {
		Model   string `json:"model"`
		Tickets int    `json:"tickets"`
	} `json:"mix"`
	Sizes []struct {
		Size    string `json:"size"`
		Tickets int    `json:"tickets"`
	} `json:"sizes"`
}

type insightsTimeReport struct {
	MinGroupTickets int                 `json:"min_group_tickets"`
	All             insightsTimeOverall `json:"all"`
	Previous        insightsTimeOverall `json:"previous"`
	Groups          []struct {
		Board string `json:"board"`
		Model string `json:"model"`
		Size  string `json:"size"`
		insightsTimeSummary
		Previous *insightsTimeSummary `json:"previous"`
	} `json:"groups"`
	HiddenTickets       int `json:"hidden_tickets"`
	UnsizedTickets      int `json:"unsized_tickets"`
	UnknownModelTickets int `json:"unknown_model_tickets"`
	MixedModelTickets   int `json:"mixed_model_tickets"`
}

type insightsReport struct {
	KPIs        insightsKPIs `json:"kpis"`
	GeneratedAt time.Time    `json:"generated_at"`
	Window      struct {
		Hours   int       `json:"hours"`
		Since   time.Time `json:"since"`
		Until   time.Time `json:"until"`
		BoardID int64     `json:"board_id,omitempty"`
		Scope   string    `json:"scope,omitempty"`
	} `json:"window"`
	Throughput struct {
		DoneTickets   int     `json:"done_tickets"`
		DonePerHour   float64 `json:"done_per_hour"`
		LandedCommits int     `json:"landed_commits"`
	} `json:"throughput"`
	Time  insightsTimeReport `json:"time"`
	Cost  api.InsightsCost   `json:"cost"`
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
		LandedTickets  int      `json:"landed_tickets"`
		TimeoutTickets int      `json:"timeout_tickets"`
		TimeoutRate    *float64 `json:"timeout_rate,omitempty"`
		Exceptions     []struct {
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
	Friction insightsFrictionReport `json:"friction"`
}

type insightsFrictionCounts struct {
	Reports            int      `json:"reports"`
	Minutes            int      `json:"minutes"`
	UnestimatedReports int      `json:"unestimated_reports"`
	ReportsPerHour     *float64 `json:"reports_per_hour"`
	MinutesPerHour     *float64 `json:"minutes_per_hour"`
}

type insightsFrictionPeriod struct {
	Since       time.Time `json:"since"`
	Until       time.Time `json:"until"`
	WorkerHours float64   `json:"worker_hours"`
	Recording   string    `json:"recording"`
	insightsFrictionCounts
}

type insightsFrictionReport struct {
	MinWorkerHours float64    `json:"min_worker_hours"`
	RecordedSince  *time.Time `json:"recorded_since"`
	Days           []struct {
		Day         string  `json:"day"`
		WorkerHours float64 `json:"worker_hours"`
		Recording   string  `json:"recording"`
		insightsFrictionCounts
		Categories []struct {
			Category string `json:"category"`
			insightsFrictionCounts
		} `json:"categories"`
	} `json:"days"`
	Fixes []struct {
		Board    string                 `json:"board"`
		Ticket   string                 `json:"ticket"`
		Title    string                 `json:"title"`
		LandedAt time.Time              `json:"landed_at"`
		Status   string                 `json:"status"`
		Before   insightsFrictionPeriod `json:"before"`
		After    insightsFrictionPeriod `json:"after"`
	} `json:"fixes"`
}

type insightsDecisionSiteReport struct {
	CallSite     string   `json:"call_site"`
	Model        string   `json:"model,omitempty"`
	Calls        int      `json:"calls"`
	Answered     int      `json:"answered"`
	Timeouts     int      `json:"timeouts"`
	Errors       int      `json:"errors"`
	Applied      int      `json:"applied"`
	HitRate      *float64 `json:"hit_rate,omitempty"`
	AnsweredRate *float64 `json:"answered_rate,omitempty"`
	LatencyP95MS *int64   `json:"latency_p95_ms,omitempty"`
	Reviewed     int      `json:"reviewed"`
	Correct      int      `json:"correct"`
	Wrong        int      `json:"wrong"`
	Unsure       int      `json:"unsure"`
	Accuracy     *float64 `json:"accuracy,omitempty"`
}

type insightsDecisionReport struct {
	Scope           string                       `json:"scope,omitempty"`
	ConfiguredModel string                       `json:"configured_model,omitempty"`
	MinReviewed     int                          `json:"min_reviewed,omitempty"`
	Calls           int                          `json:"calls"`
	Answered        int                          `json:"answered"`
	Timeouts        int                          `json:"timeouts"`
	Errors          int                          `json:"errors"`
	Applied         int                          `json:"applied"`
	HitRate         *float64                     `json:"hit_rate,omitempty"`
	AnsweredRate    *float64                     `json:"answered_rate,omitempty"`
	LatencyP95MS    *int64                       `json:"latency_p95_ms,omitempty"`
	Sites           []insightsDecisionSiteReport `json:"sites"`
	OtherModels     []insightsDecisionSiteReport `json:"other_models,omitempty"`
	QueueDepth      struct {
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

It opens with the five KPIs, each against the period before and its target. A
KPI says "too early to tell", and why, when there is too little data, no full
earlier period, or the way of counting changed.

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
	cmd.AddCommand(insightsTargetsCmd())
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
	formatKPIs(tw, r.KPIs)
	fmt.Fprintf(tw, "Tickets done\t%d (%.2f/hour)\n", r.Throughput.DoneTickets, r.Throughput.DonePerHour)

	fmt.Fprintf(tw, "Landed commits\t%d\n", r.Throughput.LandedCommits)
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
	fmt.Fprintf(tw, "Efficiency\t%d landed tickets\n", eff.LandedTickets)
	fmt.Fprintf(tw, "Review timeout\t%s (%d/%d)\n", rate(eff.TimeoutRate), eff.TimeoutTickets, eff.LandedTickets)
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
	formatTime(w, r.Time)
	formatCost(w, r.Cost)
	formatQuality(w, r.Quality)
	formatFrictionInsights(w, r.Friction)
	formatTrends(w, r.Trends)
}

func frictionMinutesText(c insightsFrictionCounts) string {
	switch {
	case c.Minutes > 0 && c.UnestimatedReports > 0:
		return fmt.Sprintf("%dm (+%d no min)", c.Minutes, c.UnestimatedReports)
	case c.Minutes > 0:
		return fmt.Sprintf("%dm", c.Minutes)
	case c.UnestimatedReports > 0:
		return fmt.Sprintf("%d no min", c.UnestimatedReports)
	default:
		return "0m"
	}
}

func frictionHoursText(hours float64, recording string) string {
	switch recording {
	case "before":
		return "before recording"
	case "partial":
		return fmt.Sprintf("%.1fh (partial)", hours)
	default:
		return fmt.Sprintf("%.1fh", hours)
	}
}

func frictionRateText(c insightsFrictionCounts, recording string) string {
	if recording != "complete" || c.ReportsPerHour == nil {
		return "-"
	}
	if c.MinutesPerHour == nil {
		return fmt.Sprintf("%.2f/h", *c.ReportsPerHour)
	}
	return fmt.Sprintf("%.2f/h, %.1fm/h", *c.ReportsPerHour, *c.MinutesPerHour)
}

func frictionFixStatusText(status string) string {
	switch status {
	case "before_recording":
		return "before recording"
	case "too_early":
		return "too early"
	case "recurred":
		return "recurred"
	case "no_recurrence":
		return "none linked since"
	default:
		return status
	}
}

func formatFrictionInsights(w io.Writer, f insightsFrictionReport) {
	if len(f.Days) == 0 && len(f.Fixes) == 0 {
		return
	}
	fmt.Fprintln(w, "\nFriction")
	if len(f.Days) > 0 {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "Day (UTC)\tCategory\tReports\tMinutes\tWorker-hours\tPer worker-hour")
		for _, d := range f.Days {
			hours := frictionHoursText(d.WorkerHours, d.Recording)
			if len(d.Categories) == 0 {
				fmt.Fprintf(tw, "%s\t-\t0\t0m\t%s\t%s\n", d.Day, hours, frictionRateText(d.insightsFrictionCounts, d.Recording))
				continue
			}
			for _, c := range d.Categories {
				fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\n", d.Day, c.Category, c.Reports, frictionMinutesText(c.insightsFrictionCounts), hours, frictionRateText(c.insightsFrictionCounts, d.Recording))
			}
		}
		_ = tw.Flush()
	}
	if len(f.Fixes) > 0 {
		fmt.Fprintln(w, "\nFriction fixes")
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "Fix\tLanded (UTC)\tBefore\tAfter\tStatus")
		for _, fix := range f.Fixes {
			fmtPeriod := func(p insightsFrictionPeriod) string {
				return fmt.Sprintf("%d rep, %s / %s", p.Reports, frictionMinutesText(p.insightsFrictionCounts), frictionHoursText(p.WorkerHours, p.Recording))
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", fix.Ticket, fix.LandedAt.UTC().Format("2006-01-02 15:04"), fmtPeriod(fix.Before), fmtPeriod(fix.After), frictionFixStatusText(fix.Status))
		}
		_ = tw.Flush()
	}
	var notes []string
	if f.RecordedSince != nil {
		notes = append(notes, "all-harness turns recorded since "+f.RecordedSince.UTC().Format("2006-01-02"))
	}
	if f.MinWorkerHours > 0 {
		notes = append(notes, fmt.Sprintf("fixes judged after %.0fh before and after", f.MinWorkerHours))
	}
	if len(notes) > 0 {
		fmt.Fprintf(w, "%s.\n", strings.Join(notes, "; "))
	}
}

// formatTime prints how Doing → Done time was spent, this window beside the
// one before, then the groups that compare like with like.
func formatTime(w io.Writer, t insightsTimeReport) {
	if t.All.Tickets == 0 {
		return
	}
	fmt.Fprintln(w, "\nTime from Doing to Done")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "\tThis window\tWindow before")
	row := func(label string, value func(insightsTimeOverall) string) {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", label, value(t.All), value(t.Previous))
	}
	row("Tickets", func(o insightsTimeOverall) string { return strconv.Itoa(o.Tickets) })
	row("Median", func(o insightsTimeOverall) string { return optionalSeconds(o.MedianSeconds) })
	row("Median working", func(o insightsTimeOverall) string {
		return fmt.Sprintf("%s (n=%d)", optionalSeconds(o.MedianWorkingSeconds), o.WorkingTickets)
	})
	share := func(label string, part func(insightsTimeOverall) int64) {
		row(label, func(o insightsTimeOverall) string { return shareOf(part(o), o.TotalSeconds) })
	}
	share("Working", func(o insightsTimeOverall) int64 { return o.Parts.WorkingSeconds })
	share("Queued for a job", func(o insightsTimeOverall) int64 { return o.Parts.QueuedSeconds })
	share("Job running", func(o insightsTimeOverall) int64 { return o.Parts.JobSeconds })
	share("Waiting for user or limit", func(o insightsTimeOverall) int64 { return o.Parts.WaitingSeconds })
	share("Waiting for review", func(o insightsTimeOverall) int64 { return o.Parts.ReviewSeconds })
	share("Unknown", func(o insightsTimeOverall) int64 { return o.Parts.UnknownSeconds })
	row("Models", func(o insightsTimeOverall) string {
		parts := make([]string, 0, len(o.Mix))
		for _, m := range o.Mix {
			parts = append(parts, fmt.Sprintf("%s %d", m.Model, m.Tickets))
		}
		return cmp.Or(strings.Join(parts, ", "), "-")
	})
	row("Sizes", func(o insightsTimeOverall) string {
		parts := make([]string, 0, len(o.Sizes))
		for _, s := range o.Sizes {
			parts = append(parts, fmt.Sprintf("%s %d", s.Size, s.Tickets))
		}
		return cmp.Or(strings.Join(parts, ", "), "-")
	})
	_ = tw.Flush()

	if len(t.Groups) > 0 {
		fmt.Fprintf(w, "\nBy board, model and size (groups of %d or more; window before in brackets)\n", t.MinGroupTickets)
		tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "Board\tModel\tSize\tTickets\tDoing→Done\tMedian working\tQueued for a job")
		for _, g := range t.Groups {
			tickets := strconv.Itoa(g.Tickets)
			median, working := optionalSeconds(g.MedianSeconds), optionalSeconds(g.MedianWorkingSeconds)
			queued := shareOf(g.Parts.QueuedSeconds, g.TotalSeconds)
			if was := g.Previous; was != nil {
				tickets += fmt.Sprintf(" (%d)", was.Tickets)
				median += fmt.Sprintf(" (%s)", optionalSeconds(was.MedianSeconds))
				working += fmt.Sprintf(" (%s)", optionalSeconds(was.MedianWorkingSeconds))
				queued += fmt.Sprintf(" (%s)", shareOf(was.Parts.QueuedSeconds, was.TotalSeconds))
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", g.Board, g.Model, g.Size, tickets, median, working, queued)
		}
		_ = tw.Flush()
	}
	fmt.Fprintf(w, "Not in a group: %d in groups under %d, %d unsized, %d of unknown model, %d of several models.\n",
		t.HiddenTickets, t.MinGroupTickets, t.UnsizedTickets, t.UnknownModelTickets, t.MixedModelTickets)
}

// formatCost prints what Done tickets cost at list prices, this window beside
// the one before, then by model and size and by week.
func formatCost(w io.Writer, c api.InsightsCost) {
	agents := c.Agents.CostUSD != nil || c.Agents.UnpricedTokens > 0
	if c.PricesChecked == "" || c.All.Tickets == 0 && !agents {
		return
	}
	fmt.Fprintf(w, "\nEstimated cost of Done tickets, at public API list prices checked %s (not what you pay on a subscription)\n", c.PricesChecked)
	median := func(s api.InsightsCostSummary) string {
		switch {
		case s.MedianUSD != nil:
			return formatDollars(*s.MedianUSD)
		case s.MedianNewTokens != nil:
			return formatTokens(int64(*s.MedianNewTokens)) + " new tokens"
		}
		return "-"
	}
	total := func(s api.InsightsCostSummary) string {
		if s.PricedTickets == 0 {
			return "-"
		}
		return formatDollars(s.TotalUSD)
	}
	usage := func(u api.UsageTotals) string {
		if u.CostUSD == nil && u.UnpricedTokens == 0 {
			return formatDollars(0)
		}
		return usageCostText(u, false)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "\tThis window\tWindow before")
	row := func(label string, value func(api.InsightsCostSummary) string) {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", label, value(c.All), value(c.Previous))
	}
	row("Median ticket", median)
	row("Total", total)
	row("Automatic reviews in that", func(s api.InsightsCostSummary) string { return formatDollars(s.ReviewsUSD) })
	row("Tickets with full figures", func(s api.InsightsCostSummary) string {
		return fmt.Sprintf("%d of %d (%s)", s.PricedTickets, s.Tickets, shareOf(int64(s.PricedTickets), int64(s.Tickets)))
	})
	row("Left out", func(s api.InsightsCostSummary) string {
		return fmt.Sprintf("%d partly known, %d unknown, %d without a list price", s.PartialTickets, s.UnknownTickets, s.UnpricedTickets)
	})
	before := "-"
	if c.Agents.Previous != nil {
		before = usage(*c.Agents.Previous)
	} else if c.Agents.RecordedSince != nil {
		before = "recorded since " + c.Agents.RecordedSince.UTC().Format(time.DateOnly)
	}
	fmt.Fprintf(tw, "Directors and staff agents, on no ticket\t%s\t%s\n", usage(c.Agents.UsageTotals), before)
	_ = tw.Flush()

	few := func(s api.InsightsCostSummary) string {
		if s.PricedTickets < c.MinGroupTickets {
			return "  (few)"
		}
		return ""
	}
	if len(c.Groups) > 0 {
		fmt.Fprintf(w, "\nBy model and size (window before in brackets; \"few\" is under %d tickets with full figures)\n", c.MinGroupTickets)
		tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "Model\tSize\tTickets\tFull figures\tMedian\tTotal")
		for _, g := range c.Groups {
			value := func(text func(api.InsightsCostSummary) string) string {
				if g.Previous == nil {
					return text(g.InsightsCostSummary)
				}
				return fmt.Sprintf("%s (%s)", text(g.InsightsCostSummary), text(*g.Previous))
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s%s\n", g.Model, g.Size,
				value(func(s api.InsightsCostSummary) string { return strconv.Itoa(s.Tickets) }),
				value(func(s api.InsightsCostSummary) string { return strconv.Itoa(s.PricedTickets) }),
				value(median), value(total), few(g.InsightsCostSummary))
		}
		_ = tw.Flush()
	}
	if len(c.Weeks) > 0 {
		fmt.Fprintln(w, "\nBy week (median per size, with how many tickets)")
		tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "Week from\tTickets\tFull figures\tMedian\tS\tM\tL\tTotal")
		for _, k := range c.Weeks {
			fmt.Fprintf(tw, "%s\t%d\t%d\t%s", k.Since.UTC().Format(time.DateOnly), k.Tickets, k.PricedTickets, median(k.InsightsCostSummary))
			for _, s := range k.Sizes {
				if s.MedianUSD == nil {
					fmt.Fprint(tw, "\t-")
				} else {
					fmt.Fprintf(tw, "\t%s (%d)", formatDollars(*s.MedianUSD), s.PricedTickets)
				}
			}
			fmt.Fprintf(tw, "\t%s%s\n", total(k.InsightsCostSummary), few(k.InsightsCostSummary))
		}
		_ = tw.Flush()
	}
}

func optionalSeconds(sec *float64) string {
	if sec == nil {
		return "-"
	}
	return formatSeconds(*sec)
}

func shareOf(part, total int64) string {
	if total <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", float64(part)*100/float64(total))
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
	fmt.Fprintln(tw, column+"\tDone\tLanded\tCommits\tFirst pass\tWorker-hours")
	for _, b := range t.Buckets {
		firstPass := "-"
		if b.ReviewedTickets > 0 {
			firstPass = rateOf(float64(b.FirstPassTickets)/float64(b.ReviewedTickets), b.FirstPassTickets, b.ReviewedTickets)
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\t%.1f\n",
			b.Start, b.DoneTickets, b.LandedTickets, b.LandedCommits, firstPass, float64(b.WorkerSeconds)/3600)
	}
	_ = tw.Flush()
}

// formatDecision prints the decision-model section: hit rate, share answered
// in time, p95 latency, and reviewed accuracy per call site (never mixing
// models), plus notice-queue depth and outcome joins.
func formatDecision(tw io.Writer, d insightsDecisionReport, rate func(*float64) string) {
	scope := d.Scope
	if scope == "" {
		scope = "server-wide"
	}
	minReviewed := d.MinReviewed
	if minReviewed <= 0 {
		minReviewed = api.DecisionMinReviewed
	}
	p95 := func(ms *int64) string {
		if ms == nil {
			return "n/a"
		}
		return (time.Duration(*ms) * time.Millisecond).String()
	}
	accText := func(s insightsDecisionSiteReport) string {
		if s.Reviewed >= minReviewed && s.Accuracy != nil {
			return fmt.Sprintf("%.0f%% of %d reviewed", *s.Accuracy*100, s.Reviewed)
		}
		if s.Reviewed > 0 {
			return fmt.Sprintf("too few reviewed (%d)", s.Reviewed)
		}
		return "too few reviewed"
	}
	fmtSite := func(label string, s insightsDecisionSiteReport) {
		line := fmt.Sprintf("%d, %d applied (hit rate %s), %d errors, p95 %s",
			s.Calls, s.Applied, rate(s.HitRate), s.Errors, p95(s.LatencyP95MS))
		if s.AnsweredRate != nil {
			line += ", in time " + rate(s.AnsweredRate)
		}
		if s.Timeouts > 0 {
			line += fmt.Sprintf(" (%d timeouts)", s.Timeouts)
		}
		if s.Calls > 0 && (s.Reviewed > 0 || s.AnsweredRate != nil || s.Model != "") {
			line += ", accuracy " + accText(s)
		}
		fmt.Fprintf(tw, "%s\t%s\n", label, line)
	}
	header := fmt.Sprintf("%d, %d applied (hit rate %s), %d errors, p95 %s (global (%s))",
		d.Calls, d.Applied, rate(d.HitRate), d.Errors, p95(d.LatencyP95MS), scope)
	if d.ConfiguredModel != "" {
		header += " [" + d.ConfiguredModel + "]"
	}
	fmt.Fprintf(tw, "Decision calls\t%s\n", header)
	for _, s := range d.Sites {
		label := "Decision " + s.CallSite
		if s.Model != "" {
			label += " (" + s.Model + ")"
		}
		fmtSite(label, s)
	}
	for _, s := range d.OtherModels {
		model := s.Model
		if model == "" {
			model = api.DecisionUnknownModel
		}
		fmtSite(fmt.Sprintf("Decision other %s (%s)", s.CallSite, model), s)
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
