package api

import (
	"context"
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
