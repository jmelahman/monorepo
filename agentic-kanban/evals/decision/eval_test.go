package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/systemonetest"
)

type scriptedDecision map[string]systemone.Asker

func (d scriptedDecision) Ask(ctx context.Context, state string, qs []systemone.Question) (systemone.Result, error) {
	return d[state].Ask(ctx, state, qs)
}

func TestDecisionReportOffline(t *testing.T) {
	cases, err := loadFixtures(bytes.NewReader(defaultFixtures))
	if err != nil {
		t.Fatal(err)
	}
	sreScores := []float64{.95, .8, .7, .6, .55, .8, .65, .5, .2, .1}
	finishedScores := []float64{.96, .82, .7, .48, .6, .75, .52, .4, .2, .1}
	// Independent scripted responses deliberately include model mistakes.
	depthChoices := []string{
		"full read plus rerun checks", "full read", "full read",
		"skim the diff", "full read plus rerun checks", "skim the diff",
		"full read", "full read", "skim the diff", "full read plus rerun checks",
	}
	if len(cases) != len(sreScores)+len(finishedScores) {
		t.Fatal("update scripted responses when changing the bundled fixtures")
	}
	asker := make(scriptedDecision, len(cases))
	var sr, ft int
	for _, c := range cases {
		switch c.Site {
		case systemone.SiteErrorPreTriage:
			asker[c.State] = &systemonetest.Decision{WakeProbability: sreScores[sr]}
			sr++
		case systemone.SiteFinishedTriage:
			asker[c.State] = &systemonetest.TriageDecision{
				Choice: depthChoices[ft], ChoiceProbability: .8, Urgency: finishedScores[ft],
			}
			ft++
		}
	}
	sre, finished := evaluate(t.Context(), asker, cases)
	for _, a := range asker {
		switch a := a.(type) {
		case *systemonetest.Decision:
			calls := a.Calls()
			if len(calls) != 1 || len(calls[0].Questions) != 1 || calls[0].Questions[0].ID != "triage" {
				t.Fatalf("expected one triage question: %+v", calls)
			}
		case *systemonetest.TriageDecision:
			calls := a.Calls()
			if len(calls) != 1 || len(calls[0].Questions) != 2 ||
				calls[0].Questions[0].ID != "review_depth" || calls[0].Questions[1].ID != "attention_urgency" {
				t.Fatalf("expected both finished triage questions in one request: %+v", calls)
			}
		}
	}

	var out strings.Builder
	writeReport(&out, []float64{.5, .7, .9}, sre, finished)
	assertReport(t, out.String(),
		"SRE error pre-triage (positive = wake): n=10 (positive=5 negative=5), scored=10, unscored=0",
		"off (always wake) 10 5 5 0 0 50.0% 100.0%",
		"0.5 (fail open) 10 5 3 2 0 62.5% 100.0%",
		"0.7 (fail open) 10 3 1 4 2 75.0% 60.0%",
		"0.9 (fail open) 10 1 0 5 4 100.0% 20.0%",
		"Finished-work urgency (positive = attend now; thresholds for analysis only): n=10 (positive=5 negative=5), scored=10, unscored=0",
		"0.5 (scored only) 10 4 2 3 1 66.7% 80.0%",
		"0.7 (scored only) 10 3 1 4 2 75.0% 60.0%",
		"0.9 (scored only) 10 1 0 5 4 100.0% 20.0%",
		"Finished-work review depth (scored only, n=10): exact accuracy 70.0%",
		"skim 2 1 0", "full 0 2 0", "full+checks 1 1 3",
		"Decision request latency (all attempts, n=10): p50=",
	)
	t.Logf("Scripted responses; not kev model evidence:\n%s", out.String())
}

func assertReport(t *testing.T, report string, wants ...string) {
	t.Helper()
	compact := strings.Join(strings.Fields(report), " ")
	for _, want := range wants {
		if !strings.Contains(compact, want) {
			t.Errorf("missing %q in report:\n%s", want, report)
		}
	}
}

func TestLoadFixturesRejectsInvalidInput(t *testing.T) {
	for _, input := range []string{
		`[]`,
		`[] []`,
		`[{"id":"a","site":"error_pretriage","state":"message","positive":null}]`,
		`[{"id":"a","site":"error_pretriage","state":"message","positive":false,"typo":1}]`,
		`[{"id":"a","site":"error_pretriage","state":"message","positive":false},{"id":"a","site":"finished_triage","state":"summary","positive":false,"depth":"skim"}]`,
		`[{"id":"a","site":"finished_triage","state":"summary","positive":false}]`,
	} {
		if _, err := loadFixtures(strings.NewReader(input)); err == nil {
			t.Errorf("accepted invalid fixtures %s", input)
		}
	}
}

func TestParseThresholds(t *testing.T) {
	for _, input := range []string{"", "0.7,", "0.7,.7", "-.1", "1.01", "NaN", "+Inf"} {
		if _, err := parseThresholds(input); err == nil {
			t.Errorf("accepted invalid thresholds %q", input)
		}
	}
}
