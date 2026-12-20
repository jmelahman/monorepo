package api

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

func TestParseLandedCommits(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{
			name: "bullet list",
			text: "Landed branch onto master (abcdef12):\n- 1111111a feat: one\n- abcdef12 fix: two\n- 1111111a duplicate",
			want: []string{"1111111a", "abcdef12"},
		},
		{
			name: "parenthesized tip",
			text: "Landed branch onto master (ABCDEF123456)",
			want: []string{"abcdef123456"},
		},
		{
			name: "not a landing note",
			text: "Review: read the diff",
			want: []string{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseLandedCommits(tc.text)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseLandedCommits(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestMedianDuration(t *testing.T) {
	h := time.Hour
	cases := []struct {
		name string
		in   []time.Duration
		want time.Duration
	}{
		{"odd unsorted", []time.Duration{5 * h, h, 3 * h}, 3 * h},
		{"even average", []time.Duration{5 * h, 2 * h}, 3*h + 30*time.Minute},
		{"single", []time.Duration{42 * time.Minute}, 42 * time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := medianDuration(tc.in); got != tc.want {
				t.Fatalf("medianDuration(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestSessionWorkerSecondsClampsToWindow(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	since := now.Add(-24 * time.Hour)
	ts := func(d time.Duration) int64 { return now.Add(d).Unix() }
	ptr := func(v int64) *int64 { return &v }

	cases := []struct {
		name    string
		started time.Time
		stopped *int64
		live    bool
		want    int64
	}{
		{"stopped before window", now.Add(-48 * time.Hour), ptr(ts(-30 * time.Hour)), false, 0},
		{"started before window stopped inside", now.Add(-30 * time.Hour), ptr(ts(-4 * time.Hour)), false, 20 * 3600},
		{"span inside window", now.Add(-5 * time.Hour), ptr(ts(-2 * time.Hour)), false, 3 * 3600},
		{"stopped after now", now.Add(-2 * time.Hour), ptr(ts(time.Hour)), false, 2 * 3600},
		{"started after now", now.Add(time.Hour), ptr(ts(2 * time.Hour)), false, 0},
		{"open live started before window", now.Add(-48 * time.Hour), nil, true, 24 * 3600},
		{"open live span inside window", now.Add(-3 * time.Hour), nil, true, 3 * 3600},
		{"open stale started before window", now.Add(-48 * time.Hour), nil, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sessionWorkerSeconds(map[string]int64{}, tc.started, tc.stopped, tc.live, nil, since, now); got != tc.want {
				t.Fatalf("sessionWorkerSeconds = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSessionWorkerSecondsSplitsAtUtcMidnight(t *testing.T) {
	now := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC)
	since := now.Add(-24 * time.Hour)
	started := time.Date(2026, 12, 16, 22, 0, 0, 0, time.UTC)
	stopped := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC).Unix()
	perDay := map[string]int64{"2026-12-16": 0, "2026-12-17": 0}
	got := sessionWorkerSeconds(perDay, started, &stopped, false, nil, since, now)
	if got != 4*3600 {
		t.Fatalf("total = %d, want %d", got, 4*3600)
	}
	if perDay["2026-12-16"] != 2*3600 || perDay["2026-12-17"] != 2*3600 {
		t.Fatalf("perDay = %v, want 2h on each side of midnight", perDay)
	}
}

func TestDoingIntervals(t *testing.T) {
	base := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	got := doingIntervals([]board.Event{
		// Out of order on purpose: history is sorted before use.
		{At: at(30), Kind: board.EventMoved, From: "Doing", To: "Review"},
		{At: at(0), Kind: board.EventCreated, To: "Ready"},
		{At: at(10), Kind: board.EventMoved, From: "Ready", To: "Doing"},
		{At: at(12), Kind: board.EventDispatched, Harness: "claude"},
		{At: at(15), Kind: board.EventMoved, From: "Doing", To: "Doing"},
		{At: at(40), Kind: board.EventMoved, From: "Review", To: "Doing"},
		{At: at(50), Kind: board.EventMoved, From: "Doing", To: "Done"},
		{At: at(60), Kind: board.EventMoved, From: "Done", To: "Doing"},
	})
	want := []workInterval{{at(10), at(30)}, {at(40), at(50)}, {start: at(60)}}
	if !slices.Equal(got, want) {
		t.Fatalf("doingIntervals = %v, want %v", got, want)
	}
	if got := doingIntervals([]board.Event{{At: at(0), Kind: board.EventCreated, To: "Done"}}); got != nil {
		t.Fatalf("doingIntervals without Doing = %v, want nil", got)
	}
}

// A worker session idles for days after its ticket leaves Doing; only the
// Doing time inside the session's span counts. Live data showed 3.4M worker
// seconds in one day from exactly this.
func TestSessionWorkerSecondsCountsOnlyDoingTime(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	since := now.Add(-168 * time.Hour)
	started := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	stopped := now.Add(-30 * time.Minute).Unix() // bulk cleanup ~94h later
	ptr := func(v int64) *int64 { return &v }
	doing := []workInterval{
		{started.Add(-5 * time.Minute), started.Add(40 * time.Minute)}, // moved to Doing just before the session started
		{started.Add(2 * time.Hour), started.Add(2*time.Hour + 20*time.Minute)},
	}
	cases := []struct {
		name    string
		stopped *int64
		live    bool
		doing   []workInterval
		want    int64
	}{
		{"idle lifetime is not work", ptr(stopped), false, doing, (40 + 20) * 60},
		{"no Doing history counts nothing", ptr(stopped), false, []workInterval{}, 0},
		{"open Doing ends at the session stop", ptr(started.Add(time.Hour).Unix()), false, []workInterval{{start: started}}, 3600},
		{"open Doing on a live agent runs to now", nil, true, []workInterval{{start: now.Add(-time.Hour)}}, 3600},
		{"open Doing on a stale row counts nothing", nil, false, []workInterval{{start: now.Add(-time.Hour)}}, 0},
		{"no ticket history falls back to the span", ptr(started.Add(time.Hour).Unix()), false, nil, 3600},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			perDay := map[string]int64{}
			got := sessionWorkerSeconds(perDay, started, tc.stopped, tc.live, tc.doing, since, now)
			if got != tc.want {
				t.Fatalf("sessionWorkerSeconds = %d, want %d", got, tc.want)
			}
			var sum int64
			for _, v := range perDay {
				sum += v
			}
			if sum != got {
				t.Fatalf("perDay sums to %d, want %d", sum, got)
			}
		})
	}
}

func TestHasNoiseLine(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"Boom\nNoise: expected transient", true},
		{"  noise: Case insensitive\n", true},
		{"Noisy boom", false},
		{"", false},
	} {
		if got := hasNoiseLine(tc.text); got != tc.want {
			t.Errorf("hasNoiseLine(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

func TestInsightsCacheExpiresAndDoesNotSlide(t *testing.T) {
	var c insightsCache
	key := insightsKey{hours: 24}
	calls := 0
	get := func() {
		t.Helper()
		got, err := c.get(t.Context(), key, func() ([]byte, error) {
			calls++
			return []byte("report"), nil
		})
		if err != nil || string(got) != "report" {
			t.Fatalf("cached report = %q, %v", got, err)
		}
	}
	get()
	expires := c.entries[key].expires
	get()
	if calls != 1 || !c.entries[key].expires.Equal(expires) {
		t.Fatal("cache hit recomputed the report or extended its TTL")
	}
	c.entries[key].expires = time.Now().Add(-time.Second)
	get()
	if calls != 2 {
		t.Fatal("expired report was not recomputed")
	}
}

func TestInsightsCacheDoesNotStoreInvalidatedLoad(t *testing.T) {
	var c insightsCache
	key := insightsKey{hours: 24}
	if _, err := c.get(t.Context(), key, func() ([]byte, error) {
		c.invalidate()
		return []byte("old"), nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := c.get(t.Context(), key, func() ([]byte, error) { return []byte("new"), nil })
	if err != nil || string(got) != "new" {
		t.Fatalf("cached report after invalidation = %q, %v", got, err)
	}
}
