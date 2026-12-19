package api

import (
	"context"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/systemone"
)

// InsightsDecision is the decision section of GET /api/insights: the
// decision-model calls recorded in decision_calls during the window. Scope is
// always "server-wide": calls are recorded per server, not per board.
type InsightsDecision struct {
	Scope string `json:"scope"`
	Calls int    `json:"calls"`
	// Errors counts calls that failed (timeout, transport, invalid answer
	// from the backend); their call sites failed open.
	Errors int `json:"errors"`
	// Applied counts calls whose answer the call site acted on.
	Applied int `json:"applied"`
	// HitRate is Applied / Calls.
	HitRate      *float64                 `json:"hit_rate,omitempty"`
	LatencyP95MS *int64                   `json:"latency_p95_ms,omitempty"`
	Sites        []InsightsDecisionSite   `json:"sites"`
	QueueDepth   InsightsDecisionQueue    `json:"queue_depth"`
	Outcomes     InsightsDecisionOutcomes `json:"outcomes"`
}

// InsightsDecisionSite is one call site's share of InsightsDecision.
type InsightsDecisionSite struct {
	CallSite     string   `json:"call_site"`
	Calls        int      `json:"calls"`
	Errors       int      `json:"errors"`
	Applied      int      `json:"applied"`
	HitRate      *float64 `json:"hit_rate,omitempty"`
	LatencyP95MS *int64   `json:"latency_p95_ms,omitempty"`
}

// InsightsDecisionQueue is the director's notice-queue depth when each
// notice was scored.
type InsightsDecisionQueue struct {
	Samples int      `json:"samples"`
	Mean    *float64 `json:"mean,omitempty"`
	Max     int      `json:"max"`
}

// InsightsDecisionOutcomes joins applied answers to what happened next.
// SkimCalls are finished-work triage calls that chose "skim the diff";
// SkimChangesNeeded of them were followed by an "Auto-review ... CHANGES
// NEEDED" note on the same ticket. WakeCalls are error pre-triage calls that
// woke the SRE agent; WakeNoise of those error tickets were closed as noise.
type InsightsDecisionOutcomes struct {
	SkimCalls             int      `json:"skim_calls"`
	SkimChangesNeeded     int      `json:"skim_changes_needed"`
	SkimChangesNeededRate *float64 `json:"skim_changes_needed_rate,omitempty"`
	WakeCalls             int      `json:"wake_calls"`
	WakeNoise             int      `json:"wake_noise"`
	WakeNoiseRate         *float64 `json:"wake_noise_rate,omitempty"`
}

type decisionTicketKey struct {
	boardID int64
	slug    string
}

func (h *handlers) aggregateDecision(ctx context.Context, resp *InsightsResponse, boards []db.Board, files []insightsFileBoard, since, now time.Time) error {
	calls, err := h.store.ListDecisionCalls(ctx, since, now)
	if err != nil {
		return err
	}
	d := &resp.Decision
	var all []int64
	bySite := map[string][]db.DecisionCall{}
	var skims, wakes []db.DecisionCall
	depthSum := 0
	for _, c := range calls {
		d.Calls++
		all = append(all, c.LatencyMS)
		bySite[c.CallSite] = append(bySite[c.CallSite], c)
		if c.Error != "" {
			d.Errors++
		}
		if c.Applied {
			d.Applied++
		}
		if c.CallSite == systemone.SiteNoticeAttention && c.QueueDepth != nil {
			d.QueueDepth.Samples++
			depthSum += *c.QueueDepth
			d.QueueDepth.Max = max(d.QueueDepth.Max, *c.QueueDepth)
		}
		switch {
		case c.CallSite == systemone.SiteFinishedTriage && c.Applied && c.Outcome == systemone.OutcomeSkim:
			skims = append(skims, c)
		case c.CallSite == systemone.SiteErrorPreTriage && c.Applied && c.Outcome == systemone.OutcomeWake:
			wakes = append(wakes, c)
		}
	}
	d.HitRate = decisionRatio(d.Applied, d.Calls)
	d.LatencyP95MS = decisionP95(all)
	if d.QueueDepth.Samples > 0 {
		d.QueueDepth.Mean = new(float64(depthSum) / float64(d.QueueDepth.Samples))
	}
	for _, site := range slices.Sorted(maps.Keys(bySite)) {
		s := InsightsDecisionSite{CallSite: site}
		var lat []int64
		for _, c := range bySite[site] {
			s.Calls++
			lat = append(lat, c.LatencyMS)
			if c.Error != "" {
				s.Errors++
			}
			if c.Applied {
				s.Applied++
			}
		}
		s.HitRate = decisionRatio(s.Applied, s.Calls)
		s.LatencyP95MS = decisionP95(lat)
		d.Sites = append(d.Sites, s)
	}

	d.Outcomes.SkimCalls = len(skims)
	if len(skims) > 0 {
		d.Outcomes.SkimChangesNeeded = skimChangesNeeded(skims, boards, files)
		d.Outcomes.SkimChangesNeededRate = decisionRatio(d.Outcomes.SkimChangesNeeded, len(skims))
	}
	d.Outcomes.WakeCalls = len(wakes)
	if len(wakes) > 0 {
		noise, err := h.errorNoiseTickets(ctx, boards, files)
		if err != nil {
			return err
		}
		for _, c := range wakes {
			if noise[decisionTicketKey{c.BoardID, c.Subject}] {
				d.Outcomes.WakeNoise++
			}
		}
		d.Outcomes.WakeNoiseRate = decisionRatio(d.Outcomes.WakeNoise, len(wakes))
	}
	return nil
}

