package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

// Give a 30s poll a little leeway to reuse a snapshot. See REGRESSIONS.md:
// "Insights polling must not rescan the board" and "Insights reports are
// built once, behind the request".
const (
	insightsCacheTTL  = 35 * time.Second
	insightsCacheSize = 64
	// insightsFirstWait is how long a request waits for a report that has
	// never been built. It stays far below the clients' own timeouts.
	insightsFirstWait = 3 * time.Second
	// insightsBuildTimeout ends a build that hangs, so a later request can
	// start another.
	insightsBuildTimeout = 10 * time.Minute
)

// errInsightsPreparing means the first report for a key is still being built.
var errInsightsPreparing = errors.New("insights report is being prepared")

type insightsKey struct {
	hours int
	scope string // sorted unique board IDs; empty is server-wide
}

// insightsSnapshot is the last good report for a key and the build that will
// replace it.
type insightsSnapshot struct {
	body    []byte // nil until a build succeeds
	expires time.Time
	stale   bool           // the board changed since body's build started
	build   *insightsBuild // non-nil while a build runs
	// failed holds the error of a first build that nobody was waiting for,
	// so the next request reports it instead of preparing forever.
	failed error
}

type insightsBuild struct {
	done        chan struct{}
	invalidated bool // the board changed while this build ran
	// body and err are set before done closes.
	body []byte
	err  error
}

type insightsCache struct {
	// ctx is the server's lifetime; builds run under it, not under the
	// request that started them. Nil means the background context.
	ctx context.Context

	mu      sync.Mutex
	entries map[insightsKey]*insightsSnapshot
}

// invalidate marks every report stale. The last good reports stay available
// until their replacements are built.
func (c *insightsCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.entries {
		entry.stale = true
		if entry.build != nil {
			entry.build.invalidated = true
		}
	}
}

// invalidateInsights marks the rendered reports stale after a landing or a
// board edit. Cached git results stay: they are checked against HEAD on every
// build.
func (h *handlers) invalidateInsights() {
	h.insightsCache.invalidate()
}

// get returns the last good report at once, starting a rebuild behind it when
// it is stale. With no report yet it waits up to wait for the first build and
// then returns errInsightsPreparing. The build goes on when ctx ends.
func (c *insightsCache) get(ctx context.Context, key insightsKey, wait time.Duration, load func(context.Context) ([]byte, error)) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	entry := c.entries[key]
	if entry == nil {
		c.evict()
		entry = &insightsSnapshot{}
		if c.entries == nil {
			c.entries = make(map[insightsKey]*insightsSnapshot)
		}
		c.entries[key] = entry
	}
	if err := entry.failed; err != nil {
		entry.failed = nil
		c.mu.Unlock()
		return nil, err
	}
	fresh := entry.body != nil && !entry.stale && time.Now().Before(entry.expires)
	if !fresh && entry.build == nil {
		entry.build = &insightsBuild{done: make(chan struct{})}
		go c.run(key, entry, entry.build, load)
	}
	body, build := entry.body, entry.build
	c.mu.Unlock()
	if body != nil {
		return body, nil
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-build.done:
		c.mu.Lock()
		entry.failed = nil // reported here
		c.mu.Unlock()
		return build.body, build.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errInsightsPreparing
	}
}

// evict makes room for one more report by dropping the oldest that is not
// being built. c.mu is held.
func (c *insightsCache) evict() {
	if len(c.entries) < insightsCacheSize {
		return
	}
	var oldest time.Time
	var evict insightsKey
	found := false
	for key, entry := range c.entries {
		if entry.build == nil && (!found || entry.expires.Before(oldest)) {
			oldest, evict, found = entry.expires, key, true
		}
	}
	if found {
		delete(c.entries, evict)
	}
}

// run builds one report and stores it.
func (c *insightsCache) run(key insightsKey, entry *insightsSnapshot, build *insightsBuild, load func(context.Context) ([]byte, error)) {
	parent := c.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, insightsBuildTimeout)
	defer cancel()
	body, err := loadInsights(ctx, load)

	c.mu.Lock()
	defer c.mu.Unlock()
	entry.build = nil
	switch {
	case err == nil:
		entry.body = body
		entry.expires = time.Now().Add(insightsCacheTTL)
		// An edit during the build may be missing from it: serve the report,
		// but rebuild on the next request.
		entry.stale = build.invalidated
	case errors.Is(err, db.ErrNotFound):
		// The report's board is gone, and so is its last good report.
		if c.entries[key] == entry {
			delete(c.entries, key)
		}
	case entry.body == nil:
		entry.failed = err
	case parent.Err() == nil:
		log.Printf("insights: refresh %dh report: %v", key.hours, err)
	}
	build.body, build.err = body, err
	close(build.done)
}

// loadInsights runs load, turning a panic into an error: outside a request
// nothing else would recover it.
func loadInsights(ctx context.Context, load func(context.Context) ([]byte, error)) (body []byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("insights: panic: %v\n%s", p, debug.Stack())
			body, err = nil, fmt.Errorf("insights report panicked: %v", p)
		}
	}()
	body, err = load(ctx)
	if err == nil {
		// A build cut short has gaps where git was interrupted.
		err = ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	return body, nil
}
