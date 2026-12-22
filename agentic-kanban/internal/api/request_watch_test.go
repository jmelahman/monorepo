package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/errreport"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/testenv"
)

type routeWatchTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *routeWatchTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *routeWatchTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	if c.now.IsZero() {
		c.now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	}
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newRouteWatchTestReporter(t *testing.T) (*db.Store, *errreport.Reporter) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reporter := errreport.New(store, errreport.Config{Enabled: true, BoardName: "Errors"})
	return store, reporter
}

func routeWatchTickets(t *testing.T, store *db.Store) []db.Ticket {
	t.Helper()
	board, err := store.GetBoardBySlug(context.Background(), "errors")
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	tickets, err := store.ListTickets(context.Background(), board.ID)
	if err != nil {
		t.Fatal(err)
	}
	return tickets
}

type routeWatchHarness struct {
	clock   *routeWatchTestClock
	mux     *http.ServeMux
	handler http.Handler
}

func newRouteWatchHarness(reporter *errreport.Reporter, build BuildInfo) *routeWatchHarness {
	var r watchReporter
	if reporter != nil {
		r = reporter
	}
	return newRouteWatchHarnessWithReporter(r, build)
}

func newRouteWatchHarnessWithReporter(reporter watchReporter, build BuildInfo) *routeWatchHarness {
	clock := &routeWatchTestClock{now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)}
	watcher := newRequestWatcherWithReporter(reporter, build, clock.Now)
	mux := http.NewServeMux()
	return &routeWatchHarness{
		clock:   clock,
		mux:     mux,
		handler: watcher.wrap(mux),
	}
}

func (h *routeWatchHarness) handle(pattern string, fn func(*routeWatchTestClock, http.ResponseWriter, *http.Request)) {
	h.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		fn(h.clock, w, r)
	})
}

func (h *routeWatchHarness) do(method, target string, advance time.Duration, abandoned bool) {
	req := httptest.NewRequest(method, target, nil)
	if abandoned {
		ctx, cancel := context.WithCancel(req.Context())
		cancel()
		req = req.WithContext(ctx)
	}
	rec := httptest.NewRecorder()
	if advance > 0 {
		h.clock.Advance(advance)
	}
	h.handler.ServeHTTP(rec, req)
}

func patternRequestParts(pattern string) (method, path string) {
	fields := strings.Fields(pattern)
	if len(fields) == 1 {
		return http.MethodGet, fields[0]
	}
	return fields[0], fields[1]
}

var pathParamRE = regexp.MustCompile(`\{[^}]+\}`)

func patternRequestPath(pattern string) string {
	_, path := patternRequestParts(pattern)
	return pathParamRE.ReplaceAllString(path, "1")
}

func TestRequestWatchRepeatedSlowFilesOneTicket(t *testing.T) {
	store, reporter := newRouteWatchTestReporter(t)
	watcher := newRouteWatchHarness(reporter, BuildInfo{Commit: "abc1234"})
	watcher.handle("GET /api/slow", func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
		c.Advance(6 * time.Second)
		w.WriteHeader(http.StatusOK)
	})

	for i := range 2 {
		watcher.do(http.MethodGet, "/api/slow", 0, false)
		if got := len(routeWatchTickets(t, store)); got != 0 {
			t.Fatalf("after %d slow requests got %d tickets; want 0", i+1, got)
		}
	}
	watcher.do(http.MethodGet, "/api/slow", 0, false)
	tickets := routeWatchTickets(t, store)
	if len(tickets) != 1 {
		t.Fatalf("after 3 slow requests got %d tickets; want 1", len(tickets))
	}
	tk := tickets[0]
	if tk.Title != "Slow route: GET /api/slow" {
		t.Fatalf("title = %q", tk.Title)
	}
	for _, want := range []string{
		"source:** `slow-route`",
		"**route:** GET /api/slow",
		"**count:** 3",
		"**typical:** 6s",
		"**worst:** 6s",
		"**first seen:** 2026-12-21T12:00:00Z",
		"**server commit:** abc1234",
	} {
		if !strings.Contains(tk.Body, want) {
			t.Errorf("ticket body missing %q:\n%s", want, tk.Body)
		}
	}
	// Further slow requests in the same episode stay on the one ticket and
	// don't inflate its occurrence count.
	watcher.do(http.MethodGet, "/api/slow", 0, false)
	tickets = routeWatchTickets(t, store)
	if len(tickets) != 1 || strings.Contains(tickets[0].Title, "×") || strings.Contains(tickets[0].Body, "Seen again at") {
		t.Fatalf("same slow episode produced a repeat: %+v", tickets)
	}
}

