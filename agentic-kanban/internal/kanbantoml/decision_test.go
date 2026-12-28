package kanbantoml

import (
	"encoding/json"
	"testing"
	"time"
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

func TestDecisionCheckinProgressingThreshold(t *testing.T) {
	withUserConfig(t, "[decision]\ncheckin_progressing_threshold = 0.65\n")
	repo := writeProject(t, "[decision]\ncheckin_progressing_threshold = 0.9\n")
	f := Load(repo)
	if got := f.Decision.CheckinProgressing(); got != 0.65 {
		t.Errorf("CheckinProgressing = %v; want user override 0.65", got)
	}
	if v, ok := GetValue(f, "decision.checkin_progressing_threshold"); !ok || v != 0.65 {
		t.Errorf("GetValue = %v, %v", v, ok)
	}

	var unset *DecisionSection
	if got := unset.CheckinProgressing(); got != DefaultCheckinProgressingThreshold {
		t.Errorf("unset = %v; want 0.8", got)
	}
	if got := (&DecisionSection{}).CheckinProgressing(); got != 0.8 {
		t.Errorf("no key = %v; want 0.8", got)
	}
	for _, bad := range []float64{-0.1, 1.5} {
		if got := (&DecisionSection{CheckinProgressingThreshold: &bad}).CheckinProgressing(); got != 0.8 {
			t.Errorf("out-of-range %v = %v; want default 0.8", bad, got)
		}
	}
	zero := 0.0
	if got := (&DecisionSection{CheckinProgressingThreshold: &zero}).CheckinProgressing(); got != 0 {
		t.Errorf("explicit 0 = %v; want 0", got)
	}

	if v, err := NormalizeValue("decision.checkin_progressing_threshold", json.RawMessage("0.75")); err != nil || v != 0.75 {
		t.Fatalf("normalize = %v, %v", v, err)
	}
	if _, err := NormalizeValue("decision.checkin_progressing_threshold", json.RawMessage("1.5")); err == nil {
		t.Fatal("threshold > 1 should be rejected")
	}
	if v, err := CoerceCLIValue("decision.checkin_progressing_threshold", "0.7"); err != nil || v != 0.7 {
		t.Fatalf("coerce = %v, %v", v, err)
	}
}

func TestDecisionCapacityDurations(t *testing.T) {
	withUserConfig(t, "[decision]\ncapacity_alerts_enabled = false\nidle_capacity_cooldown = \"0\"\n")
	repo := writeProject(t, "[decision]\nidle_capacity_cooldown = \"1h\"\nready_stall_after = \"15m\"\n")
	f := Load(repo)
	if f.Decision.CapacityAlerts() {
		t.Fatal("capacity alerts should be disabled")
	}
	if got := f.Decision.IdleCooldown(); got != 0 {
		t.Errorf("IdleCooldown = %v, want disabled", got)
	}
	if got := f.Decision.ReadyStall(); got != 15*time.Minute {
		t.Errorf("ReadyStall = %v, want 15m", got)
	}
	for key, want := range map[string]string{
		"decision.idle_capacity_cooldown": "0",
		"decision.ready_stall_after":      "15m",
	} {
		if got, ok := GetValue(f, key); !ok || got != want {
			t.Errorf("GetValue(%q) = %v, %v; want %q", key, got, ok, want)
		}
		if got, err := CoerceCLIValue(key, want); err != nil || got != want {
			t.Errorf("CoerceCLIValue(%q, %q) = %v, %v", key, want, got, err)
		}
		for _, bad := range []string{`"tomorrow"`, `"-1m"`, `10`} {
			if _, err := NormalizeValue(key, json.RawMessage(bad)); err == nil {
				t.Errorf("NormalizeValue(%q, %s) accepted invalid duration", key, bad)
			}
		}
	}
	var unset *DecisionSection
	if !unset.CapacityAlerts() || unset.IdleCooldown() != 30*time.Minute || unset.ReadyStall() != 10*time.Minute {
		t.Fatal("unexpected capacity warning defaults")
	}
	bad := &DecisionSection{IdleCapacityCooldown: new("soon"), ReadyStallAfter: new("-1m")}
	if bad.IdleCooldown() != unset.IdleCooldown() || bad.ReadyStall() != unset.ReadyStall() {
		t.Fatal("invalid durations did not fall back to defaults")
	}
}

func TestDecisionPermissionThreshold(t *testing.T) {
	const key = "decision.permission_threshold"
	withUserConfig(t, "[decision]\npermission_threshold = 0.0\n")
	f := Load(writeProject(t, "[decision]\npermission_threshold = 0.95\n"))
	if got := f.Decision.PermissionMinProbability(); got != 0 {
		t.Errorf("Permission = %v, want explicit zero override", got)
	}
	if got, ok := GetValue(f, key); !ok || got != 0.0 {
		t.Errorf("GetValue = %v, %v", got, ok)
	}
	if got := (&DecisionSection{PermissionThreshold: new(-1.0)}).PermissionMinProbability(); got != DefaultPermissionThreshold {
		t.Errorf("invalid threshold yielded %v, want default", got)
	}
	if _, err := NormalizeValue(key, json.RawMessage("1.01")); err == nil {
		t.Error("out-of-range threshold accepted")
	}
}

func TestDecisionTimeouts(t *testing.T) {
	var unset *DecisionSection
	if unset.DecisionTimeout() != 30*time.Second ||
		unset.FinishedCallTimeout() != 30*time.Second ||
		unset.ErrorCallTimeout() != 30*time.Second ||
		unset.CheckinCallTimeout() != 30*time.Second ||
		unset.CheckinTotalLimit() != 2*time.Minute {
		t.Fatalf("unset defaults = (%v, %v, %v, %v, %v)",
			unset.DecisionTimeout(), unset.FinishedCallTimeout(), unset.ErrorCallTimeout(),
			unset.CheckinCallTimeout(), unset.CheckinTotalLimit())
	}

	shared := &DecisionSection{Timeout: new("45s"), ErrorTimeout: new("20s"), CheckinTotalTimeout: new("3m")}
	if shared.DecisionTimeout() != 45*time.Second ||
		shared.FinishedCallTimeout() != 45*time.Second ||
		shared.ErrorCallTimeout() != 20*time.Second ||
		shared.CheckinCallTimeout() != 45*time.Second ||
		shared.CheckinTotalLimit() != 3*time.Minute {
		t.Fatalf("shared/override = (%v, %v, %v, %v, %v)",
			shared.DecisionTimeout(), shared.FinishedCallTimeout(), shared.ErrorCallTimeout(),
			shared.CheckinCallTimeout(), shared.CheckinTotalLimit())
	}

	bad := &DecisionSection{Timeout: new("0s"), FinishedTimeout: new("-5s"), CheckinTotalTimeout: new("nope")}
	if bad.DecisionTimeout() != 30*time.Second || bad.FinishedCallTimeout() != 30*time.Second || bad.CheckinTotalLimit() != 2*time.Minute {
		t.Fatalf("invalid values did not fall back: (%v, %v, %v)", bad.DecisionTimeout(), bad.FinishedCallTimeout(), bad.CheckinTotalLimit())
	}

	withUserConfig(t, "[decision]\ntimeout = \"40s\"\nfinished_timeout = \"25s\"\n")
	f := Load(writeProject(t, "[decision]\ntimeout = \"10s\"\nerror_timeout = \"12s\"\n"))
	if f.Decision.DecisionTimeout() != 40*time.Second || f.Decision.FinishedCallTimeout() != 25*time.Second || f.Decision.ErrorCallTimeout() != 12*time.Second {
		t.Fatalf("merged timeouts = (%v, %v, %v)", f.Decision.DecisionTimeout(), f.Decision.FinishedCallTimeout(), f.Decision.ErrorCallTimeout())
	}

	for _, key := range []string{"decision.timeout", "decision.finished_timeout", "decision.error_timeout", "decision.checkin_timeout", "decision.checkin_total_timeout"} {
		if _, err := NormalizeValue(key, json.RawMessage(`"15s"`)); err != nil {
			t.Errorf("NormalizeValue(%s, 15s) = %v", key, err)
		}
		if _, err := NormalizeValue(key, json.RawMessage(`"0s"`)); err == nil {
			t.Errorf("NormalizeValue(%s, 0s) should fail", key)
		}
	}
}
