package api

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

// Comparisons never pool boards or task categories. Mixed and unavailable
// attribution have their own rows, not credit toward an observed model.
type InsightsModelComparison struct {
	BoardID       int64  `json:"board_id"`
	TaskCategory  string `json:"task_category"`
	Harness       string `json:"harness,omitempty"`
	ObservedModel string `json:"observed_model,omitempty"`
	MixedModel    bool   `json:"mixed_model,omitempty"`
	MixedHarness  bool   `json:"mixed_harness,omitempty"`
	SmallSample   bool   `json:"small_sample"`
	MissingTurns  int    `json:"missing_turn_evidence_tickets"`
	PartialModels int    `json:"incomplete_model_tickets"`
	PartialTokens int    `json:"incomplete_token_tickets"`
	InsightsModelMetrics
	Turnaround   InsightsModelDistribution  `json:"turnaround_seconds"`
	Active       InsightsModelDistribution  `json:"active_seconds"`
	Waiting      InsightsModelDistribution  `json:"waiting_seconds"`
	ReviewRounds InsightsModelDistribution  `json:"review_rounds"`
	Tickets      []InsightsComparisonTicket `json:"tickets"`
}

type InsightsModelDistribution struct {
	N      int      `json:"n"`
	Median *float64 `json:"median,omitempty"`
	P90    *float64 `json:"p90,omitempty"`
}

type InsightsComparisonTicket struct {
	Slug            string     `json:"slug"`
	FirstDispatchAt *time.Time `json:"first_dispatch_at,omitempty"`
	LandedAt        time.Time  `json:"landed_at"`
	Turnaround      *float64   `json:"turnaround_seconds,omitempty"`
	Active          *float64   `json:"active_seconds,omitempty"`
	Waiting         *float64   `json:"waiting_seconds,omitempty"`
	Rounds          *int       `json:"review_rounds,omitempty"`
	Rework          bool       `json:"changes_requested"`
	ReviewerTimeout bool       `json:"reviewer_timeout"`
	ObservedModels  []string   `json:"observed_models,omitempty"`
	RequestedModels []string   `json:"requested_models,omitempty"`
	Turns           int        `json:"turns"`
	UnknownTurns    int        `json:"turns_without_model"`
	TokenTurns      int        `json:"turns_with_tokens"`
	Tokens          *int64     `json:"total_tokens,omitempty"`
}

type modelComparisonKey struct {
	boardID                  int64
	category, driver, model  string
	mixedModel, mixedHarness bool
}

func comparisonTicket(et efficiencyTicket, turns []db.WorkerTurn) (modelComparisonKey, InsightsComparisonTicket) {
	k := modelComparisonKey{boardID: et.boardID, category: et.dispatchCategory, driver: et.dispatchHarness, mixedHarness: et.mixedHarness}
	t := InsightsComparisonTicket{Slug: et.slug, LandedAt: et.landedAt, Rework: et.changesNeeded, ReviewerTimeout: et.timeout, Turns: len(turns)}
	if et.reviewed {
		t.Rounds = &et.rounds
	}
	if !et.firstDispatch.IsZero() {
		t.FirstDispatchAt = &et.firstDispatch
		wall := et.landedAt.Sub(et.firstDispatch).Seconds()
		t.Turnaround = &wall
	}
	k.mixedModel, _ = ticketHasMixedModel(turns)
	for _, turn := range turns {
		if et.firstDispatch.IsZero() && k.category == "" {
			k.category = strings.TrimSpace(turn.TaskCategory)
		}
		models := turnObservedModels(turn)
		if len(models) == 0 {
			t.UnknownTurns++
		}
		for _, model := range models {
			t.ObservedModels = appendUnique(t.ObservedModels, model)
		}
		if model := strings.TrimSpace(turn.RequestedModel); model != "" {
			t.RequestedModels = appendUnique(t.RequestedModels, model)
		}
		var tokens modelTokenTotals
		tokens.addTurn(turn)
		if tokens.total != nil {
			t.TokenTurns++
			addInt64Value(&t.Tokens, *tokens.total)
		}
	}
	if k.category == "" {
		k.category = "uncategorized"
	}
	if len(turns) != 0 {
		// #916's persisted worker turns come exclusively from Codex.
		k.mixedHarness = k.mixedHarness || (k.driver != "" && k.driver != "codex")
		k.driver = "codex"
	}
	if k.mixedHarness {
		k.driver = ""
	}
	if !k.mixedModel && !k.mixedHarness && len(t.ObservedModels) == 1 && t.UnknownTurns == 0 {
		k.model = t.ObservedModels[0]
	}
	slices.Sort(t.ObservedModels)
	slices.Sort(t.RequestedModels)
	// Do not estimate waiting from a partial interval set, or assign Codex
	// intervals to work on a second harness for which we lack evidence.
	if !k.mixedHarness {
		t.Active = observedActiveSeconds(turns, et.firstDispatch, et.landedAt)
	}
	if t.Turnaround != nil && t.Active != nil {
		waiting := *t.Turnaround - *t.Active
		t.Waiting = &waiting
	}
	return k, t
}

func appendUnique(values []string, value string) []string {
	if !slices.Contains(values, value) {
		return append(values, value)
	}
	return values
}

