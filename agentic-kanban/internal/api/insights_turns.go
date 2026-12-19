package api

import (
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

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
