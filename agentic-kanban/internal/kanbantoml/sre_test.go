package kanbantoml

import (
	"encoding/json"
	"testing"
)

func TestLoad_SreSectionAndUserOverride(t *testing.T) {
	withUserConfig(t, `[sre]
decision_threshold = 0.9
decision_model = "clef-flash"
`)
	repo := writeProject(t, `[sre]
decision_backend = "kev"
decision_endpoint = "http://127.0.0.1:8085/v1/systemone"
decision_account_id = "acct"
decision_model = "clef"
decision_threshold = 0.5
`)
	f := Load(repo)
	if f.Sre == nil {
		t.Fatal("Sre section missing")
	}
	if f.Sre.DecisionBackend == nil || *f.Sre.DecisionBackend != "kev" {
		t.Errorf("decision_backend = %v; want kev", f.Sre.DecisionBackend)
	}
	if f.Sre.DecisionEndpoint == nil || *f.Sre.DecisionEndpoint != "http://127.0.0.1:8085/v1/systemone" {
		t.Errorf("decision_endpoint = %v", f.Sre.DecisionEndpoint)
	}
	if f.Sre.DecisionAccountID == nil || *f.Sre.DecisionAccountID != "acct" {
		t.Errorf("decision_account_id = %v", f.Sre.DecisionAccountID)
	}
	if f.Sre.DecisionModel == nil || *f.Sre.DecisionModel != "clef-flash" {
		t.Errorf("decision_model = %v; want user override clef-flash", f.Sre.DecisionModel)
	}
	if f.Sre.DecisionThreshold == nil || *f.Sre.DecisionThreshold != 0.9 {
		t.Errorf("decision_threshold = %v; want user override 0.9", f.Sre.DecisionThreshold)
	}
}

func TestSreConfigAPIKeys(t *testing.T) {
	threshold, err := NormalizeValue("sre.decision_threshold", json.RawMessage("0.75"))
	if err != nil || threshold != 0.75 {
		t.Fatalf("normalize threshold = %v, %v", threshold, err)
	}
	if _, err := NormalizeValue("sre.decision_threshold", json.RawMessage("1.5")); err == nil {
		t.Fatal("threshold > 1 should be rejected")
	}
	if _, err := NormalizeValue("sre.decision_backend", json.RawMessage(`"bogus"`)); err == nil {
		t.Fatal("unknown backend should be rejected")
	}
	if v, err := NormalizeValue("sre.decision_backend", json.RawMessage(`"clef"`)); err != nil || v != "clef" {
		t.Fatalf("normalize backend = %v, %v", v, err)
	}
	if v, err := CoerceCLIValue("sre.decision_threshold", "0.7"); err != nil || v != 0.7 {
		t.Fatalf("coerce threshold = %v, %v", v, err)
	}
	be := "kev"
	th := 0.7
	f := File{Sre: &SreSection{DecisionBackend: &be, DecisionThreshold: &th}}
	if v, ok := GetValue(f, "sre.decision_backend"); !ok || v != "kev" {
		t.Errorf("GetValue backend = %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "sre.decision_threshold"); !ok || v != 0.7 {
		t.Errorf("GetValue threshold = %v, %v", v, ok)
	}
}
