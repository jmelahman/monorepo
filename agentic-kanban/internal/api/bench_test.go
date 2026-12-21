package api_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/perffixture"
	"github.com/jmelahman/kanban/internal/perftest"
)

// hotEndpoint is a GET the UI or CLI polls, benchmarked at every fixture size.
type hotEndpoint struct {
	name string
	path func(f *perffixture.Fixture) string
}

func hotEndpoints() []hotEndpoint {
	first := func(f *perffixture.Fixture) int64 { return f.Boards[0].ID }
	return []hotEndpoint{
		{"insights-24h-all", func(*perffixture.Fixture) string { return "/api/insights?hours=24" }},
		{"insights-168h-all", func(*perffixture.Fixture) string { return "/api/insights?hours=168" }},
		{"insights-24h-board", func(f *perffixture.Fixture) string {
			return fmt.Sprintf("/api/insights?hours=24&board_id=%d", first(f))
		}},
		{"insights-168h-board", func(f *perffixture.Fixture) string {
			return fmt.Sprintf("/api/insights?hours=168&board_id=%d", first(f))
		}},
		{"usage", func(*perffixture.Fixture) string { return "/api/usage" }},
		{"sessions", func(f *perffixture.Fixture) string { return fmt.Sprintf("/api/boards/%d/sessions", first(f)) }},
		{"tickets", func(f *perffixture.Fixture) string { return fmt.Sprintf("/api/boards/%d/state", first(f)) }},
		{"inbox", func(f *perffixture.Fixture) string { return fmt.Sprintf("/api/boards/%d/inbox", first(f)) }},
		{"inbox-all", func(*perffixture.Fixture) string { return "/api/inbox" }},
		{"queue", func(f *perffixture.Fixture) string { return fmt.Sprintf("/api/boards/%d/queue", first(f)) }},
		{"research", func(f *perffixture.Fixture) string { return fmt.Sprintf("/api/boards/%d/research", first(f)) }},
	}
}

// BenchmarkHotHandlers times the hot read handlers against the perf fixture
// at each size. Besides ns/op and allocs/op it reports queries/op (SQL
// statements) and opens/op (files and directories opened), counted over a
// few calls outside the timed loop. scripts/perf/check.sh gates on these
// against perf/budgets.json.
func BenchmarkHotHandlers(b *testing.B) {
	for _, size := range perffixture.Sizes {
		f := perffixture.New(b, size)
		for _, ep := range hotEndpoints() {
			path := ep.path(f)
			b.Run(size.Name+"/"+ep.name, func(b *testing.B) {
				// Measure warms the handler first, so Insights numbers
				// represent steady-state polling inside the TTL.
				counts, err := perftest.Measure(f.Files, 3, func() { f.Get(b, path) })
				if err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					f.Get(b, path)
				}
				b.ReportMetric(counts.Queries, "queries/op")
				if perftest.FilesSupported {
					b.ReportMetric(counts.Opens, "opens/op")
				}
			})
		}
	}
}

// TestHotHandlersFixture keeps the benchmark fixture working under plain
// `go test`: every hot endpoint answers at the smallest size, and the
// counters see the work it does.
func TestHotHandlersFixture(t *testing.T) {
	f := perffixture.New(t, perffixture.S)
	for _, ep := range hotEndpoints() {
		counts, err := perftest.Measure(f.Files, 1, func() { f.Get(t, ep.path(f)) })
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(ep.name, "insights-") {
			if counts.Queries != 0 {
				t.Errorf("%s: warm poll ran %v SQL statements, want none", ep.name, counts.Queries)
			}
		} else if counts.Queries == 0 {
			t.Errorf("%s: counted no SQL statements", ep.name)
		}
		if perftest.FilesSupported && ep.name == "inbox" && counts.Opens >= float64(perffixture.S.Tickets) {
			t.Errorf("%s: counted %v file opens, want fewer than one per ticket (%d) on a warm cached poll", ep.name, counts.Opens, perffixture.S.Tickets)
		}
	}
}

// TestInsightsPollAvoidsFixtureIO measures both sides of the cache on the
// large benchmark fixture. A cached poll should not reopen any board files.
func TestInsightsPollAvoidsFixtureIO(t *testing.T) {
	for _, ep := range hotEndpoints() {
		if !strings.HasPrefix(ep.name, "insights-") {
			continue
		}
		t.Run(ep.name, func(t *testing.T) {
			// One fixture per endpoint: the parsed-ticket cache is shared by
			// path, so an earlier endpoint's board scan would make this
			// endpoint's cold call look cached.
			f := perffixture.New(t, perffixture.L)
			get := func() { f.Get(t, ep.path(f)) }
			if _, err := f.Files.Drain(); err != nil {
				t.Fatal(err)
			}
			before := perftest.Queries()
			get()
			coldQueries := perftest.Queries() - before
			coldOpens, err := f.Files.Drain()
			if err != nil {
				t.Fatal(err)
			}
			warm, err := perftest.Measure(f.Files, 2, get)
			if err != nil {
				t.Fatal(err)
			}
			if coldQueries == 0 || warm.Queries != 0 {
				t.Errorf("SQL statements per request: cold=%v warm=%v, want none on hit", coldQueries, warm.Queries)
			}
			if perftest.FilesSupported && (float64(coldOpens) < 10 || warm.Opens > float64(coldOpens)/10) {
				t.Errorf("opens/op: cold=%v warm=%v, want at least 10x fewer on hit", float64(coldOpens), warm.Opens)
			}
		})
	}
}

// TestBoardStateQueryCountConstant guards the board state endpoint against
// per-ticket SQL queries: its statement count must not grow with fixture size.
func TestBoardStateQueryCountConstant(t *testing.T) {
	count := func(size perffixture.Size) float64 {
		t.Helper()
		f := perffixture.New(t, size)
		path := fmt.Sprintf("/api/boards/%d/state", f.Boards[0].ID)
		counts, err := perftest.Measure(f.Files, 1, func() { f.Get(t, path) })
		if err != nil {
			t.Fatal(err)
		}
		return counts.Queries
	}
	small := count(perffixture.S)
	large := count(perffixture.L)
	if small != large {
		t.Errorf("board state queries/op grew from %v at size S to %v at size L; want a constant number", small, large)
	}
}
