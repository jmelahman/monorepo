package api

import (
	"context"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/systemone"
)

// DecisionMinReviewed is the minimum number of reviewed answers required
// before Insights reports a site's accuracy as a percentage rather than
// "too few reviewed".
const DecisionMinReviewed = 10

// DecisionUnknownModel labels calls recorded without a model name (for example
// early timeouts before a backend without [decision].model has answered once).
const DecisionUnknownModel = "unknown model"

func resolveDecisionModel(configured string, asker systemone.Asker) string {
	if s := strings.TrimSpace(configured); s != "" {
		return s
	}
	if m, ok := asker.(interface{ Model() string }); ok {
		return strings.TrimSpace(m.Model())
	}
	return ""
}

// InsightsDecision is the decision section of GET /api/insights: the
// decision-model calls recorded in decision_calls during the window. Scope is
// always "server-wide": calls are recorded per server, not per board.
type InsightsDecision struct {
	Scope string `json:"scope"`
	// ConfiguredModel is the decision model currently configured on the server.
	ConfiguredModel string `json:"configured_model,omitempty"`
	// MinReviewed is the minimum reviewed count before accuracy is shown as a
	// percentage (10).
	MinReviewed int `json:"min_reviewed,omitempty"`
	Calls       int `json:"calls"`
	// Answered counts calls that returned a valid answer in time (Calls - Errors).
	Answered int `json:"answered"`
	// Timeouts counts calls that timed out (subset of Errors).
	Timeouts int `json:"timeouts"`
	// Errors counts calls that failed (timeout, transport, invalid answer
	// from the backend); their call sites failed open.
	Errors int `json:"errors"`
	// Applied counts calls whose answer the call site acted on.
	Applied int `json:"applied"`
	// HitRate is Applied / Calls.
	HitRate *float64 `json:"hit_rate,omitempty"`
	// AnsweredRate is Answered / Calls (share answered in time).
	AnsweredRate *float64 `json:"answered_rate,omitempty"`
	LatencyP95MS *int64   `json:"latency_p95_ms,omitempty"`
	// Sites holds one entry per call site for the currently configured model
	// (or each site's latest model when none is configured). Different models
	// are never mixed.
	Sites []InsightsDecisionSite `json:"sites"`
	// OtherModels keeps calls from non-configured / earlier models separate,
	// grouped by (call_site, model).
	OtherModels []InsightsDecisionSite   `json:"other_models,omitempty"`
	QueueDepth  InsightsDecisionQueue    `json:"queue_depth"`
	Outcomes    InsightsDecisionOutcomes `json:"outcomes"`
}

// InsightsDecisionQuestion is per-question review accuracy within a site.
type InsightsDecisionQuestion struct {
	QuestionID string   `json:"question_id"`
	Reviewed   int      `json:"reviewed"`
	Correct    int      `json:"correct"`
	Wrong      int      `json:"wrong"`
	Unsure     int      `json:"unsure"`
	Accuracy   *float64 `json:"accuracy,omitempty"`
}

