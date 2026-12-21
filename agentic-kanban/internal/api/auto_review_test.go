package api

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/harness"
)

func TestParseAutoReviewVerdict(t *testing.T) {
	tests := []struct {
		name        string
		output      string
		wantVerdict string
		wantDetail  string
		wantOK      bool
	}{
		{
			name:        "lgtm alone",
			output:      "LGTM\n",
			wantVerdict: "lgtm",
			wantOK:      true,
		},
		{
			name:        "lgtm with detail on next line",
			output:      "LGTM\nlooks good to me\n",
			wantVerdict: "lgtm",
			wantDetail:  "looks good to me",
			wantOK:      true,
		},
		{
			name:        "lgtm inline",
			output:      "Verdict: LGTM - clean diff",
			wantVerdict: "lgtm",
			wantDetail:  "clean diff",
			wantOK:      true,
		},
		{
			name:        "lgtm with no changes needed is lgtm",
			output:      "LGTM - no changes needed\n",
			wantVerdict: "lgtm",
			wantDetail:  "no changes needed",
			wantOK:      true,
		},
		{
			name:        "lgtm followed by prose saying no changes needed",
			output:      "LGTM\nthere are no changes needed\n",
			wantVerdict: "lgtm",
			wantDetail:  "there are no changes needed",
			wantOK:      true,
		},
		{
			name:        "bold verdict line with markdown",
			output:      "**LGTM** — no changes needed\n",
			wantVerdict: "lgtm",
			wantDetail:  "no changes needed",
			wantOK:      true,
		},
		{
			name:        "verdict label with bold verdict",
			output:      "**Verdict:** LGTM\nclean diff\n",
			wantVerdict: "lgtm",
			wantDetail:  "clean diff",
			wantOK:      true,
		},
		{
			name:        "verdict label changes needed",
			output:      "Verdict: **CHANGES NEEDED**\n- fix foo.go\n",
			wantVerdict: "changes",
			wantDetail:  "Verdict: **CHANGES NEEDED**\n- fix foo.go",
			wantOK:      true,
		},
		{
			name:        "changes needed",
			output:      "CHANGES NEEDED\n- fix foo.go\n- add a test\n",
			wantVerdict: "changes",
			wantDetail:  "CHANGES NEEDED\n- fix foo.go\n- add a test",
			wantOK:      true,
		},
		{
			name:        "changes needed colon detail",
			output:      "CHANGES NEEDED: fix foo.go",
			wantVerdict: "changes",
			wantDetail:  "CHANGES NEEDED: fix foo.go",
			wantOK:      true,
		},
		{
			name:        "last verdict wins over one mentioned in progress",
			output:      "Checking whether this is LGTM or CHANGES NEEDED.\nLGTM\nwas my first guess\nCHANGES NEEDED\n- fix foo.go\n",
			wantVerdict: "changes",
			wantDetail:  "CHANGES NEEDED\n- fix foo.go",
			wantOK:      true,
		},
		{
			name:        "final lgtm after earlier changes needed",
			output:      "CHANGES NEEDED\n- maybe foo.go\n$ go test ./...\nok\nLGTM\nfoo.go was fine\n",
			wantVerdict: "lgtm",
			wantDetail:  "foo.go was fine",
			wantOK:      true,
		},
		{
			name:        "transcript lines dropped from findings",
			output:      "CHANGES NEEDED\n$ git diff\n  $ go vet ./...\n- fix foo.go\n",
			wantVerdict: "changes",
			wantDetail:  "CHANGES NEEDED\n- fix foo.go",
			wantOK:      true,
		},
		{
			name:   "not lgtm is not lgtm",
			output: "not LGTM",
			wantOK: false,
		},
		{
			name:   "no verdict",
			output: "I could not finish reviewing",
			wantOK: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, detail, ok := parseAutoReviewVerdict(tc.output)
			if ok != tc.wantOK || v != tc.wantVerdict {
				t.Fatalf("parse(%q) = %q, %q, %v; want %q, %v", tc.output, v, detail, ok, tc.wantVerdict, tc.wantOK)
			}
			if tc.wantDetail != "" && detail != tc.wantDetail {
				t.Fatalf("detail = %q, want %q", detail, tc.wantDetail)
			}
		})
	}
}

func TestAutoReviewerArgv(t *testing.T) {
	tests := []struct {
		name     string
		reviewer string
		model    string
		want     []string
	}{
		{
			name:     "opencode read-only agent",
			reviewer: "opencode",
			want:     []string{"opencode", "run", "--archived", "--standalone", "--format", "json", "--agent", "auto-review"},
		},
		{
			name:     "opencode configured model",
			reviewer: "opencode",
			model:    "opencode-go/test-model",
			want:     []string{"opencode", "run", "--archived", "--standalone", "--format", "json", "--agent", "auto-review", "--model", "opencode-go/test-model"},
		},
		{
			name:     "claude read-only tools and plan mode",
			reviewer: "claude",
			want:     []string{"claude", "-p", "--output-format", "json", "--permission-mode", "plan", "--tools", "Read,Grep,Glob"},
		},
		{
			name:     "claude configured model",
			reviewer: "claude",
			model:    "sonnet",
			want:     []string{"claude", "-p", "--output-format", "json", "--permission-mode", "plan", "--tools", "Read,Grep,Glob", "--model", "sonnet"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			argv, err := autoReviewerArgv(tc.reviewer, tc.model)
			if err != nil {
				t.Fatal(err)
			}
			if len(argv) != len(tc.want) {
				t.Fatalf("argv = %v, want %v", argv, tc.want)
			}
			for i := range tc.want {
				if argv[i] != tc.want[i] {
					t.Fatalf("argv = %v, want %v", argv, tc.want)
				}
			}
		})
	}
	if _, err := autoReviewerArgv("nope", ""); err == nil {
		t.Fatal("unsupported reviewer should error")
	}
}

