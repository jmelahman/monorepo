package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/errreport"
)

// Route-level timeseries are deliberately a plain threshold, not a model
// signal: an endpoint that takes seconds per request or whose clients keep
// disconnecting should surface as an error ticket even when every response is
// a 200. The SRE pre-triage decision model still scores the resulting new
// ticket through the reporter's normal alert path.
const (
	stateSlowAfter      = 5 * time.Second
	stateSlowThreshold  = 3
	stateAbandonAfter   = 2 * time.Second
	stateAbandonLimit   = 3
	stateWatchWindow    = 15 * time.Minute
	stateQuietWindow    = 15 * time.Minute
	stateWatchSource    = "slow-route"
	stateAbandonSource  = "abandoned-route"
	stateSessionSlow    = 30 * time.Second
	stateSessionLimit   = 5
	stateWatchTitleSlow = "Slow route"
	stateWatchTitleDrop = "Clients abandon route"
)

type routeLimits struct {
	slowAfter     time.Duration
	slowThreshold int
	abandonAfter  time.Duration
	abandonLimit  int
}

var defaultRouteLimits = routeLimits{
	slowAfter:     stateSlowAfter,
	slowThreshold: stateSlowThreshold,
	abandonAfter:  stateAbandonAfter,
	abandonLimit:  stateAbandonLimit,
}

// Routes that are meant to stay open, wait for slow work, or legitimately take
// a long time. They are matched by ServeMux pattern so new paths don't inherit
// an exemption accidentally.
var exemptRoutePatterns = map[string]bool{
	// SSE streams and long-polls.
	"GET /api/events":             true,
	"GET /api/boards/{id}/events": true,
	"GET /api/jobs/{id}/wait":     true,
	"GET /api/boards/{id}/wait":   true,
	// WebSocket upgrades.
	"/ws/sessions/{id}/pty":            true,
	"/ws/sessions/{id}/shell":          true,
	"GET /ws/boards/{id}/director":     true,
	"GET /ws/boards/{id}/staff/{name}": true,
	"GET /ws/boards/{id}/shell":        true,
	// Log follow/tail routes.
	"GET /api/jobs/{id}/log":                true,
	"GET /api/sessions/{id}/log":            true,
	"GET /api/boards/{id}/director/log":     true,
	"GET /api/boards/{id}/staff/{name}/log": true,
	// Self-deploy, landing/merge worktrees, and pruning.
	"POST /api/server/deploy":                   true,
	"POST /api/server/rollback":                 true,
	"POST /api/boards/{id}/tickets/{slug}/land": true,
	"POST /api/tickets/{id}/merge":              true,
	"POST /api/worktrees/prune":                 true,
}

// Session and director startup does real worktree/agent startup; give those
// routes a higher slow limit and a higher repeat count before filing instead
// of exempting them outright.
var sessionStartRouteLimits = routeLimits{
	slowAfter:     stateSessionSlow,
	slowThreshold: stateSessionLimit,
	abandonAfter:  stateAbandonAfter,
	abandonLimit:  stateSessionLimit,
}

var routeLimitOverrides = map[string]routeLimits{
	"POST /api/boards/{id}/run":            sessionStartRouteLimits,
	"POST /api/sessions/{id}/start":        sessionStartRouteLimits,
	"POST /api/sessions/{id}/restart":      sessionStartRouteLimits,
	"POST /api/boards/{id}/director/start": sessionStartRouteLimits,
}

func routeLimitsFor(pattern string) routeLimits {
	if lim, ok := routeLimitOverrides[pattern]; ok {
		return lim
	}
	return defaultRouteLimits
}

func apiPattern(pattern string) bool {
	path := pattern
	if _, rest, ok := strings.Cut(pattern, " "); ok {
		path = rest
	}
	return strings.HasPrefix(path, "/api/")
}

func routeExempt(pattern string) bool {
	if exemptRoutePatterns[pattern] {
		return true
	}
	// Be conservative about websocket upgrades even if a new route is added
	// without a method prefix or with a different method registration.
	return strings.HasPrefix(pattern, "/ws/") || strings.Contains(pattern, " /ws/")
}

type watchObservation struct {
	at       time.Time
	duration time.Duration
}

