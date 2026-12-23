package api

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/pricing"
)

// InsightsCostSummary is what a set of Done tickets cost at list prices, over
// all their attempts and automatic reviews. Only the PricedTickets are in the
// dollar figures: the others are PartialTickets, whose real cost is higher than
// what is on record, UnknownTickets, with nothing on record, and
// UnpricedTickets, where a model has no confirmed price. The four add up to
// Tickets.
type InsightsCostSummary struct {
	Tickets         int `json:"tickets"`
	PricedTickets   int `json:"priced_tickets"`
	UnpricedTickets int `json:"unpriced_tickets"`
	PartialTickets  int `json:"partial_tickets"`
	UnknownTickets  int `json:"unknown_tickets"`
	// MedianUSD is null without a priced ticket. ReviewsUSD is the automatic
	// reviews' part of TotalUSD.
	MedianUSD  *float64 `json:"median_usd"`
	TotalUSD   float64  `json:"total_usd"`
	ReviewsUSD float64  `json:"reviews_usd"`
	// MedianNewTokens leaves out cache reads, and covers the unpriced tickets
	// too.
	MedianNewTokens *float64 `json:"median_new_tokens"`
}

// InsightsCostGroup is the Done tickets of one model and size. Previous is the
// same group in the window before, null when under 5 of its tickets had a price.
type InsightsCostGroup struct {
	Model string `json:"model"`
	Size  string `json:"size"`
	InsightsCostSummary
	Previous *InsightsCostSummary `json:"previous"`
}

// InsightsCostSize is one size's tickets in a week.
type InsightsCostSize struct {
	Size          string   `json:"size"`
	PricedTickets int      `json:"priced_tickets"`
	MedianUSD     *float64 `json:"median_usd"`
}

// InsightsCostWeek is the tickets done in the 7 days from Since. Sizes has S, M
// and L, so that weeks of bigger tickets don't read as dearer ones.
type InsightsCostWeek struct {
	Since time.Time `json:"since"`
	InsightsCostSummary
	Sizes []InsightsCostSize `json:"sizes"`
}

// InsightsCostAgents is what the directors and staff agents used in the window.
// They work on no single ticket, so no ticket's cost includes them. Previous is
// null when the window before began earlier than RecordedSince.
type InsightsCostAgents struct {
	UsageTotals
	Previous      *UsageTotals `json:"previous"`
	RecordedSince *time.Time   `json:"recorded_since"`
}

// InsightsCost is the cost section of GET /api/insights.
type InsightsCost struct {
	MinGroupTickets int                 `json:"min_group_tickets"`
	PricesChecked   string              `json:"prices_checked"`
	All             InsightsCostSummary `json:"all"`
	Previous        InsightsCostSummary `json:"previous"`
	Groups          []InsightsCostGroup `json:"groups"`
	Weeks           []InsightsCostWeek  `json:"weeks"`
	Agents          InsightsCostAgents  `json:"agents"`
}

type costGroupKey struct{ model, size string }

type costedTicket struct {
	group        costGroupKey
	doneAt       time.Time
	known        string
	priced       bool
	usd, reviews float64
	newTokens    int64
}

const week = 7 * 24 * time.Hour

// lastDone is when a ticket that is still Done got there. One that was reopened
// is still being paid for, and one done twice is counted at its second Done.
func lastDone(t board.Ticket) (time.Time, bool) {
	if !strings.EqualFold(t.Column, "Done") {
		return time.Time{}, false
	}
	for _, ev := range slices.Backward(t.History) {
		if ev.Kind == board.EventMoved && strings.EqualFold(ev.To, "Done") {
			return ev.At, true
		}
	}
	return time.Time{}, false
}

