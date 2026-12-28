package api

import (
	"context"
	"encoding/json"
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
	Column         string     `json:"column,omitempty"`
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
	resp, err := h.collectUsage(r.Context(), h.quotas.now(), false)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	limits, err := h.publishUsage(r.Context(), resp)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	for i, p := range resp.Harnesses {
		limit := limits[p.ID]
		if p.ID == "agy" {
			resp.Harnesses[i].Plan = p.Plan.AgyDisplayPlan(resp.GeneratedAt)
			limit = limit.WidgetLimit()
		}
		if !limit.Until.IsZero() {
			resp.Harnesses[i].Limit = new(int)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// addHarnessCaps adds one board's harness caps to the sums over boards.
func addHarnessCaps(limits, caps map[string]int, hasCap map[string]bool) {
	for id, limit := range limits {
		caps[id] += max(limit, 0)
		hasCap[id] = true
	}
}

// narrowToGlobalCaps applies the caps across all boards to the boards' summed
// harness caps: the global one is the real one when it is lower, or when no
// board has one.
func (h *handlers) narrowToGlobalCaps(ctx context.Context, caps map[string]int, hasCap map[string]bool) error {
	global, err := h.store.WorkerCaps(ctx)
	if err != nil {
		return err
	}
	for id, limit := range global.Harnesses {
		if !hasCap[id] || limit < caps[id] {
			caps[id], hasCap[id] = limit, true
		}
	}
	return nil
}

func (h *handlers) collectUsage(ctx context.Context, now time.Time, quotasOnly bool) (UsageResponse, error) {
	boards, err := h.store.ListBoards(ctx)
	if err != nil {
		return UsageResponse{}, err
	}

	caps := map[string]int{}
	hasCap := map[string]bool{}
	used := map[string]int{}
	lastActivity := map[string]time.Time{}
	workers := []UsageWorker{}
	var claudeScreens, opencodeScreens, codexScreens [][]byte
	var agyScreens []agyScreen

	for _, b := range boards {
		if !quotasOnly {
			addHarnessCaps(h.directorLimits(ctx, b.ID).HarnessLimits, caps, hasCap)
		}
		if h.sessions == nil {
			continue
		}
		sessions, err := h.store.ListSessionsByBoard(ctx, b.ID)
		if err != nil {
			return UsageResponse{}, err
		}
		var tickets []db.Ticket
		if !quotasOnly {
			tickets, _ = h.store.ListTickets(ctx, b.ID)
		}
		// Loaded on the board's first worker: most boards have none running.
		var colNames map[int64]string
		ticketByID := make(map[int64]struct {
			Slug, Title string
			ColumnID    int64
		}, len(tickets))
		for _, t := range tickets {
			ticketByID[t.ID] = struct {
				Slug, Title string
				ColumnID    int64
			}{t.Slug, t.Title, t.ColumnID}
		}
		resolveHarness := sessionHarnessForBoard(b.RepoPath, "", nil)
		for _, s := range sessions {
			status := h.sessionViewStatus(&s)
			s.Status = status
			info := h.sessionActivityInfo(&s)
			harnessID, running := h.sessions.AgentHarness(s.ID)
			if !running || harnessID == "" {
				harnessID = resolveHarness(s.Harness)
			}
			if !info.AgentRunning && status != db.SessionStatusReviewing {
				// Stopping an idle worker is not harness usage: its stop time
				// must not count as activity or an untouched harness's accurate
				// reading turns stale. A stopped PTY carries no last-output time.
				continue
			}
			at := workerActivityAt(info.LastOutputAt, s.StartedAt, now)
			if at.After(lastActivity[harnessID]) {
				lastActivity[harnessID] = at
			}
			if info.AgentRunning {
				h.collectAgentScreen(harnessID, s.ID, &claudeScreens, &opencodeScreens, &codexScreens, &agyScreens)
			}
			if quotasOnly {
				continue
			}
			meta := ticketByID[s.TicketID]
			if colNames == nil {
				colNames = map[int64]string{}
				cols, _ := h.store.ListColumns(ctx, b.ID)
				for _, c := range cols {
					colNames[c.ID] = c.Name
				}
			}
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
				Column:         colNames[meta.ColumnID],
				IdleSeconds:    info.IdleSeconds,
				RunningSeconds: runningSecs,
				LastOutputAt:   info.LastOutputAt,
			})
			used[harnessID]++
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
	plans := map[string]*usage.PlanUsage{
		"claude": h.claudePlan(home, claudeScreens, now),
		"codex":  h.codexPlan(codexScreens, now, lastActivity["codex"]),
	}
	// Token totals (including the opencode stats subprocess and the agy
	// conversation database scan) are not subscription quotas.
	if quotasOnly {
		plans["opencode"] = usage.MergePlans(nil, h.opencodeQuotaPlan(home, opencodeScreens, now), now)
		plans["agy"] = h.agyQuotaPlan(agyScreens, now)
	} else {
		plans["opencode"] = h.opencodePlan(home, opencodeScreens, now)
		plans["agy"] = h.agyPlan(home, agyScreens, now)
		if err := h.narrowToGlobalCaps(ctx, caps, hasCap); err != nil {
			return UsageResponse{}, err
		}
	}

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
		hu.Plan = plans[id]
		hu.Plan.MarkStale(now, lastActivity[id])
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

// workerActivityAt is when a running worker last did real work: its last PTY
// output, else its start time, else now.
func workerActivityAt(lastOutputAt *time.Time, startedAt *int64, now time.Time) time.Time {
	if lastOutputAt != nil {
		return *lastOutputAt
	}
	if startedAt != nil && *startedAt > 0 {
		return time.Unix(*startedAt, 0)
	}
	return now
}

func (h *handlers) collectAgentScreen(harnessID string, sessionID int64, claudeScreens, opencodeScreens, codexScreens *[][]byte, agyScreens *[]agyScreen) {
	if harnessID == "agy" {
		raw, _, _, model, err := h.sessions.AgentScreenModel(sessionID)
		if err == nil && len(raw) > 0 {
			*agyScreens = append(*agyScreens, agyScreen{raw: raw, model: model})
		}
		return
	}
	if harnessID != "claude" && harnessID != "opencode" && harnessID != "codex" {
		return
	}
	raw, err := h.sessions.AgentScreen(sessionID)
	if err != nil || len(raw) == 0 {
		return
	}
	switch harnessID {
	case "claude":
		*claudeScreens = append(*claudeScreens, raw)
	case "opencode":
		*opencodeScreens = append(*opencodeScreens, raw)
	case "codex":
		*codexScreens = append(*codexScreens, raw)
	}
}

// recordFinalScreen saves any limit banner on an ending worker's screen.
// Sampling reads only running agents, so a banner printed since the last
// sample would otherwise be lost and dispatch would use a spent harness.
func (h *handlers) recordFinalScreen(_ int64, harnessID, model string, raw []byte) {
	screens := [][]byte{raw}
	now := h.quotaNow()
	switch harnessID {
	case "claude":
		h.claudeScreenPlan(screens, now)
	case "codex":
		h.codexScreenPlan(screens, nil, now)
	case "opencode":
		home, _ := os.UserHomeDir()
		h.opencodeScreenPlan(home, screens, now)
	case "agy":
		h.agyScreenPlan([]agyScreen{{raw: raw, model: model}}, nil, now)
	default:
		return
	}
	// Make the next limit check read the updated cache.
	h.quotas.mu.Lock()
	h.quotas.sampled = time.Time{}
	h.quotas.mu.Unlock()
}

func harnessOrder(id string) int {
	for i, reg := range harness.Registry {
		if reg.ID == id {
			return i
		}
	}
	return len(harness.Registry)
}

// claudePlan merges the newest observations per limit. Even a recent JSON
// snapshot can be behind what a worker screen says about the 5-hour window.
func (h *handlers) claudePlan(home string, screens [][]byte, now time.Time) *usage.PlanUsage {
	return usage.MergePlans(usage.ReadClaudeCache(home), h.claudeScreenPlan(screens, now), now)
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

// codexPlan merges Codex's rollout rate limits with any usage-limit banner on
// a worker screen. A banner re-detects the limit even when the rollout has no
// fresh snapshot, and its parsed reset survives the worker stopping.
func (h *handlers) codexPlan(screens [][]byte, now, lastActivity time.Time) *usage.PlanUsage {
	rollout := usage.ReadCodexRollouts(usage.CodexSessionsDir(harness.CodexHome(nil)), now)
	if rollout != nil {
		rollout.MarkStale(now, lastActivity)
	}
	return usage.MergePlans(rollout, h.codexScreenPlan(screens, rollout, now), now)
}

func (h *handlers) codexScreenPlan(screens [][]byte, rollout *usage.PlanUsage, now time.Time) *usage.PlanUsage {
	limits := make([]usage.CodexLimit, 0, len(screens))
	for _, raw := range screens {
		limits = append(limits, usage.ParseCodexScreen(plainText(raw), now)...)
	}
	cachePath := ""
	if h.config != nil && h.config.DataDir != "" {
		cachePath = filepath.Join(h.config.DataDir, "usage-codex-screen.json")
	}
	var existing *usage.PlanUsage
	if cachePath != "" {
		h.usageMu.Lock()
		defer h.usageMu.Unlock()
		existing = usage.ReadCodexScreenCache(cachePath)
	}
	merged := existing
	changed := false
	if len(limits) > 0 {
		merged, changed = usage.MergeCodexScreenTracked(existing, limits, now)
	}
	if superseded, ok := usage.SupersedeCodexScreenLimit(merged, rollout); ok {
		merged, changed = superseded, true
	} else if superseded != nil {
		merged = superseded
	}
	if changed && cachePath != "" {
		_ = usage.WriteCodexScreenCache(cachePath, merged)
	}
	return merged
}

// opencodePlan prefers OpenCode's local SQLite history. When the database
// can't be read — missing, locked, or a schema kanban doesn't know — it falls
// back to running `opencode stats --days 7 --json` (resolved like any harness
// binary) and parsing that. Subscription percentages come from the v2.5.0
// limits API via kanban's OpenCode worker plugin (cached under the data dir),
// with the old screen footer and "usage limit reached" messages (on a screen
// or in OpenCode's log) as the fallback; a reached limit reads as 100% until
// its reset. Cost/tokens stay from the database (or stats fallback).
func (h *handlers) opencodePlan(home string, screens [][]byte, now time.Time) *usage.PlanUsage {
	var base *usage.PlanUsage
	path := usage.OpencodeDBPath(home)
	if plan, err := usage.ReadOpencodeDB(path, now, 7); err == nil {
		base = plan
	} else if bin, err := harness.ResolveBinary("opencode"); err == nil {
		base = h.cachedUsageCmd("opencode-stats:"+bin+"|7", now, false, func(ctx context.Context, at time.Time) *usage.PlanUsage {
			return usage.RunOpencodeStats(ctx, bin, at, 7)
		})
	}

	return usage.MergePlans(base, h.opencodeQuotaPlan(home, screens, now), now)
}

// opencodeQuotaPlan combines the newest subscription observations: the
// v2.5.0 limits API cache first, then worker-screen and log readings. MergePlans
// keeps the later observation per window, so a fresh limits report outranks an
// old footer while a newer logged reached-limit error still wins.
func (h *handlers) opencodeQuotaPlan(home string, screens [][]byte, now time.Time) *usage.PlanUsage {
	return usage.MergePlans(h.opencodeLimitsPlan(), h.opencodeScreenPlan(home, screens, now), now)
}

func (h *handlers) opencodeLimitsCachePath() string {
	if h.config == nil || h.config.DataDir == "" {
		return ""
	}
	return filepath.Join(h.config.DataDir, "usage-opencode-limits.json")
}

// opencodeLimitsPlan reads the plan-limit cache filled by the OpenCode TUI
// plugin's POST /api/sessions/{id}/opencode-limits reports.
func (h *handlers) opencodeLimitsPlan() *usage.PlanUsage {
	path := h.opencodeLimitsCachePath()
	if path == "" {
		return nil
	}
	h.usageMu.Lock()
	defer h.usageMu.Unlock()
	return usage.ReadOpencodeLimitsCache(path)
}

// reportOpencodeLimits accepts OpenCode 2.5.0's /api/experimental/usage/limits
// response forwarded by kanban's OpenCode worker plugin and caches the Go
// meters as the current subscription reading. Kanban itself stays offline:
// OpenCode's authenticated client made the provider request.
func (h *handlers) reportOpencodeLimits(w http.ResponseWriter, r *http.Request) {
	raw, err := decodeBody[json.RawMessage](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if _, err := h.store.GetSession(r.Context(), pathID(r)); err != nil {
		h.httpError(w, err, http.StatusNotFound)
		return
	}
	now := h.quotas.now()
	limits, err := usage.ParseOpencodeLimits(raw, now)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if len(limits) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	path := h.opencodeLimitsCachePath()
	h.usageMu.Lock()
	defer h.usageMu.Unlock()
	var existing *usage.PlanUsage
	if path != "" {
		existing = usage.ReadOpencodeLimitsCache(path)
	}
	merged := usage.MergeOpencodeLimits(existing, limits, now)
	if path != "" {
		_ = usage.WriteOpencodeLimitsCache(path, merged)
	}
	w.WriteHeader(http.StatusNoContent)
}

// opencodeScreenPlan merges OpenCode's subscription readings — footer
// percentages and "usage limit reached" messages on worker screens, plus the
// reached-limit errors OpenCode logs — into the persisted screen cache, and
// returns the raw observations.
func (h *handlers) opencodeScreenPlan(home string, screens [][]byte, now time.Time) *usage.PlanUsage {
	limits := usage.ReadOpencodeLogLimits(usage.OpencodeLogDir(home))
	for _, raw := range screens {
		limits = append(limits, usage.ParseOpencodeScreen(plainText(raw))...)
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

// agyPlan combines Antigravity's local conversation token totals with its
// account quota (from `agy usage --json`) and any quota-limit banner on a
// worker screen. The conversation context pair is a compaction gauge, not
// plan usage, so it is never reported as a percentage.
type agyScreen struct {
	raw   []byte
	model string
}

func (h *handlers) agyPlan(home string, screens []agyScreen, now time.Time) *usage.PlanUsage {
	var dbPlan *usage.PlanUsage
	if plan, err := usage.ReadAgyDBs(usage.AgyConversationsDir(home), now, 7); err == nil {
		dbPlan = plan
	}
	plan := h.agyQuotaPlan(screens, now)
	if plan == nil {
		return dbPlan
	}
	if dbPlan != nil {
		plan.Tokens, plan.WindowDays = dbPlan.Tokens, dbPlan.WindowDays
		plan.Source = dbPlan.Source
		if plan.LastSeenAt == nil || dbPlan.LastSeenAt.After(*plan.LastSeenAt) {
			plan.LastSeenAt = dbPlan.LastSeenAt
		}
	}
	return plan
}

// agyQuotaPlan combines Antigravity's subscription quota from `agy usage
// --json` with any quota-limit banner on worker screens and the persisted
// screen cache. It carries no token totals, so quotasOnly responses include
// it too. It never waits for `agy usage --json` inline.
func (h *handlers) agyQuotaPlan(screens []agyScreen, now time.Time) *usage.PlanUsage {
	var quota *usage.PlanUsage
	if bin, err := harness.ResolveBinary("agy"); err == nil {
		quota = h.cachedUsageCmd("agy-usage:"+bin, now, true, func(ctx context.Context, at time.Time) *usage.PlanUsage {
			return usage.RunAgyUsage(ctx, bin, at)
		})
	}
	return usage.MergeAgyPlans(quota, h.agyScreenPlan(screens, quota, now), now)
}

// agyScreenPlan merges Antigravity's quota-limit banner from worker screens
// and the exhausted windows of quota (nil if the caller has none) into the
// persisted screen cache, so a limit survives the screen scrolling away, the
// worker stopping or a restart, and holds until its reset, or until quota
// shows the usage was reset early.
func (h *handlers) agyScreenPlan(screens []agyScreen, quota *usage.PlanUsage, now time.Time) *usage.PlanUsage {
	limits := map[usage.AgyGroup][]usage.AgyLimit{}
	for _, screen := range screens {
		if observed := usage.ParseAgyScreen(plainText(screen.raw)); len(observed) > 0 {
			group := usage.AgyModelGroup(screen.model)
			limits[group] = append(limits[group], observed...)
		}
	}
	cachePath := ""
	if h.config != nil && h.config.DataDir != "" {
		cachePath = filepath.Join(h.config.DataDir, "usage-agy-screen.json")
	}
	var existing *usage.PlanUsage
	if cachePath != "" {
		h.usageMu.Lock()
		defer h.usageMu.Unlock()
		existing = usage.ReadAgyScreenCache(cachePath)
	}
	merged, changed := usage.UpdateAgyScreenCache(existing, quota, limits, now)
	if changed && cachePath != "" {
		_ = usage.WriteAgyScreenCache(cachePath, merged)
	}
	return merged
}
