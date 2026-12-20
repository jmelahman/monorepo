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

	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/usage"
)

// Share observations across boards polling the queue. Dispatch resamples;
// even a cache hit rechecks resets against the current clock.
type usageCache struct {
	mu        sync.Mutex
	plans     []HarnessUsage
	overrides map[string]time.Time
	sampled   time.Time
	now       func() time.Time
}

func (h *handlers) usageLimits(ctx context.Context, refresh bool) (map[string]usage.Limit, error) {
	c := &h.quotas
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if refresh || c.sampled.IsZero() || now.Sub(c.sampled) >= 5*time.Second {
		resp, err := h.collectUsage(ctx, now, true)
		if err != nil {
			return nil, err
		}
		c.plans, c.sampled = resp.Harnesses, now
	}
	return h.limitsLocked(ctx)
}

func (h *handlers) publishUsage(ctx context.Context, resp UsageResponse) (map[string]usage.Limit, error) {
	c := &h.quotas
	c.mu.Lock()
	defer c.mu.Unlock()
	if !resp.GeneratedAt.Before(c.sampled) {
		c.plans, c.sampled = slices.Clone(resp.Harnesses), resp.GeneratedAt
	}
	return h.limitsLocked(ctx)
}

func (h *handlers) limitsLocked(ctx context.Context) (map[string]usage.Limit, error) {
	c := &h.quotas
	now := c.now()
	if c.overrides == nil {
		overrides, err := h.store.HarnessLimits(ctx, now)
		if err != nil {
			return nil, err
		}
		c.overrides = overrides
	}
	limits := make(map[string]usage.Limit, len(c.plans))
	for _, p := range c.plans {
		limits[p.ID] = p.Plan.LimitAt(now).WithOverride(now, c.overrides[p.ID])
	}
	if h.director != nil {
		h.director.ObserveLimits(ctx, limits)
	}
	return limits, nil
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