// costModel names the model a ticket's cost counts under: the one behind at
// least 90% of its work's new tokens, so that a small helper doesn't make it a
// ticket of several models. Past attempts have tokens but often no model on
// record, so the attempts are asked only where there are no tokens.
func costModel(attempts []db.Attempt, usage []db.TokenUsage, doneAt time.Time, harness string) string {
	tokens := map[string]int64{}
	var total int64
	for _, u := range usage {
		if u.Role == db.UsageWorker {
			n := u.Input + u.CacheWrite + u.CacheWriteLong + u.Output
			tokens[pricing.Name(u.Model)] += n
			total += n
		}
	}
	if total > 0 {
		for model, n := range tokens {
			if n*10 >= total*9 {
				return cmp.Or(model, timeModelUnknown)
			}
		}
		return timeModelMixed
	}
	m := ticketModel(attempts, doneAt, harness)
	switch m.Attribution {
	case modelMixed:
		return timeModelMixed
	case modelUnknown:
		return timeModelUnknown
	}
	return m.Model
}

func costTicket(attempts []db.Attempt, verdicts []db.Verdict, usage []db.TokenUsage, doneAt time.Time, harness, size string) costedTicket {
	c := costedTicket{doneAt: doneAt, group: costGroupKey{model: costModel(attempts, usage, doneAt, harness), size: cmp.Or(size, timeUnsized)}}
	gaps := findUsageGaps(attempts, verdicts, usage)
	c.known = gaps.known
	if c.known == usageFull && gaps.pending > 0 {
		c.known = usagePartial // done, so its worker's tokens should be there by now
	}
	var total, reviews UsageTotals
	for _, u := range usage {
		total.add(u)
		if u.Role == db.UsageReview {
			reviews.add(u)
		}
	}
	c.priced = c.known == usageFull && total.UnpricedTokens == 0 && total.CostUSD != nil
	c.usd, c.reviews = usd(total.CostUSD), usd(reviews.CostUSD)
	c.newTokens = total.InputTokens + total.CacheWriteTokens + total.OutputTokens
	return c
}

func summarizeCost(tickets []costedTicket) InsightsCostSummary {
	s := InsightsCostSummary{Tickets: len(tickets)}
	costs, tokens := make([]float64, 0, len(tickets)), make([]float64, 0, len(tickets))
	for _, t := range tickets {
		switch {
		case t.known == usageUnknown:
			s.UnknownTickets++
			continue
		case t.known == usagePartial:
			s.PartialTickets++
			continue
		case !t.priced:
			s.UnpricedTickets++
		default:
			s.PricedTickets++
			s.TotalUSD += t.usd
			s.ReviewsUSD += t.reviews
			costs = append(costs, t.usd)
		}
		tokens = append(tokens, float64(t.newTokens))
	}
	s.MedianUSD, s.MedianNewTokens = median(costs), median(tokens)
	return s
}

// median is null without values.
func median(v []float64) *float64 {
	if len(v) == 0 {
		return nil
	}
	slices.Sort(v)
	mid := v[len(v)/2]
	if len(v)%2 == 0 {
		mid = (mid + v[len(v)/2-1]) / 2
	}
	return &mid
}

func costGroups(current, previous []costedTicket) []InsightsCostGroup {
	split := func(tickets []costedTicket) map[costGroupKey][]costedTicket {
		out := map[costGroupKey][]costedTicket{}
		for _, t := range tickets {
			out[t.group] = append(out[t.group], t)
		}
		return out
	}
	now, before := split(current), split(previous)
	groups := make([]InsightsCostGroup, 0, len(now))
	for key, tickets := range now {
		g := InsightsCostGroup{Model: key.model, Size: key.size, InsightsCostSummary: summarizeCost(tickets)}
		if was := summarizeCost(before[key]); was.PricedTickets >= insightsMinGroupTickets {
			g.Previous = &was
		}
		groups = append(groups, g)
	}
	models := map[string]int{timeModelMixed: 1, timeModelUnknown: 2} // after the known ones
	sizes := map[string]int{"S": 0, "M": 1, "L": 2, timeUnsized: 3}
	slices.SortFunc(groups, func(a, b InsightsCostGroup) int {
		return cmp.Or(cmp.Compare(models[a.Model], models[b.Model]), cmp.Compare(a.Model, b.Model), cmp.Compare(sizes[a.Size], sizes[b.Size]))
	})
	return groups
}

