package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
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
	DoneTickets              int            `json:"done_tickets"`
	DonePerHour              float64        `json:"done_per_hour"`
	DoneTicketsPerDay        map[string]int `json:"done_tickets_per_day"`
	LandedCommits            int            `json:"landed_commits"`
	LandedCommitsPerDay      map[string]int `json:"landed_commits_per_day"`
	ReadyToDoneTickets       int            `json:"ready_to_done_tickets"`
	MedianReadyToDoneSeconds *float64       `json:"median_ready_to_done_seconds,omitempty"`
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
	AutoReviewMaxRound      int `json:"auto_review_max_round"`
	ReviewNotes             int `json:"review_notes"`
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
	MedianReadyToDoingSeconds  *float64                      `json:"median_ready_to_doing_seconds,omitempty"`
	ReadyToDoingTickets        int                           `json:"ready_to_doing_tickets"`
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
	WaitingTickets          int                          `json:"waiting_tickets"`
	MedianWaitingSeconds    *float64                     `json:"median_waiting_seconds,omitempty"`
	MixedModelTickets       int                          `json:"mixed_model_tickets"`
	MixedModelTurns         int                          `json:"mixed_model_turns"`
	UnfinishedTickets       int                          `json:"unfinished_tickets"`
	UnfinishedTurns         int                          `json:"unfinished_turns"`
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
	Workforce       InsightsWorkforce       `json:"workforce"`
	Reliability     InsightsReliability     `json:"reliability"`
	Trends          InsightsTrends          `json:"trends"`
}

type insightsFileBoard struct {
	id      int64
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
	body, err := h.insightsCache.get(r.Context(), insightsKey{hours: hours, scope: string(scope)}, func() ([]byte, error) {
		resp, err := h.collectInsights(r.Context(), time.Now().UTC(), hours, boardIDs)
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(resp)
		return append(data, '\n'), err
	})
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
			Models: []InsightsModelEfficiencyRow{},
		},
		Workforce: InsightsWorkforce{
			WorkerSecondsPerDay: map[string]int64{},
			Harnesses:           []InsightsHarnessWorkforce{},
		},
		Reliability: InsightsReliability{
			Scope: "server-wide",
		},
	}

	files := make([]insightsFileBoard, 0, len(boards))
	for _, b := range boards {
		files = append(files, insightsFileBoard{id: b.ID, tickets: insightsTickets(&b)})
	}

	aggregateThroughput(&resp, files, hours, since, now)
	aggregateQuality(&resp, files, since, now)
	cohort := aggregateEfficiency(&resp, files, since, now)
	turnBoards := make([]int64, 0, len(boards))
	for _, b := range boards {
		turnBoards = append(turnBoards, b.ID)
	}
	if err := h.aggregateModelEfficiency(ctx, &resp, cohort, turnBoards, since, now); err != nil {
		return InsightsResponse{}, err
	}

	if err := h.aggregateWorkforce(ctx, &resp, boards, since, now); err != nil {
		return InsightsResponse{}, err
	}
	h.aggregateSpend(ctx, &resp, now)
	if err := h.aggregateReliability(ctx, &resp, allBoards, files, since, now); err != nil {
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
	landedBulletRE  = regexp.MustCompile(`(?m)^\s*-\s*([0-9a-fA-F]{7,40})\b`)
	landedParenRE   = regexp.MustCompile(`\(([0-9a-fA-F]{7,40})\)`)
	landedAnySHARe  = regexp.MustCompile(`\b([0-9a-fA-F]{7,40})\b`)
	autoReviewRE    = regexp.MustCompile(`(?i)^Auto-review \(round (\d+)\):\s*(LGTM|CHANGES NEEDED|error)\b`)
	reviewTimeoutRE = regexp.MustCompile(`(?i)\btimed out\b`)
	noiseLineRE     = regexp.MustCompile(`(?im)^\s*Noise:`)
)

func inWindow(t, since, now time.Time) bool {
	return !t.Before(since) && !t.After(now)
}

