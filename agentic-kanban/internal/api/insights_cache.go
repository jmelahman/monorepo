package api

import (
	"context"
	"sync"
	"time"
)

// Give a 30s poll a little leeway to reuse a snapshot. See REGRESSIONS.md:
// "Insights polling must not rescan the board".
const (
	insightsCacheTTL  = 35 * time.Second
	insightsCacheSize = 64
)

type insightsKey struct {
	hours int
	scope string // sorted unique board IDs; empty is server-wide
}

type insightsSnapshot struct {
	ready   chan struct{} // non-nil while the report is loading
	body    []byte
	expires time.Time
}

type insightsCache struct {
	mu      sync.Mutex
	entries map[insightsKey]*insightsSnapshot
}

func (c *insightsCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
}

// invalidateInsights drops both the rendered report and cached git history,
// so a new landing or board edit is reflected on the next request.
func (h *handlers) invalidateInsights() {
	h.insightsCache.invalidate()
	h.insightsGit.invalidate()
}

func (c *insightsCache) get(ctx context.Context, key insightsKey, load func() ([]byte, error)) ([]byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		if entry := c.entries[key]; entry != nil {
			if ready := entry.ready; ready != nil {
				c.mu.Unlock()
				select {
				case <-ready:
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if time.Now().Before(entry.expires) {
				body := entry.body
				c.mu.Unlock()
				return body, nil
			}
			delete(c.entries, key)
		}
		if len(c.entries) >= insightsCacheSize {
			var oldest time.Time
			var evict insightsKey
			for k, entry := range c.entries {
				if entry.ready == nil && (oldest.IsZero() || entry.expires.Before(oldest)) {
					oldest, evict = entry.expires, k
				}
			}
			if oldest.IsZero() {
				c.mu.Unlock()
				return load() // all slots are in flight
			}
			delete(c.entries, evict)
		}
		entry := &insightsSnapshot{ready: make(chan struct{})}
		if c.entries == nil {
			c.entries = make(map[insightsKey]*insightsSnapshot)
		}
		c.entries[key] = entry
		c.mu.Unlock()

		body, err := load()
		c.mu.Lock()
		// Invalidation may have detached this load. Never republish it
		// or delete a newer entry for the same key.
		if c.entries[key] == entry {
			if err != nil || ctx.Err() != nil {
				delete(c.entries, key)
			} else {
				entry.body = body
				entry.expires = time.Now().Add(insightsCacheTTL)
			}
		}
		close(entry.ready)
		entry.ready = nil
		c.mu.Unlock()
		return body, err
	}
}