// costWeeks splits the tickets into the whole weeks, counted back from now, that
// fit in from → now, oldest first. Weeks before the first ticket are left out.
func costWeeks(tickets []costedTicket, from, now time.Time) []InsightsCostWeek {
	byWeek := make([][]costedTicket, int(now.Sub(from)/week))
	for _, t := range tickets {
		if i := int(now.Sub(t.doneAt) / week); i < len(byWeek) {
			byWeek[i] = append(byWeek[i], t)
		}
	}
	weeks := []InsightsCostWeek{}
	for i, tickets := range slices.Backward(byWeek) {
		if len(weeks) == 0 && len(tickets) == 0 {
			continue
		}
		w := InsightsCostWeek{Since: now.Add(-time.Duration(i+1) * week), InsightsCostSummary: summarizeCost(tickets)}
		for _, size := range []string{"S", "M", "L"} {
			var costs []float64
			for _, t := range tickets {
				if t.priced && t.group.size == size {
					costs = append(costs, t.usd)
				}
			}
			w.Sizes = append(w.Sizes, InsightsCostSize{Size: size, PricedTickets: len(costs), MedianUSD: median(costs)})
		}
		weeks = append(weeks, w)
	}
	return weeks
}

// aggregateCost fills resp.Cost for the report's window and the equal one before
// it. It adds three queries, however many tickets there are, and prices only the
// tickets done since trendSince, which it returns.
func (h *handlers) aggregateCost(ctx context.Context, resp *InsightsResponse, files []insightsFileBoard, boardIDs []int64,
	attempts map[db.TicketKey][]db.Attempt, verdicts map[db.TicketKey][]db.Verdict, sizes map[db.TicketKey]string, hours int, trendSince, since, now time.Time,
) ([]costedTicket, error) {
	prevSince := since.Add(-time.Duration(hours) * time.Hour)
	usage, err := h.store.BoardUsage(ctx, boardIDs)
	if err != nil {
		return nil, err
	}
	var current, previous, older []costedTicket
	for _, fb := range files {
		for _, t := range fb.tickets {
			doneAt, ok := lastDone(t)
			if !ok || !inWindow(doneAt, trendSince, now) {
				continue
			}
			harness := ""
			for _, ev := range t.History {
				if ev.Kind == board.EventDispatched {
					harness = ev.Harness
				}
			}
			key := db.TicketKey{BoardID: fb.id, Slug: t.Slug}
			c := costTicket(attempts[key], verdicts[key], usage[key], doneAt, harness, sizes[key])
			switch {
			case doneAt.Before(prevSince):
				older = append(older, c)
			case doneAt.Before(since):
				previous = append(previous, c)
			default:
				current = append(current, c)
			}
		}
	}
	resp.Cost = InsightsCost{
		MinGroupTickets: insightsMinGroupTickets,
		PricesChecked:   pricing.Checked(),
		All:             summarizeCost(current),
		Previous:        summarizeCost(previous),
		Groups:          costGroups(current, previous),
		Weeks:           costWeeks(slices.Concat(previous, current), prevSince, now),
	}

	agents, err := h.store.AgentUsage(ctx, boardIDs, prevSince, now)
	if err != nil {
		return nil, err
	}
	recorded, err := h.store.UsageSince(ctx)
	if err != nil {
		return nil, err
	}
	var before UsageTotals
	for _, u := range agents {
		// A row is a day's calls, counted where the last of them falls.
		if inWindow(u.LastAt, since, now) {
			resp.Cost.Agents.add(u)
		} else if inWindow(u.LastAt, prevSince, since) {
			before.add(u)
		}
	}
	if !recorded.IsZero() {
		recorded = recorded.UTC()
		resp.Cost.Agents.RecordedSince = &recorded
		if !recorded.After(prevSince) {
			resp.Cost.Agents.Previous = &before
		}
	}
	return slices.Concat(older, previous, current), nil
}