func TestRequestWatchOneOffSlowNoTicket(t *testing.T) {
	store, reporter := newRouteWatchTestReporter(t)
	watcher := newRouteWatchHarness(reporter, BuildInfo{Commit: "abc1234"})
	watcher.handle("GET /api/once", func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
		c.Advance(6 * time.Second)
		w.WriteHeader(http.StatusOK)
	})
	watcher.do(http.MethodGet, "/api/once", 0, false)
	if got := len(routeWatchTickets(t, store)); got != 0 {
		t.Fatalf("one-off slow request got %d tickets; want 0", got)
	}
	// Two slow requests separated by more than the 15-minute window don't
	// accumulate into a slow episode.
	watcher.do(http.MethodGet, "/api/once", 0, false)
	watcher.clock.Advance(16 * time.Minute)
	watcher.do(http.MethodGet, "/api/once", 6*time.Second, false)
	if got := len(routeWatchTickets(t, store)); got != 0 {
		t.Fatalf("stale slow observations produced %d tickets; want 0", got)
	}
}

func TestRequestWatchAbandonedFilesTicket(t *testing.T) {
	store, reporter := newRouteWatchTestReporter(t)
	watcher := newRouteWatchHarness(reporter, BuildInfo{Commit: "deadbeef"})
	watcher.handle("GET /api/abandoned", func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
		c.Advance(3 * time.Second)
		w.WriteHeader(http.StatusOK)
	})
	for range 2 {
		watcher.do(http.MethodGet, "/api/abandoned", 0, true)
		if got := len(routeWatchTickets(t, store)); got != 0 {
			t.Fatalf("got %d tickets before repeated abandonment threshold; want 0", got)
		}
	}
	watcher.do(http.MethodGet, "/api/abandoned", 0, true)
	tickets := routeWatchTickets(t, store)
	if len(tickets) != 1 {
		t.Fatalf("got %d tickets after 3 abandoned requests; want 1", len(tickets))
	}
	tk := tickets[0]
	if tk.Title != "Clients abandon route: GET /api/abandoned" {
		t.Fatalf("title = %q", tk.Title)
	}
	for _, want := range []string{
		"source:** `abandoned-route`",
		"**route:** GET /api/abandoned",
		"**count:** 3",
		"**typical:** 3s",
		"**worst:** 3s",
		"**server commit:** deadbeef",
	} {
		if !strings.Contains(tk.Body, want) {
			t.Errorf("ticket body missing %q:\n%s", want, tk.Body)
		}
	}
}

func TestRequestWatchQuickAbandonedIgnored(t *testing.T) {
	store, reporter := newRouteWatchTestReporter(t)
	watcher := newRouteWatchHarness(reporter, BuildInfo{Commit: "abc1234"})
	wait := 500 * time.Millisecond
	watcher.handle("GET /api/cancel", func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
		c.Advance(wait)
		w.WriteHeader(http.StatusOK)
	})
	// Quick cancellations from filter changes or leaving a page must not
	// accumulate into an abandoned-route ticket.
	for range 20 {
		watcher.do(http.MethodGet, "/api/cancel", 0, true)
	}
	if got := len(routeWatchTickets(t, store)); got != 0 {
		t.Fatalf("quick cancellations got %d tickets; want 0", got)
	}
	// Long waits that cancel still file once after the threshold.
	wait = 3 * time.Second
	for range 2 {
		watcher.do(http.MethodGet, "/api/cancel", 0, true)
		if got := len(routeWatchTickets(t, store)); got != 0 {
			t.Fatalf("long cancellations below threshold got %d tickets; want 0", got)
		}
	}
	watcher.do(http.MethodGet, "/api/cancel", 0, true)
	tickets := routeWatchTickets(t, store)
	if len(tickets) != 1 {
		t.Fatalf("long cancellations got %d tickets; want 1", len(tickets))
	}
	if !strings.Contains(tickets[0].Body, "**count:** 3") {
		t.Fatalf("ticket body = %q; want count 3 (quick cancels ignored)", tickets[0].Body)
	}
}

