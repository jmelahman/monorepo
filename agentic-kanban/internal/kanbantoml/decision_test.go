package kanbantoml

import (
	"encoding/json"
	"testing"
)

func TestLoad_DecisionSectionAndUserOverride(t *testing.T) {
	withUserConfig(t, `[decision]
sre_threshold = 0.9
model = "clef-flash"
`)
	repo := writeProject(t, `[decision]
backend = "kev"
endpoint = "http://127.0.0.1:8085/v1/systemone"
account_id = "acct"
model = "clef"
sre_threshold = 0.5
`)
	f := Load(repo)
	if f.Decision == nil {
		t.Fatal("Decision section missing")
	}
	if f.Decision.Backend == nil || *f.Decision.Backend != "kev" {
		t.Errorf("backend = %v; want kev", f.Decision.Backend)
	}
	if f.Decision.Endpoint == nil || *f.Decision.Endpoint != "http://127.0.0.1:8085/v1/systemone" {
		t.Errorf("endpoint = %v", f.Decision.Endpoint)
	}
	if f.Decision.AccountID == nil || *f.Decision.AccountID != "acct" {
		t.Errorf("account_id = %v", f.Decision.AccountID)
	}
	if f.Decision.Model == nil || *f.Decision.Model != "clef-flash" {
		t.Errorf("model = %v; want user override clef-flash", f.Decision.Model)
	}
	if f.Decision.SreThreshold == nil || *f.Decision.SreThreshold != 0.9 {
		t.Errorf("sre_threshold = %v; want user override 0.9", f.Decision.SreThreshold)
	}
}

func TestDecisionConfigAPIKeys(t *testing.T) {
	threshold, err := NormalizeValue("decision.sre_threshold", json.RawMessage("0.75"))
	if err != nil || threshold != 0.75 {
		t.Fatalf("normalize threshold = %v, %v", threshold, err)
	}
	if _, err := NormalizeValue("decision.sre_threshold", json.RawMessage("1.5")); err == nil {
		t.Fatal("threshold > 1 should be rejected")
	}
	if _, err := NormalizeValue("decision.backend", json.RawMessage(`"bogus"`)); err == nil {
		t.Fatal("unknown backend should be rejected")
	}
	if v, err := NormalizeValue("decision.backend", json.RawMessage(`"clef"`)); err != nil || v != "clef" {
		t.Fatalf("normalize backend = %v, %v", v, err)
	}
	if v, err := CoerceCLIValue("decision.sre_threshold", "0.7"); err != nil || v != 0.7 {
		t.Fatalf("coerce threshold = %v, %v", v, err)
	}
	be := "kev"
	th := 0.7
	f := File{Decision: &DecisionSection{Backend: &be, SreThreshold: &th}}
	if v, ok := GetValue(f, "decision.backend"); !ok || v != "kev" {
		t.Errorf("GetValue backend = %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "decision.sre_threshold"); !ok || v != 0.7 {
		t.Errorf("GetValue threshold = %v, %v", v, ok)
	}
	for _, old := range []string{"sre.decision_backend", "sre.decision_threshold"} {
		if _, _, ok := Lookup(old); ok {
			t.Errorf("legacy key %q should be removed", old)
		}
	}
}
