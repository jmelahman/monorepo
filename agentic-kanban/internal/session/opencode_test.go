package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

func TestOpencodeConfigWritesPluginUnderHome(t *testing.T) {
	home := t.TempDir()
	model := "opencode-go/picked"
	var cfg struct {
		Model   string   `json:"model"`
		Plugins []string `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(opencodeConfig(home, &kanbantoml.HarnessSection{OpencodeModel: &model})), &cfg); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".cache", "kanban", "opencode-plugin")
	if cfg.Model != model || len(cfg.Plugins) != 1 || cfg.Plugins[0] != want {
		t.Fatalf("config = %+v; want model %q and plugin %q", cfg, model, want)
	}
	if _, err := os.Stat(filepath.Join(want, "index.js")); err != nil {
		t.Fatalf("plugin not written: %v", err)
	}

	if err := json.Unmarshal([]byte(opencodeConfig(home, nil)), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Model != harness.OpencodeDefaultModel {
		t.Errorf("model without config = %q; want the default", cfg.Model)
	}
}
