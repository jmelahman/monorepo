package harness

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCodexContextCommand(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	projectConfig := filepath.Join(root, ".codex")
	if err := os.Mkdir(projectConfig, 0o700); err != nil {
		t.Fatal(err)
	}
	for dir, server := range map[string]string{home: "home-server", projectConfig: "project-server"} {
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[mcp_servers."+server+"]\ncommand = 'true'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := []string{"codex", "resume", "session-id", "keep going"}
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
			got := CodexContextCommand(base, tt.cap, tt.lean, home, root, nil)
			if got[0] != "codex" || !slices.Equal(got[len(got)-3:], base[1:]) {
				t.Fatalf("launch lost its resume arguments: %q", got)
			}
			for _, override := range []string{"model_auto_compact_token_limit=150000", `model_auto_compact_token_limit_scope="total"`} {
				if slices.Contains(got, override) != (tt.cap > 0) {
					t.Errorf("compaction override %q: argv = %q", override, got)
				}
			}
			for _, prefix := range []string{"plugins", "apps", `instructions="`, `"home-server"={enabled=false}`, `"project-server"={enabled=false}`} {
				if strings.Contains(strings.Join(got, " "), prefix) != tt.lean {
					t.Errorf("lean override %q: argv = %q", prefix, got)
				}
			}
		})
	}
}

func TestCodexContextCommandInheritsSessionEnv(t *testing.T) {
	base := []string{"codex", "--sandbox", "danger-full-access", "fix it"}
	got := CodexContextCommand(base, 0, false, t.TempDir(), t.TempDir(), nil)
	found := false
	for i := 0; i+1 < len(got); i++ {
		if got[i] == "-c" && got[i+1] == `shell_environment_policy.inherit="all"` {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("codex argv = %q, want -c %q so shell commands see KANBAN_API_URL/SESSION_ID/BOARD_ID; the CLI otherwise reports no local board without contacting the server", got, `shell_environment_policy.inherit="all"`)
	}
	if got[0] != "codex" || !slices.Equal(got[len(got)-len(base[1:]):], base[1:]) {
		t.Fatalf("launch args changed: %q", got)
	}
}

func TestCodexContextCommandPinsCacheEnvOverrides(t *testing.T) {
	base := []string{"codex", "--sandbox", "danger-full-access", "fix it"}
	overrides := map[string]string{
		"GOPATH":  "/home/user/go",
		"GOCACHE": `/home/user/.cache/"go-build"`,
		"EMPTY":   "",
	}
	got := CodexContextCommand(base, 0, false, t.TempDir(), t.TempDir(), overrides)
	wantFlags := []string{
		`shell_environment_policy.inherit="all"`,
		`shell_environment_policy.set.GOCACHE="/home/user/.cache/\"go-build\""`,
		`shell_environment_policy.set.GOPATH="/home/user/go"`,
	}
	var gotFlags []string
	for i := 0; i+1 < len(got); i++ {
		if got[i] == "-c" {
			gotFlags = append(gotFlags, got[i+1])
		}
	}
	if !slices.Equal(gotFlags, wantFlags) {
		t.Fatalf("codex -c flags = %q, want %q", gotFlags, wantFlags)
	}
	if got[0] != "codex" || !slices.Equal(got[len(got)-len(base[1:]):], base[1:]) {
		t.Fatalf("launch args changed: %q", got)
	}
}
