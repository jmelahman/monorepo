package server

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
)

type insightsModelMetricsReport struct {
	SampleSize            int      `json:"sample_size"`
	ReviewedTickets       int      `json:"reviewed_tickets"`
	UnreviewedTickets     int      `json:"unreviewed_tickets"`
	FirstPassApprovals    int      `json:"first_pass_approvals"`
	FirstPassApprovalRate *float64 `json:"first_pass_approval_rate,omitempty"`
	ChangesRequested      int      `json:"changes_requested"`
	ChangesRequestedRate  *float64 `json:"changes_requested_rate,omitempty"`
	ReviewerTimeouts      int      `json:"reviewer_timeouts"`
	ReviewerTimeoutRate   *float64 `json:"reviewer_timeout_rate,omitempty"`
	ActiveTickets         int      `json:"active_tickets"`
	MedianActiveSeconds   *float64 `json:"median_active_seconds,omitempty"`
	TokenTickets          int      `json:"token_tickets"`
	TokenCoverage         *float64 `json:"token_coverage,omitempty"`
	InputTokens           *int64   `json:"input_tokens,omitempty"`
	CachedInputTokens     *int64   `json:"cached_input_tokens,omitempty"`
	CacheWriteTokens      *int64   `json:"cache_write_input_tokens,omitempty"`
	OutputTokens          *int64   `json:"output_tokens,omitempty"`
	ReasoningTokens       *int64   `json:"reasoning_output_tokens,omitempty"`
	TotalTokens           *int64   `json:"total_tokens,omitempty"`
	TokensPerLandedTicket *float64 `json:"tokens_per_landed_ticket,omitempty"`
	AttributableCostUSD   *float64 `json:"attributable_cost_usd,omitempty"`
}

type insightsModelCategoryReport struct {
	TaskCategory string `json:"task_category"`
	insightsModelMetricsReport
}

type insightsModelRowReport struct {
	ObservedModel   string   `json:"observed_model"`
	RequestedModels []string `json:"requested_models,omitempty"`
	insightsModelMetricsReport
	TaskCategories []insightsModelCategoryReport `json:"task_categories"`
}

type insightsModelEfficiencyReport struct {
	LandedTickets           int                      `json:"landed_tickets"`
	TicketsWithTurnEvidence int                      `json:"tickets_with_turn_evidence"`
	DataCoverage            *float64                 `json:"data_coverage,omitempty"`
	ReviewedTickets         int                      `json:"reviewed_tickets"`
	UnreviewedTickets       int                      `json:"unreviewed_tickets"`
	MixedModelTickets       int                      `json:"mixed_model_tickets"`
	MixedModelTurns         int                      `json:"mixed_model_turns"`
	UnfinishedTickets       int                      `json:"unfinished_tickets"`
	UnfinishedTurns         int                      `json:"unfinished_turns"`
	Models                  []insightsModelRowReport `json:"models"`
}

type insightsHarnessChurnBucketReport struct {
	Tickets          int      `json:"tickets"`
	ReviewChurn      int      `json:"review_churn"`
	ChurnedTickets   int      `json:"churned_tickets"`
	FirstPassTickets int      `json:"first_pass_tickets"`
	FirstPassRate    *float64 `json:"first_pass_rate,omitempty"`
}

type insightsHarnessChurnBySizeReport struct {
	Small  insightsHarnessChurnBucketReport `json:"small"`
	Medium insightsHarnessChurnBucketReport `json:"medium"`
	Large  insightsHarnessChurnBucketReport `json:"large"`
}

