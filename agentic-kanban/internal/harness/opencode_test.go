package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOpencodeHarnessRegistered(t *testing.T) {
	if !IsKnown("opencode") {
		t.Fatal("opencode harness not registered")
	}
	h := Get("opencode")
	if h.Label != "OpenCode" {
		t.Errorf("label = %q, want OpenCode", h.Label)
	}
	// A shared background server would run the worker's tools outside its
	// sandbox. See REGRESSIONS.md: "OpenCode workers must run --standalone".
	if !slices.Contains(h.PTYCommand, "--standalone") || !slices.Contains(h.PTYCommand, "--auto") {
		t.Errorf("PTYCommand = %q, want --standalone and --auto", h.PTYCommand)
	}
	if h.ReadyMarker == "" || !h.WatchPermissionPrompt {
		t.Errorf("ReadyMarker = %q, WatchPermissionPrompt = %v; want both set", h.ReadyMarker, h.WatchPermissionPrompt)
	}
	if h.CommitMsgTemplate != "" {
		t.Errorf("CommitMsgTemplate = %q, want none", h.CommitMsgTemplate)
	}
	got, inArgv := h.CommandWithPrompt(h.PTYCommand, "fix the typo")
	want := []string{"opencode", "--standalone", "--auto", "--prompt", "fix the typo"}
	if !slices.Equal(got, want) || !inArgv {
		t.Errorf("CommandWithPrompt = %q, %v; want %q, true", got, inArgv, want)
	}
}

func TestOpencodeConfig(t *testing.T) {
	var cfg struct {
		Model   string   `json:"model"`
		Plugins []string `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(OpencodeConfig("", "/p")), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Model != OpencodeDefaultModel || !slices.Equal(cfg.Plugins, []string{"/p"}) {
		t.Errorf("default config = %+v", cfg)
	}
	got := OpencodeConfig("opencode-go/other", "")
	if got != `{"model":"opencode-go/other"}` {
		t.Errorf("config without plugin = %s", got)
	}
}

func TestOpencodeReviewerConfigReadOnlyAgent(t *testing.T) {
	raw := OpencodeReviewerConfig("", "/p")
	var cfg struct {
		Model   string   `json:"model"`
		Plugins []string `json:"plugins"`
		Agents  map[string]struct {
			Mode        string `json:"mode"`
			Permissions []struct {
				Action   string `json:"action"`
				Resource string `json:"resource"`
				Effect   string `json:"effect"`
			} `json:"permissions"`
		} `json:"agents"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Model != OpencodeDefaultModel || !slices.Equal(cfg.Plugins, []string{"/p"}) {
		t.Errorf("reviewer config lost base settings: %+v", cfg)
	}
	agent, ok := cfg.Agents[OpencodeReviewerAgent]
	if !ok || agent.Mode != "primary" {
		t.Fatalf("reviewer agent missing or wrong mode: %s", raw)
	}
	want := []struct{ action, resource, effect string }{
		{"*", "*", "deny"},
		{"read", "*", "allow"},
		{"grep", "*", "allow"},
		{"glob", "*", "allow"},
	}
	if len(agent.Permissions) != len(want) {
		t.Fatalf("reviewer permissions = %+v, want %+v", agent.Permissions, want)
	}
	for i, w := range want {
		got := agent.Permissions[i]
		if got.Action != w.action || got.Resource != w.resource || got.Effect != w.effect {
			t.Errorf("permission %d = %+v, want %+v", i, got, w)
		}
	}
}

func TestOpencodeSessionConfig(t *testing.T) {
	const plugin = "/kanban/activity"
	const base = `{"model":"opencode-go/picked","compaction":{"auto":false,"keep":{"tokens":9000}},"plugins":["user-plugin","/kanban/activity"]}`
	for _, tt := range []struct {
		name string
		cap  int
		lean bool
	}{
		{"unset", 0, false},
		{"cap only", 150000, false},
		{"lean only", 0, true},
		{"cap and lean", 150000, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := OpencodeSessionConfig(base, plugin, tt.cap, tt.lean)
			if err != nil {
				t.Fatal(err)
			}
			var cfg struct {
				Model      string
				Plugins    []json.RawMessage
				Policies   []map[string]string
				Compaction struct {
					Auto   bool
					Buffer int
					Keep   struct{ Tokens int }
				}
			}
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				t.Fatal(err)
			}
			if cfg.Model != "opencode-go/picked" || cfg.Compaction.Keep.Tokens != 9000 {
				t.Fatalf("custom model or retention lost in %s", raw)
			}
			if cfg.Compaction.Auto != (tt.cap > 0) || (cfg.Compaction.Buffer > 0) != (tt.cap > 0) {
				t.Errorf("wrong compaction settings in %s", raw)
			}
			if tt.lean {
				if len(cfg.Plugins) != 1 || len(cfg.Policies) != 3 ||
					cfg.Policies[0]["action"] != "mcp.use" || cfg.Policies[0]["effect"] != "deny" ||
					cfg.Policies[1]["action"] != "plugin.use" || cfg.Policies[1]["effect"] != "deny" ||
					cfg.Policies[2]["resource"] != plugin || cfg.Policies[2]["effect"] != "allow" {
					t.Fatalf("wrong lean policy in %s", raw)
				}
			} else if len(cfg.Plugins) != 2 || string(cfg.Plugins[0]) != `"user-plugin"` || len(cfg.Policies) != 0 {
				t.Fatalf("user plugin config altered in %s", raw)
			}
			activity := cfg.Plugins[len(cfg.Plugins)-1]
			if tt.cap == 0 {
				if string(activity) != `"/kanban/activity"` {
					t.Errorf("activity plugin = %s", activity)
				}
				return
			}
			var entry struct {
				Package string
				Options struct{ InputWindow int }
			}
			if err := json.Unmarshal(activity, &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Package != plugin || entry.Options.InputWindow-cfg.Compaction.Buffer != tt.cap {
				t.Errorf("wrong activity plugin window in %s", raw)
			}
		})
	}
}

func TestWriteOpencodePlugin(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plugin")
	if err := WriteOpencodePlugin(dir); err != nil {
		t.Fatal(err)
	}
	index, err := os.ReadFile(filepath.Join(dir, "index.js"))
	if err != nil || !strings.Contains(string(index), "/activity") {
		t.Fatalf("index.js = %q, %v", index, err)
	}
	tui, err := os.ReadFile(filepath.Join(dir, "tui.js"))
	if err != nil || !strings.Contains(string(tui), "experimental?.usage") ||
		!strings.Contains(string(tui), "/opencode-limits") {
		t.Fatalf("tui.js = %q, %v", tui, err)
	}
	var pkg struct {
		Exports map[string]string `json:"exports"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil || json.Unmarshal(data, &pkg) != nil {
		t.Fatalf("package.json = %q, %v", data, err)
	}
	if pkg.Exports["."] != "./index.js" || pkg.Exports["./tui"] != "./tui.js" {
		t.Fatalf("package.json exports = %+v", pkg.Exports)
	}

	// A second write leaves matching files untouched.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "index.js"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := WriteOpencodePlugin(dir); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(dir, "index.js")); !st.ModTime().Equal(old) {
		t.Errorf("index.js rewritten although unchanged")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Errorf("plugin dir holds %d entries, want 3 (no temp files left)", len(entries))
	}
}