// InsightsDecisionSite is one (call_site, model) share of InsightsDecision.
type InsightsDecisionSite struct {
	CallSite     string                     `json:"call_site"`
	Model        string                     `json:"model,omitempty"`
	Calls        int                        `json:"calls"`
	Answered     int                        `json:"answered"`
	Timeouts     int                        `json:"timeouts"`
	Errors       int                        `json:"errors"`
	Applied      int                        `json:"applied"`
	HitRate      *float64                   `json:"hit_rate,omitempty"`
	AnsweredRate *float64                   `json:"answered_rate,omitempty"`
	LatencyP95MS *int64                     `json:"latency_p95_ms,omitempty"`
	Reviewed     int                        `json:"reviewed"`
	Correct      int                        `json:"correct"`
	Wrong        int                        `json:"wrong"`
	Unsure       int                        `json:"unsure"`
	Accuracy     *float64                   `json:"accuracy,omitempty"`
	Questions    []InsightsDecisionQuestion `json:"questions,omitempty"`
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

type decisionSiteModelKey struct {
	site  string
	model string
}

func (h *handlers) aggregateDecision(ctx context.Context, resp *InsightsResponse, boards []db.Board, files []insightsFileBoard, since, now time.Time) error {
	calls, err := h.store.ListDecisionCalls(ctx, since, now)
	if err != nil {
		return err
	}
	d := &resp.Decision
	// Prefer explicit config, else the model the running backend last reported
	// (read dynamically so Kev.Model() updates as soon as it answers once).
	activeModel := resolveDecisionModel(h.decisionModel, h.triage)
	d.ConfiguredModel = activeModel
	d.MinReviewed = DecisionMinReviewed
	if len(calls) == 0 {
		return nil
	}
	reviewsByCall, err := h.store.ListDecisionReviewsInWindow(ctx, since, now)
	if err != nil {
		return err
	}

	var all []int64
	bySiteModel := map[decisionSiteModelKey][]db.DecisionCall{}
	siteModels := map[string]map[string]time.Time{}
	var skims, wakes []db.DecisionCall
	depthSum := 0
	for _, c := range calls {
		d.Calls++
		all = append(all, c.LatencyMS)
		model := strings.TrimSpace(c.Model)
		key := decisionSiteModelKey{site: c.CallSite, model: model}
		bySiteModel[key] = append(bySiteModel[key], c)
		if siteModels[c.CallSite] == nil {
			siteModels[c.CallSite] = map[string]time.Time{}
		}
		if prev, ok := siteModels[c.CallSite][model]; !ok || c.At.After(prev) {
			siteModels[c.CallSite][model] = c.At
		}
		status := c.EffectiveStatus()
		if status == systemone.StatusOK {
			d.Answered++
		} else {
			d.Errors++
			if status == systemone.StatusTimeout {
				d.Timeouts++
			}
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
	d.AnsweredRate = decisionRatio(d.Answered, d.Calls)
	d.LatencyP95MS = decisionP95(all)
	if d.QueueDepth.Samples > 0 {
		d.QueueDepth.Mean = new(float64(depthSum) / float64(d.QueueDepth.Samples))
	}

	// Never mix accuracy of different models: per call site, prefer the
	// configured or last-reported backend model; otherwise pick the site's
	// newest named model (never letting "" win while a named model exists).
	// Unnamed calls stay visible labeled "unknown model".
	for _, site := range slices.Sorted(maps.Keys(siteModels)) {
		models := siteModels[site]
		primary := activeModel
		if primary == "" {
			var latest time.Time
			for _, m := range slices.Sorted(maps.Keys(models)) {
				if m == "" {
					continue
				}
				if latest.IsZero() || models[m].After(latest) {
					latest = models[m]
					primary = m
				}
			}
		}
		for _, model := range slices.Sorted(maps.Keys(models)) {
			displayModel := model
			if displayModel == "" {
				displayModel = DecisionUnknownModel
			}
			stat := aggregateDecisionSite(site, displayModel, bySiteModel[decisionSiteModelKey{site: site, model: model}], reviewsByCall)
			if model == primary {
				d.Sites = append(d.Sites, stat)
			} else {
				d.OtherModels = append(d.OtherModels, stat)
			}
		}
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

func aggregateDecisionSite(site, model string, calls []db.DecisionCall, reviewsByCall map[int64][]db.DecisionReview) InsightsDecisionSite {
	s := InsightsDecisionSite{CallSite: site, Model: model}
	lat := make([]int64, 0, len(calls))
	qStats := map[string]*InsightsDecisionQuestion{}
	for _, c := range calls {
		s.Calls++
		lat = append(lat, c.LatencyMS)
		status := c.EffectiveStatus()
		if status == systemone.StatusOK {
			s.Answered++
			// Only answered calls contribute to accuracy; timeouts and errors
			// are counted separately and never count as wrong answers.
			for _, r := range reviewsByCall[c.ID] {
				qs := qStats[r.QuestionID]
				if qs == nil {
					qs = &InsightsDecisionQuestion{QuestionID: r.QuestionID}
					qStats[r.QuestionID] = qs
				}
				switch r.Verdict {
				case db.DecisionVerdictCorrect:
					s.Correct++
					s.Reviewed++
					qs.Correct++
					qs.Reviewed++
				case db.DecisionVerdictWrong:
					s.Wrong++
					s.Reviewed++
					qs.Wrong++
					qs.Reviewed++
				case db.DecisionVerdictUnsure:
					s.Unsure++
					qs.Unsure++
				}
			}
		} else {
			s.Errors++
			if status == systemone.StatusTimeout {
				s.Timeouts++
			}
		}
		if c.Applied {
			s.Applied++
		}
	}
	s.HitRate = decisionRatio(s.Applied, s.Calls)
	s.AnsweredRate = decisionRatio(s.Answered, s.Calls)
	s.LatencyP95MS = decisionP95(lat)
	s.Accuracy = decisionRatio(s.Correct, s.Reviewed)
	for _, qid := range slices.Sorted(maps.Keys(qStats)) {
		qs := qStats[qid]
		qs.Accuracy = decisionRatio(qs.Correct, qs.Reviewed)
		s.Questions = append(s.Questions, *qs)
	}
	return s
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
