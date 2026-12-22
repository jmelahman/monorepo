package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/pricing"
)

// How much of a ticket's work has known tokens.
const (
	usageFull    = "full"
	usagePartial = "partial" // at least: a part is missing
	usageUnknown = "unknown"
)

// shortAttempt is how long an attempt can last and have made no model call: its
// worker may have been stopped before it was given anything to do.
const shortAttempt = time.Minute

// UsageTotals adds up tokens. The counts don't overlap, except that
// OutputTokens includes ReasoningTokens. CostUSD is what they would cost at the
// providers' public API prices, and null when no model among them has a price;
// UnpricedTokens are in no cost.
type UsageTotals struct {
	InputTokens      int64    `json:"input_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	ReasoningTokens  int64    `json:"reasoning_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
	UnpricedTokens   int64    `json:"unpriced_tokens"`
}

func (t *UsageTotals) add(u db.TokenUsage) {
	written := u.CacheWrite + u.CacheWriteLong
	t.InputTokens += u.Input
	t.CacheReadTokens += u.CacheRead
	t.CacheWriteTokens += written
	t.OutputTokens += u.Output
	t.ReasoningTokens += u.Reasoning
	usd, ok := pricing.Cost(u.Model, u.Tier, pricing.Tokens{
		Input: u.Input, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, CacheWriteLong: u.CacheWriteLong, Output: u.Output,
	})
	if !ok {
		t.UnpricedTokens += u.Input + u.CacheRead + written + u.Output
		return
	}
	if t.CostUSD != nil {
		usd += *t.CostUSD
	}
	t.CostUSD = &usd
}

// ModelUsage is one model's part of a UsageSplit. Model is "" when the harness
// didn't say.
type ModelUsage struct {
	Model string `json:"model"`
	UsageTotals
}

// UsageSplit is a total and the models it is made of, dearest first.
type UsageSplit struct {
	UsageTotals
	Models []ModelUsage `json:"models"`
}

func splitUsage(usage []db.TokenUsage) UsageSplit {
	s := UsageSplit{Models: []ModelUsage{}}
	for _, u := range usage {
		s.add(u)
		name := pricing.Name(u.Model)
		i := slices.IndexFunc(s.Models, func(m ModelUsage) bool { return m.Model == name })
		if i < 0 {
			i = len(s.Models)
			s.Models = append(s.Models, ModelUsage{Model: name})
		}
		s.Models[i].add(u)
	}
	slices.SortFunc(s.Models, func(a, b ModelUsage) int {
		return cmp.Or(cmp.Compare(usd(b.CostUSD), usd(a.CostUSD)), cmp.Compare(b.OutputTokens, a.OutputTokens), cmp.Compare(a.Model, b.Model))
	})
	return s
}

