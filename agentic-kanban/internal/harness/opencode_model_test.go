package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOpencodeModelHelpers(t *testing.T) {
	for _, tc := range []struct {
		in       string
		provider string
		model    string
		variant  string
		ok       bool
	}{
		{"opencode-go/deepseek-v4.1-flash", "opencode-go", "deepseek-v4.1-flash", "", true},
		{"opencode-go/glm-5.3#high", "opencode-go", "glm-5.3", "high", true},
		{"stub/a/b#low", "stub", "a/b", "low", true},
		{"", "", "", "", false},
		{"no-slash", "", "", "", false},
		{"/model", "", "", "", false},
		{"provider/", "", "", "", false},
		{"provider/model#", "", "", "", false},
		{"-flag/model", "", "", "", false},
		{"provider/has space", "", "", "", false},
	} {
		p, m, v, ok := OpencodeModelParts(tc.in)
		if p != tc.provider || m != tc.model || v != tc.variant || ok != tc.ok {
			t.Errorf("OpencodeModelParts(%q) = (%q, %q, %q, %v), want (%q, %q, %q, %v)",
				tc.in, p, m, v, ok, tc.provider, tc.model, tc.variant, tc.ok)
		}
		if err := ValidateOpencodeModel(tc.in); (err == nil) != tc.ok {
			t.Errorf("ValidateOpencodeModel(%q) err = %v, want ok=%v", tc.in, err, tc.ok)
		}
	}

	if got := OpencodeBaseModel("opencode-go/glm-5.3#high"); got != "opencode-go/glm-5.3" {
		t.Errorf("OpencodeBaseModel = %q, want opencode-go/glm-5.3", got)
	}
	if got := OpencodeBaseModel("opencode-go/deepseek-v4.1-flash"); got != "opencode-go/deepseek-v4.1-flash" {
		t.Errorf("OpencodeBaseModel plain = %q", got)
	}
}

func TestWriteOpencodeModelState(t *testing.T) {
	dir := t.TempDir()
	if err := WriteOpencodeModelState(dir, "opencode-go/deepseek-v4.1-flash"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "opencode", "model.json")
	var doc struct {
		Recent []struct {
			ProviderID string `json:"providerID"`
			ModelID    string `json:"modelID"`
			Variant    string `json:"variant"`
		} `json:"recent"`
		Favorite []any             `json:"favorite"`
		Variant  map[string]string `json:"variant"`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Recent) != 1 || doc.Recent[0].ProviderID != "opencode-go" || doc.Recent[0].ModelID != "deepseek-v4.1-flash" || doc.Recent[0].Variant != "" {
		t.Fatalf("model.json recent = %+v", doc.Recent)
	}
	if len(doc.Favorite) != 0 || len(doc.Variant) != 0 {
		t.Fatalf("model.json unexpected favorite/variant = %+v", doc)
	}

	// Unchanged write leaves mtime untouched.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := WriteOpencodeModelState(dir, "opencode-go/deepseek-v4.1-flash"); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(path); !st.ModTime().Equal(old) {
		t.Errorf("model.json rewritten although unchanged")
	}

	// Variant model updates variant map and recent entry.
	if err := WriteOpencodeModelState(dir, "opencode-go/glm-5.3#high"); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc = struct {
		Recent []struct {
			ProviderID string `json:"providerID"`
			ModelID    string `json:"modelID"`
			Variant    string `json:"variant"`
		} `json:"recent"`
		Favorite []any             `json:"favorite"`
		Variant  map[string]string `json:"variant"`
	}{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Recent) != 1 || doc.Recent[0].ModelID != "glm-5.3" || doc.Recent[0].Variant != "high" {
		t.Fatalf("variant model.json recent = %+v", doc.Recent)
	}
	if doc.Variant["opencode-go/glm-5.3"] != "high" {
		t.Fatalf("variant map = %+v", doc.Variant)
	}

	// Invalid model returns an error without overwriting the file.
	if err := WriteOpencodeModelState(dir, "missing-provider"); err == nil {
		t.Error("expected error for invalid model")
	}
}

func TestOpencodeSessionConfigWithModel(t *testing.T) {
	const plugin = "/kanban/activity"
	const base = `{"model":"opencode-go/default-model"}`
	raw, err := OpencodeSessionConfigWithModel(base, plugin, "opencode-go/override#low", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := OpencodeConfigModel(raw); got != "opencode-go/override#low" {
		t.Fatalf("model = %q, want opencode-go/override#low", got)
	}
	var cfg struct {
		Plugins []struct {
			Package string `json:"package"`
			Options struct {
				ExpectedModel string `json:"expectedModel"`
			} `json:"options"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Plugins) != 1 || cfg.Plugins[0].Package != plugin || cfg.Plugins[0].Options.ExpectedModel != "opencode-go/override" {
		t.Fatalf("plugins = %+v, want expectedModel opencode-go/override", cfg.Plugins)
	}

	// Harness supports model overrides in config without a --model CLI flag,
	// and does not pass --prompt (so SendAgent waits for readiness).
	h := Get("opencode")
	if !h.SupportsModel() || h.ModelFlag != "" {
		t.Errorf("opencode SupportsModel=%v ModelFlag=%q; want true and empty", h.SupportsModel(), h.ModelFlag)
	}
	if got, inArgv := h.CommandWithPrompt(h.PTYCommand, "fix it"); inArgv || slices.Contains(got, "--prompt") {
		t.Errorf("opencode CommandWithPrompt = %q, %v; want typed prompt (no --prompt)", got, inArgv)
	}
	if index, err := os.ReadFile("opencode_plugin.js"); err != nil ||
		!strings.Contains(string(index), "/opencode-model") ||
		!strings.Contains(string(index), "KANBAN_PTY_ID") ||
		!strings.Contains(string(index), "pty_id") {
		t.Errorf("opencode_plugin.js missing /opencode-model or pty_id reporting: %v", err)
	}
	if tui, err := os.ReadFile("opencode_plugin_tui.js"); err != nil ||
		!strings.Contains(string(tui), "/opencode-model") ||
		!strings.Contains(string(tui), "KANBAN_PTY_ID") ||
		!strings.Contains(string(tui), "pty_id") {
		t.Errorf("opencode_plugin_tui.js missing /opencode-model or pty_id reporting: %v", err)
	}
}
