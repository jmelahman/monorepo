package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/usage"
)

const (
	usageLimitsSampleTTL = 5 * time.Second
	usageCmdRefreshTTL   = time.Minute
)

type usageCmdEntry struct {
	plan    *usage.PlanUsage
	sampled time.Time
	running bool
}

// Share observations across boards polling the queue. Dispatch resamples local
// files; even a cache hit rechecks resets against the current clock. Harness
// CLI usage commands never run inline or while mu is held: one background
// refresh per command key updates the last-known plan and publishes changes.
// See REGRESSIONS.md: "Host usage limits change dispatch and notices".
type usageCache struct {
	// ctx is the server's lifetime; background usage command refreshes run
	// under it and stop cleanly on shutdown. Nil uses context.Background.
	ctx context.Context

	mu          sync.Mutex
	observeMu   sync.Mutex // serializes director.ObserveLimits without holding mu
	plans       []HarnessUsage
	overrides   map[string]time.Time
	overrideGen uint64
	sampled     time.Time
	now         func() time.Time
	cmds        map[string]*usageCmdEntry
}

func (h *handlers) usageLimits(ctx context.Context, refresh bool) (map[string]usage.Limit, error) {
	c := &h.quotas
	now := c.now()
	c.mu.Lock()
	needSample := refresh || c.sampled.IsZero() || now.Sub(c.sampled) >= usageLimitsSampleTTL
	if !needSample && c.overrides != nil {
		limits := h.computeLimitsLocked(now)
		c.mu.Unlock()
		h.observeLimits(ctx, limits)
		return limits, nil
	}
	c.mu.Unlock()

	if needSample {
		resp, err := h.collectUsage(ctx, now, true)
		if err != nil {
			return nil, err
		}
		return h.publishUsage(ctx, resp)
	}
	overrides, err := h.loadOverrides(ctx, now)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	limits := h.computeLimitsWith(now, overrides)
	c.mu.Unlock()
	h.observeLimits(ctx, limits)
	return limits, nil
}

// atUsageLimit reports whether a harness was at its limit when usage was last
// sampled. It never samples, so closing a run can't wait on a provider.
func (h *handlers) atUsageLimit(harnessID, model string) bool {
	h.quotas.mu.Lock()
	defer h.quotas.mu.Unlock()
	limit := h.computeLimitsLocked(h.quotas.now())[harnessID]
	if harnessID == "agy" {
		limit = limit.ForModel(model)
	}
	return !limit.Until.IsZero()
}

func (h *handlers) publishUsage(ctx context.Context, resp UsageResponse) (map[string]usage.Limit, error) {
	limits, _, err := h.publishUsageChanged(ctx, resp, false)
	return limits, err
}

// publishUsageChanged stores resp when it is at least as new as the cached
// snapshot, computes limits at the current clock, and notifies the director.
// When wantDiff is true it also compares against the previous limits and
// returns the harness IDs whose limit deadline changed.
func (h *handlers) publishUsageChanged(ctx context.Context, resp UsageResponse, wantDiff bool) (map[string]usage.Limit, map[string]bool, error) {
	c := &h.quotas
	now := c.now()
	c.mu.Lock()
	var prevLimits map[string]usage.Limit
	if wantDiff && c.overrides != nil {
		prevLimits = h.computeLimitsLocked(now)
	}
	if !resp.GeneratedAt.Before(c.sampled) {
		c.plans, c.sampled = slices.Clone(resp.Harnesses), resp.GeneratedAt
	}
	needOverrides := c.overrides == nil
	gen := c.overrideGen
	var limits map[string]usage.Limit
	if !needOverrides {
		limits = h.computeLimitsLocked(now)
	}
	c.mu.Unlock()

	if needOverrides {
		overrides, err := h.store.HarnessLimits(ctx, now)
		if err != nil {
			return nil, nil, err
		}
		c.mu.Lock()
		if c.overrideGen == gen {
			c.overrides = overrides
		}
		limits = h.computeLimitsWith(now, overrides)
		c.mu.Unlock()
	}
	var changed map[string]bool
	if prevLimits != nil {
		for id, l := range limits {
			if !prevLimits[id].SameDeadlines(l) {
				if changed == nil {
					changed = make(map[string]bool)
				}
				changed[id] = true
			}
		}
		for id, prev := range prevLimits {
			if _, ok := limits[id]; !ok && !prev.Until.IsZero() {
				if changed == nil {
					changed = make(map[string]bool)
				}
				changed[id] = true
			}
		}
	}
	h.observeLimits(ctx, limits)
	return limits, changed, nil
}

func (h *handlers) loadOverrides(ctx context.Context, now time.Time) (map[string]time.Time, error) {
	c := &h.quotas
	c.mu.Lock()
	if c.overrides != nil {
		ov := c.overrides
		c.mu.Unlock()
		return ov, nil
	}
	gen := c.overrideGen
	c.mu.Unlock()

	overrides, err := h.store.HarnessLimits(ctx, now)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.overrideGen == gen {
		c.overrides = overrides
	}
	c.mu.Unlock()
	return overrides, nil
}

func (h *handlers) computeLimitsLocked(now time.Time) map[string]usage.Limit {
	return h.computeLimitsWith(now, h.quotas.overrides)
}

func (h *handlers) computeLimitsWith(now time.Time, overrides map[string]time.Time) map[string]usage.Limit {
	c := &h.quotas
	limits := make(map[string]usage.Limit, len(c.plans))
	for _, p := range c.plans {
		limits[p.ID] = p.Plan.LimitAt(now).WithOverride(now, overrides[p.ID])
	}
	return limits
}

