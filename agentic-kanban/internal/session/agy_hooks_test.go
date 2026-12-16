package session

import (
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

func TestAgyHooksAreValidJSON(t *testing.T) {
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
	if err := json.Unmarshal([]byte(agyHooks), &parsed); err != nil {
		t.Fatalf("unmarshal agyHooks: %v", err)
	}
	h, ok := parsed["kanban-activity"]
	if !ok {
		t.Fatalf("missing kanban-activity hook in %v", parsed)
	}
	if len(h.PreInvocation) == 0 || len(h.Stop) == 0 || len(h.PreToolUse) == 0 || len(h.PostToolUse) == 0 {
		t.Errorf("expected PreInvocation, PreToolUse, PostToolUse, and Stop hooks; got %+v", h)
	}
}
