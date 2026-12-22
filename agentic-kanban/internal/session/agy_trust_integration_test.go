package session_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/testenv"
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

// Attaching an agy agent interactively (the Start Session button path) also
// pre-trusts the worktree before the agent's PTY starts.
func TestAttachingAgyTrustsItsWorktree(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ctx := t.Context()

	b := &db.Board{Name: "Ops", Slug: "ops", MountPath: dir, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v", err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Trust attach", Slug: "trust-attach", Position: 1}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	row := &db.Session{TicketID: tk.ID, WorktreePath: dir, Status: db.SessionStatusStopped}
	if err := store.UpsertSession(ctx, row); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)
	sess, err := m.Start(ctx, row.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background(), sess.ID) })

	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = m.AttachAgent(r.Context(), sess, w, r, "agy", []string{"bash", "-c", "sleep 30"}, dir)
	}))
	defer srv.Close()
	hdr := http.Header{}
	hdr.Set("Origin", srv.URL)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), hdr)
	if err != nil {
		t.Fatalf("dial AttachAgent: %v", err)
	}
	defer conn.Close()

	data, err := os.ReadFile(sandbox.AgySettingsPath(home))
	if err != nil {
		t.Fatalf("read agy settings: %v", err)
	}
	var cfg struct {
		TrustedWorkspaces []string `json:"trustedWorkspaces"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("decode agy settings: %v", err)
	}
	found := false
	for _, ws := range cfg.TrustedWorkspaces {
		if ws == dir {
			found = true
		}
	}
	if !found {
		t.Fatalf("trustedWorkspaces = %v, want %q", cfg.TrustedWorkspaces, dir)
	}
}
