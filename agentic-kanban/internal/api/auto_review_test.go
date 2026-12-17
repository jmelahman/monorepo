package api

import "testing"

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
	argv, err := autoReviewerArgv("opencode")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"opencode", "run", "--archived", "--standalone"}
	if len(argv) != len(want) {
		t.Fatalf("argv = %v, want %v", argv, want)
	}
	for i := range want {
		if argv[i] != want[i] {
			t.Fatalf("argv = %v, want %v", argv, want)
		}
	}
	if _, err := autoReviewerArgv("nope"); err == nil {
		t.Fatal("unsupported reviewer should error")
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
	sample := "\x1b[1;32m> build · deepseek-v4.1-flash\x1b[0m\n\x1b[0m\nCHANGES NEEDED\n\x1b[31m- fix foo.go\x1b[0m\n"
	got := cleanReviewerOutput(sample)
	want := "CHANGES NEEDED\n- fix foo.go"
	if got != want {
		t.Fatalf("cleanReviewerOutput = %q, want %q", got, want)
	}
}