type insightsHarnessQualityRowReport struct {
	Harness                 string                            `json:"harness"`
	ObservedModel           string                            `json:"observed_model,omitempty"`
	SmallSample             bool                              `json:"small_sample"`
	LandedTickets           int                               `json:"landed_tickets"`
	AbandonedTickets        int                               `json:"abandoned_tickets"`
	ReopenedTickets         int                               `json:"reopened_tickets"`
	ReviewChurn             int                               `json:"review_churn"`
	ChurnedTickets          int                               `json:"churned_tickets"`
	FirstPassTickets        int                               `json:"first_pass_tickets"`
	FirstPassRate           *float64                          `json:"first_pass_rate,omitempty"`
	PostLandDefects         *int                              `json:"post_land_defects"`
	PostLandDefectRate      *float64                          `json:"post_land_defect_rate,omitempty"`
	TimeToLandTickets       int                               `json:"time_to_land_tickets"`
	MedianTimeToLandSeconds *float64                          `json:"median_time_to_land_seconds,omitempty"`
	ActiveTimeTickets       int                               `json:"active_time_tickets"`
	MedianActiveSeconds     *float64                          `json:"median_active_seconds,omitempty"`
	TokenTickets            int                               `json:"token_tickets"`
	TokenCoverage           *float64                          `json:"token_coverage,omitempty"`
	TotalTokens             *int64                            `json:"total_tokens,omitempty"`
	TokensPerLandedTicket   *float64                          `json:"tokens_per_landed_ticket,omitempty"`
	DiffSizeTickets         int                               `json:"diff_size_tickets"`
	MedianDiffLines         *float64                          `json:"median_diff_lines,omitempty"`
	MedianDiffFiles         *float64                          `json:"median_diff_files,omitempty"`
	ChurnBySize             insightsHarnessChurnBySizeReport  `json:"churn_by_size"`
	Models                  []insightsHarnessQualityRowReport `json:"models,omitempty"`
}

