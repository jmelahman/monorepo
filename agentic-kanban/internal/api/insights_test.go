package api

import (
	"reflect"
	"testing"
	"time"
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

func TestBucketSessionWorkerSecondsClampsToWindow(t *testing.T) {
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
			if got := bucketSessionWorkerSeconds(map[string]int64{}, tc.started, tc.stopped, tc.live, since, now); got != tc.want {
				t.Fatalf("bucketSessionWorkerSeconds = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestBucketSessionWorkerSecondsSplitsAtUtcMidnight(t *testing.T) {
	now := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC)
	since := now.Add(-24 * time.Hour)
	started := time.Date(2026, 12, 16, 22, 0, 0, 0, time.UTC)
	stopped := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC).Unix()
	perDay := map[string]int64{"2026-12-16": 0, "2026-12-17": 0}
	got := bucketSessionWorkerSeconds(perDay, started, &stopped, false, since, now)
	if got != 4*3600 {
		t.Fatalf("total = %d, want %d", got, 4*3600)
	}
	if perDay["2026-12-16"] != 2*3600 || perDay["2026-12-17"] != 2*3600 {
		t.Fatalf("perDay = %v, want 2h on each side of midnight", perDay)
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
