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

func TestOpencodeHarnessRegistered(t *testing.T) {
	if !IsKnown("opencode") {
		t.Fatal("opencode harness not registered")
	}
	h := Get("opencode")
	if h.Label != "OpenCode" {
		t.Errorf("label = %q, want OpenCode", h.Label)
	}
	// A shared background server would run the worker's tools outside its
	// sandbox. See REGRESSIONS.md: "OpenCode workers must run --standalone".
	if !slices.Contains(h.PTYCommand, "--standalone") || !slices.Contains(h.PTYCommand, "--auto") {
		t.Errorf("PTYCommand = %q, want --standalone and --auto", h.PTYCommand)
	}
	if h.ReadyMarker == "" || !h.WatchPermissionPrompt {
		t.Errorf("ReadyMarker = %q, WatchPermissionPrompt = %v; want both set", h.ReadyMarker, h.WatchPermissionPrompt)
	}
	if h.CommitMsgTemplate != "" {
		t.Errorf("CommitMsgTemplate = %q, want none", h.CommitMsgTemplate)
	}
	got, inArgv := h.CommandWithPrompt(h.PTYCommand, "fix the typo")
	want := []string{"opencode", "--standalone", "--auto", "--prompt", "fix the typo"}
	if !slices.Equal(got, want) || !inArgv {
		t.Errorf("CommandWithPrompt = %q, %v; want %q, true", got, inArgv, want)
	}
}

func TestOpencodeConfig(t *testing.T) {
	var cfg struct {
		Model   string   `json:"model"`
		Plugins []string `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(OpencodeConfig("", "/p")), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Model != OpencodeDefaultModel || !slices.Equal(cfg.Plugins, []string{"/p"}) {
		t.Errorf("default config = %+v", cfg)
	}
	got := OpencodeConfig("opencode-go/other", "")
	if got != `{"model":"opencode-go/other"}` {
		t.Errorf("config without plugin = %s", got)
	}
}

func TestWriteOpencodePlugin(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plugin")
	if err := WriteOpencodePlugin(dir); err != nil {
		t.Fatal(err)
	}
	index, err := os.ReadFile(filepath.Join(dir, "index.js"))
	if err != nil || !strings.Contains(string(index), "/activity") {
		t.Fatalf("index.js = %q, %v", index, err)
	}
	var pkg map[string]any
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil || json.Unmarshal(data, &pkg) != nil {
		t.Fatalf("package.json = %q, %v", data, err)
	}

	// A second write leaves matching files untouched.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "index.js"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := WriteOpencodePlugin(dir); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(dir, "index.js")); !st.ModTime().Equal(old) {
		t.Errorf("index.js rewritten although unchanged")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Errorf("plugin dir holds %d entries, want 2 (no temp files left)", len(entries))
	}
}
