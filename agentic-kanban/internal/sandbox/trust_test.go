package sandbox_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestTrustDirKeepsOtherSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".claude.json")
	if err := os.WriteFile(path, []byte(`{"theme":"dark","projects":{"/a":{"x":1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sandbox.TrustDir(dir, "/b"); err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Theme    string                    `json:"theme"`
		Projects map[string]map[string]any `json:"projects"`
	}
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "dark" || cfg.Projects["/a"]["x"] != float64(1) || cfg.Projects["/b"]["hasTrustDialogAccepted"] != true {
		t.Fatalf("config = %s", data)
	}
}

func TestAcceptCodeMode(t *testing.T) {
	dir := t.TempDir()
	if err := sandbox.AcceptCodeMode(dir); err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	data, _ := os.ReadFile(filepath.Join(dir, ".claude.json"))
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["codeModeCaveatsAcceptedV1"] != true || cfg["codeModeAutoModeCaveatAcceptedV1"] != true {
		t.Fatalf("config = %s", data)
	}
}
