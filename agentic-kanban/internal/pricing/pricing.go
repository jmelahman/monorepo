// Package pricing estimates what tokens would cost at the providers' public API
// prices. The prices are in prices.toml, with the page and date they came from.
package pricing

import (
	_ "embed"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"
)

//go:embed prices.toml
var pricesTOML []byte

// Rates are dollars per million tokens. A nil cache rate falls back as
// prices.toml describes.
type Rates struct {
	Input          float64  `toml:"input"`
	CacheRead      *float64 `toml:"cache_read"`
	CacheWrite     *float64 `toml:"cache_write"`
	CacheWriteLong *float64 `toml:"cache_write_long"`
	Output         float64  `toml:"output"`
}

type model struct {
	IDs []string `toml:"ids"`
	Rates
	LongOver int64  `toml:"long_over"`
	Long     *Rates `toml:"long"`
	OffPeak  *Rates `toml:"off_peak"`
}

// Provider is one price page and the day it was read.
type Provider struct {
	Name    string `toml:"name" json:"name"`
	Source  string `toml:"source" json:"source"`
	Checked string `toml:"checked" json:"checked"`
	Note    string `toml:"note" json:"-"`

	Models []model `toml:"models" json:"-"`
}

type table struct {
	providers []Provider
	models    map[string]*model
}

func parse(data []byte) (*table, error) {
	var file struct {
		Provider []Provider `toml:"provider"`
	}
	if err := toml.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	t := &table{providers: file.Provider, models: map[string]*model{}}
	for i := range file.Provider {
		for j := range file.Provider[i].Models {
			m := &file.Provider[i].Models[j]
			for _, id := range m.IDs {
				t.models[id] = m
			}
		}
	}
	return t, nil
}

var prices = sync.OnceValue(func() *table {
	t, err := parse(pricesTOML)
	if err != nil {
		panic("pricing: prices.toml: " + err.Error()) // embedded, so a test catches it
	}
	return t
})

// Providers lists the price pages used.
func Providers() []Provider { return prices().providers }

// Checked is the oldest date any of the prices was read, as YYYY-MM-DD.
func Checked() string {
	oldest := ""
	for _, p := range Providers() {
		if oldest == "" || p.Checked < oldest {
			oldest = p.Checked
		}
	}
	return oldest
}

var (
	// Antigravity puts the effort level in the model's name.
	effortSuffix = regexp.MustCompile(`(-tiered)?-(minimal|low|medium|high|xhigh|max)$`)
	dateSuffix   = regexp.MustCompile(`-20\d{6}$`)
)

// Name is a model's own name, however a harness writes it: without the provider
// it was reached through ("opencode-go/glm-5.3"), the variant ("#high"), the
// effort level ("-tiered-high") or the release date ("-20260401"). Turns of one
// model on different harnesses share a name, so they can be compared.
func Name(id string) string {
	id, _, _ = strings.Cut(strings.TrimSpace(id), "#")
	id = strings.ToLower(id[strings.LastIndexByte(id, '/')+1:])
	id = dateSuffix.ReplaceAllString(id, "")
	if m := prices().models[id]; m != nil {
		return m.IDs[0] // before the suffix is cut: qwen3.8-max is a model
	}
	id = effortSuffix.ReplaceAllString(id, "")
	if m := prices().models[id]; m != nil {
		return m.IDs[0]
	}
	return id
}

// Tiers a call can be billed at besides the ordinary prices.
const (
	TierLong    = "long"
	TierOffPeak = "off-peak"
)

// Tier says which of a model's prices a single call is billed at. It depends on
// that call's own prompt size and time, so it must be asked before calls are
// added up.
func Tier(id string, promptTokens int64, at time.Time) string {
	m := prices().models[Name(id)]
	switch {
	case m == nil:
		return ""
	case m.Long != nil && promptTokens > m.LongOver:
		return TierLong
	case m.OffPeak != nil && !deepseekPeak(at):
		return TierOffPeak
	}
	return ""
}

func deepseekPeak(at time.Time) bool {
	at = at.UTC()
	if day := at.Weekday(); day == time.Saturday || day == time.Sunday {
		return false
	}
	h := at.Hour()
	return (h >= 1 && h < 4) || (h >= 6 && h < 10)
}

// Tokens are counts that don't overlap: Input leaves out what was read from or
// written to the cache, and Output includes reasoning.
type Tokens struct {
	Input, CacheRead, CacheWrite, CacheWriteLong, Output int64
}

// Cost is what t would cost in dollars at list prices. ok is false for a model
// with no confirmed price.
func Cost(id, tier string, t Tokens) (usd float64, ok bool) {
	m := prices().models[Name(id)]
	if m == nil {
		return 0, false
	}
	r := m.Rates
	if tier == TierLong && m.Long != nil {
		r = *m.Long
	} else if tier == TierOffPeak && m.OffPeak != nil {
		r = *m.OffPeak
	}
	write := or(r.CacheWrite, r.Input)
	return (float64(t.Input)*r.Input +
		float64(t.CacheRead)*or(r.CacheRead, r.Input) +
		float64(t.CacheWrite)*write +
		float64(t.CacheWriteLong)*or(r.CacheWriteLong, write) +
		float64(t.Output)*r.Output) / 1e6, true
}

func or(v *float64, fallback float64) float64 {
	if v == nil {
		return fallback
	}
	return *v
}
