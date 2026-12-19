package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/usage"
)

// UsageWorker is one running worker agent contributing to a harness's used
// count on GET /api/usage.
type UsageWorker struct {
	SessionID      int64      `json:"session_id"`
	BoardID        int64      `json:"board_id"`
	Project        string     `json:"project"`
	TicketID       int64      `json:"ticket_id"`
	Slug           string     `json:"slug"`
	Title          string     `json:"title"`
	Harness        string     `json:"harness"`
	Activity       string     `json:"activity"`
	IdleSeconds    int64      `json:"idle_seconds,omitempty"`
	RunningSeconds int64      `json:"running_seconds,omitempty"`
	LastOutputAt   *time.Time `json:"last_output_at,omitempty"`
}

// HarnessUsage is one harness's running workers vs its cap (summed across
// boards) plus local plan usage when available.
type HarnessUsage struct {
	ID    string           `json:"id"`
	Label string           `json:"label"`
	Used  int              `json:"used"`
	Limit *int             `json:"limit,omitempty"`
	Plan  *usage.PlanUsage `json:"plan,omitempty"`
}

// UsageResponse is GET /api/usage: per-harness worker usage and local plan
// usage, plus the running workers behind the counts.
type UsageResponse struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Harnesses   []HarnessUsage `json:"harnesses"`
	Workers     []UsageWorker  `json:"workers"`
}

func (h *handlers) usage(w http.ResponseWriter, r *http.Request) {
	resp, err := h.collectUsage(r.Context(), time.Now())
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *handlers) collectUsage(ctx context.Context, now time.Time) (UsageResponse, error) {
	boards, err := h.store.ListBoards(ctx)
	if err != nil {
		return UsageResponse{}, err
	}

	caps := map[string]int{}
	hasCap := map[string]bool{}
	used := map[string]int{}
	workers := []UsageWorker{}
	var claudeScreens, opencodeScreens [][]byte

	for _, b := range boards {
		limits := h.directorLimits(ctx, b.ID)
		for id, lim := range limits.HarnessLimits {
			caps[id] += max(lim, 0)
			hasCap[id] = true
		}
		if h.sessions == nil {
			continue
		}
		sessions, err := h.store.ListSessionsByBoard(ctx, b.ID)
		if err != nil {
			return UsageResponse{}, err
		}
		tickets, _ := h.store.ListTickets(ctx, b.ID)
		ticketByID := make(map[int64]struct{ Slug, Title string }, len(tickets))
		for _, t := range tickets {
			ticketByID[t.ID] = struct{ Slug, Title string }{t.Slug, t.Title}
		}
		for _, s := range sessions {
			status := h.sessionViewStatus(&s)
			s.Status = status
			info := h.sessionActivityInfo(&s)
			harnessID, running := h.sessions.AgentHarness(s.ID)
			if !running || harnessID == "" {
				harnessID = harness.ForSession(s.Harness, b.RepoPath).ID
			}
			if !info.AgentRunning && status != db.SessionStatusReviewing {
				continue
			}
			meta := ticketByID[s.TicketID]
			var runningSecs int64
			if s.StartedAt != nil && *s.StartedAt > 0 {
				if d := now.Unix() - *s.StartedAt; d > 0 {
					runningSecs = d
				}
			}
			workers = append(workers, UsageWorker{
				SessionID:      s.ID,
				BoardID:        b.ID,
				Project:        b.Name,
				TicketID:       s.TicketID,
				Slug:           meta.Slug,
				Title:          meta.Title,
				Harness:        harnessID,
				Activity:       info.State,
				IdleSeconds:    info.IdleSeconds,
				RunningSeconds: runningSecs,
				LastOutputAt:   info.LastOutputAt,
			})
			used[harnessID]++
			if info.AgentRunning {
				h.collectAgentScreen(harnessID, s.ID, &claudeScreens, &opencodeScreens)
			}
		}
	}

	sort.Slice(workers, func(i, j int) bool {
		a, b := workers[i], workers[j]
		if a.Harness != b.Harness {
			return harnessOrder(a.Harness) < harnessOrder(b.Harness)
		}
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		return a.SessionID < b.SessionID
	})

	home, _ := os.UserHomeDir()
	claudePlan := h.claudePlan(home, claudeScreens, now)
	opencodePlan := h.opencodePlan(ctx, home, opencodeScreens, now)
	agyPlan := h.agyPlan(home, now)
	codexPlan := usage.ReadCodexRollouts(usage.CodexSessionsDir(harness.CodexHome(nil)), now)

	seen := map[string]bool{}
	out := UsageResponse{GeneratedAt: now.UTC(), Workers: workers}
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
		hu := HarnessUsage{ID: id, Label: label, Used: used[id]}
		if hasCap[id] {
			v := caps[id]
			hu.Limit = &v
		}
		switch id {
		case "claude":
			hu.Plan = claudePlan
		case "opencode":
			hu.Plan = opencodePlan
		case "agy":
			hu.Plan = agyPlan
		case "codex":
			hu.Plan = codexPlan
		}
		out.Harnesses = append(out.Harnesses, hu)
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
	sort.SliceStable(out.Harnesses, func(i, j int) bool {
		return harnessOrder(out.Harnesses[i].ID) < harnessOrder(out.Harnesses[j].ID)
	})
	if out.Workers == nil {
		out.Workers = []UsageWorker{}
	}
	return out, nil
}

func (h *handlers) collectAgentScreen(harnessID string, sessionID int64, claudeScreens, opencodeScreens *[][]byte) {
	if harnessID != "claude" && harnessID != "opencode" {
		return
	}
	raw, err := h.sessions.AgentScreen(sessionID)
	if err != nil || len(raw) == 0 {
		return
	}
	if harnessID == "claude" {
		*claudeScreens = append(*claudeScreens, raw)
		return
	}
	*opencodeScreens = append(*opencodeScreens, raw)
}

