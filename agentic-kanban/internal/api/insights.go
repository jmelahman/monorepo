package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/usage"
)

// InsightsWindow describes the rolling window a report covers. Scope is
// "server" when no board filter was requested (all boards on the server) and
// "boards" when the report is scoped to the requested board or boards.
type InsightsWindow struct {
	Hours    int       `json:"hours"`
	Since    time.Time `json:"since"`
	Until    time.Time `json:"until"`
	BoardID  int64     `json:"board_id,omitempty"`
	BoardIDs []int64   `json:"board_ids,omitempty"`
	Scope    string    `json:"scope"`
}

// InsightsThroughput is the throughput section of GET /api/insights.
type InsightsThroughput struct {
	DoneTickets         int            `json:"done_tickets"`
	DonePerHour         float64        `json:"done_per_hour"`
	DoneTicketsPerDay   map[string]int `json:"done_tickets_per_day"`
	LandedCommits       int            `json:"landed_commits"`
	LandedCommitsPerDay map[string]int `json:"landed_commits_per_day"`
	// MedianDoingToDoneSeconds is the median time from a counted ticket's
	// first entry into Doing (since any earlier Done) to its counted Done move.
	DoingToDoneTickets       int      `json:"doing_to_done_tickets"`
	MedianDoingToDoneSeconds *float64 `json:"median_doing_to_done_seconds,omitempty"`
	// DoneBreakdown splits the same Done events as DoneTickets by UTC day,
	// worker harness and observed model. Tickets whose harness cannot be
	// attributed are left out, so its counts can sum to less than DoneTickets.
	DoneBreakdown []InsightsDoneBreakdownRow `json:"done_breakdown"`
}

// InsightsHarnessSpend is one harness's local spend/usage signal over the
// report window. Claude Code exposes percentages only, so Tokens and CostUSD
// stay nil and PercentOnly marks why.
type InsightsHarnessSpend struct {
	ID             string        `json:"id"`
	Label          string        `json:"label"`
	Source         string        `json:"source,omitempty"`
	WindowDays     int           `json:"window_days,omitempty"`
	Tokens         *usage.Tokens `json:"tokens,omitempty"`
	CostUSD        *float64      `json:"cost_usd,omitempty"`
	PercentOnly    bool          `json:"percent_only,omitempty"`
	WeeklyPercent  *float64      `json:"weekly_percent,omitempty"`
	WeeklyResetsAt *time.Time    `json:"weekly_resets_at,omitempty"`
	SessionPercent *float64      `json:"session_percent,omitempty"`
	SessionResets  *time.Time    `json:"session_resets_at,omitempty"`
	MonthlyPercent *float64      `json:"monthly_percent,omitempty"`
	LastSeenAt     *time.Time    `json:"last_seen_at,omitempty"`
}

// InsightsSpend is the spend section of GET /api/insights. Scope is always
// "machine-wide": local harness usage is not board-scoped.
type InsightsSpend struct {
	Scope      string                 `json:"scope"`
	WindowDays int                    `json:"window_days"`
	Harnesses  []InsightsHarnessSpend `json:"harnesses"`
}

// InsightsQuality is the quality-loop section of GET /api/insights.
type InsightsQuality struct {
	AutoReviewRounds        int `json:"auto_review_rounds"`
	AutoReviewLGTM          int `json:"auto_review_lgtm"`
	AutoReviewChangesNeeded int `json:"auto_review_changes_needed"`
	AutoReviewErrors        int `json:"auto_review_errors"`
	// AutoReviewTimeouts counts the error rounds whose note says the
	// reviewer timed out; it is a subset of AutoReviewErrors.
	AutoReviewTimeouts int `json:"auto_review_timeouts"`
	AutoReviewMaxRound int `json:"auto_review_max_round"`
	ReviewNotes        int `json:"review_notes"`
}

