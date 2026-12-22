package session

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestKanbanHookFiles(t *testing.T) {
	t.Run("matches files written by kanban", func(t *testing.T) {
		dir := t.TempDir()
		if err := writeClaudeSettings(dir); err != nil {
			t.Fatalf("writeClaudeSettings: %v", err)
		}
		if err := writeAgyHooks(dir); err != nil {
			t.Fatalf("writeAgyHooks: %v", err)
		}
		got := KanbanHookFiles(dir, "")
		want := []string{".claude/settings.local.json", ".agents/hooks.json"}
		if !slices.Equal(got, want) {
			t.Fatalf("KanbanHookFiles = %v, want %v", got, want)
		}
	})

	t.Run("matches legacy claude settings", func(t *testing.T) {
		for i, legacy := range legacyClaudeSettings {
			dir := t.TempDir()
			p := filepath.Join(dir, ".claude", "settings.local.json")
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(legacy), 0o644); err != nil {
				t.Fatal(err)
			}
			got := KanbanHookFiles(dir, "")
			want := []string{".claude/settings.local.json"}
			if !slices.Equal(got, want) {
				t.Fatalf("legacy %d: KanbanHookFiles = %v, want %v", i, got, want)
			}
		}
	})

	t.Run("matches legacy agy hooks", func(t *testing.T) {
		for i, legacy := range legacyAgyHooks {
			dir := t.TempDir()
			p := filepath.Join(dir, ".agents", "hooks.json")
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(legacy), 0o644); err != nil {
				t.Fatal(err)
			}
			got := KanbanHookFiles(dir, "")
			want := []string{".agents/hooks.json"}
			if !slices.Equal(got, want) {
				t.Fatalf("legacy %d: KanbanHookFiles = %v, want %v", i, got, want)
			}
		}
	})

	t.Run("omits modified legacy agy hooks", func(t *testing.T) {
		for i, legacy := range legacyAgyHooks {
			dir := t.TempDir()
			p := filepath.Join(dir, ".agents", "hooks.json")
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(legacy+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := KanbanHookFiles(dir, ""); len(got) != 0 {
				t.Fatalf("modified legacy %d: KanbanHookFiles = %v, want empty", i, got)
			}
		}
	})

	t.Run("omits user-authored or modified files", func(t *testing.T) {
		dir := t.TempDir()
		if err := writeClaudeSettings(dir); err != nil {
			t.Fatalf("writeClaudeSettings: %v", err)
		}
		if err := writeAgyHooks(dir); err != nil {
			t.Fatalf("writeAgyHooks: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.local.json"), []byte(`{"hooks":{}}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".agents", "hooks.json"), []byte(agyHooks+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := KanbanHookFiles(dir, ""); len(got) != 0 {
			t.Fatalf("KanbanHookFiles = %v, want empty", got)
		}
	})

	t.Run("respects projectDir", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "services", "api")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeClaudeSettings(dir, "services/api"); err != nil {
			t.Fatalf("writeClaudeSettings: %v", err)
		}
		if err := writeAgyHooks(dir, "services/api"); err != nil {
			t.Fatalf("writeAgyHooks: %v", err)
		}
		got := KanbanHookFiles(dir, "services/api")
		want := []string{"services/api/.claude/settings.local.json", "services/api/.agents/hooks.json"}
		if !slices.Equal(got, want) {
			t.Fatalf("KanbanHookFiles = %v, want %v", got, want)
		}
		if gotRoot := KanbanHookFiles(dir, ""); len(gotRoot) != 0 {
			t.Fatalf("KanbanHookFiles(root) = %v, want empty", gotRoot)
		}
	})

	t.Run("rejects symlinks", func(t *testing.T) {
		target := t.TempDir()
		if err := writeClaudeSettings(target); err != nil {
			t.Fatalf("writeClaudeSettings: %v", err)
		}
		dir := t.TempDir()
		if err := os.Symlink(filepath.Join(target, ".claude"), filepath.Join(dir, ".claude")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, ".agents"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeAgyHooks(target); err != nil {
			t.Fatalf("writeAgyHooks: %v", err)
		}
		if err := os.Symlink(filepath.Join(target, ".agents", "hooks.json"), filepath.Join(dir, ".agents", "hooks.json")); err != nil {
			t.Fatal(err)
		}
		if got := KanbanHookFiles(dir, ""); len(got) != 0 {
			t.Fatalf("KanbanHookFiles = %v, want empty", got)
		}
	})
}
