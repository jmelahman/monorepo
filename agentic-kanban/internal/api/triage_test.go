package api

import (
	"math"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/systemone"
)

func TestExtractReviewDepthValidatesAnswer(t *testing.T) {
	tests := []struct {
		name   string
		answer systemone.Answer
		want   string
		wantP  float64
		wantOK bool
	}{
		{
			name: "choice probability",
			answer: systemone.Answer{
				Type:   systemone.KindChoice,
				Choice: "full read",
				Probabilities: map[string]float64{
					"skim the diff": 0.05, "full read": 0.91, "full read plus rerun checks": 0.04,
				},
			},
			want: "full", wantP: 0.91, wantOK: true,
		},
		{
			name: "missing choice picks highest positive option",
			answer: systemone.Answer{
				Type: systemone.KindChoice,
				Probabilities: map[string]float64{
					"skim the diff": 0.1, "full read": 0.2, "full read plus rerun checks": 0.7,
				},
			},
			want: "full+checks", wantP: 0.7, wantOK: true,
		},
		{
			name: "confidence fallback",
			answer: systemone.Answer{
				Type:       systemone.KindChoice,
				Choice:     "skim the diff",
				Confidence: 0.8,
			},
			want: "skim", wantP: 0.8, wantOK: true,
		},
		{
			name:   "empty answer",
			answer: systemone.Answer{},
		},
		{
			name:   "wrong type",
			answer: systemone.Answer{Type: systemone.KindNoul, Choice: "full read", Probabilities: map[string]float64{"full read": 0.9}},
		},
		{
			name: "all zero probabilities",
			answer: systemone.Answer{
				Type:   systemone.KindChoice,
				Choice: "full read",
				Probabilities: map[string]float64{
					"skim the diff": 0, "full read": 0, "full read plus rerun checks": 0,
				},
			},
		},
		{
			name: "unknown choice and no probabilities",
			answer: systemone.Answer{
				Type:       systemone.KindChoice,
				Choice:     "nonsense",
				Confidence: 0.8,
			},
		},
		{
			name: "zero confidence fallback",
			answer: systemone.Answer{
				Type:       systemone.KindChoice,
				Choice:     "full read",
				Confidence: 0,
			},
		},
		{
			name: "nan probability",
			answer: systemone.Answer{
				Type:          systemone.KindChoice,
				Choice:        "full read",
				Probabilities: map[string]float64{"full read": math.NaN()},
			},
		},
		{
			name: "out of range probability",
			answer: systemone.Answer{
				Type:          systemone.KindChoice,
				Choice:        "full read",
				Probabilities: map[string]float64{"full read": 1.2},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			short, p, ok := extractReviewDepth(systemone.Result{"review_depth": tc.answer})
			if ok != tc.wantOK || short != tc.want || (ok && p != tc.wantP) {
				t.Fatalf("extractReviewDepth = %q, %v, %v; want %q, %v, %v", short, p, ok, tc.want, tc.wantP, tc.wantOK)
			}
		})
	}
}

func TestExtractAttentionUrgencyValidatesAnswer(t *testing.T) {
	tests := []struct {
		name   string
		answer systemone.Answer
		want   float64
		wantOK bool
	}{
		{
			name: "probabilities",
			answer: systemone.Answer{
				Type:          systemone.KindNoul,
				Noul:          0.35,
				Probabilities: map[string]float64{"true": 0.35, "false": 0.65},
			},
			want: 0.35, wantOK: true,
		},
		{
			name:   "noul field without probabilities",
			answer: systemone.Answer{Type: systemone.KindNoul, Noul: 0.72},
			want:   0.72, wantOK: true,
		},
		{
			name: "explicit zero probability",
			answer: systemone.Answer{
				Type:          systemone.KindNoul,
				Probabilities: map[string]float64{"true": 0, "false": 1},
			},
			want: 0, wantOK: true,
		},
		{
			name:   "empty answer",
			answer: systemone.Answer{},
		},
		{
			name:   "missing noul value",
			answer: systemone.Answer{Type: systemone.KindNoul},
		},
		{
			name:   "wrong type",
			answer: systemone.Answer{Type: systemone.KindChoice, Noul: 0.5, Probabilities: map[string]float64{"true": 0.5}},
		},
		{
			name:   "nan",
			answer: systemone.Answer{Type: systemone.KindNoul, Probabilities: map[string]float64{"true": math.NaN()}},
		},
		{
			name:   "out of range",
			answer: systemone.Answer{Type: systemone.KindNoul, Noul: 1.5},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, ok := extractAttentionUrgency(systemone.Result{"attention_urgency": tc.answer})
			if ok != tc.wantOK || (ok && p != tc.want) {
				t.Fatalf("extractAttentionUrgency = %v, %v; want %v, %v", p, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestParseNumstatZHandlesRenames(t *testing.T) {
	out := strings.Join([]string{
		"2\t1\tinternal/foo.go",
		"0\t0\t",
		"docs/guide/auth.md",
		"docs/manual/auth.md",
		"3\t0\tdocs/new.md",
	}, "\x00") + "\x00"
	entries := parseNumstatZ(out)
	if len(entries) != 3 {
		t.Fatalf("entries = %+v, want 3", entries)
	}
	if entries[0].newPath != "internal/foo.go" || entries[0].insertions != 2 || entries[0].deletions != 1 {
		t.Errorf("normal entry = %+v", entries[0])
	}
	if entries[1].oldPath != "docs/guide/auth.md" || entries[1].newPath != "docs/manual/auth.md" {
		t.Errorf("rename entry = %+v", entries[1])
	}
	if entries[2].newPath != "docs/new.md" || entries[2].insertions != 3 {
		t.Errorf("second normal entry = %+v", entries[2])
	}
}

func TestFailedCheckSignal(t *testing.T) {
	for report, want := range map[string]string{
		"go test ./... passed, 0 failed":      "no",
		"go test ./... failed":                "yes",
		"go test -race ./internal/api failed": "yes",
		"go test ./... completed, 0 failed":   "unknown",
		"go test ./... passed, lint failed":   "yes",
	} {
		if got := failedCheckSignal(report); got != want {
			t.Errorf("%q: failed-checks=%s, want %s", report, got, want)
		}
	}
}