// InsightsEfficiency is the review-loop efficiency section of GET /api/insights.
// Rates and medians are per landed ticket in the report window, with their
// denominators alongside them. A review timeout is reported separately and
// does not count as rework or as a completed review round.
type InsightsEfficiency struct {
	LandedTickets              int                           `json:"landed_tickets"`
	TimeoutTickets             int                           `json:"timeout_tickets"`
	TimeoutRate                *float64                      `json:"timeout_rate,omitempty"`
	ChangesNeededTickets       int                           `json:"changes_needed_tickets"`
	ChangesNeededRate          *float64                      `json:"changes_needed_rate,omitempty"`
	FirstPassLGTMTickets       int                           `json:"first_pass_lgtm_tickets"`
	FirstPassLGTMRate          *float64                      `json:"first_pass_lgtm_rate,omitempty"`
	Rounds                     int                           `json:"rounds"`
	RoundsPerTicket            *float64                      `json:"rounds_per_ticket,omitempty"`
	MedianDoingToReviewSeconds *float64                      `json:"median_doing_to_review_seconds,omitempty"`
	DoingToReviewTickets       int                           `json:"doing_to_review_tickets"`
	MedianReviewToDoneSeconds  *float64                      `json:"median_review_to_done_seconds,omitempty"`
	ReviewToDoneTickets        int                           `json:"review_to_done_tickets"`
	Exceptions                 []InsightsEfficiencyException `json:"exceptions"`
}

// InsightsEfficiencyException is one metric whose current 7-day value differs
// significantly from its previous 28-day baseline. TicketSlugs drills down into
// the current-window tickets behind the current measurement.
type InsightsEfficiencyException struct {
	Metric      string   `json:"metric"`
	Current     float64  `json:"current"`
	Baseline    float64  `json:"baseline"`
	Delta       float64  `json:"delta"`
	CurrentN    int      `json:"current_n"`
	BaselineN   int      `json:"baseline_n"`
	TicketSlugs []string `json:"ticket_slugs"`
}

// InsightsModelMetrics are the per-model (or per-category) efficiency
// measurements over landed tickets in the report window. Rates use
// ReviewedTickets as their denominator (unreviewed work is reported
// separately), while medians carry their own sample sizes. Token counts are
// reported only from turns that actually supplied them: nil means unavailable,
// never zero. AttributableCostUSD is populated only when a turn-level cost is
// available; machine-wide harness spend is never allocated to tickets.
type InsightsModelMetrics struct {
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
	WaitingTickets        int      `json:"waiting_tickets"`
	MedianWaitingSeconds  *float64 `json:"median_waiting_seconds,omitempty"`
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

// InsightsModelCategoryRow breaks one model's metrics down by the task
// category snapshotted at worker dispatch.
type InsightsModelCategoryRow struct {
	TaskCategory string `json:"task_category"`
	InsightsModelMetrics
}

// InsightsModelEfficiencyRow is one observed model's efficiency over landed
// tickets solely attributed to it. Tickets whose turns used more than one
// observed model are excluded and counted in MixedModelTickets instead.
type InsightsModelEfficiencyRow struct {
	ObservedModel   string   `json:"observed_model"`
	RequestedModels []string `json:"requested_models,omitempty"`
	InsightsModelMetrics
	TaskCategories []InsightsModelCategoryRow `json:"task_categories"`
}

// InsightsModelEfficiency is the model-efficiency section of GET /api/insights.
// It reports only evidence attributed to worker sessions: persisted Codex turn
// metadata and the same landed-ticket review history used by Efficiency.
type InsightsModelEfficiency struct {
	LandedTickets           int                          `json:"landed_tickets"`
	TicketsWithTurnEvidence int                          `json:"tickets_with_turn_evidence"`
	DataCoverage            *float64                     `json:"data_coverage,omitempty"`
	ReviewedTickets         int                          `json:"reviewed_tickets"`
	UnreviewedTickets       int                          `json:"unreviewed_tickets"`
	MixedModelTickets       int                          `json:"mixed_model_tickets"`
	MixedModelTurns         int                          `json:"mixed_model_turns"`
	UnfinishedTickets       int                          `json:"unfinished_tickets"`
	UnfinishedTurns         int                          `json:"unfinished_turns"`
	Comparisons             []InsightsModelComparison    `json:"comparisons"`
	Models                  []InsightsModelEfficiencyRow `json:"models"`
}

// InsightsHarnessWorkforce is one harness's current running workers vs cap.
type InsightsHarnessWorkforce struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Used  int    `json:"used"`
	Limit *int   `json:"limit,omitempty"`
}

// InsightsWorkforce is the workforce section of GET /api/insights.
type InsightsWorkforce struct {
	WorkerSeconds       int64                      `json:"worker_seconds"`
	WorkerSecondsPerDay map[string]int64           `json:"worker_seconds_per_day"`
	WorkerHours         float64                    `json:"worker_hours"`
	SessionsStarted     int                        `json:"sessions_started"`
	SessionsStopped     int                        `json:"sessions_stopped"`
	Harnesses           []InsightsHarnessWorkforce `json:"harnesses"`
}