type routeWatchState struct {
	slow            routeKindWatch
	abandoned       routeKindWatch
	lastDisturbance time.Time
}

type routeKindWatch struct {
	observations []watchObservation
	alerted      bool
}

// watchReporter is the slice of the error reporter the route watcher uses.
// Keeping it an interface lets tests block a report while proving requests
// still complete without the watcher lock held.
type watchReporter interface {
	Report(ctx context.Context, source, title, stack string, meta map[string]string)
	AddNote(ctx context.Context, source, title, stack, note string)
}

type requestWatcher struct {
	reporter watchReporter
	build    BuildInfo
	now      func() time.Time

	mu     sync.Mutex
	routes map[string]*routeWatchState
}

func newRequestWatcher(reporter *errreport.Reporter, build BuildInfo, now func() time.Time) *requestWatcher {
	var r watchReporter
	if reporter != nil {
		r = reporter
	}
	return newRequestWatcherWithReporter(r, build, now)
}

func newRequestWatcherWithReporter(reporter watchReporter, build BuildInfo, now func() time.Time) *requestWatcher {
	if now == nil {
		now = time.Now
	}
	return &requestWatcher{
		reporter: reporter,
		build:    build,
		now:      now,
		routes:   map[string]*routeWatchState{},
	}
}

// wrap times requests after the inner mux has resolved the route pattern.
// r.Pattern is populated by ServeMux before the handler runs, so the outer
// middleware can read it once the handler returns.
func (w *requestWatcher) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		start := w.now()
		next.ServeHTTP(rw, r)
		elapsed := w.now().Sub(start)
		pattern := r.Pattern
		if pattern == "" || !apiPattern(pattern) || routeExempt(pattern) {
			return
		}
		limits := routeLimitsFor(pattern)
		if r.Context().Err() != nil {
			// React Query and similar clients cancel in-flight requests when
			// filters change or a view unmounts. Only count cancellations
			// after the client waited long enough to look like a real stall.
			if elapsed >= limits.abandonAfter {
				w.observeAbandoned(pattern, start, elapsed)
			}
			return
		}
		if elapsed > limits.slowAfter {
			w.observeSlow(pattern, start, elapsed)
			return
		}
		w.observeRecovery(pattern, start, elapsed)
	})
}

func (w *requestWatcher) observeSlow(pattern string, at time.Time, elapsed time.Duration) {
	w.observe(pattern, true, at, elapsed)
}

func (w *requestWatcher) observeAbandoned(pattern string, at time.Time, elapsed time.Duration) {
	w.observe(pattern, false, at, elapsed)
}

type watchReport struct {
	source  string
	title   string
	pattern string
	obs     []watchObservation
}

func (w *requestWatcher) observe(pattern string, slow bool, at time.Time, elapsed time.Duration) {
	now := w.now()
	limits := routeLimitsFor(pattern)

	var pending *watchReport
	w.mu.Lock()
	state := w.routes[pattern]
	if state == nil {
		state = &routeWatchState{}
		w.routes[pattern] = state
	}
	state.lastDisturbance = now
	kind := &state.slow
	source := stateWatchSource
	title := fmt.Sprintf("%s: %s", stateWatchTitleSlow, pattern)
	threshold := limits.slowThreshold
	if !slow {
		kind = &state.abandoned
		source = stateAbandonSource
		title = fmt.Sprintf("%s: %s", stateWatchTitleDrop, pattern)
		threshold = limits.abandonLimit
	}
	if !kind.alerted {
		kind.observations = pruneObservations(kind.observations, now, stateWatchWindow)
		kind.observations = append(kind.observations, watchObservation{at: at, duration: elapsed})
		if len(kind.observations) >= threshold {
			pending = &watchReport{
				source:  source,
				title:   title,
				pattern: pattern,
				obs:     slices.Clone(kind.observations),
			}
			kind.observations = nil
			kind.alerted = true
		}
	}
	w.mu.Unlock()

	if pending != nil {
		w.reportSlowRoute(*pending)
	}
}

type watchRecovery struct {
	source      string
	titlePrefix string
	pattern     string
	at          time.Time
	elapsed     time.Duration
}

