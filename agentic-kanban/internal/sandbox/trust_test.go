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

func TestTrustAgyDirAddsWorktreeAndKeepsSettings(t *testing.T) {
	home := t.TempDir()
	path := sandbox.AgySettingsPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	seed := `{"allowNonWorkspaceAccess":true,"trustedWorkspaces":["/already"]}`
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sandbox.TrustAgyDir(home, "/worktree/ticket"); err != nil {
		t.Fatal(err)
	}
	// Trusting the same folder again is a no-op.
	if err := sandbox.TrustAgyDir(home, "/worktree/ticket"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		AllowNonWorkspaceAccess bool     `json:"allowNonWorkspaceAccess"`
		TrustedWorkspaces       []string `json:"trustedWorkspaces"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.AllowNonWorkspaceAccess {
		t.Errorf("allowNonWorkspaceAccess lost: %s", data)
	}
	want := []string{"/already", "/worktree/ticket"}
	if len(cfg.TrustedWorkspaces) != len(want) || cfg.TrustedWorkspaces[0] != want[0] || cfg.TrustedWorkspaces[1] != want[1] {
		t.Fatalf("trustedWorkspaces = %v, want %v", cfg.TrustedWorkspaces, want)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("settings mode = %o, want 600", fi.Mode().Perm())
	}
}

func TestTrustAgyDirCreatesMissingSettings(t *testing.T) {
	home := t.TempDir()
	if err := sandbox.TrustAgyDir(home, "/worktree/new"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(sandbox.AgySettingsPath(home))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		TrustedWorkspaces []string `json:"trustedWorkspaces"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.TrustedWorkspaces) != 1 || cfg.TrustedWorkspaces[0] != "/worktree/new" {
		t.Fatalf("trustedWorkspaces = %v, want [/worktree/new]", cfg.TrustedWorkspaces)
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