func usd(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

// TicketUsage is the body of GET /api/tickets/{id}/usage: the tokens of a
// ticket's work over all its attempts, and those of its automatic reviews.
type TicketUsage struct {
	// Known is "full", "partial" when an attempt or review has no tokens on
	// record, so that the real figures are higher, or "unknown". Note says
	// what is missing.
	Known    string `json:"known"`
	Note     string `json:"note"`
	Attempts int    `json:"attempts"`
	// Running says that an attempt still runs, so there is more to come.
	Running bool `json:"running"`
	// Backfilled says that some of it was read from logs of before the server
	// recorded tokens.
	Backfilled bool        `json:"backfilled"`
	Total      UsageTotals `json:"total"` // Work and Reviews
	Work       UsageSplit  `json:"work"`
	Reviews    UsageSplit  `json:"reviews"`
	// PricesChecked is the day the prices were read, as YYYY-MM-DD.
	PricesChecked string `json:"prices_checked"`
}

// usageGaps is what is missing from a ticket's usage.
type usageGaps struct {
	known             string
	attempts, reviews int // without tokens
	running           bool
	pending           int // running attempts without tokens, not in attempts
}

// findUsageGaps compares a ticket's recorded usage with the attempts and
// automatic reviews it should have come from. The ticket and Insights both ask
// here, so they agree on which tickets are fully known.
func findUsageGaps(attempts []db.Attempt, verdicts []db.Verdict, usage []db.TokenUsage) usageGaps {
	var g usageGaps
	work := func(a db.Attempt) bool {
		return slices.ContainsFunc(usage, func(u db.TokenUsage) bool { return u.Role == db.UsageWorker && u.RunID == a.RunID })
	}
	for _, a := range attempts {
		running := a.EndedAt.IsZero() && !a.Backfilled
		g.running = g.running || running
		if running && !work(a) {
			g.pending++
		}
		if running || !a.EndedAt.IsZero() && a.EndedAt.Sub(a.StartedAt) < shortAttempt {
			continue
		}
		if !work(a) {
			g.attempts++
		}
	}
	// Each round of review is a conversation of its own.
	var reviews []string
	for _, u := range usage {
		if u.Role == db.UsageReview && !slices.Contains(reviews, u.Conversation) {
			reviews = append(reviews, u.Conversation)
		}
	}
	for _, v := range verdicts {
		if v.Source == db.VerdictFromAutoReview && v.Verdict != db.VerdictError {
			g.reviews++
		}
	}
	g.reviews = max(0, g.reviews-len(reviews))
	switch {
	case len(usage) == 0:
		g.known = usageUnknown
	case g.attempts > 0 || g.reviews > 0 || len(attempts) == 0:
		g.known = usagePartial
	default:
		g.known = usageFull
	}
	return g
}

func (g usageGaps) note(attempts int) string {
	switch {
	case g.known == usageFull:
		return ""
	case attempts == 0:
		return "No work on this ticket is on record."
	case g.known == usageUnknown && g.running && g.attempts == 0:
		return "Nothing counted yet. Tokens appear when the worker's turn ends."
	case g.known == usageUnknown:
		return "The logs of this ticket's work are gone or hold no tokens."
	}
	var missing []string
	if g.attempts > 0 {
		missing = append(missing, fmt.Sprintf("%d of %s", g.attempts, plural(attempts, "attempt")))
	}
	if g.reviews > 0 {
		missing = append(missing, plural(g.reviews, "automatic review"))
	}
	return "Partly known, so the real figures are higher. No tokens on record for " + strings.Join(missing, " and ") + "."
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func (h *handlers) ticketUsage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid, err := h.store.GetTicketUID(ctx, pathID(r))
	if err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	usage, err := h.store.TicketUsage(ctx, uid)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	attempts, err := h.store.TicketAttempts(ctx, uid)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	verdicts, err := h.store.TicketVerdicts(ctx, uid)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	gaps := findUsageGaps(attempts, verdicts, usage)
	out := TicketUsage{
		Known: gaps.known, Note: gaps.note(len(attempts)), Attempts: len(attempts), Running: gaps.running,
		PricesChecked: pricing.Checked(),
	}
	var work, reviews []db.TokenUsage
	for _, u := range usage {
		out.Backfilled = out.Backfilled || u.Backfilled
		out.Total.add(u)
		if u.Role == db.UsageReview {
			reviews = append(reviews, u)
		} else {
			work = append(work, u)
		}
	}
	out.Work, out.Reviews = splitUsage(work), splitUsage(reviews)
	writeJSON(w, http.StatusOK, out)
}

// usageChangedIn has the tokens of a session's work counted again soon.
func (h *handlers) usageChangedIn(sessionID int64) {
	if h.usageRecorder != nil {
		h.usageRecorder.Session(sessionID)
	}
}

// reportTicketUsage tells clients that a ticket's tokens were counted. For
// ticket 0, a change to many, only Insights is worth telling.
func (h *handlers) reportTicketUsage(ticketID int64) {
	h.invalidateInsights()
	h.publishTicketProgress(context.Background(), ticketID)
}
