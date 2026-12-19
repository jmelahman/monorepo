package director

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

func TestBoardShellHistoryEnvUsesWritableBind(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	ctx := context.Background()

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	b := &db.Board{Name: "Shell History", Slug: "shell-history", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(store, nil)
	d := New(Config{Store: store, Sessions: sessions, StateDir: t.TempDir()})

	sb, _, err := d.boardShellSandbox(ctx, b.ID)
	if err != nil {
		t.Fatalf("boardShellSandbox: %v", err)
	}
	hist := sb.Spec.Env["HISTFILE"]
	if hist == "" {
		t.Fatal("board shell env has no HISTFILE")
	}
	if hist == filepath.Join(home, ".zsh_history") {
		t.Fatalf("HISTFILE = %q; must not point at the read-only ~/.zsh_history", hist)
	}
	dir := filepath.Dir(hist)
	if dir == home {
		t.Fatalf("HISTFILE = %q; must not live directly in $HOME", hist)
	}
	if !slices.Contains(sb.Spec.Binds, dir) {
		t.Fatalf("HISTFILE dir %q is not a sandbox bind (binds: %v)", dir, sb.Spec.Binds)
	}
	rel, err := filepath.Rel(dir, hist)
	if err != nil || rel == ".." || filepath.IsAbs(rel) || rel == "." {
		t.Fatalf("HISTFILE %q is not inside bind %q", hist, dir)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("HISTFILE dir %q: %v", dir, err)
	}
	if err := os.WriteFile(hist, []byte("echo ok\n"), 0o600); err != nil {
		t.Fatalf("write HISTFILE %q: %v", hist, err)
	}
}