type insightsHarnessQualityReport struct {
	Harnesses []insightsHarnessQualityRowReport `json:"harnesses"`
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
		DoneTickets              int            `json:"done_tickets"`
		DonePerHour              float64        `json:"done_per_hour"`
		LandedCommits            int            `json:"landed_commits"`
		LandedCommitsPerDay      map[string]int `json:"landed_commits_per_day"`
		DoingToDoneTickets       int            `json:"doing_to_done_tickets"`
		MedianDoingToDoneSeconds *float64       `json:"median_doing_to_done_seconds,omitempty"`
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
	QualityLoop struct {
		AutoReviewRounds        int `json:"auto_review_rounds"`
		AutoReviewLGTM          int `json:"auto_review_lgtm"`
		AutoReviewChangesNeeded int `json:"auto_review_changes_needed"`
		AutoReviewErrors        int `json:"auto_review_errors"`
		AutoReviewTimeouts      int `json:"auto_review_timeouts"`
		AutoReviewMaxRound      int `json:"auto_review_max_round"`
		ReviewNotes             int `json:"review_notes"`
	} `json:"quality_loop"`
	Efficiency struct {
		LandedTickets              int      `json:"landed_tickets"`
		TimeoutTickets             int      `json:"timeout_tickets"`
		TimeoutRate                *float64 `json:"timeout_rate,omitempty"`
		ChangesNeededTickets       int      `json:"changes_needed_tickets"`
		ChangesNeededRate          *float64 `json:"changes_needed_rate,omitempty"`
		FirstPassLGTMTickets       int      `json:"first_pass_lgtm_tickets"`
		FirstPassLGTMRate          *float64 `json:"first_pass_lgtm_rate,omitempty"`
		Rounds                     int      `json:"rounds"`
		RoundsPerTicket            *float64 `json:"rounds_per_ticket,omitempty"`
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
	ModelEfficiency insightsModelEfficiencyReport `json:"model_efficiency"`
	Workforce       struct {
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
	Decision       insightsDecisionReport       `json:"decision"`
	HarnessQuality insightsHarnessQualityReport `json:"harness_quality"`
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

Aggregates ticket moves, landed commits, auto-review and review notes, session
time, local harness usage, Errors-board tickets, and recorded decision-model
calls, plus a per-harness and per-observed-model quality comparison. Read-only:
nothing is recorded or collected in the background. --board limits
board-derived metrics to one board; local spend, reliability and decision calls
are always global.`,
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

	days := make([]string, 0, len(r.Throughput.LandedCommitsPerDay))
	for day := range r.Throughput.LandedCommitsPerDay {
		days = append(days, day)
	}
	sort.Strings(days)
	dayParts := make([]string, 0, len(days))
	for _, day := range days {
		dayParts = append(dayParts, fmt.Sprintf("%s: %d", day, r.Throughput.LandedCommitsPerDay[day]))
	}
	perDay := "none"
	if len(dayParts) > 0 {
		perDay = strings.Join(dayParts, ", ")
	}
	fmt.Fprintf(tw, "Landed commits\t%d\n", r.Throughput.LandedCommits)
	fmt.Fprintf(tw, "Landed per day\t%s\n", perDay)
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

	fmt.Fprintf(tw, "Auto-review\t%d LGTM, %d CHANGES NEEDED, %d timed out, %d other errors (%d rounds, max round %d)\n",
		r.QualityLoop.AutoReviewLGTM, r.QualityLoop.AutoReviewChangesNeeded, r.QualityLoop.AutoReviewTimeouts,
		r.QualityLoop.AutoReviewErrors-r.QualityLoop.AutoReviewTimeouts, r.QualityLoop.AutoReviewRounds, r.QualityLoop.AutoReviewMaxRound)
	fmt.Fprintf(tw, "Review notes\t%d\n", r.QualityLoop.ReviewNotes)
	eff := r.Efficiency
	rate := func(p *float64) string {
		if p == nil {
			return "n/a"
		}
		return fmt.Sprintf("%.1f%%", *p*100)
	}
	roundsPerTicket := "n/a"
	if eff.RoundsPerTicket != nil {
		roundsPerTicket = strconv.FormatFloat(*eff.RoundsPerTicket, 'f', 2, 64)
	}
	medianText := func(sec *float64, n int) string {
		if sec == nil {
			return "n/a"
		}
		return fmt.Sprintf("%s (n=%d)", formatSeconds(*sec), n)
	}
	fmt.Fprintf(tw, "Efficiency\t%d landed tickets\n", eff.LandedTickets)
	fmt.Fprintf(tw, "Review timeout\t%s (%d/%d)\n", rate(eff.TimeoutRate), eff.TimeoutTickets, eff.LandedTickets)
	fmt.Fprintf(tw, "Changes needed\t%s (%d/%d)\n", rate(eff.ChangesNeededRate), eff.ChangesNeededTickets, eff.LandedTickets)
	fmt.Fprintf(tw, "First-pass LGTM\t%s (%d/%d)\n", rate(eff.FirstPassLGTMRate), eff.FirstPassLGTMTickets, eff.LandedTickets)
	fmt.Fprintf(tw, "Rounds / ticket\t%s (%d rounds / %d tickets)\n", roundsPerTicket, eff.Rounds, eff.LandedTickets)
	fmt.Fprintf(tw, "Doing→Review\t%s\n", medianText(eff.MedianDoingToReviewSeconds, eff.DoingToReviewTickets))
	fmt.Fprintf(tw, "Review→Done\t%s\n", medianText(eff.MedianReviewToDoneSeconds, eff.ReviewToDoneTickets))
	for _, ex := range eff.Exceptions {
		slugs := strings.Join(ex.TicketSlugs, ", ")
		fmt.Fprintf(tw, "Exception %s\t%s → %s (n %d → %d; delta %s; %s)\n",
			ex.Metric, formatEfficiencyValue(ex.Metric, ex.Baseline), formatEfficiencyValue(ex.Metric, ex.Current),
			ex.BaselineN, ex.CurrentN, formatEfficiencyValue(ex.Metric, ex.Delta), slugs)
	}
	formatModelEfficiency(tw, r.ModelEfficiency)
	formatHarnessQuality(tw, r.HarnessQuality, rate)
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
}

// formatHarnessQuality prints the per-harness (and nested model) comparison:
// landed/abandoned/reopened counts, review churn, first-pass rate, time to
// land, active time, diff size and churn by size, token use, and post-land
// defects (unavailable until a tracked defect link exists).
func formatHarnessQuality(tw *tabwriter.Writer, hq insightsHarnessQualityReport, rate func(*float64) string) {
	formatRow := func(label string, r insightsHarnessQualityRowReport) {
		small := ""
		if r.SmallSample {
			small = " (small sample)"
		}
		firstPass := "n/a"
		if r.FirstPassRate != nil {
			firstPass = fmt.Sprintf("%s (%d/%d)", rate(r.FirstPassRate), r.FirstPassTickets, r.LandedTickets)
		}
		timeToLand := "n/a"
		if r.MedianTimeToLandSeconds != nil {
			timeToLand = fmt.Sprintf("%s (n=%d)", formatSeconds(*r.MedianTimeToLandSeconds), r.TimeToLandTickets)
		}
		active := "n/a"
		if r.MedianActiveSeconds != nil {
			active = fmt.Sprintf("%s (n=%d)", formatSeconds(*r.MedianActiveSeconds), r.ActiveTimeTickets)
		}
		size := "n/a"
		if r.MedianDiffLines != nil && r.MedianDiffFiles != nil {
			size = fmt.Sprintf("%.0f ln / %.0f f (n=%d)", *r.MedianDiffLines, *r.MedianDiffFiles, r.DiffSizeTickets)
		}
		buckets := r.ChurnBySize
		bySize := fmt.Sprintf("S %d·%dsb · M %d·%dsb · L %d·%dsb",
			buckets.Small.Tickets, buckets.Small.ReviewChurn,
			buckets.Medium.Tickets, buckets.Medium.ReviewChurn,
			buckets.Large.Tickets, buckets.Large.ReviewChurn)
		tokens := "n/a"
		if r.TokensPerLandedTicket != nil {
			tokens = fmt.Sprintf("%s/landed (n=%d/%d, coverage %s)", formatTokens(int64(*r.TokensPerLandedTicket)), r.TokenTickets, r.LandedTickets, rate(r.TokenCoverage))
		}
		defects := "unavailable (not tracked)"
		if r.PostLandDefects != nil {
			defects = strconv.Itoa(*r.PostLandDefects)
		}
		fmt.Fprintf(tw,
			"Quality %s\t%d landed%s, %d abandoned, %d reopened, churn %d sb (%d tickets), first-pass %s; time to land %s; active %s; size %s; churn by size %s; tokens %s; post-land defects %s\n",
			label, r.LandedTickets, small, r.AbandonedTickets, r.ReopenedTickets,
			r.ReviewChurn, r.ChurnedTickets, firstPass, timeToLand, active, size, bySize, tokens, defects)
	}
	for _, h := range hq.Harnesses {
		formatRow(h.Harness, h)
		for _, m := range h.Models {
			formatRow(h.Harness+" / "+m.ObservedModel, m)
		}
	}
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

func formatModelEfficiency(tw *tabwriter.Writer, me insightsModelEfficiencyReport) {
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
	coverage := "n/a"
	if me.DataCoverage != nil {
		coverage = fmt.Sprintf("%.1f%%", *me.DataCoverage*100)
	}
	fmt.Fprintf(tw, "Model coverage\t%d/%d landed tickets with turn evidence (%s), %d unreviewed\n",
		me.TicketsWithTurnEvidence, me.LandedTickets, coverage, me.UnreviewedTickets)
	fmt.Fprintf(tw, "Model exclusions\t%d mixed-model tickets (%d mixed turns), %d unfinished tickets (%d turns in window)\n",
		me.MixedModelTickets, me.MixedModelTurns, me.UnfinishedTickets, me.UnfinishedTurns)
	formatModelMetrics := func(prefix string, m insightsModelMetricsReport) {
		fmt.Fprintf(tw, "%s\t%d landed (reviewed %d, unreviewed %d), first-pass %s (%d/%d), changes %s (%d/%d), timeout %s (%d/%d)\n",
			prefix, m.SampleSize, m.ReviewedTickets, m.UnreviewedTickets,
			rate(m.FirstPassApprovalRate), m.FirstPassApprovals, m.ReviewedTickets,
			rate(m.ChangesRequestedRate), m.ChangesRequested, m.ReviewedTickets,
			rate(m.ReviewerTimeoutRate), m.ReviewerTimeouts, m.ReviewedTickets)
		fmt.Fprintf(tw, "%s active\t%s\n", prefix, medianText(m.MedianActiveSeconds, m.ActiveTickets))
		tokenCoverage := "n/a"
		if m.TokenCoverage != nil {
			tokenCoverage = fmt.Sprintf("%.1f%%", *m.TokenCoverage*100)
		}
		perTicket := "n/a"
		if m.TokensPerLandedTicket != nil {
			perTicket = formatTokens(int64(math.Round(*m.TokensPerLandedTicket)))
		}
		cost := "unavailable"
		if m.AttributableCostUSD != nil {
			cost = fmt.Sprintf("$%.2f/ticket", *m.AttributableCostUSD)
		}
		fmt.Fprintf(tw, "%s tokens\t%s/ticket (coverage %s, %d token-covered tickets; attributable cost %s)\n",
			prefix, perTicket, tokenCoverage, m.TokenTickets, cost)
	}
	for _, m := range me.Models {
		prefix := "Model " + m.ObservedModel
		if len(m.RequestedModels) > 0 {
			prefix += " [requested " + strings.Join(m.RequestedModels, ", ") + "]"
		}
		formatModelMetrics(prefix, m.insightsModelMetricsReport)
		for _, c := range m.TaskCategories {
			formatModelMetrics(prefix+" / "+c.TaskCategory, c.insightsModelMetricsReport)
		}
	}
}