func TestAutoReviewerArgvRestrictsHarnesses(t *testing.T) {
	opencode, err := autoReviewerArgv("opencode", "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(opencode, "--agent") || !slices.Contains(opencode, harness.OpencodeReviewerAgent) {
		t.Errorf("opencode reviewer argv %v lacks the read-only agent", opencode)
	}
	claude, err := autoReviewerArgv("claude", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--permission-mode", "plan", "--tools", "Read,Grep,Glob"} {
		if !slices.Contains(claude, flag) {
			t.Errorf("claude reviewer argv %v lacks %q", claude, flag)
		}
	}
	if slices.Contains(claude, "Bash") {
		t.Errorf("claude reviewer argv %v allows Bash", claude)
	}
}

func TestCleanReviewerOutputOpencodeSample(t *testing.T) {
	sample := "\x1b[0m\n> build · deepseek-v4.1-flash\nLGTM"
	got := cleanReviewerOutput(sample)
	if got != "LGTM" {
		t.Fatalf("cleanReviewerOutput = %q, want %q", got, "LGTM")
	}
	verdict, _, ok := parseAutoReviewVerdict(got)
	if !ok || verdict != "lgtm" {
		t.Fatalf("parse(clean sample) = %q, %v; want lgtm", verdict, ok)
	}
}

func TestCleanReviewerOutputStripsANSIAndHeaderFromFindings(t *testing.T) {
	sample := "\x1b[1;32m> build · deepseek-v4.1-flash\x1b[0m\x07\n\x1b[0m\nCHANGES NEEDED\u009b2J\n\x1b[31m- fix foo.go\x1b[0m\u0085\n"
	got := cleanReviewerOutput(sample)
	want := "CHANGES NEEDED\n- fix foo.go"
	if got != want {
		t.Fatalf("cleanReviewerOutput = %q, want %q", got, want)
	}
}

func TestReviewerAnswer(t *testing.T) {
	tests := []struct{ name, stdout, want string }{
		{"plain text", "LGTM\nok\n", "LGTM\nok\n"},
		{"claude json", `{"type":"result","subtype":"success","is_error":false,"result":"CHANGES NEEDED\n- fix foo.go"}`, "CHANGES NEEDED\n- fix foo.go"},
		{
			"opencode json events",
			`{"type":"step_start","part":{"type":"step-start"}}
{"type":"tool_use","part":{"type":"tool","tool":"bash","state":{"input":{"command":"go test"},"output":"LGTM"}}}
{"type":"text","part":{"type":"text","text":"Looked at the diff."}}
{"type":"text","part":{"type":"text","text":"LGTM\nclean"}}
{"type":"step_finish","part":{"type":"step-finish"}}`,
			"Looked at the diff.\nLGTM\nclean",
		},
		{"json without text falls back", `{"type":"error","error":{"message":"boom"}}`, `{"type":"error","error":{"message":"boom"}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := reviewerAnswer(tc.stdout); got != tc.want {
				t.Fatalf("reviewerAnswer = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAutoReviewSendBackText(t *testing.T) {
	short := autoReviewSendBackText(1, "CHANGES NEEDED\n- fix foo.go\n")
	if !strings.HasSuffix(short, "\n\nCHANGES NEEDED\n- fix foo.go") {
		t.Fatalf("short send-back = %q", short)
	}
	long := "CHANGES NEEDED\n" + strings.Repeat("- finding é\n", 1000) + "- LAST FINDING"
	got := autoReviewSendBackText(2, long)
	if len(got) > autoReviewSendBackCap {
		t.Fatalf("send-back is %d bytes, cap %d", len(got), autoReviewSendBackCap)
	}
	if !strings.HasPrefix(got, "Auto-review (round 2) found changes needed.") || !strings.HasSuffix(got, "- LAST FINDING") || !strings.Contains(got, "earlier findings truncated") {
		t.Fatalf("long send-back lost its header or tail: %q", got)
	}
	if !utf8.ValidString(got) {
		t.Fatal("send-back split a rune")
	}
}

func TestAutoReviewTimeoutScalesWithDiff(t *testing.T) {
	base := 10 * time.Minute
	tests := []struct {
		lines int
		want  time.Duration
	}{
		{0, base},
		{autoReviewTimeoutDiffLines, base},
		{2 * autoReviewTimeoutDiffLines, 2 * base},
		{100 * autoReviewTimeoutDiffLines, 3 * base},
	}
	for _, tc := range tests {
		if got := autoReviewTimeout(base, tc.lines); got != tc.want {
			t.Errorf("autoReviewTimeout(%s, %d) = %s, want %s", base, tc.lines, got, tc.want)
		}
	}
	if got := autoReviewTimeout(40*time.Minute, 100*autoReviewTimeoutDiffLines); got != board.MaxAutoReviewTimeout {
		t.Errorf("large base scaled to %s, want cap %s", got, board.MaxAutoReviewTimeout)
	}
	if got := autoReviewTimeout(0, 0); got != board.DefaultAutoReviewTimeout {
		t.Errorf("zero base = %s, want default", got)
	}
}