// InsightsReliability is the reliability section of GET /api/insights. Scope
// is always "server-wide": it reads the server's Errors board even when the
// rest of the report is scoped to a board.
type InsightsReliability struct {
	Scope                     string `json:"scope"`
	ErrorBoardID              int64  `json:"error_board_id,omitempty"`
	ErrorTicketsFiled         int    `json:"error_tickets_filed"`
	ErrorTicketsClosedAsNoise int    `json:"error_tickets_closed_as_noise"`
	ErrorTicketsNoiseTotal    int    `json:"error_tickets_noise_total"`
}

// InsightsResponse is GET /api/insights.
type InsightsResponse struct {
	GeneratedAt     time.Time               `json:"generated_at"`
	Window          InsightsWindow          `json:"window"`
	Throughput      InsightsThroughput      `json:"throughput"`
	Spend           InsightsSpend           `json:"spend"`
	QualityLoop     InsightsQuality         `json:"quality_loop"`
	Efficiency      InsightsEfficiency      `json:"efficiency"`
	ModelEfficiency InsightsModelEfficiency `json:"model_efficiency"`
	HarnessQuality  InsightsHarnessQuality  `json:"harness_quality"`
	VersionControl  InsightsVersionControl  `json:"version_control"`
	Workforce       InsightsWorkforce       `json:"workforce"`
	Reliability     InsightsReliability     `json:"reliability"`
	Decision        InsightsDecision        `json:"decision"`
	Trends          InsightsTrends          `json:"trends"`
}

type insightsFileBoard struct {
	id      int64
	repo    string
	tickets []board.Ticket
}

const maxInsightsHours = 90 * 24

