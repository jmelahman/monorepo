package api

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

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
	var out []db.WorkerTurn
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
	comparisons := map[modelComparisonKey]*InsightsModelComparison{}
	for key, et := range cohortByKey {
		ticketTurns := landedTicketTurns(turnsByTicket[key], et.landedAt)
		addModelComparison(comparisons, et, ticketTurns)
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
	me.Comparisons = finishModelComparisons(comparisons)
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

// insightsTurns loads, in one query, the worker turn evidence both the model
// efficiency and Done breakdown read: turns overlapping the window plus every
// turn of a landed or Done ticket, whose older turns still attribute it.
func (h *handlers) insightsTurns(ctx context.Context, cohort []efficiencyTicket, done []doneEvent, turnBoards []int64, since, now time.Time) ([]db.WorkerTurn, error) {
	if h.store == nil || len(turnBoards) == 0 {
		return nil, nil
	}
	tickets := make([]db.WorkerTurnTicket, 0, len(cohort)+len(done))
	seen := make(map[ticketTurnKey]bool, len(cohort)+len(done))
	add := func(boardID int64, slug string) {
		key := ticketTurnKey{boardID: boardID, slug: slug}
		if !seen[key] {
			seen[key] = true
			tickets = append(tickets, db.WorkerTurnTicket{BoardID: boardID, TicketSlug: slug})
		}
	}
	for _, et := range cohort {
		add(et.boardID, et.slug)
	}
	for _, d := range done {
		add(d.boardID, d.slug)
	}
	return h.store.ListWorkerTurnsInWindow(ctx, turnBoards, since.Unix(), now.Unix(), tickets)
}

// aggregateModelEfficiency reads only in-window turns of tickets outside the
// landed cohort, so the older Done-ticket turns insightsTurns also loads never
// change it.
func aggregateModelEfficiency(resp *InsightsResponse, cohort []efficiencyTicket, turns []db.WorkerTurn, since, now time.Time) {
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
}
