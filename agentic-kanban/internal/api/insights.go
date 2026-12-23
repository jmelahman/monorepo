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

// InsightsEfficiency is the review-loop efficiency section of GET /api/insights.
// Rates are per landed ticket in the report window, with their denominators
// alongside them. A review timeout is reported separately and
// does not count as rework or as a completed review round.
type InsightsEfficiency struct {
	LandedTickets  int                           `json:"landed_tickets"`
	TimeoutTickets int                           `json:"timeout_tickets"`
	TimeoutRate    *float64                      `json:"timeout_rate,omitempty"`
	Exceptions     []InsightsEfficiencyException `json:"exceptions"`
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
	GeneratedAt time.Time           `json:"generated_at"`
	Window      InsightsWindow      `json:"window"`
	Throughput  InsightsThroughput  `json:"throughput"`
	Spend       InsightsSpend       `json:"spend"`
	Quality     InsightsQuality     `json:"quality"`
	Efficiency  InsightsEfficiency  `json:"efficiency"`
	Workforce   InsightsWorkforce   `json:"workforce"`
	Reliability InsightsReliability `json:"reliability"`
	Decision    InsightsDecision    `json:"decision"`
	Trends      InsightsTrends      `json:"trends"`
	Time        InsightsTime        `json:"time"`
	Cost        InsightsCost        `json:"cost"`
	Friction    InsightsFriction    `json:"friction"`
	KPIs        InsightsKPIs        `json:"kpis"`
}

type insightsFileBoard struct {
	id      int64
	name    string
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
		resp, err := h.collectInsights(ctx, h.insightsNow().UTC(), hours, boardIDs)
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
		Quality: InsightsQuality{
			Models: []InsightsModelQuality{},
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
		files = append(files, insightsFileBoard{id: b.ID, name: b.Name, repo: b.RepoPath, tickets: insightsTickets(&b)})
	}
	// Telling whose commit is whose needs the landing notes of every board that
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
	selectedIDs := make([]int64, 0, len(boards))
	for _, b := range boards {
		selectedIDs = append(selectedIDs, b.ID)
	}
	verdicts, err := h.store.BoardVerdicts(ctx, selectedIDs)
	if err != nil {
		return InsightsResponse{}, err
	}
	cohort := aggregateEfficiency(&resp, files, verdicts, since, now)
	// The time split compares with the window before, so it needs the turns of
	// the tickets done then too.
	prevSince := since.Add(-time.Duration(hours) * time.Hour)
	// The KPIs compare with that window and draw at least a week, so they read
	// one longer stretch of the same records instead of asking again.
	trendSince := kpiTrendSince(prevSince, now)
	turns, err := h.insightsTurns(ctx, append(doneTickets(files, prevSince, since), doneEvents...), selectedIDs, trendSince, now)
	if err != nil {
		return InsightsResponse{}, err
	}
	sessions, err := h.insightsSessions(ctx, boards, since)
	if err != nil {
		return InsightsResponse{}, err
	}
	aggregateDoneBreakdown(&resp, doneEvents, turns, sessions)
	attempts, err := h.store.BoardAttempts(ctx, selectedIDs)
	if err != nil {
		return InsightsResponse{}, err
	}
	// A ticket's follow-up is known a week after it landed, so the KPI's
	// windows lie a week back.
	landed := efficiencyCohort(files, verdicts, trendSince.Add(-insightsFollowUpWindow), now)
	fixed := h.followUpFixes(ctx, attributionFiles, landed, now)
	if err := h.aggregateQuality(ctx, &resp, attempts, cohort, fixed, now); err != nil {
		return InsightsResponse{}, err
	}
	sizes, err := h.store.BoardSizes(ctx, selectedIDs)
	if err != nil {
		return InsightsResponse{}, err
	}
	costed, err := h.aggregateCost(ctx, &resp, files, selectedIDs, attempts, verdicts, sizes, hours, trendSince, since, now)
	if err != nil {
		return InsightsResponse{}, err
	}
	if err := h.aggregateTime(ctx, &resp, files, selectedIDs, attempts, turns, sizes, hours, since, now); err != nil {
		return InsightsResponse{}, err
	}
	reports, err := h.aggregateFriction(ctx, &resp, allBoards, files, selectedIDs, turns, trendSince, since, now)
	if err != nil {
		return InsightsResponse{}, err
	}
	h.aggregateWorkforce(ctx, &resp, boards, files, sessions, since, now)
	h.aggregateSpend(&resp, now)
	if err := h.aggregateReliability(ctx, &resp, allBoards, files, since, now); err != nil {
		return InsightsResponse{}, err
	}
	if err := h.aggregateDecision(ctx, &resp, allBoards, files, since, now); err != nil {
		return InsightsResponse{}, err
	}
	aggregateTrends(&resp, files, verdicts, hours, since, now)
	targets, err := h.store.KPITargets(ctx)
	if err != nil {
		return InsightsResponse{}, err
	}
	aggregateKPIs(&resp, kpiRecords{
		files: files, attempts: attempts, sizes: sizes, landed: landed, fixed: fixed,
		costed: costed, reports: reports, turns: turns, targets: targets,
	}, trendSince)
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
