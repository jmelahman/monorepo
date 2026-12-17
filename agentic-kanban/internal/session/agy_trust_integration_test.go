package session_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// Starting an agy agent in a worktree pre-trusts that worktree in agy's
// settings, keeping the user's other settings and trusted folders.
func TestStartingAgyTrustsItsWorktree(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	settingsPath := sandbox.AgySettingsPath(home)
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"model":"x","trustedWorkspaces":["/already"]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)

	const id = -4344
	sb := &sandbox.Sandbox{ID: "agy-trust-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := m.StartStandalone(id, sb, "agy", []string{"bash", "-c", "sleep 30"}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { m.StopAgent(t.Context(), id) })

	data, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Model             string   `json:"model"`
		TrustedWorkspaces []string `json:"trustedWorkspaces"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "x" {
		t.Errorf("model setting lost: %s", data)
	}
	want := []string{"/already", dir}
	if len(cfg.TrustedWorkspaces) != len(want) || cfg.TrustedWorkspaces[0] != want[0] || cfg.TrustedWorkspaces[1] != want[1] {
		t.Fatalf("trustedWorkspaces = %v, want %v", cfg.TrustedWorkspaces, want)
	}
}
