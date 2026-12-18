package api_test

import (
	"fmt"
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
		if counts.Queries == 0 {
			t.Errorf("%s: counted no SQL statements", ep.name)
		}
		if perftest.FilesSupported && ep.name == "inbox" && counts.Opens < float64(perffixture.S.Tickets) {
			t.Errorf("%s: counted %v file opens, want at least one per ticket (%d)", ep.name, counts.Opens, perffixture.S.Tickets)
		}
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
