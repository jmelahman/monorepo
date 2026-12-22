package session

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAgyHooks_CreatesFile(t *testing.T) {
	dir := t.TempDir()
	if err := writeAgyHooks(dir); err != nil {
		t.Fatalf("writeAgyHooks: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, ".agents", "hooks.json"))
	if err != nil {
		t.Fatalf("read written hooks: %v", err)
	}
	if string(got) != agyHooks {
		t.Errorf("written file does not match template")
	}
}

func TestWriteAgyHooks_PreservesExistingFile(t *testing.T) {
	dir := t.TempDir()
	agentsDir := filepath.Join(dir, ".agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	existing := `{"custom": {"Stop": [{"type": "command", "command": "printf '{}'"}]}}`
	path := filepath.Join(agentsDir, "hooks.json")
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	if err := writeAgyHooks(dir); err != nil {
		t.Fatalf("writeAgyHooks: %v", err)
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
// It isn't hand-authored, so it must pick up the new hooks (including pty_id).
func TestWriteAgyHooks_UpgradesLegacyGeneratedFile(t *testing.T) {
	for name, legacy := range map[string]string{
		"v1": legacyAgyHooksV1,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			agentsDir := filepath.Join(dir, ".agents")
			if err := os.MkdirAll(agentsDir, 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			path := filepath.Join(agentsDir, "hooks.json")
			if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
				t.Fatalf("seed file: %v", err)
			}
			if err := writeAgyHooks(dir); err != nil {
				t.Fatalf("writeAgyHooks: %v", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if string(got) != agyHooks {
				t.Errorf("legacy %s generated file was not upgraded", name)
			}
		})

		t.Run(name+"-modified", func(t *testing.T) {
			dir := t.TempDir()
			agentsDir := filepath.Join(dir, ".agents")
			if err := os.MkdirAll(agentsDir, 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			modified := legacy + "\n"
			path := filepath.Join(agentsDir, "hooks.json")
			if err := os.WriteFile(path, []byte(modified), 0o644); err != nil {
				t.Fatalf("seed file: %v", err)
			}
			if err := writeAgyHooks(dir); err != nil {
				t.Fatalf("writeAgyHooks: %v", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if string(got) != modified {
				t.Errorf("modified legacy %s file was overwritten", name)
			}
		})
	}
}

func TestAgyHooksTemplateHashes(t *testing.T) {
	sum := func(s string) string {
		h := sha1.Sum([]byte(s))
		return hex.EncodeToString(h[:])
	}
	const wantCurrent = "333a9c53b5ef5237fe21eaae4730f25d38788a72"
	if got := sum(agyHooks); got != wantCurrent {
		t.Fatalf("agyHooks sha1 = %s, want %s; if you changed agyHooks, add the previous text to legacyAgyHooks and update this hash", got, wantCurrent)
	}
	const wantLegacyV1 = "510bdee0f6e5a0e4d6970ee41bfdc86fc9fd497c"
	if got := sum(legacyAgyHooksV1); got != wantLegacyV1 {
		t.Fatalf("legacyAgyHooksV1 sha1 = %s, want %s", got, wantLegacyV1)
	}
}

func TestAgyHooksAreValidJSON(t *testing.T) {
	for name, raw := range map[string]string{
		"current":   agyHooks,
		"legacy-v1": legacyAgyHooksV1,
	} {
		var parsed map[string]struct {
			PreInvocation []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"PreInvocation"`
			PreToolUse []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Type    string `json:"type"`
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
			PostToolUse []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Type    string `json:"type"`
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PostToolUse"`
			Stop []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"Stop"`
		}
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("%s: unmarshal agyHooks: %v", name, err)
		}
		h, ok := parsed["kanban-activity"]
		if !ok {
			t.Fatalf("%s: missing kanban-activity hook in %v", name, parsed)
		}
		if len(h.PreInvocation) == 0 || len(h.Stop) == 0 || len(h.PreToolUse) == 0 || len(h.PostToolUse) == 0 {
			t.Errorf("%s: expected PreInvocation, PreToolUse, PostToolUse, and Stop hooks; got %+v", name, h)
		}
	}
}

func TestWriteAgyHooks_RejectsSymlinks(t *testing.T) {
	t.Run("symlinked .agents directory", func(t *testing.T) {
		worktree := t.TempDir()
		target := t.TempDir()
		if err := os.Symlink(target, filepath.Join(worktree, ".agents")); err != nil {
			t.Fatal(err)
		}
		if err := writeAgyHooks(worktree); err == nil {
			t.Fatal("writeAgyHooks accepted a symlinked .agents directory")
		}
		if _, err := os.Stat(filepath.Join(target, "hooks.json")); !os.IsNotExist(err) {
			t.Fatalf("target hooks.json was touched (err = %v)", err)
		}
	})

	t.Run("symlinked hooks file", func(t *testing.T) {
		worktree := t.TempDir()
		if err := os.Mkdir(filepath.Join(worktree, ".agents"), 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "hooks.json")
		const existing = "do not touch"
		if err := os.WriteFile(target, []byte(existing), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(worktree, ".agents", "hooks.json")); err != nil {
			t.Fatal(err)
		}
		if err := writeAgyHooks(worktree); err == nil {
			t.Fatal("writeAgyHooks accepted a symlinked hooks.json")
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

func TestWriteAgyHooks_RejectsSymlinkedProjectDir(t *testing.T) {
	worktree := t.TempDir()
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(worktree, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := writeAgyHooks(worktree, "sub"); err == nil {
		t.Fatal("writeAgyHooks accepted a symlinked project_dir")
	}
	if _, err := os.Stat(filepath.Join(target, ".agents", "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("target hooks.json was touched (err = %v)", err)
	}
}