func harnessOrder(id string) int {
	for i, reg := range harness.Registry {
		if reg.ID == id {
			return i
		}
	}
	return len(harness.Registry)
}

const claudeCacheFreshFor = 15 * time.Minute

// claudePlan prefers a recent Claude Code cache. Otherwise, newer limit
// readings from worker screens can replace individual cached limits.
// See REGRESSIONS.md: "Claude usage freshness belongs to each limit".
func (h *handlers) claudePlan(home string, screens [][]byte, now time.Time) *usage.PlanUsage {
	plan := usage.ReadClaudeCache(home)
	if plan != nil && plan.LastSeenAt != nil && now.Sub(*plan.LastSeenAt) <= claudeCacheFreshFor {
		return plan
	}
	return usage.MergeClaudePlans(plan, h.claudeScreenPlan(screens, now))
}

// claudeScreenPlan keeps screen readings separate from Claude's own cache so
// they survive the line scrolling away without re-stamping cached JSON limits.
func (h *handlers) claudeScreenPlan(screens [][]byte, now time.Time) *usage.PlanUsage {
	limits := make([]usage.ClaudeLimit, 0, len(screens))
	for _, raw := range screens {
		limits = append(limits, usage.ParseClaudeScreen(plainText(raw), now)...)
	}
	cachePath := ""
	if h.config != nil && h.config.DataDir != "" {
		cachePath = filepath.Join(h.config.DataDir, "usage-claude-screen.json")
	}
	var existing *usage.PlanUsage
	if cachePath != "" {
		h.usageMu.Lock()
		defer h.usageMu.Unlock()
		existing = usage.ReadClaudeScreenCache(cachePath)
	}
	if len(limits) > 0 {
		// Merge against the cached plan so a screen showing only one limit
		// line doesn't discard the other limit, and an unchanged reading
		// doesn't bump last_seen_at. The whole read -> merge -> write runs
		// under usageMu so concurrent /api/usage requests cannot clobber it.
		merged, changed := usage.MergeClaudeScreenTracked(existing, limits, now)
		if changed && cachePath != "" {
			_ = usage.WriteClaudeScreenCache(cachePath, merged)
		}
		return merged
	}
	return existing
}

// opencodePlan prefers OpenCode's local SQLite history. When the database
// can't be read — missing, locked, or a schema kanban doesn't know — it falls
// back to running `opencode stats --days 7 --json` (resolved like any harness
// binary) and parsing that. Subscription percentages are scraped from the
// "1h N% · 7d M% · 30d K%" footer on running OpenCode worker screens and cached
// under the data dir, so they survive the footer scrolling away or the worker
// stopping; cost/tokens stay from the database (or stats fallback).
func (h *handlers) opencodePlan(ctx context.Context, home string, screens [][]byte, now time.Time) *usage.PlanUsage {
	var base *usage.PlanUsage
	path := usage.OpencodeDBPath(home)
	if plan, err := usage.ReadOpencodeDB(path, now, 7); err == nil {
		base = plan
	} else if bin, err := harness.ResolveBinary("opencode"); err == nil {
		base = usage.RunOpencodeStats(ctx, bin, now, 7)
	}

	screenPlan := h.opencodeScreenPlan(screens, now)
	if base == nil {
		return screenPlan
	}
	if screenPlan != nil {
		if screenPlan.SessionPercent != nil {
			v := *screenPlan.SessionPercent
			base.SessionPercent = &v
		}
		if screenPlan.WeeklyPercent != nil {
			v := *screenPlan.WeeklyPercent
			base.WeeklyPercent = &v
		}
		if screenPlan.MonthlyPercent != nil {
			v := *screenPlan.MonthlyPercent
			base.MonthlyPercent = &v
		}
		if screenPlan.LastSeenAt != nil && (base.LastSeenAt == nil || screenPlan.LastSeenAt.After(*base.LastSeenAt)) {
			t := *screenPlan.LastSeenAt
			base.LastSeenAt = &t
		}
	}
	return base
}

func (h *handlers) opencodeScreenPlan(screens [][]byte, now time.Time) *usage.PlanUsage {
	limits := make([]usage.OpencodeLimit, 0, len(screens)*3)
	nowText := plainText
	for _, raw := range screens {
		limits = append(limits, usage.ParseOpencodeScreen(nowText(raw))...)
	}
	cachePath := ""
	if h.config != nil && h.config.DataDir != "" {
		cachePath = filepath.Join(h.config.DataDir, "usage-opencode-screen.json")
	}
	var existing *usage.PlanUsage
	if cachePath != "" {
		h.usageMu.Lock()
		defer h.usageMu.Unlock()
		existing = usage.ReadOpencodeScreenCache(cachePath)
	}
	if len(limits) > 0 {
		merged, changed := usage.MergeOpencodeScreenTracked(existing, limits, now)
		if changed && cachePath != "" {
			_ = usage.WriteOpencodeScreenCache(cachePath, merged)
		}
		return merged
	}
	return existing
}

// agyPlan reads the token counts Antigravity records per conversation under
// ~/.gemini/antigravity-cli/conversations. See usage.ReadAgyDBs for what that
// covers; no local signal (no conversation in the window) returns nil.
func (h *handlers) agyPlan(home string, now time.Time) *usage.PlanUsage {
	plan, err := usage.ReadAgyDBs(usage.AgyConversationsDir(home), now, 7)
	if err != nil {
		return nil
	}
	return plan
}
