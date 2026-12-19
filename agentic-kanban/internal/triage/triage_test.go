package triage

import (
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/systemone"
)

func TestExtractReviewDepth(t *testing.T) {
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
			name:   "empty answer",
			answer: systemone.Answer{},
		},
		{
			name:   "wrong type",
			answer: systemone.Answer{Type: systemone.KindNoul, Choice: "full read", Probabilities: map[string]float64{"full read": 0.9}},
		},
		{
			name: "unknown choice",
			answer: systemone.Answer{
				Type:          systemone.KindChoice,
				Choice:        "nonsense",
				Probabilities: map[string]float64{"nonsense": 1},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			short, p, ok := ExtractReviewDepth(systemone.Result{"review_depth": tc.answer})
			if ok != tc.wantOK || short != tc.want || (ok && p != tc.wantP) {
				t.Fatalf("ExtractReviewDepth = %q, %v, %v; want %q, %v, %v", short, p, ok, tc.want, tc.wantP, tc.wantOK)
			}
		})
	}
}

func TestExtractAttentionUrgency(t *testing.T) {
	tests := []struct {
		name   string
		answer systemone.Answer
		want   float64
		wantOK bool
	}{
		{
			name: "valid noul",
			answer: systemone.Answer{
				Type:          systemone.KindNoul,
				Noul:          0.35,
				Probabilities: map[string]float64{"true": 0.35, "false": 0.65},
			},
			want: 0.35, wantOK: true,
		},
		{
			name:   "explicit zero",
			answer: systemone.Answer{Type: systemone.KindNoul, Probabilities: map[string]float64{"true": 0, "false": 1}},
			want:   0, wantOK: true,
		},
		{
			name:   "empty answer",
			answer: systemone.Answer{},
		},
		{
			name:   "wrong type",
			answer: systemone.Answer{Type: systemone.KindChoice, Noul: 0.5, Probabilities: map[string]float64{"true": 0.5}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, ok := ExtractAttentionUrgency(systemone.Result{"attention_urgency": tc.answer})
			if ok != tc.wantOK || (ok && p != tc.want) {
				t.Fatalf("ExtractAttentionUrgency = %v, %v; want %v, %v", p, ok, tc.want, tc.wantOK)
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

func TestSecurityRelevantPathFixture(t *testing.T) {
	for path, want := range map[string]bool{
		".env.example":                    true,
		"docs/guide/secret-handbook.md":   true,
		"internal/auth/token_marker.go":   true,
		"internal/crypto/key_marker.go":   true,
		"internal/password/reset.go":      true,
		"internal/permission/check.go":    true,
		"internal/secret/config.go":       true,
		"internal/session/sandbox.go":     true,
		"migrations/001_secret_table.sql": true,
		"README.md":                       false,
		"internal/private/notes.go":       false,
		"web/src/app.tsx":                 false,
	} {
		if got := isSecurityRelevantPath(path); got != want {
			t.Errorf("isSecurityRelevantPath(%q) = %v, want %v", path, got, want)
		}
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