// skimChangesNeeded counts skim calls followed by a CHANGES NEEDED
// auto-review note on the scored ticket. Notes live in board files, so it
// reuses the in-scope listing and opens any other board once.
func skimChangesNeeded(skims []db.DecisionCall, boards []db.Board, files []insightsFileBoard) int {
	tickets := map[int64][]board.Ticket{}
	for _, f := range files {
		tickets[f.id] = f.tickets
	}
	n := 0
	for _, c := range skims {
		ts, ok := tickets[c.BoardID]
		if !ok {
			if i := slices.IndexFunc(boards, func(b db.Board) bool { return b.ID == c.BoardID }); i >= 0 {
				ts = insightsTickets(&boards[i])
			}
			tickets[c.BoardID] = ts
		}
		i := slices.IndexFunc(ts, func(t board.Ticket) bool { return t.Slug == c.Subject })
		if i < 0 {
			continue
		}
		for _, note := range ts[i].Notes {
			if r, ok := parseAutoReviewNote(note.Text); ok && r.outcome == "CHANGES NEEDED" && !note.At.Before(c.At) {
				n++
				break
			}
		}
	}
	return n
}

// errorNoiseTickets returns the Errors board's tickets closed as noise, by a
// Noise: line in the body or in a file note.
func (h *handlers) errorNoiseTickets(ctx context.Context, boards []db.Board, files []insightsFileBoard) (map[decisionTicketKey]bool, error) {
	errBoard := resolveErrorsBoard(boards)
	if errBoard == nil {
		return map[decisionTicketKey]bool{}, nil
	}
	tickets, err := h.store.ListTickets(ctx, errBoard.ID)
	if err != nil {
		return nil, err
	}
	archived, err := h.store.ListArchivedTickets(ctx, errBoard.ID)
	if err != nil {
		return nil, err
	}
	noise := map[decisionTicketKey]bool{}
	for _, t := range append(tickets, archived...) {
		if hasNoiseLine(t.Body) {
			noise[decisionTicketKey{errBoard.ID, t.Slug}] = true
		}
	}
	if filesync.Root(errBoard) != "" {
		var fileTickets []board.Ticket
		if i := slices.IndexFunc(files, func(f insightsFileBoard) bool { return f.id == errBoard.ID }); i >= 0 {
			fileTickets = files[i].tickets
		} else {
			fileTickets = insightsTickets(errBoard)
		}
		for _, ft := range fileTickets {
			if slices.ContainsFunc(ft.Notes, func(n board.Note) bool { return hasNoiseLine(n.Text) }) {
				noise[decisionTicketKey{errBoard.ID, ft.Slug}] = true
			}
		}
	}
	return noise, nil
}

func decisionRatio(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	return new(float64(n) / float64(d))
}

// p95 is the nearest-rank 95th percentile.
func decisionP95(v []int64) *int64 {
	if len(v) == 0 {
		return nil
	}
	s := slices.Sorted(slices.Values(v))
	return new(s[int(math.Ceil(0.95*float64(len(s))))-1])
}
