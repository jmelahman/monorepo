package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestClaudeConfigDir(t *testing.T) {
	read := func(t *testing.T, p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	t.Run("seeds_from_home_once", func(t *testing.T) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"v":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		dir, err := ClaudeConfigDir(home)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(home, ".claude"); dir != want {
			t.Fatalf("dir = %q, want %q", dir, want)
		}
		seeded := filepath.Join(dir, ".claude.json")
		if got := read(t, seeded); got != `{"v":1}` {
			t.Fatalf("seeded = %q", got)
		}

		// A session's own writes survive later calls.
		if err := os.WriteFile(seeded, []byte(`{"v":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ClaudeConfigDir(home); err != nil {
			t.Fatal(err)
		}
		if got := read(t, seeded); got != `{"v":2}` {
			t.Fatalf("after second call = %q, want the session's copy", got)
		}
		leftovers, _ := filepath.Glob(filepath.Join(dir, ".claude.json.seed-*"))
		if len(leftovers) != 0 {
			t.Fatalf("temp files left: %v", leftovers)
		}
	})

	t.Run("no_home_config", func(t *testing.T) {
		home := t.TempDir()
		dir, err := ClaudeConfigDir(home)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".claude.json")); !os.IsNotExist(err) {
			t.Fatalf("expected no config file, stat err = %v", err)
		}
	})
}

func TestCodexBindsInDefaultHome(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "home")
	want := filepath.Join(dir, ".codex")
	var found bool
	if slices.Contains(HomeBinds(dir), want) {
		found = true
	}
	if !found {
		t.Errorf("HomeBinds(%q) = %v; missing %q for Codex auth, config and session rollouts", dir, HomeBinds(dir), want)
	}
}