func aggregateThroughput(resp *InsightsResponse, files []insightsFileBoard, hours int, since, now time.Time) {
	var ages []time.Duration
	done := map[string]int{}
	landed := map[string]int{}
	totalLanded := 0

	for _, fb := range files {
		for _, t := range fb.tickets {
			var readyAt time.Time
			doneRecorded := false
			for _, ev := range t.History {
				switch {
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

// bucketSessionWorkerSeconds splits a session's assistant run inside
// [since, now] across UTC days, adding each day's overlap to perDay and
// returning the total. A stopped session contributes the intersection of
// [StartedAt, StoppedAt] with the window; a session without StoppedAt only
// counts while its agent is actually running, so stale rows that never got a
// stopped stamp contribute nothing.
func bucketSessionWorkerSeconds(perDay map[string]int64, started time.Time, stopped *int64, live bool, since, now time.Time) int64 {
	start := started
	if start.Before(since) {
		start = since
	}
	end := now
	switch {
	case stopped != nil && *stopped > 0:
		end = time.Unix(*stopped, 0).UTC()
	case !live:
		return 0
	}
	if end.After(now) {
		end = now
	}
	if !end.After(start) {
		return 0
	}
	var total int64
	for cursor := start; cursor.Before(end); {
		dayEnd := time.Date(cursor.Year(), cursor.Month(), cursor.Day()+1, 0, 0, 0, 0, time.UTC)
		segmentEnd := end
		if dayEnd.Before(segmentEnd) {
			segmentEnd = dayEnd
		}
		seconds := int64(segmentEnd.Sub(cursor).Seconds())
		if seconds > 0 {
			perDay[cursor.UTC().Format("2006-01-02")] += seconds
			total += seconds
		}
		cursor = segmentEnd
	}
	return total
}

func (h *handlers) aggregateWorkforce(ctx context.Context, resp *InsightsResponse, boards []db.Board, since, now time.Time) error {
	caps := map[string]int{}
	hasCap := map[string]bool{}
	used := map[string]int{}
	dayStart := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.UTC)
	dayEnd := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for d := dayStart; !d.After(dayEnd); d = d.AddDate(0, 0, 1) {
		resp.Workforce.WorkerSecondsPerDay[d.Format("2006-01-02")] = 0
	}

	// boards is already scoped to the requested board (or all boards when no
	// board filter is set). WorkerSeconds is active time inside [since, now]:
	// only the window intersection of each session on these boards counts.
	for _, b := range boards {
		limits := h.directorLimits(ctx, b.ID)
		for id, lim := range limits.HarnessLimits {
			caps[id] += max(lim, 0)
			hasCap[id] = true
		}
		sessions, err := h.store.ListSessionsByBoardSince(ctx, b.ID, since.Unix())
		if err != nil {
			return err
		}
		for i := range sessions {
			s := &sessions[i]
			harnessID, agentRunning := "", false
			if h.sessions != nil {
				harnessID, agentRunning = h.sessions.AgentHarness(s.ID)
			}
			if s.StartedAt != nil && *s.StartedAt > 0 {
				started := time.Unix(*s.StartedAt, 0).UTC()
				if inWindow(started, since, now) {
					resp.Workforce.SessionsStarted++
				}
				if s.StoppedAt != nil && *s.StoppedAt > 0 {
					stopped := time.Unix(*s.StoppedAt, 0).UTC()
					if inWindow(stopped, since, now) {
						resp.Workforce.SessionsStopped++
					}
				}
				resp.Workforce.WorkerSeconds += bucketSessionWorkerSeconds(resp.Workforce.WorkerSecondsPerDay, started, s.StoppedAt, agentRunning, since, now)
			} else if s.StoppedAt != nil && *s.StoppedAt > 0 {
				stopped := time.Unix(*s.StoppedAt, 0).UTC()
				if inWindow(stopped, since, now) {
					resp.Workforce.SessionsStopped++
				}
			}

			if h.sessions == nil || (!agentRunning && h.sessionViewStatus(s) != db.SessionStatusReviewing) {
				continue
			}
			if harnessID == "" {
				harnessID = harness.ForSession(s.Harness, b.RepoPath).ID
			}
			used[harnessID]++
		}
	}
	if hours := resp.Window.Hours; hours > 0 {
		resp.Workforce.WorkerHours = float64(resp.Workforce.WorkerSeconds) / 3600
	}

	seen := map[string]bool{}
	addHarness := func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		label := id
		for _, reg := range harness.Registry {
			if reg.ID == id {
				label = reg.Label
				break
			}
		}
		hw := InsightsHarnessWorkforce{ID: id, Label: label, Used: used[id]}
		if hasCap[id] {
			v := caps[id]
			hw.Limit = &v
		}
		resp.Workforce.Harnesses = append(resp.Workforce.Harnesses, hw)
	}
	for _, reg := range harness.Registry {
		addHarness(reg.ID)
	}
	for id := range hasCap {
		addHarness(id)
	}
	for id := range used {
		addHarness(id)
	}
	sort.SliceStable(resp.Workforce.Harnesses, func(i, j int) bool {
		return harnessOrder(resp.Workforce.Harnesses[i].ID) < harnessOrder(resp.Workforce.Harnesses[j].ID)
	})
	return nil
}

// aggregateSpend reports local harness usage. It is deliberately global
// (machine-wide), not scoped by the requested board_id; the API and CLI docs
// document that exception to board-scoped insights.
func (h *handlers) aggregateSpend(ctx context.Context, resp *InsightsResponse, now time.Time) {
	days := resp.Spend.WindowDays
	if days <= 0 {
		days = 1
	}
	home, _ := os.UserHomeDir()
	var opencodePlan *usage.PlanUsage
	if plan, err := usage.ReadOpencodeDB(usage.OpencodeDBPath(home), now, days); err == nil {
		opencodePlan = plan
	} else if bin, err := harness.ResolveBinary("opencode"); err == nil {
		opencodePlan = usage.RunOpencodeStats(ctx, bin, now, days)
	}
	if screen := h.opencodeScreenPlan(nil, now); screen != nil {
		if opencodePlan == nil {
			opencodePlan = screen
		} else {
			if screen.SessionPercent != nil {
				v := *screen.SessionPercent
				opencodePlan.SessionPercent = &v
			}
			if screen.WeeklyPercent != nil {
				v := *screen.WeeklyPercent
				opencodePlan.WeeklyPercent = &v
			}
			if screen.MonthlyPercent != nil {
				v := *screen.MonthlyPercent
				opencodePlan.MonthlyPercent = &v
			}
			if screen.LastSeenAt != nil && (opencodePlan.LastSeenAt == nil || screen.LastSeenAt.After(*opencodePlan.LastSeenAt)) {
				t := *screen.LastSeenAt
				opencodePlan.LastSeenAt = &t
			}
		}
	}
	agyPlan, _ := usage.ReadAgyDBs(usage.AgyConversationsDir(home), now, days)
	claudePlan := h.claudePlan(home, nil, now)

	seen := map[string]bool{}
	add := func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		label := id
		for _, reg := range harness.Registry {
			if reg.ID == id {
				label = reg.Label
				break
			}
		}
		entry := InsightsHarnessSpend{ID: id, Label: label, PercentOnly: id == "claude"}
		var plan *usage.PlanUsage
		switch id {
		case "claude":
			plan = claudePlan
		case "opencode":
			plan = opencodePlan
		case "agy":
			plan = agyPlan
		}
		copySpendPlan(&entry, plan)
		resp.Spend.Harnesses = append(resp.Spend.Harnesses, entry)
	}
	for _, reg := range harness.Registry {
		add(reg.ID)
	}
	for _, id := range []string{"claude", "opencode", "agy"} {
		add(id)
	}
	sort.SliceStable(resp.Spend.Harnesses, func(i, j int) bool {
		return harnessOrder(resp.Spend.Harnesses[i].ID) < harnessOrder(resp.Spend.Harnesses[j].ID)
	})
}

func copySpendPlan(dst *InsightsHarnessSpend, p *usage.PlanUsage) {
	if p == nil {
		return
	}
	dst.Source = p.Source
	dst.WindowDays = p.WindowDays
	if p.Tokens != nil {
		t := *p.Tokens
		dst.Tokens = &t
	}
	if p.CostUSD != nil {
		v := *p.CostUSD
		dst.CostUSD = &v
	}
	if p.WeeklyPercent != nil {
		v := *p.WeeklyPercent
		dst.WeeklyPercent = &v
	}
	if p.WeeklyResetsAt != nil {
		v := *p.WeeklyResetsAt
		dst.WeeklyResetsAt = &v
	}
	if p.SessionPercent != nil {
		v := *p.SessionPercent
		dst.SessionPercent = &v
	}
	if p.SessionResetsAt != nil {
		v := *p.SessionResetsAt
		dst.SessionResets = &v
	}
	if p.MonthlyPercent != nil {
		v := *p.MonthlyPercent
		dst.MonthlyPercent = &v
	}
	if p.LastSeenAt != nil {
		v := *p.LastSeenAt
		dst.LastSeenAt = &v
	}
}

// resolveErrorsBoard finds the server's Errors board by identity: its kind
// first, then the legacy ordinary board with slug/name "errors". It never
// guesses from a board ID.
func resolveErrorsBoard(boards []db.Board) *db.Board {
	for i := range boards {
		if boards[i].Kind == db.BoardKindErrors {
			b := boards[i]
			return &b
		}
	}
	for i := range boards {
		if boards[i].Kind != "" {
			continue
		}
		if boards[i].Slug == "errors" || strings.EqualFold(boards[i].Name, "Errors") {
			b := boards[i]
			return &b
		}
	}
	return nil
}

func (h *handlers) aggregateReliability(ctx context.Context, resp *InsightsResponse, boards []db.Board, files []insightsFileBoard, since, now time.Time) error {
	errBoard := resolveErrorsBoard(boards)
	if errBoard == nil {
		return nil
	}
	resp.Reliability.ErrorBoardID = errBoard.ID
	tickets, err := h.store.ListTickets(ctx, errBoard.ID)
	if err != nil {
		return err
	}
	archived, err := h.store.ListArchivedTickets(ctx, errBoard.ID)
	if err != nil {
		return err
	}
	tickets = append(tickets, archived...)

	// A legacy Errors board can be file-backed. Reuse the ticket listing
	// when it is in scope; otherwise list it once instead of opening
	// board.json and the ticket file for each DB row.
	var noiseNotes map[string]time.Time
	if filesync.Root(errBoard) != "" {
		var fileTickets []board.Ticket
		if i := slices.IndexFunc(files, func(f insightsFileBoard) bool { return f.id == errBoard.ID }); i >= 0 {
			fileTickets = files[i].tickets
		} else {
			fileTickets = insightsTickets(errBoard)
		}
		noiseNotes = make(map[string]time.Time)
		for _, ft := range fileTickets {
			for _, n := range ft.Notes {
				if hasNoiseLine(n.Text) {
					noiseNotes[ft.Slug] = n.At
					break
				}
			}
		}
	}
	for _, t := range tickets {
		created := time.Unix(t.CreatedAt, 0).UTC()
		if inWindow(created, since, now) {
			resp.Reliability.ErrorTicketsFiled++
		}
		noise := hasNoiseLine(t.Body)
		noiseAt, hasNoiseNote := noiseNotes[t.Slug]
		if noise || hasNoiseNote {
			resp.Reliability.ErrorTicketsNoiseTotal++
		}
		// DB-only body closures have no timestamp, so use the filing
		// time. A body marker takes precedence over a file note.
		closedInWindow := noise && inWindow(created, since, now) ||
			!noise && hasNoiseNote && inWindow(noiseAt, since, now)
		if closedInWindow {
			resp.Reliability.ErrorTicketsClosedAsNoise++
		}
	}
	return nil
}

func hasNoiseLine(text string) bool {
	return noiseLineRE.MatchString(text)
}

type ticketTurnKey struct {
	boardID int64
	slug    string
}

func turnObservedModels(t db.WorkerTurn) []string {
	if len(t.ObservedModels) > 0 {
		out := make([]string, 0, len(t.ObservedModels))
		for _, m := range t.ObservedModels {
			if m = strings.TrimSpace(m); m != "" {
				out = append(out, m)
			}
		}
		return out
	}
	if m := strings.TrimSpace(t.ObservedModel); m != "" {
		return []string{m}
	}
	return nil
}

func addInt64Value(dst **int64, v int64) {
	if *dst == nil {
		value := v
		*dst = &value
		return
	}
	**dst += v
}

type modelTokenTotals struct {
	input, cachedInput, cacheWrite, output, reasoning, total *int64
	known                                                    bool
}

func (m *modelTokenTotals) addTurn(t db.WorkerTurn) {
	addField := func(dst **int64, src *int64) {
		if src != nil {
			addInt64Value(dst, *src)
		}
	}
	addField(&m.input, t.InputTokens)
	addField(&m.cachedInput, t.CachedInputTokens)
	addField(&m.cacheWrite, t.CacheWriteTokens)
	addField(&m.output, t.OutputTokens)
	addField(&m.reasoning, t.ReasoningTokens)
	if t.TotalTokens != nil {
		addInt64Value(&m.total, *t.TotalTokens)
	} else if t.InputTokens != nil || t.OutputTokens != nil {
		// Codex reports Total = Input + Output; when a release omits the
		// total field but reports the components, derive it for aggregation
		// without rewriting the stored observed fields.
		var v int64
		if t.InputTokens != nil {
			v += *t.InputTokens
		}
		if t.OutputTokens != nil {
			v += *t.OutputTokens
		}
		addInt64Value(&m.total, v)
	}
	for _, src := range []*int64{t.InputTokens, t.CachedInputTokens, t.CacheWriteTokens, t.OutputTokens, t.ReasoningTokens, t.TotalTokens} {
		if src != nil {
			m.known = true
			break
		}
	}
}

func (m *modelTokenTotals) add(other modelTokenTotals) {
	copyField := func(dst **int64, src *int64) {
		if src != nil {
			addInt64Value(dst, *src)
		}
	}
	copyField(&m.input, other.input)
	copyField(&m.cachedInput, other.cachedInput)
	copyField(&m.cacheWrite, other.cacheWrite)
	copyField(&m.output, other.output)
	copyField(&m.reasoning, other.reasoning)
	copyField(&m.total, other.total)
	if other.known {
		m.known = true
	}
}

type modelMetricAccumulator struct {
	requestedModels map[string]bool
	sample          int
	reviewed        int
	unreviewed      int
	firstPass       int
	changes         int
	timeouts        int
	active          []time.Duration
	waiting         []time.Duration
	tokenTickets    int
	tokens          modelTokenTotals
	categories      map[string]*modelMetricAccumulator
}

func (a *modelMetricAccumulator) mergeRequested(rs map[string]bool) {
	if len(rs) == 0 {
		return
	}
	if a.requestedModels == nil {
		a.requestedModels = map[string]bool{}
	}
	for m := range rs {
		a.requestedModels[m] = true
	}
}

func (a *modelMetricAccumulator) requestedList() []string {
	if len(a.requestedModels) == 0 {
		return nil
	}
	out := make([]string, 0, len(a.requestedModels))
	for m := range a.requestedModels {
		out = append(out, m)
	}
	slices.Sort(out)
	return out
}

func (a *modelMetricAccumulator) addTicket(et efficiencyTicket, active time.Duration, hasActive bool, tokens modelTokenTotals, tokenKnown bool, category string) {
	a.sample++
	if et.reviewed {
		a.reviewed++
	} else {
		a.unreviewed++
	}
	if et.firstPassLGTM {
		a.firstPass++
	}
	if et.changesNeeded {
		a.changes++
	}
	if et.timeout {
		a.timeouts++
	}
	if hasActive {
		a.active = append(a.active, active)
	}
	if et.hasReadyToDoing {
		a.waiting = append(a.waiting, et.readyToDoing)
	}
	if tokenKnown {
		a.tokenTickets++
		a.tokens.add(tokens)
	}
	if a.categories == nil {
		a.categories = map[string]*modelMetricAccumulator{}
	}
	cat := a.categories[category]
	if cat == nil {
		cat = &modelMetricAccumulator{}
		a.categories[category] = cat
	}
	if category != "" {
		// The parent was already populated; categories accumulate the same
		// ticket once, with their own review/token/time samples.
		cat.addCategoryTicket(et, active, hasActive, tokens, tokenKnown)
	}
}

func (a *modelMetricAccumulator) addCategoryTicket(et efficiencyTicket, active time.Duration, hasActive bool, tokens modelTokenTotals, tokenKnown bool) {
	a.sample++
	if et.reviewed {
		a.reviewed++
	} else {
		a.unreviewed++
	}
	if et.firstPassLGTM {
		a.firstPass++
	}
	if et.changesNeeded {
		a.changes++
	}
	if et.timeout {
		a.timeouts++
	}
	if hasActive {
		a.active = append(a.active, active)
	}
	if et.hasReadyToDoing {
		a.waiting = append(a.waiting, et.readyToDoing)
	}
	if tokenKnown {
		a.tokenTickets++
		a.tokens.add(tokens)
	}
}

func (a *modelMetricAccumulator) metrics() InsightsModelMetrics {
	m := InsightsModelMetrics{
		SampleSize:         a.sample,
		ReviewedTickets:    a.reviewed,
		UnreviewedTickets:  a.unreviewed,
		FirstPassApprovals: a.firstPass,
		ChangesRequested:   a.changes,
		ReviewerTimeouts:   a.timeouts,
		ActiveTickets:      len(a.active),
		WaitingTickets:     len(a.waiting),
		TokenTickets:       a.tokenTickets,
		InputTokens:        a.tokens.input,
		CachedInputTokens:  a.tokens.cachedInput,
		CacheWriteTokens:   a.tokens.cacheWrite,
		OutputTokens:       a.tokens.output,
		ReasoningTokens:    a.tokens.reasoning,
		TotalTokens:        a.tokens.total,
	}
	if a.reviewed > 0 {
		n := float64(a.reviewed)
		v := float64(a.firstPass) / n
		m.FirstPassApprovalRate = &v
		v = float64(a.changes) / n
		m.ChangesRequestedRate = &v
		v = float64(a.timeouts) / n
		m.ReviewerTimeoutRate = &v
	}
	if len(a.active) > 0 {
		v := medianDuration(a.active).Seconds()
		m.MedianActiveSeconds = &v
	}
	if len(a.waiting) > 0 {
		v := medianDuration(a.waiting).Seconds()
		m.MedianWaitingSeconds = &v
	}
	if a.sample > 0 {
		v := float64(a.tokenTickets) / float64(a.sample)
		m.TokenCoverage = &v
		if m.TotalTokens != nil {
			per := float64(*m.TotalTokens) / float64(a.sample)
			m.TokensPerLandedTicket = &per
		}
	}
	return m
}

func ticketHasMixedModel(turns []db.WorkerTurn) (bool, map[string]bool) {
	models := map[string]bool{}
	mixedTurn := false
	for _, t := range turns {
		ms := turnObservedModels(t)
		if len(ms) > 1 {
			mixedTurn = true
		}
		for _, m := range ms {
			models[m] = true
		}
	}
	return mixedTurn || len(models) > 1, models
}

// turnInterval returns the turn's observed active interval. A running turn
// with no end yet extends to now so a window catches work that began before
// its start boundary; a turn with no start has no usable interval.
func turnInterval(t db.WorkerTurn, now time.Time) (start, end time.Time, ok bool) {
	if t.StartedAt != nil && *t.StartedAt > 0 {
		start = time.Unix(*t.StartedAt, 0).UTC()
	} else if t.FirstSeenAt > 0 {
		start = time.Unix(t.FirstSeenAt, 0).UTC()
	} else {
		return time.Time{}, time.Time{}, false
	}
	end = start
	if t.EndedAt != nil && *t.EndedAt > 0 {
		end = time.Unix(*t.EndedAt, 0).UTC()
	} else if t.Status == "running" && now.After(start) {
		end = now
	}
	if end.Before(start) {
		end = start
	}
	return start, end, true
}

// turnInWindow reports whether the turn's interval overlaps [since, now], so
// turns that started before since but were active or completed inside the
// window are not dropped.
func turnInWindow(t db.WorkerTurn, since, now time.Time) bool {
	start, end, ok := turnInterval(t, now)
	if !ok {
		return false
	}
	return !end.Before(since) && !start.After(now)
}

func modelEfficiencyOverview(me *InsightsModelEfficiency, cohort []efficiencyTicket) map[ticketTurnKey]efficiencyTicket {
	cohortByKey := make(map[ticketTurnKey]efficiencyTicket, len(cohort))
	var waiting []time.Duration
	reviewed := 0
	for _, et := range cohort {
		key := ticketTurnKey{boardID: et.boardID, slug: et.slug}
		cohortByKey[key] = et
		if et.reviewed {
			reviewed++
		} else {
			me.UnreviewedTickets++
		}
		if et.hasReadyToDoing {
			waiting = append(waiting, et.readyToDoing)
		}
	}
	me.ReviewedTickets = reviewed
	me.WaitingTickets = len(waiting)
	if len(waiting) > 0 {
		v := medianDuration(waiting).Seconds()
		me.MedianWaitingSeconds = &v
	}
	return cohortByKey
}

func groupModelTurns(me *InsightsModelEfficiency, turns []db.WorkerTurn, since, now time.Time) map[ticketTurnKey][]db.WorkerTurn {
	turnsByTicket := map[ticketTurnKey][]db.WorkerTurn{}
	for _, t := range turns {
		key := ticketTurnKey{boardID: t.BoardID, slug: t.TicketSlug}
		if t.TicketID != nil && t.TicketSlug == "" {
			// The slug is snapshotted with every persisted turn; if an older
			// or hand-seeded row lacks it, keep it out of landed attribution
			// rather than guessing from a ticket id that may be reused.
			continue
		}
		turnsByTicket[key] = append(turnsByTicket[key], t)
		if len(turnObservedModels(t)) > 1 && turnInWindow(t, since, now) {
			me.MixedModelTurns++
		}
	}
	return turnsByTicket
}

type ticketTurnSummary struct {
	model     string
	active    time.Duration
	hasActive bool
	tokens    modelTokenTotals
	category  string
	requested map[string]bool
}

func summarizeTicketTurns(turns []db.WorkerTurn) ticketTurnSummary {
	sum := ticketTurnSummary{category: "", requested: map[string]bool{}}
	mixed, modelSet := ticketHasMixedModel(turns)
	if mixed {
		sum.model = ""
		return sum
	}
	for m := range modelSet {
		sum.model = m
		break
	}
	if sum.model == "" {
		sum.model = "unknown"
	}
	for _, t := range turns {
		if t.StartedAt != nil && t.EndedAt != nil && *t.EndedAt >= *t.StartedAt {
			sum.active += time.Duration(*t.EndedAt-*t.StartedAt) * time.Second
			sum.hasActive = true
		}
		sum.tokens.addTurn(t)
		if sum.category == "" && strings.TrimSpace(t.TaskCategory) != "" {
			sum.category = strings.TrimSpace(t.TaskCategory)
		}
		if rm := strings.TrimSpace(t.RequestedModel); rm != "" {
			sum.requested[rm] = true
		}
	}
	if sum.category == "" {
		sum.category = "uncategorized"
	}
	return sum
}

// turnStartedAfter reports whether a turn's observed start is after at.
// Turns with no usable start are treated as part of the ticket's landed work
// rather than post-landing follow-up.
func turnStartedAfter(t db.WorkerTurn, at time.Time) bool {
	start, _, ok := turnInterval(t, at)
	return ok && start.After(at)
}

// landedTicketTurns keeps only turn evidence up to the ticket's landing time.
// Work from a later reopen or follow-up dispatch is unfinished work, not part
// of the landed ticket's model-efficiency cohort.
func landedTicketTurns(turns []db.WorkerTurn, landedAt time.Time) []db.WorkerTurn {
	out := make([]db.WorkerTurn, 0, len(turns))
	for _, t := range turns {
		if turnStartedAfter(t, landedAt) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func addLandedModelTickets(me *InsightsModelEfficiency, cohortByKey map[ticketTurnKey]efficiencyTicket, turnsByTicket map[ticketTurnKey][]db.WorkerTurn) map[string]*modelMetricAccumulator {
	models := map[string]*modelMetricAccumulator{}
	for key, et := range cohortByKey {
		ticketTurns := landedTicketTurns(turnsByTicket[key], et.landedAt)
		if len(ticketTurns) == 0 {
			continue
		}
		me.TicketsWithTurnEvidence++
		mixed, _ := ticketHasMixedModel(ticketTurns)
		if mixed {
			me.MixedModelTickets++
			continue
		}
		sum := summarizeTicketTurns(ticketTurns)
		acc := models[sum.model]
		if acc == nil {
			acc = &modelMetricAccumulator{}
			models[sum.model] = acc
		}
		acc.mergeRequested(sum.requested)
		acc.addTicket(et, sum.active, sum.hasActive, sum.tokens, sum.tokens.known, sum.category)
	}
	return models
}

func countUnfinishedModelTickets(me *InsightsModelEfficiency, cohortByKey map[ticketTurnKey]efficiencyTicket, turnsByTicket map[ticketTurnKey][]db.WorkerTurn, since, now time.Time) {
	for key, turns := range turnsByTicket {
		landed, isLanded := cohortByKey[key]
		var inWindowTurns []db.WorkerTurn
		for _, t := range turns {
			if !turnInWindow(t, since, now) {
				continue
			}
			// A landed ticket's in-window turns up to landing are its landed
			// evidence; only work started after landing is unfinished.
			if isLanded && !turnStartedAfter(t, landed.landedAt) {
				continue
			}
			inWindowTurns = append(inWindowTurns, t)
		}
		if len(inWindowTurns) == 0 {
			continue
		}
		me.UnfinishedTickets++
		me.UnfinishedTurns += len(inWindowTurns)
		if mixed, _ := ticketHasMixedModel(inWindowTurns); mixed {
			me.MixedModelTickets++
		}
	}
}

func modelEfficiencyRows(models map[string]*modelMetricAccumulator) []InsightsModelEfficiencyRow {
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	slices.Sort(names)
	rows := make([]InsightsModelEfficiencyRow, 0, len(names))
	for _, name := range names {
		acc := models[name]
		row := InsightsModelEfficiencyRow{
			ObservedModel:        name,
			RequestedModels:      acc.requestedList(),
			InsightsModelMetrics: acc.metrics(),
			TaskCategories:       []InsightsModelCategoryRow{},
		}
		catNames := make([]string, 0, len(acc.categories))
		for cat := range acc.categories {
			catNames = append(catNames, cat)
		}
		slices.Sort(catNames)
		for _, cat := range catNames {
			row.TaskCategories = append(row.TaskCategories, InsightsModelCategoryRow{
				TaskCategory:         cat,
				InsightsModelMetrics: acc.categories[cat].metrics(),
			})
		}
		rows = append(rows, row)
	}
	return rows
}

func (h *handlers) aggregateModelEfficiency(ctx context.Context, resp *InsightsResponse, cohort []efficiencyTicket, turnBoards []int64, since, now time.Time) error {
	var turns []db.WorkerTurn
	if h.store != nil && len(turnBoards) > 0 {
		landed := make([]db.WorkerTurnTicket, 0, len(cohort))
		for _, et := range cohort {
			landed = append(landed, db.WorkerTurnTicket{BoardID: et.boardID, TicketSlug: et.slug})
		}
		var err error
		turns, err = h.store.ListWorkerTurnsInWindow(ctx, turnBoards, since.Unix(), now.Unix(), landed)
		if err != nil {
			return err
		}
	}
	me := InsightsModelEfficiency{
		LandedTickets: len(cohort),
		Models:        []InsightsModelEfficiencyRow{},
	}
	cohortByKey := modelEfficiencyOverview(&me, cohort)
	turnsByTicket := groupModelTurns(&me, turns, since, now)
	models := addLandedModelTickets(&me, cohortByKey, turnsByTicket)
	countUnfinishedModelTickets(&me, cohortByKey, turnsByTicket, since, now)
	if me.LandedTickets > 0 {
		v := float64(me.TicketsWithTurnEvidence) / float64(me.LandedTickets)
		me.DataCoverage = &v
	}
	me.Models = modelEfficiencyRows(models)
	resp.ModelEfficiency = me
	return nil
}