func TestRequestWatchExemptRoutes(t *testing.T) {
	for pattern := range exemptRoutePatterns {
		t.Run(pattern, func(t *testing.T) {
			store, reporter := newRouteWatchTestReporter(t)
			watcher := newRouteWatchHarness(reporter, BuildInfo{Commit: "abc1234"})
			method, _ := patternRequestParts(pattern)
			path := patternRequestPath(pattern)
			watcher.handle(pattern, func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
				c.Advance(6 * time.Second)
				w.WriteHeader(http.StatusOK)
			})
			for range 4 {
				watcher.do(method, path, 0, false)
				watcher.do(method, path, 0, true)
			}
			if got := len(routeWatchTickets(t, store)); got != 0 {
				t.Fatalf("exempt route %q got %d tickets; want 0", pattern, got)
			}
		})
	}
}

func TestRequestWatchSessionStartsUseHigherLimit(t *testing.T) {
	patterns := []string{
		"POST /api/boards/{id}/run",
		"POST /api/sessions/{id}/start",
		"POST /api/sessions/{id}/restart",
		"POST /api/boards/{id}/director/start",
	}
	for _, pattern := range patterns {
		t.Run(pattern, func(t *testing.T) {
			store, reporter := newRouteWatchTestReporter(t)
			watcher := newRouteWatchHarness(reporter, BuildInfo{Commit: "abc1234"})
			method, _ := patternRequestParts(pattern)
			path := patternRequestPath(pattern)
			dur := 6 * time.Second
			watcher.handle(pattern, func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
				c.Advance(dur)
				w.WriteHeader(http.StatusOK)
			})
			// Three 6-second starts are under the startup routes' higher limit.
			for range 3 {
				watcher.do(method, path, 0, false)
			}
			if got := len(routeWatchTickets(t, store)); got != 0 {
				t.Fatalf("6s starts got %d tickets; want 0 under higher limit", got)
			}
			// Repeated starts over the higher 30s limit still file, after 5.
			dur = 31 * time.Second
			for i := range 4 {
				watcher.clock.Advance(31 * time.Second)
				watcher.do(method, path, 0, false)
				if got := len(routeWatchTickets(t, store)); got != 0 {
					t.Fatalf("after %d slow starts got %d tickets; want 0", i+1, got)
				}
			}
			watcher.clock.Advance(31 * time.Second)
			watcher.do(method, path, 0, false)
			tickets := routeWatchTickets(t, store)
			if len(tickets) != 1 {
				t.Fatalf("after 5 slow starts got %d tickets; want 1", len(tickets))
			}
			if !strings.Contains(tickets[0].Body, "**count:** 5") || !strings.Contains(tickets[0].Body, "**worst:** 31s") {
				t.Fatalf("startup ticket body = %q", tickets[0].Body)
			}
		})
	}
}

func TestRequestWatchRecoveryAndDedupe(t *testing.T) {
	store, reporter := newRouteWatchTestReporter(t)
	watcher := newRouteWatchHarness(reporter, BuildInfo{Commit: "abc1234"})
	slow := true
	watcher.handle("GET /api/flaky", func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
		if slow {
			c.Advance(6 * time.Second)
		} else {
			c.Advance(200 * time.Millisecond)
		}
		w.WriteHeader(http.StatusOK)
	})
	runSlowEpisode := func() {
		for range 3 {
			watcher.do(http.MethodGet, "/api/flaky", 0, false)
		}
	}

	runSlowEpisode()
	tickets := routeWatchTickets(t, store)
	if len(tickets) != 1 {
		t.Fatalf("first episode got %d tickets; want 1", len(tickets))
	}

	// One normal response inside the quiet window is not recovery yet.
	slow = false
	watcher.do(http.MethodGet, "/api/flaky", 0, false)
	tickets = routeWatchTickets(t, store)
	if len(tickets) != 1 {
		t.Fatalf("early recovery created a new ticket: %d", len(tickets))
	}
	if strings.Contains(tickets[0].Body, "Recovered at ") {
		t.Fatalf("recovery noted before quiet window:\n%s", tickets[0].Body)
	}

	// After a full quiet window with no slow request, a normal response
	// records recovery on the existing ticket.
	watcher.clock.Advance(16 * time.Minute)
	watcher.do(http.MethodGet, "/api/flaky", 0, false)
	tickets = routeWatchTickets(t, store)
	if len(tickets) != 1 {
		t.Fatalf("recovery created a new ticket: %d", len(tickets))
	}
	if !strings.Contains(tickets[0].Body, "Recovered at ") {
		t.Fatalf("recovery note missing:\n%s", tickets[0].Body)
	}

	// A second slow episode dedupes onto the same ticket via the reporter's
	// fingerprint and bumps the recurrence count once.
	slow = true
	runSlowEpisode()
	tickets = routeWatchTickets(t, store)
	if len(tickets) != 1 {
		t.Fatalf("second episode created a new ticket: %d", len(tickets))
	}
	if tickets[0].Title != "Slow route: GET /api/flaky (×2)" {
		t.Fatalf("dedupe title = %q; want one recurrence marker", tickets[0].Title)
	}
	if !strings.Contains(tickets[0].Body, "Seen again at") {
		t.Fatalf("recurrence marker missing:\n%s", tickets[0].Body)
	}
	if strings.Count(tickets[0].Body, "Recovered at ") != 1 {
		t.Fatalf("unexpected recovery notes:\n%s", tickets[0].Body)
	}
}

