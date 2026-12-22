package pricing

import (
	"math"
	"net/url"
	"testing"
	"time"
)

func TestPriceFileIsDatedAndSourced(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Providers() {
		if _, err := time.Parse(time.DateOnly, p.Checked); err != nil {
			t.Errorf("%s: checked %q is not a date", p.Name, p.Checked)
		}
		if u, err := url.Parse(p.Source); err != nil || u.Scheme != "https" {
			t.Errorf("%s: source %q is not a page", p.Name, p.Source)
		}
		for _, m := range p.Models {
			for _, id := range m.IDs {
				if seen[id] {
					t.Errorf("%s is listed twice", id)
				}
				seen[id] = true
				if Name(id) != m.IDs[0] {
					t.Errorf("Name(%q) = %q, want %q", id, Name(id), m.IDs[0])
				}
			}
			for _, r := range []*Rates{&m.Rates, m.Long, m.OffPeak} {
				if r != nil && (r.Input <= 0 || r.Output <= r.Input || (r.CacheRead != nil && *r.CacheRead >= r.Input)) {
					t.Errorf("%v: unlikely prices %+v", m.IDs, *r)
				}
			}
			if (m.Long == nil) != (m.LongOver == 0) {
				t.Errorf("%v: long and long_over go together", m.IDs)
			}
		}
	}
}

func TestName(t *testing.T) {
	for in, want := range map[string]string{
		"claude-opus-5-6":                            "claude-opus-5-6",
		"claude-haiku-4-5-20251001":                  "claude-haiku-4-5",
		"claude-opus-5-5-medium":                     "claude-opus-5-5",
		"gemini-4-hydrogen-tiered-xhigh":             "gemini-4-hydrogen",
		"gemini-helium":                              "gemini-4-helium",
		"opencode-go/deepseek-v4.1-flash#high":       "deepseek-v4.1-flash",
		"openrouter/xiaomi/mimo-v2.6-pro":            "mimo-v2.6-pro",
		"opencode-go/qwen3.8-max":                    "qwen3.8-max",
		"openrouter/nvidia/nemotron-3-super-9b:free": "nemotron-3-super-9b:free",
		"": "",
	} {
		if got := Name(in); got != want {
			t.Errorf("Name(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTier(t *testing.T) {
	peak := time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC) // a Monday
	for _, c := range []struct {
		model  string
		prompt int64
		at     time.Time
		want   string
	}{
		{"gpt-6.3-astra", 272000, peak, ""},
		{"gpt-6.3-astra", 272001, peak, TierLong},
		{"opencode-go/grok-4.7", 200000, peak, TierLong},
		{"claude-opus-5-6", 900000, peak, ""},
		{"deepseek-v4.1-flash", 10, peak, ""},
		{"deepseek-v4.1-flash", 10, peak.Add(4 * time.Hour), TierOffPeak},
		{"deepseek-v4.1-flash", 10, peak.Add(-24 * time.Hour), TierOffPeak},
		{"no-such-model", 1 << 40, peak, ""},
	} {
		if got := Tier(c.model, c.prompt, c.at); got != c.want {
			t.Errorf("Tier(%s, %d, %s) = %q, want %q", c.model, c.prompt, c.at, got, c.want)
		}
	}
}

func TestCost(t *testing.T) {
	const m = 1_000_000
	for _, c := range []struct {
		model, tier string
		tok         Tokens
		want        float64
	}{
		{"claude-opus-5-6", "", Tokens{Input: m, CacheRead: 10 * m, CacheWrite: m, CacheWriteLong: m, Output: m}, 4 + 2 + 5 + 8 + 20},
		{"claude-haiku-5-5", TierLong, Tokens{Input: m, Output: m}, 3},
		{"deepseek-v4.1-flash", TierOffPeak, Tokens{Output: m}, 0.60},
		// No price for cache writes: they are billed as input.
		{"glm-5.3", "", Tokens{CacheWrite: m, CacheWriteLong: m}, 2.8},
	} {
		got, ok := Cost(c.model, c.tier, c.tok)
		if !ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("Cost(%s %s) = %v, %v; want %v", c.model, c.tier, got, ok, c.want)
		}
	}
	if got, ok := Cost("opencode-go/kimi-k3", "", Tokens{Input: m}); ok || got != 0 {
		t.Errorf("a model without a price cost %v", got)
	}
}
