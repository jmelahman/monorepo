package errreport

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/systemone"
)

func TestPrivateContentDefaultsToLocalHandling(t *testing.T) {
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	cfg := ResolveConfig("")
	if cfg.DecisionBackend != "" {
		t.Fatalf("default decision backend = %q; want empty (no outbound)", cfg.DecisionBackend)
	}
	asker, err := systemone.FromConfig(cfg.DecisionBackend, cfg.DecisionEndpoint, cfg.DecisionAccountID, cfg.DecisionModel)
	if err != nil || asker != nil {
		t.Fatalf("default decision model = (%v, %v); want (nil, nil) local/no outbound", asker, err)
	}
}

func TestResolveConfigDecisionThreshold(t *testing.T) {
	write := func(t *testing.T, body string) Config {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("KANBAN_CONFIG", path)
		return ResolveConfig("")
	}

	if got := write(t, "[decision]\nbackend = \"kev\"\n").DecisionThreshold; got != DefaultDecisionThreshold {
		t.Errorf("default threshold = %v; want %v", got, DefaultDecisionThreshold)
	}
	zero := write(t, "[decision]\nsre_threshold = 0.0\n")
	if zero.DecisionThreshold != 0 || !zero.DecisionThresholdSet {
		t.Errorf("explicit zero = %v (set=%v); want 0, true", zero.DecisionThreshold, zero.DecisionThresholdSet)
	}
	if got := effectiveDecisionThreshold(zero.DecisionThreshold, zero.DecisionThresholdSet); got != 0 {
		t.Errorf("New effective threshold for explicit zero = %v; want 0", got)
	}
	if got := write(t, "[decision]\nsre_threshold = 1.5\n").DecisionThreshold; got != DefaultDecisionThreshold {
		t.Errorf("out-of-range threshold = %v; want default %v", got, DefaultDecisionThreshold)
	}
}

func TestNewDecisionThresholdValidation(t *testing.T) {
	cases := []struct {
		name  string
		value float64
		set   bool
		want  float64
	}{
		{"unset zero defaults", 0, false, DefaultDecisionThreshold},
		{"explicit zero kept", 0, true, 0},
		{"valid", 0.4, false, 0.4},
		{"too high", 2, true, DefaultDecisionThreshold},
		{"negative", -0.1, true, DefaultDecisionThreshold},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := New(nil, Config{Enabled: true, DecisionThreshold: tc.value, DecisionThresholdSet: tc.set})
			if r.cfg.DecisionThreshold != tc.want {
				t.Errorf("threshold = %v; want %v", r.cfg.DecisionThreshold, tc.want)
			}
		})
	}
}

func TestResolveConfigDecisionSection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := `[decision]
backend = "kev"
endpoint = "http://127.0.0.1:8085/v1/systemone"
account_id = "acct"
model = "clef-flash"
sre_threshold = 0.6
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_CONFIG", path)
	cfg := ResolveConfig("")
	if cfg.DecisionBackend != "kev" || cfg.DecisionEndpoint != "http://127.0.0.1:8085/v1/systemone" ||
		cfg.DecisionAccountID != "acct" || cfg.DecisionModel != "clef-flash" ||
		cfg.DecisionThreshold != 0.6 || !cfg.DecisionThresholdSet {
		t.Fatalf("ResolveConfig decision = %+v", cfg)
	}
}