// observeRecovery clears alerted episodes only after a full quiet window with
// no slow or long-abandoned request and at least one normal response. A cached
// route that alternates slow and fast therefore stays on one open episode
// instead of flapping with recovery notes and recurrences.
func (w *requestWatcher) observeRecovery(pattern string, at time.Time, elapsed time.Duration) {
	now := w.now()
	var pending []watchRecovery

	w.mu.Lock()
	state := w.routes[pattern]
	if state != nil {
		state.slow.observations = pruneObservations(state.slow.observations, now, stateWatchWindow)
		state.abandoned.observations = pruneObservations(state.abandoned.observations, now, stateWatchWindow)
		quiet := !state.lastDisturbance.IsZero() && now.Sub(state.lastDisturbance) >= stateQuietWindow
		if quiet {
			if state.slow.alerted {
				state.slow = routeKindWatch{}
				pending = append(pending, watchRecovery{
					source:      stateWatchSource,
					titlePrefix: stateWatchTitleSlow,
					pattern:     pattern,
					at:          at,
					elapsed:     elapsed,
				})
			}
			if state.abandoned.alerted {
				state.abandoned = routeKindWatch{}
				pending = append(pending, watchRecovery{
					source:      stateAbandonSource,
					titlePrefix: stateWatchTitleDrop,
					pattern:     pattern,
					at:          at,
					elapsed:     elapsed,
				})
			}
		}
		if len(state.slow.observations) == 0 && len(state.abandoned.observations) == 0 &&
			!state.slow.alerted && !state.abandoned.alerted {
			delete(w.routes, pattern)
		}
	}
	w.mu.Unlock()

	for _, recovery := range pending {
		w.noteRecovery(recovery)
	}
}

func (w *requestWatcher) reportSlowRoute(rep watchReport) {
	if w.reporter == nil {
		return
	}
	meta := routeWatchMeta(rep.pattern, rep.obs, w.build.Commit)
	// The fingerprint hashes source + title + stack, so keep the title stable
	// across episodes; the latest counts and timings go in the ticket body.
	w.reporter.Report(context.Background(), rep.source, rep.title, "", meta)
}

func (w *requestWatcher) noteRecovery(rec watchRecovery) {
	if w.reporter == nil {
		return
	}
	title := fmt.Sprintf("%s: %s", rec.titlePrefix, rec.pattern)
	note := fmt.Sprintf("Recovered at %s: %s completed in %s",
		rec.at.UTC().Format(time.RFC3339), rec.pattern, formatWatchDuration(rec.elapsed))
	w.reporter.AddNote(context.Background(), rec.source, title, "", note)
}

func pruneObservations(obs []watchObservation, now time.Time, window time.Duration) []watchObservation {
	kept := obs[:0]
	for _, o := range obs {
		if now.Sub(o.at) <= window {
			kept = append(kept, o)
		}
	}
	return kept
}

func routeWatchMeta(pattern string, obs []watchObservation, commit string) map[string]string {
	count := len(obs)
	typical, worst := watchStats(obs)
	firstSeen := obs[0].at
	for _, o := range obs[1:] {
		if o.at.Before(firstSeen) {
			firstSeen = o.at
		}
	}
	if strings.TrimSpace(commit) == "" {
		commit = "unknown"
	}
	return map[string]string{
		"route":         pattern,
		"count":         strconv.Itoa(count),
		"typical":       formatWatchDuration(typical),
		"worst":         formatWatchDuration(worst),
		"first seen":    firstSeen.UTC().Format(time.RFC3339),
		"server commit": commit,
	}
}

func watchStats(obs []watchObservation) (typical, worst time.Duration) {
	if len(obs) == 0 {
		return 0, 0
	}
	durs := make([]time.Duration, 0, len(obs))
	for _, o := range obs {
		durs = append(durs, o.duration)
		if o.duration > worst {
			worst = o.duration
		}
	}
	slices.Sort(durs)
	mid := len(durs) / 2
	if len(durs)%2 == 1 {
		typical = durs[mid]
	} else {
		typical = time.Duration((int64(durs[mid-1]) + int64(durs[mid])) / 2)
	}
	return typical, worst
}

func formatWatchDuration(d time.Duration) string {
	rounded := d.Round(time.Millisecond)
	if rounded == 0 && d != 0 {
		// Keep sub-millisecond durations visible instead of printing 0s.
		return d.String()
	}
	return rounded.String()
}
