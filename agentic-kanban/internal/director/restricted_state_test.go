package director

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

func writeCodexRollout(t *testing.T, path, id, cwd, msg string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"cwd\":%q}}\n{\"type\":\"event_msg\",\"payload\":{\"type\":\"agent_message\",\"message\":%q}}\n", id, cwd, msg)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestRestrictedProfileIgnoresSavedHostCodexState simulates switching an
// existing board to profile = "restricted": the persisted Codex rollout path
// still points at host ~/.codex, and director Log/transcript must not read it
// until the path is resolved under the role's dedicated state home.
// TestAttachShellRejectsRestrictedBindOverlappingHome covers the board shell
// path: when the board checkout is $HOME, the restricted profile's state home
// would be overwritten by the later bind, so the shell must be refused before
// any websocket upgrade.
func TestAttachShellRejectsRestrictedBindOverlappingHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	if err := os.MkdirAll(filepath.Join(home, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".kanban.toml"), []byte("[sandbox]\nprofile = \"restricted\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	b := &db.Board{Name: "Shell Home", Slug: "shell-home", RepoPath: home, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(store, nil)
	sessions.SetSandboxStateDir(t.TempDir())
	d := New(Config{Store: store, Sessions: sessions, StateDir: t.TempDir()})

	rec := httptest.NewRecorder()
	err = d.AttachShell(ctx, b.ID, rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/ws/boards/%d/shell", b.ID), nil))
	if err == nil {
		t.Fatal("AttachShell accepted a restricted bind equal to $HOME")
	}
	if !strings.Contains(err.Error(), "$HOME") {
		t.Fatalf("AttachShell error %q does not explain the $HOME overlap", err)
	}
}

func TestRestrictedProfileIgnoresSavedHostCodexState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	hostCodex := filepath.Join(t.TempDir(), "host-codex")
	t.Setenv("CODEX_HOME", hostCodex)
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	ctx := context.Background()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte("[sandbox]\nprofile = \"restricted\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	b := &db.Board{Name: "Restricted", Slug: "restricted", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(store, nil)
	sessions.SetSandboxStateDir(t.TempDir())
	d := New(Config{Store: store, Sessions: sessions, StateDir: t.TempDir()})

	const codexID = "old-codex-session"
	hostPath := filepath.Join(hostCodex, "sessions", "2026", "12", "18", "rollout-host.jsonl")
	writeCodexRollout(t, hostPath, codexID, repo, "host secret")
	if err := d.save(b.ID, State{Agent: "codex", CodexSessionID: codexID, codexPath: hostPath}); err != nil {
		t.Fatal(err)
	}
	turns, err := d.Log(b.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 0 {
		t.Fatalf("Log read saved host Codex state after switching to restricted: %+v", turns)
	}
	if got := d.transcript(b.ID, d.load(b.ID)); got != "" {
		t.Fatalf("transcript = %q; want empty for saved host path", got)
	}

	state := sessions.StandaloneSandboxState(ctx, b, repo, fmt.Sprintf("director-%d", b.ID))
	if state.Home == "" {
		t.Fatal("restricted director state home is empty")
	}
	restrictedPath := filepath.Join(state.Home, ".codex", "sessions", "2026", "12", "18", "rollout-restricted.jsonl")
	writeCodexRollout(t, restrictedPath, codexID, repo, "restricted message")
	if err := d.save(b.ID, State{Agent: "codex", CodexSessionID: codexID, codexPath: restrictedPath}); err != nil {
		t.Fatal(err)
	}
	turns, err = d.Log(b.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || turns[0].Text != "restricted message" {
		t.Fatalf("Log restricted turns = %+v; want restricted message", turns)
	}
	if got := d.transcript(b.ID, d.load(b.ID)); got != restrictedPath {
		t.Fatalf("transcript = %q; want %q", got, restrictedPath)
	}
}
