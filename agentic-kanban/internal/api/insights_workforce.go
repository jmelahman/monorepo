package api

import (
	"context"
	"fmt"
	"log"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/usage"
)

// bucketWorkerSeconds splits the part of [start, end] inside [since, now]
// across UTC days, adding each day's overlap to perDay and returning the total.
func bucketWorkerSeconds(perDay map[string]int64, start, end, since, now time.Time) int64 {
	if start.Before(since) {
		start = since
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

// workInterval is a span a worker was working on a ticket. A zero end means
// the span is still open.
type workInterval struct {
	start, end time.Time
}

// columnIntervals returns the spans a ticket sat in column, from each entry
// into it to the next move out. Re-entering it while already there does not
// restart the span, and the spans never overlap.
func columnIntervals(history []board.Event, column string) []workInterval {
	events := append([]board.Event(nil), history...)
	slices.SortStableFunc(events, func(a, b board.Event) int { return a.At.Compare(b.At) })
	var out []workInterval
	var open time.Time
	for _, ev := range events {
		if ev.Kind != board.EventMoved && ev.Kind != board.EventCreated {
			continue
		}
		if strings.EqualFold(ev.To, column) {
			if open.IsZero() {
				open = ev.At
			}
			continue
		}
		if !open.IsZero() {
			out = append(out, workInterval{start: open, end: ev.At})
			open = time.Time{}
		}
	}
	if !open.IsZero() {
		out = append(out, workInterval{start: open})
	}
	return out
}

// sessionWorkerSeconds buckets one session's working time inside
// [since, now] into perDay and returns the total. The session's own span is
// [started, stopped], or [started, now] while its agent is actually running;
// an open row with no running agent is stale and counts nothing.
//
// A worker session stays open long after its worker stops: it idles until
// the ticket lands or someone cleans it up, often days later. So when the
// ticket's history is known (doing is non-nil), only the parts of the span
// the ticket spent in Doing count. A ticket whose file has no Doing entry
// (history written before Doing was recorded) counts nothing rather than
// its idle lifetime. Without ticket history (doing is nil) the session span
// is the only evidence and counts whole.
func sessionWorkerSeconds(perDay map[string]int64, started time.Time, stopped *int64, live bool, doing []workInterval, since, now time.Time) int64 {
	end := now
	switch {
	case stopped != nil && *stopped > 0:
		end = time.Unix(*stopped, 0).UTC()
	case !live:
		return 0
	}
	if doing == nil {
		return bucketWorkerSeconds(perDay, started, end, since, now)
	}
	var total int64
	for _, iv := range doing {
		ivEnd := iv.end
		if ivEnd.IsZero() || ivEnd.After(end) {
			ivEnd = end
		}
		total += bucketWorkerSeconds(perDay, maxTime(iv.start, started), ivEnd, since, now)
	}
	return total
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// insightsSessions lists each in-scope board's sessions that can overlap the
// window, once per report. Workforce and the Done breakdown both read it.
func (h *handlers) insightsSessions(ctx context.Context, boards []db.Board, since time.Time) (map[int64][]db.TicketSession, error) {
	out := make(map[int64][]db.TicketSession, len(boards))
	for _, b := range boards {
		sessions, err := h.store.ListSessionsByBoardSince(ctx, b.ID, since.Unix())
		if err != nil {
			return nil, err
		}
		out[b.ID] = sessions
	}
	return out, nil
}

func (h *handlers) aggregateWorkforce(ctx context.Context, resp *InsightsResponse, boards []db.Board, files []insightsFileBoard, sessionsByBoard map[int64][]db.TicketSession, since, now time.Time) {
	caps := map[string]int{}
	hasCap := map[string]bool{}
	used := map[string]int{}
	dayStart := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.UTC)
	dayEnd := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for d := dayStart; !d.After(dayEnd); d = d.AddDate(0, 0, 1) {
		resp.Workforce.WorkerSecondsPerDay[d.Format("2006-01-02")] = 0
	}
	ticketsByBoard := make(map[int64]map[string][]board.Event, len(files))
	for _, fb := range files {
		if len(fb.tickets) == 0 {
			continue
		}
		bySlug := make(map[string][]board.Event, len(fb.tickets))
		for _, t := range fb.tickets {
			bySlug[t.Slug] = t.History
		}
		ticketsByBoard[fb.id] = bySlug
	}

	// boards is already scoped to the requested board (or all boards when no
	// board filter is set). WorkerSeconds is working time inside [since, now];
	// see sessionWorkerSeconds for what counts.
	for _, b := range boards {
		addHarnessCaps(h.directorLimits(ctx, b.ID).HarnessLimits, caps, hasCap)
		histories := ticketsByBoard[b.ID]
		for i := range sessionsByBoard[b.ID] {
			s := &sessionsByBoard[b.ID][i].Session
			harnessID, agentRunning := "", false
			if h.sessions != nil {
				harnessID, agentRunning = h.sessions.AgentHarness(s.ID)
			}
			if s.StoppedAt != nil && *s.StoppedAt > 0 && inWindow(time.Unix(*s.StoppedAt, 0).UTC(), since, now) {
				resp.Workforce.SessionsStopped++
			}
			if s.StartedAt != nil && *s.StartedAt > 0 {
				started := time.Unix(*s.StartedAt, 0).UTC()
				if inWindow(started, since, now) {
					resp.Workforce.SessionsStarted++
				}
				var doing []workInterval
				if history, ok := histories[sessionsByBoard[b.ID][i].TicketSlug]; ok {
					doing = columnIntervals(history, "Doing")
					if doing == nil {
						doing = []workInterval{}
					}
				}
				resp.Workforce.WorkerSeconds += sessionWorkerSeconds(resp.Workforce.WorkerSecondsPerDay, started, s.StoppedAt, agentRunning, doing, since, now)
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
	resp.Workforce.WorkerHours = float64(resp.Workforce.WorkerSeconds) / 3600

	// A cap across all boards narrows what these boards allow together.
	if global, err := h.store.WorkerCaps(ctx); err != nil {
		log.Printf("insights: read global worker limits: %v", err)
	} else {
		for id, limit := range global.Harnesses {
			if hasCap[id] {
				caps[id] = min(caps[id], limit)
			}
		}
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
}

// aggregateSpend reports local harness usage. It is deliberately global
// (machine-wide), not scoped by the requested board_id; the API and CLI docs
// document that exception to board-scoped insights.
func (h *handlers) aggregateSpend(resp *InsightsResponse, now time.Time) {
	days := resp.Spend.WindowDays
	if days <= 0 {
		days = 1
	}
	home, _ := os.UserHomeDir()
	var opencodePlan *usage.PlanUsage
	if plan, err := usage.ReadOpencodeDB(usage.OpencodeDBPath(home), now, days); err == nil {
		opencodePlan = plan
	} else if bin, err := harness.ResolveBinary("opencode"); err == nil {
		key := fmt.Sprintf("opencode-stats:%s|%d", bin, days)
		opencodePlan = h.cachedUsageCmd(key, now, false, func(runCtx context.Context, at time.Time) *usage.PlanUsage {
			return usage.RunOpencodeStats(runCtx, bin, at, days)
		})
	}
	opencodePlan = usage.MergePlans(opencodePlan, h.opencodeQuotaPlan(home, nil, now), now)
	agyPlan, _ := usage.ReadAgyDBs(usage.AgyConversationsDir(home), now, days)
	claudePlan := h.claudePlan(home, nil, now)
	// Codex's rate_limits snapshot is the same reading /api/usage shows; its
	// secondary window is the weekly quota.
	codexPlan := usage.ReadCodexRollouts(usage.CodexSessionsDir(harness.CodexHome(nil)), now)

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
		// Claude Code and Codex expose quota percentages only, no tokens or cost.
		entry := InsightsHarnessSpend{ID: id, Label: label, PercentOnly: id == "claude" || id == "codex"}
		var plan *usage.PlanUsage
		switch id {
		case "claude":
			plan = claudePlan
		case "opencode":
			plan = opencodePlan
		case "agy":
			plan = agyPlan
		case "codex":
			plan = codexPlan
		}
		copySpendPlan(&entry, plan)
		resp.Spend.Harnesses = append(resp.Spend.Harnesses, entry)
	}
	for _, reg := range harness.Registry {
		add(reg.ID)
	}
	for _, id := range []string{"claude", "opencode", "agy", "codex"} {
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
