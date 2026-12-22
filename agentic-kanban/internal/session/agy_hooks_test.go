package session

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/testenv"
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
		"v2": legacyAgyHooksV2,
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
	const wantCurrent = "0208cf2f8be355dc4a999eea132934ae0cee2ef7"
	if got := sum(agyHooks); got != wantCurrent {
		t.Fatalf("agyHooks sha1 = %s, want %s; if you changed agyHooks, add the previous text to legacyAgyHooks and update this hash", got, wantCurrent)
	}
	const wantLegacyV2 = "333a9c53b5ef5237fe21eaae4730f25d38788a72"
	if got := sum(legacyAgyHooksV2); got != wantLegacyV2 {
		t.Fatalf("legacyAgyHooksV2 sha1 = %s, want %s", got, wantLegacyV2)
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
		"legacy-v2": legacyAgyHooksV2,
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

func TestStopHookCommandForwardsStdinJSON(t *testing.T) {
	var claudeParsed struct {
		Hooks struct {
			Stop []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"Stop"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(claudeSettings), &claudeParsed); err != nil {
		t.Fatal(err)
	}
	var agyParsed map[string]struct {
		Stop []struct {
			Command string `json:"command"`
		} `json:"Stop"`
	}
	if err := json.Unmarshal([]byte(agyHooks), &agyParsed); err != nil {
		t.Fatal(err)
	}
	commands := map[string]struct {
		cmd        string
		wantStdout string
	}{
		"claude": {cmd: claudeParsed.Hooks.Stop[0].Hooks[0].Command, wantStdout: ""},
		"agy":    {cmd: agyParsed["kanban-activity"].Stop[0].Command, wantStdout: "{}"},
	}

	type received struct {
		query string
		body  string
	}
	for name, spec := range commands {
		t.Run(name, func(t *testing.T) {
			var got []received
			srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				got = append(got, received{query: r.URL.RawQuery, body: string(b)})
				if string(b) == "bad" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer srv.Close()

			run := func(stdin string) {
				t.Helper()
				got = nil
				cmd := exec.Command("sh", "-c", spec.cmd)
				cmd.Env = append(os.Environ(),
					"KANBAN_API_URL="+srv.URL,
					"KANBAN_SESSION_ID=7",
					"KANBAN_PTY_ID=agent-ABC",
				)
				cmd.Stdin = bytes.NewBufferString(stdin)
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("hook command failed: %v", err)
				}
				if string(out) != spec.wantStdout {
					t.Fatalf("stdout = %q, want %q", out, spec.wantStdout)
				}
			}

			const payload = `{"background_tasks":[{"id":"sh-1"}],"last_assistant_message":"waiting"}`
			run(payload)
			if len(got) != 1 || got[0].query != "state=finished&pty_id=agent-ABC" || got[0].body != payload {
				t.Fatalf("valid JSON forwarded = %+v", got)
			}

			run("")
			if len(got) != 1 || got[0].query != "state=finished&pty_id=agent-ABC" || got[0].body != "" {
				t.Fatalf("empty stdin forwarded = %+v", got)
			}

			run("bad")
			if len(got) != 2 || got[0].body != "bad" || got[1].body != "" || got[1].query != "state=finished&pty_id=agent-ABC" {
				t.Fatalf("400 fallback = %+v", got)
			}
		})
	}
}
