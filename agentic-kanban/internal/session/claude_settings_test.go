package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteClaudeSettings_CreatesFile(t *testing.T) {
	dir := t.TempDir()
	if err := writeClaudeSettings(dir); err != nil {
		t.Fatalf("writeClaudeSettings: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, ".claude", "settings.local.json"))
	if err != nil {
		t.Fatalf("read written settings: %v", err)
	}
	if string(got) != claudeSettings {
		t.Errorf("written file does not match template")
	}
}

func TestWriteClaudeSettings_PreservesExistingFile(t *testing.T) {
	dir := t.TempDir()
	settingsDir := filepath.Join(dir, ".claude")
	if err := os.MkdirAll(settingsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	existing := `{"hooks": {"UserPromptSubmit": [{"hooks": [{"type": "command", "command": "/usr/local/bin/my-hook"}]}]}}`
	path := filepath.Join(settingsDir, "settings.local.json")
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	if err := writeClaudeSettings(dir); err != nil {
		t.Fatalf("writeClaudeSettings: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != existing {
		t.Errorf("existing file was modified: got %q want %q", string(got), existing)
	}
}

// A worktree created by an earlier kanban holds an older generated file.
// It isn't hand-authored, so it must pick up the new hooks.
func TestWriteClaudeSettings_UpgradesLegacyGeneratedFile(t *testing.T) {
	for name, legacy := range map[string]string{
		"v1": legacyClaudeSettingsV1,
		"v2": legacyClaudeSettingsV2,
		"v3": legacyClaudeSettingsV3,
		"v4": legacyClaudeSettingsV4,
		"v5": legacyClaudeSettingsV5,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			settingsDir := filepath.Join(dir, ".claude")
			if err := os.MkdirAll(settingsDir, 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			path := filepath.Join(settingsDir, "settings.local.json")
			if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
				t.Fatalf("seed file: %v", err)
			}
			if err := writeClaudeSettings(dir); err != nil {
				t.Fatalf("writeClaudeSettings: %v", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if string(got) != claudeSettings {
				t.Errorf("legacy %s generated file was not upgraded", name)
			}
		})
	}
}

func TestClaudeSettingsAreValidJSON(t *testing.T) {
	for name, raw := range map[string]string{
		"current":   claudeSettings,
		"legacy-v1": legacyClaudeSettingsV1,
		"legacy-v2": legacyClaudeSettingsV2,
		"legacy-v3": legacyClaudeSettingsV3,
		"legacy-v4": legacyClaudeSettingsV4,
		"legacy-v5": legacyClaudeSettingsV5,
	} {
		var v struct {
			Hooks map[string]json.RawMessage `json:"hooks"`
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("%s settings: %v", name, err)
		}
		_, hasPost := v.Hooks["PostToolUse"]
		if hasPost != (name != "legacy-v1") {
			t.Errorf("%s settings: PostToolUse present = %v", name, hasPost)
		}
	}
}

func TestWriteClaudeSettings_RejectsSymlinks(t *testing.T) {
	t.Run("symlinked .claude directory", func(t *testing.T) {
		worktree := t.TempDir()
		target := t.TempDir()
		if err := os.Symlink(target, filepath.Join(worktree, ".claude")); err != nil {
			t.Fatal(err)
		}
		if err := writeClaudeSettings(worktree); err == nil {
			t.Fatal("writeClaudeSettings accepted a symlinked .claude directory")
		}
		if _, err := os.Stat(filepath.Join(target, "settings.local.json")); !os.IsNotExist(err) {
			t.Fatalf("target settings.local.json was touched (err = %v)", err)
		}
	})

	t.Run("symlinked settings file", func(t *testing.T) {
		worktree := t.TempDir()
		if err := os.Mkdir(filepath.Join(worktree, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "settings.local.json")
		const existing = "do not touch"
		if err := os.WriteFile(target, []byte(existing), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(worktree, ".claude", "settings.local.json")); err != nil {
			t.Fatal(err)
		}
		if err := writeClaudeSettings(worktree); err == nil {
			t.Fatal("writeClaudeSettings accepted a symlinked settings.local.json")
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != existing {
			t.Fatalf("target changed: got %q, want %q", got, existing)
		}
	})
}

func TestWriteClaudeSettings_RejectsSymlinkedProjectDir(t *testing.T) {
	worktree := t.TempDir()
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(worktree, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := writeClaudeSettings(worktree, "sub"); err == nil {
		t.Fatal("writeClaudeSettings accepted a symlinked project_dir")
	}
	if _, err := os.Stat(filepath.Join(target, ".claude", "settings.local.json")); !os.IsNotExist(err) {
		t.Fatalf("target settings.local.json was touched (err = %v)", err)
	}
}