func (h *handlers) observeLimits(ctx context.Context, limits map[string]usage.Limit) {
	if h.director == nil {
		return
	}
	// ObserveLimits expects serial callers; use a dedicated lock so mu is
	// never held across DB or notice writes.
	c := &h.quotas
	c.observeMu.Lock()
	defer c.observeMu.Unlock()
	h.director.ObserveLimits(ctx, limits)
}

// cachedUsageCmd returns the last-known plan for key at once (nil if it has
// never been sampled). When the cached entry is missing or older than
// usageCmdRefreshTTL and no refresh is already running for key, it starts one
// background refresh bound to the server's lifetime context. When publish is
// true, a completed refresh re-collects quotas and publishes any limit change.
func (h *handlers) cachedUsageCmd(key string, now time.Time, publish bool, run func(context.Context, time.Time) *usage.PlanUsage) *usage.PlanUsage {
	c := &h.quotas
	parent := c.ctx
	if parent == nil {
		parent = context.Background()
	}
	c.mu.Lock()
	entry := c.cmds[key]
	var last *usage.PlanUsage
	needRefresh := true
	if entry != nil {
		last = usage.ClonePlan(entry.plan)
		needRefresh = entry.sampled.IsZero() || now.Sub(entry.sampled) >= usageCmdRefreshTTL
	}
	if needRefresh && (entry == nil || !entry.running) && parent.Err() == nil {
		if entry == nil {
			entry = &usageCmdEntry{}
			if c.cmds == nil {
				c.cmds = make(map[string]*usageCmdEntry)
			}
			c.cmds[key] = entry
		}
		entry.running = true
		go h.runUsageCmd(parent, entry, now, publish, run)
	}
	c.mu.Unlock()
	return last
}

func (h *handlers) runUsageCmd(parent context.Context, entry *usageCmdEntry, at time.Time, publish bool, run func(context.Context, time.Time) *usage.PlanUsage) {
	plan := run(parent, at)
	cancelled := parent.Err() != nil

	c := &h.quotas
	c.mu.Lock()
	entry.running = false
	if !cancelled {
		entry.plan = usage.ClonePlan(plan)
		// A reading is as old as the command that produced it: stamped with
		// the finish time, a slow run would pass off old quota as fresh.
		entry.sampled = at
	}
	c.mu.Unlock()

	if cancelled || !publish {
		return
	}
	h.publishRefreshedUsage(parent)
}

func (h *handlers) publishRefreshedUsage(ctx context.Context) {
	now := h.quotas.now()
	resp, err := h.collectUsage(ctx, now, true)
	if err != nil || ctx.Err() != nil {
		return
	}
	_, changed, err := h.publishUsageChanged(ctx, resp, true)
	if err != nil || ctx.Err() != nil || len(changed) == 0 {
		return
	}
	h.publishLimitedTicketProgress(ctx, changed)
}

func (h *handlers) publishLimitedTicketProgress(ctx context.Context, changed map[string]bool) {
	if h.bus == nil || h.store == nil || h.sessions == nil {
		return
	}
	boards, err := h.store.ListBoards(ctx)
	if err != nil {
		return
	}
	for _, b := range boards {
		if ctx.Err() != nil {
			return
		}
		sessions, err := h.store.ListSessionsByBoard(ctx, b.ID)
		if err != nil {
			continue
		}
		resolveHarness := sessionHarnessForBoard(b.RepoPath, boardProjectPath(&b), nil)
		for i := range sessions {
			s := &sessions[i]
			if !h.sessionActivityInfo(s).AgentRunning && h.sessionViewStatus(s) != db.SessionStatusReviewing {
				continue
			}
			harnessID, running := h.sessions.AgentHarness(s.ID)
			if !running || harnessID == "" {
				harnessID = resolveHarness(s.Harness)
			}
			if changed[harnessID] {
				h.publishTicketProgress(ctx, s.TicketID)
			}
		}
	}
}

func (h *handlers) harnessLimits(w http.ResponseWriter, r *http.Request) {
	overrides, err := h.store.HarnessLimits(r.Context(), h.quotas.now())
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, overrides)
}

func (h *handlers) setHarnessLimit(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		h.httpError(w, errors.New("worker sessions may not change global limits"), 403)
		return
	}
	id := r.PathValue("harness")
	if !harness.IsKnown(id) {
		h.httpError(w, errors.New("unknown harness"), 400)
		return
	}
	var until time.Time
	if r.Method == http.MethodPut {
		req, err := decodeBody[struct {
			Until time.Time `json:"until"`
		}](r)
		if err != nil {
			h.httpError(w, err, 400)
			return
		}
		until = req.Until.UTC().Truncate(time.Second)
		if !until.After(h.quotas.now()) {
			h.httpError(w, errors.New("until must be in the future"), 400)
			return
		}
	}
	c := &h.quotas
	c.mu.Lock()
	err := h.store.SetHarnessLimit(r.Context(), id, until)
	c.overrides = nil
	c.overrideGen++
	c.mu.Unlock()
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	// Refresh immediately so a manual transition reaches directors without
	// waiting for a browser poll or a worker dispatch.
	if _, err := h.usageLimits(r.Context(), true); err != nil {
		log.Printf("refresh harness limits: %v", err)
	}
	w.WriteHeader(http.StatusNoContent)
}