// See REGRESSIONS.md: "Turnaround needs dispatch and observed intervals".
// observedActiveSeconds merges overlapping intervals and clips them to the
// turnaround window. It is unavailable until every known turn has timings.
// With no dispatch, active time is still measurable up to landing.
func observedActiveSeconds(turns []db.WorkerTurn, dispatch, landed time.Time) *float64 {
	if len(turns) == 0 {
		return nil
	}
	type interval struct{ start, end int64 }
	var spans []interval
	for _, t := range turns {
		if t.StartedAt == nil || t.EndedAt == nil || *t.StartedAt <= 0 || *t.EndedAt < *t.StartedAt || t.Status == "running" {
			return nil
		}
		start, end := *t.StartedAt, min(*t.EndedAt, landed.Unix())
		if !dispatch.IsZero() {
			start = max(start, dispatch.Unix())
		}
		if end >= start {
			spans = append(spans, interval{start, end})
		}
	}
	if len(spans) == 0 {
		return nil
	}
	slices.SortFunc(spans, func(a, b interval) int { return cmp.Compare(a.start, b.start) })
	var total int64
	end := spans[0].start
	for _, span := range spans {
		if span.end > end {
			total += span.end - max(span.start, end)
			end = span.end
		}
	}
	seconds := float64(total)
	return &seconds
}

func addModelComparison(groups map[modelComparisonKey]*InsightsModelComparison, et efficiencyTicket, turns []db.WorkerTurn) {
	k, t := comparisonTicket(et, turns)
	g := groups[k]
	if g == nil {
		g = &InsightsModelComparison{BoardID: k.boardID, TaskCategory: k.category, Harness: k.driver, ObservedModel: k.model, MixedHarness: k.mixedHarness, MixedModel: k.mixedModel}
		groups[k] = g
	}
	g.Tickets = append(g.Tickets, t)
	if et.firstPassLGTM {
		g.FirstPassApprovals++
	}
}

func distribution(values []float64) InsightsModelDistribution {
	d := InsightsModelDistribution{N: len(values)}
	if d.N == 0 {
		return d
	}
	slices.Sort(values)
	median := (values[(d.N-1)/2] + values[d.N/2]) / 2
	p90 := values[d.N-1-d.N/10] // nearest rank ceil(.9*n), zero-indexed
	d.Median, d.P90 = &median, &p90
	return d
}

func (g *InsightsModelComparison) summarize() {
	var wall, active, waiting, rounds []float64
	for _, t := range g.Tickets {
		if t.Turns == 0 {
			g.MissingTurns++
		}
		if t.Turns == 0 || t.UnknownTurns > 0 {
			g.PartialModels++
		}
		if t.Turns == 0 || t.TokenTurns < t.Turns {
			g.PartialTokens++
		}
		if t.Tokens != nil {
			g.TokenTickets++
			addInt64Value(&g.TotalTokens, *t.Tokens)
		}
		if t.Rounds != nil {
			g.ReviewedTickets++
			rounds = append(rounds, float64(*t.Rounds))
		}
		if t.Rework {
			g.ChangesRequested++
		}
		if t.ReviewerTimeout {
			g.ReviewerTimeouts++
		}
		if t.Turnaround != nil {
			wall = append(wall, *t.Turnaround)
		}
		if t.Active != nil {
			active = append(active, *t.Active)
		}
		if t.Waiting != nil {
			waiting = append(waiting, *t.Waiting)
		}
	}
	g.SampleSize = len(g.Tickets)
	g.SmallSample = g.SampleSize < 5
	g.UnreviewedTickets = g.SampleSize - g.ReviewedTickets
	g.Turnaround, g.Active, g.Waiting, g.ReviewRounds = distribution(wall), distribution(active), distribution(waiting), distribution(rounds)
	g.ActiveTickets, g.WaitingTickets = g.Active.N, g.Waiting.N
	g.MedianActiveSeconds, g.MedianWaitingSeconds = g.Active.Median, g.Waiting.Median
	ratio := func(num, den int) *float64 {
		if den == 0 {
			return nil
		}
		v := float64(num) / float64(den)
		return &v
	}
	g.FirstPassApprovalRate = ratio(g.FirstPassApprovals, g.ReviewedTickets)
	g.ChangesRequestedRate = ratio(g.ChangesRequested, g.ReviewedTickets)
	g.ReviewerTimeoutRate = ratio(g.ReviewerTimeouts, g.ReviewedTickets)
	g.TokenCoverage = ratio(g.TokenTickets, g.SampleSize)
	if g.TotalTokens != nil {
		per := float64(*g.TotalTokens) / float64(g.SampleSize)
		g.TokensPerLandedTicket = &per
	}
	slices.SortFunc(g.Tickets, func(a, b InsightsComparisonTicket) int { return cmp.Compare(a.Slug, b.Slug) })
}

func finishModelComparisons(groups map[modelComparisonKey]*InsightsModelComparison) []InsightsModelComparison {
	out := make([]InsightsModelComparison, 0, len(groups))
	for _, group := range groups {
		group.summarize()
		out = append(out, *group)
	}
	slices.SortFunc(out, func(a, b InsightsModelComparison) int {
		return cmp.Or(cmp.Compare(a.BoardID, b.BoardID), cmp.Compare(a.TaskCategory, b.TaskCategory),
			cmp.Compare(a.Harness, b.Harness), cmp.Compare(a.ObservedModel, b.ObservedModel),
			cmp.Compare(boolInt(a.MixedHarness), boolInt(b.MixedHarness)), cmp.Compare(boolInt(a.MixedModel), boolInt(b.MixedModel)))
	})
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
