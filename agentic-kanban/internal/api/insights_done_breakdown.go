package api

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
)

// Done breakdown identities when a dimension has no single known value.
const (
	// breakdownMixed marks a Done ticket with more than one known identity.
	breakdownMixed = "Mixed"
	// breakdownUnknown marks a Done ticket with no evidence for a dimension.
	breakdownUnknown = "Unknown"
)

// InsightsDoneBreakdownRow counts the Done tickets of one UTC day attributed
// to one worker harness and one observed model. Harness comes from the
// ticket's dispatch history up to the counted Done move, else from the
// harness recorded on its session row; a ticket with neither is left out.
// Harness is "Mixed" for several dispatched harnesses. The model comes from
// its persisted worker turns up to the Done move: "Mixed" for several known
// models, "Unknown" when there are none.
type InsightsDoneBreakdownRow struct {
	DayUTC        string `json:"day_utc"`
	Harness       string `json:"harness"`
	ObservedModel string `json:"observed_model"`
	Count         int    `json:"count"`
}

// doneEvent is one ticket's counted Done move in the report window.
type doneEvent struct {
	boardID int64
	slug    string
	at      time.Time
	harness string
}

// breakdownIdentity collapses a set of known identities to one label.
func breakdownIdentity(set map[string]bool) string {
	switch len(set) {
	case 0:
		return breakdownUnknown
	case 1:
		for v := range set {
			return v
		}
	}
	return breakdownMixed
}

// aggregateDoneBreakdown groups the throughput's Done events by day, harness
// and observed model, leaving out tickets whose harness is unknown. Turns that started after the Done move belong to later
// work and never attribute it. See REGRESSIONS.md: "Insights reports are cached and built behind the request" — it reads only what the report already loaded.
func aggregateDoneBreakdown(resp *InsightsResponse, events []doneEvent, turns []db.WorkerTurn, sessions map[int64][]db.TicketSession) {
	sessionHarness := map[ticketTurnKey]string{}
	for boardID, rows := range sessions {
		for _, s := range rows {
			if s.TicketSlug != "" && harness.IsKnown(s.Harness) {
				sessionHarness[ticketTurnKey{boardID: boardID, slug: s.TicketSlug}] = s.Harness
			}
		}
	}
	turnsByTicket := map[ticketTurnKey][]db.WorkerTurn{}
	for _, t := range turns {
		if t.TicketSlug == "" {
			continue
		}
		key := ticketTurnKey{boardID: t.BoardID, slug: t.TicketSlug}
		turnsByTicket[key] = append(turnsByTicket[key], t)
	}
	counts := map[InsightsDoneBreakdownRow]int{}
	for _, ev := range events {
		harnessID := ev.harness
		if harnessID == breakdownUnknown {
			harnessID = sessionHarness[ticketTurnKey{boardID: ev.boardID, slug: ev.slug}]
		}
		if harnessID == "" {
			continue
		}
		models := map[string]bool{}
		for _, t := range turnsByTicket[ticketTurnKey{boardID: ev.boardID, slug: ev.slug}] {
			if turnStartedAfter(t, ev.at) {
				continue
			}
			for _, m := range turnObservedModels(t) {
				models[m] = true
			}
		}
		key := InsightsDoneBreakdownRow{
			DayUTC:        ev.at.UTC().Format("2006-01-02"),
			Harness:       harnessID,
			ObservedModel: breakdownIdentity(models),
		}
		counts[key]++
	}
	rows := make([]InsightsDoneBreakdownRow, 0, len(counts))
	for key, n := range counts {
		key.Count = n
		rows = append(rows, key)
	}
	slices.SortFunc(rows, func(a, b InsightsDoneBreakdownRow) int {
		return cmp.Or(
			strings.Compare(a.DayUTC, b.DayUTC),
			strings.Compare(a.Harness, b.Harness),
			strings.Compare(a.ObservedModel, b.ObservedModel),
		)
	})
	resp.Throughput.DoneBreakdown = rows
}