func (h *handlers) insights(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	hours := 24
	if v := strings.TrimSpace(query.Get("hours")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > maxInsightsHours {
			h.httpError(w, fmt.Errorf("hours must be an integer between 1 and %d", maxInsightsHours), http.StatusBadRequest)
			return
		}
		hours = n
	}
	var boardIDs []int64
	if v := strings.TrimSpace(query.Get("board_id")); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			h.httpError(w, errors.New("board_id must be a positive integer"), http.StatusBadRequest)
			return
		}
		boardIDs = append(boardIDs, id)
	}
	if v := strings.TrimSpace(query.Get("board_ids")); v != "" {
		for part := range strings.SplitSeq(v, ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
			if err != nil || id <= 0 {
				h.httpError(w, errors.New("board_ids must be positive integers"), http.StatusBadRequest)
				return
			}
			boardIDs = append(boardIDs, id)
		}
	}
	slices.Sort(boardIDs)
	boardIDs = slices.Compact(boardIDs)
	var scope []byte
	for _, id := range boardIDs {
		scope = strconv.AppendInt(scope, id, 10)
		scope = append(scope, ',')
	}
	body, err := h.insightsCache.get(r.Context(), insightsKey{hours: hours, scope: string(scope)}, insightsFirstWait, func(ctx context.Context) ([]byte, error) {
		resp, err := h.collectInsights(ctx, time.Now().UTC(), hours, boardIDs)
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(resp)
		return append(data, '\n'), err
	})
	if errors.Is(err, errInsightsPreparing) {
		// Not httpError: a report in progress is no server error to file.
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error(), "status": "preparing"})
		return
	}
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, db.ErrNotFound) {
			code = http.StatusNotFound
		}
		h.httpError(w, err, code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (h *handlers) collectInsights(ctx context.Context, now time.Time, hours int, boardIDs []int64) (InsightsResponse, error) {
	allBoards, err := h.store.ListBoards(ctx)
	if err != nil {
		return InsightsResponse{}, err
	}
	boards := allBoards
	scope := "server"
	if len(boardIDs) > 0 {
		scope = "boards"
		want := make(map[int64]bool, len(boardIDs))
		for _, id := range boardIDs {
			want[id] = true
		}
		boards = make([]db.Board, 0, len(boardIDs))
		for _, b := range allBoards {
			if want[b.ID] {
				boards = append(boards, b)
				delete(want, b.ID)
			}
		}
		if len(want) > 0 {
			return InsightsResponse{}, db.ErrNotFound
		}
	}

	since := now.Add(-time.Duration(hours) * time.Hour)
	window := InsightsWindow{
		Hours: hours,
		Since: since,
		Until: now,
		Scope: scope,
	}
	if len(boardIDs) == 1 {
		window.BoardID = boardIDs[0]
	} else if len(boardIDs) > 1 {
		window.BoardIDs = slices.Clone(boardIDs)
	}
	resp := InsightsResponse{
		GeneratedAt: now,
		Window:      window,
		Throughput: InsightsThroughput{
			DoneTicketsPerDay:   map[string]int{},
			LandedCommitsPerDay: map[string]int{},
			DoneBreakdown:       []InsightsDoneBreakdownRow{},
		},
		Spend: InsightsSpend{
			Scope:      "machine-wide",
			WindowDays: (hours + 23) / 24,
			Harnesses:  []InsightsHarnessSpend{},
		},
		Efficiency: InsightsEfficiency{
			Exceptions: []InsightsEfficiencyException{},
		},
		ModelEfficiency: InsightsModelEfficiency{
			Models:      []InsightsModelEfficiencyRow{},
			Comparisons: []InsightsModelComparison{},
		},
		HarnessQuality: InsightsHarnessQuality{
			Harnesses: []InsightsHarnessQualityRow{},
		},
		VersionControl: InsightsVersionControl{
			Harnesses: []InsightsVersionControlRow{},
		},
		Workforce: InsightsWorkforce{
			WorkerSecondsPerDay: map[string]int64{},
			Harnesses:           []InsightsHarnessWorkforce{},
		},
		Reliability: InsightsReliability{
			Scope: "server-wide",
		},
		Decision: InsightsDecision{
			Scope: "server-wide",
			Sites: []InsightsDecisionSite{},
		},
	}

	files := make([]insightsFileBoard, 0, len(boards))
	for _, b := range boards {
		files = append(files, insightsFileBoard{id: b.ID, repo: b.RepoPath, tickets: insightsTickets(&b)})
	}
	// Version-control attribution needs the landing notes of every board that
	// shares a selected board's repository, even in a board-scoped report.
	attributionFiles := files
	if scope != "server" {
		selected := make(map[int64]bool, len(boards))
		repos := map[string]bool{}
		for _, b := range boards {
			selected[b.ID] = true
			if repo := strings.TrimSpace(b.RepoPath); repo != "" {
				repos[repo] = true
			}
		}
		var shared []insightsFileBoard
		for _, b := range allBoards {
			if selected[b.ID] {
				continue
			}
			if repo := strings.TrimSpace(b.RepoPath); repo != "" && repos[repo] {
				shared = append(shared, insightsFileBoard{id: b.ID, repo: b.RepoPath, tickets: insightsTickets(&b)})
			}
		}
		if len(shared) > 0 {
			attributionFiles = append(shared, files...)
		}
	}

	doneEvents := aggregateThroughput(&resp, files, hours, since, now)
	aggregateQuality(&resp, files, since, now)
	cohort := aggregateEfficiency(&resp, files, since, now)
	turnBoards := make([]int64, 0, len(boards))
	for _, b := range boards {
		turnBoards = append(turnBoards, b.ID)
	}
	turns, err := h.insightsTurns(ctx, cohort, doneEvents, turnBoards, since, now)
	if err != nil {
		return InsightsResponse{}, err
	}
	aggregateModelEfficiency(&resp, cohort, turns, since, now)
	sessions, err := h.insightsSessions(ctx, boards, since)
	if err != nil {
		return InsightsResponse{}, err
	}
	aggregateDoneBreakdown(&resp, doneEvents, turns, sessions)
	h.aggregateHarnessQuality(ctx, &resp, files, attributionFiles, cohort, turns, sessions, since, now)
	h.aggregateWorkforce(ctx, &resp, boards, files, sessions, since, now)
	h.aggregateSpend(ctx, &resp, now)
	if err := h.aggregateReliability(ctx, &resp, allBoards, files, since, now); err != nil {
		return InsightsResponse{}, err
	}
	if err := h.aggregateDecision(ctx, &resp, allBoards, files, since, now); err != nil {
		return InsightsResponse{}, err
	}
	aggregateTrends(&resp, files, hours, since, now)
	return resp, nil
}

func insightsTickets(b *db.Board) []board.Ticket {
	root := filesync.Root(b)
	if root == "" {
		return nil
	}
	fs, err := board.Open(root)
	if err != nil {
		return nil
	}
	tickets, _, err := fs.List(true)
	if err != nil {
		return nil
	}
	return tickets
}

var (
	autoReviewRE    = regexp.MustCompile(`(?i)^Auto-review \(round (\d+)\):\s*(LGTM|CHANGES NEEDED|error)\b`)
	reviewTimeoutRE = regexp.MustCompile(`(?i)\btimed out\b`)
	noiseLineRE     = regexp.MustCompile(`(?im)^\s*Noise:`)
)

func inWindow(t, since, now time.Time) bool {
	return !t.Before(since) && !t.After(now)
}
