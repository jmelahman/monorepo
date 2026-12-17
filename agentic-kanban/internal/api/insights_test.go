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