func TestRequestWatchCachedRouteAlternatingDoesNotRecover(t *testing.T) {
	store, reporter := newRouteWatchTestReporter(t)
	watcher := newRouteWatchHarness(reporter, BuildInfo{Commit: "abc1234"})
	dur := 6 * time.Second
	watcher.handle("GET /api/insights", func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
		c.Advance(dur)
		w.WriteHeader(http.StatusOK)
	})
	for range 3 {
		watcher.do(http.MethodGet, "/api/insights", 0, false)
	}
	if got := len(routeWatchTickets(t, store)); got != 1 {
		t.Fatalf("initial slow requests got %d tickets; want 1", got)
	}

	// A cached route alternates slow 6s and fast 200ms responses. No gap is a
	// full quiet window, so it must stay one ticket with no recovery note.
	for range 5 {
		watcher.clock.Advance(time.Minute)
		dur = 200 * time.Millisecond
		watcher.do(http.MethodGet, "/api/insights", 0, false)
		watcher.clock.Advance(time.Minute)
		dur = 6 * time.Second
		watcher.do(http.MethodGet, "/api/insights", 0, false)
	}
	tickets := routeWatchTickets(t, store)
	if len(tickets) != 1 {
		t.Fatalf("alternating route got %d tickets; want 1", len(tickets))
	}
	if strings.Contains(tickets[0].Body, "Recovered at ") {
		t.Fatalf("alternating route wrote a recovery note:\n%s", tickets[0].Body)
	}
	if strings.Contains(tickets[0].Title, "×") || strings.Contains(tickets[0].Body, "Seen again at") {
		t.Fatalf("alternating route produced a recurrence: %+v", tickets[0])
	}
}

type blockingWatchReporter struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingWatchReporter) Report(context.Context, string, string, string, map[string]string) {
	b.once.Do(func() { close(b.started) })
	<-b.release
}

func (b *blockingWatchReporter) AddNote(context.Context, string, string, string, string) {}

func TestRequestWatchBlockedReporterDoesNotStallRequests(t *testing.T) {
	blocker := &blockingWatchReporter{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	watcher := newRouteWatchHarnessWithReporter(blocker, BuildInfo{Commit: "abc1234"})
	slowDur := 6 * time.Second
	watcher.handle("GET /api/slow", func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
		c.Advance(slowDur)
		w.WriteHeader(http.StatusOK)
	})
	watcher.handle("GET /api/fast", func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
		c.Advance(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	})
	for range 2 {
		watcher.do(http.MethodGet, "/api/slow", 0, false)
	}
	slowDone := make(chan struct{})
	go func() {
		watcher.do(http.MethodGet, "/api/slow", 0, false)
		close(slowDone)
	}()
	select {
	case <-blocker.started:
	case <-time.After(2 * time.Second):
		t.Fatal("slow route never reached the reporter")
	}

	// The reporter is blocked in its ticket write; an ordinary request must
	// still complete because the watcher lock was released first.
	fastDone := make(chan struct{})
	go func() {
		watcher.do(http.MethodGet, "/api/fast", 0, false)
		close(fastDone)
	}()
	select {
	case <-fastDone:
	case <-time.After(1 * time.Second):
		t.Fatal("normal request stalled while reporter was blocked")
	}
	close(blocker.release)
	select {
	case <-slowDone:
	case <-time.After(1 * time.Second):
		t.Fatal("slow request did not finish after reporter release")
	}
}

func TestRequestWatchRoutePatternsAreRegistered(t *testing.T) {
	data, err := os.ReadFile("api.go")
	if err != nil {
		t.Fatal(err)
	}
	registered := map[string]bool{}
	re := regexp.MustCompile(`mux\.HandleFunc\("([^"]+)"`)
	for _, m := range re.FindAllStringSubmatch(string(data), -1) {
		registered[m[1]] = true
	}
	for pattern := range exemptRoutePatterns {
		if !registered[pattern] {
			t.Errorf("exempt route pattern %q is not registered in api.go", pattern)
		}
	}
	for pattern := range routeLimitOverrides {
		if !registered[pattern] {
			t.Errorf("route limit override %q is not registered in api.go", pattern)
		}
	}
	if !exemptRoutePatterns["POST /api/tickets/{id}/merge"] {
		t.Error("POST /api/tickets/{id}/merge must be exempt")
	}
	for _, pattern := range []string{
		"POST /api/boards/{id}/run",
		"POST /api/sessions/{id}/start",
		"POST /api/sessions/{id}/restart",
		"POST /api/boards/{id}/director/start",
	} {
		if _, ok := routeLimitOverrides[pattern]; !ok {
			t.Errorf("startup route %q needs a higher route limit", pattern)
		}
	}
}

func TestRequestWatchQuickInsightsPreparingFilesNothing(t *testing.T) {
	store, reporter := newRouteWatchTestReporter(t)
	watcher := newRouteWatchHarness(reporter, BuildInfo{Commit: "abc1234"})
	watcher.handle("GET /api/insights", func(c *routeWatchTestClock, w http.ResponseWriter, _ *http.Request) {
		c.Advance(100 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"Insights report is being prepared","status":"preparing"}`))
	})
	for range 5 {
		watcher.do(http.MethodGet, "/api/insights?hours=24", 0, false)
	}
	if got := len(routeWatchTickets(t, store)); got != 0 {
		t.Fatalf("quick preparing answers got %d tickets; want 0", got)
	}
}

// TestInsightsSlowRouteFilesOneTicket reproduces the original miss: the
// Insights endpoint returns 200 but takes over 5s for several requests, so the
// route watcher should file exactly one error ticket through the real mux and
// Insights handler.
func TestInsightsSlowRouteFilesOneTicket(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hookRunner := hooks.NewRunner(store)
	sessionMgr := session.NewManager(store, hookRunner)
	reporter := errreport.New(store, errreport.Config{Enabled: true, BoardName: "Errors"})
	cfg := &config.Config{DataDir: dir}

	base := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	calls := 0
	now := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		calls++
		// Every clock read jumps 6s, so each request is measured as >5s.
		return base.Add(time.Duration(calls) * 6 * time.Second)
	}
	handler := NewMux(Deps{
		Store: store, Sessions: sessionMgr, Hooks: hookRunner, Config: cfg,
		Reporter: reporter, Build: BuildInfo{Version: "test", Commit: "insights123"},
		Now: now,
	})
	srv := testenv.NewServer(t, handler)
	t.Cleanup(srv.Close)

	for range 3 {
		resp, err := http.Get(srv.URL + "/api/insights?hours=24")
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/insights status = %d body = %s", resp.StatusCode, body)
		}
	}
	tickets := routeWatchTickets(t, store)
	if len(tickets) != 1 {
		t.Fatalf("slow Insights requests got %d tickets; want 1\n%+v", len(tickets), tickets)
	}
	tk := tickets[0]
	if !strings.Contains(tk.Title, "GET /api/insights") {
		t.Fatalf("ticket title = %q; want Insights route", tk.Title)
	}
	for _, want := range []string{
		"**route:** GET /api/insights",
		"**count:** 3",
		"**server commit:** insights123",
	} {
		if !strings.Contains(tk.Body, want) {
			t.Errorf("Insights ticket missing %q:\n%s", want, tk.Body)
		}
	}
}
