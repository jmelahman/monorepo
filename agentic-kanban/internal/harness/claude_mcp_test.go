package harness

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeJSONFile(t *testing.T, path string, v any) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return data
}

func settingsFlagValue(t *testing.T, cmd []string) (string, bool) {
	t.Helper()
	for i := 1; i < len(cmd); i++ {
		if cmd[i] == "--settings" && i+1 < len(cmd) {
			return cmd[i+1], true
		}
	}
	return "", false
}

func assertDisabledServers(t *testing.T, cmd []string, want []string) {
	t.Helper()
	raw, ok := settingsFlagValue(t, cmd)
	if len(want) == 0 {
		if ok {
			t.Fatalf("unexpected --settings %s in cmd %q", raw, cmd)
		}
		return
	}
	if !ok {
		t.Fatalf("missing --settings in cmd %q; want disabled %q", cmd, want)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("invalid --settings JSON %q: %v", raw, err)
	}
	if _, hasEnableAll := got["enableAllProjectMcpServers"]; hasEnableAll {
		t.Fatalf("--settings must not set enableAllProjectMcpServers: %s", raw)
	}
	listRaw, err := json.Marshal(got["disabledMcpjsonServers"])
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	if err := json.Unmarshal(listRaw, &list); err != nil {
		t.Fatalf("disabledMcpjsonServers not string slice in %s: %v", raw, err)
	}
	if !slices.Equal(list, want) {
		t.Fatalf("disabledMcpjsonServers = %q, want %q", list, want)
	}
}

func TestClaudeMCPCommand_UnapprovedApprovedAndMissing(t *testing.T) {
	base := []string{"claude", "--model", "sonnet", "fix it"}

	t.Run("no mcp.json leaves command unchanged", func(t *testing.T) {
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		work := t.TempDir()
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		got := ClaudeMCPCommand(base, work, work, "", env, false)
		if !slices.Equal(got, base) {
			t.Fatalf("cmd = %q, want unchanged %q", got, base)
		}
	})

	t.Run("unapproved server is disabled without modifying files", func(t *testing.T) {
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		work := t.TempDir()
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		mcpPath := filepath.Join(work, ".mcp.json")
		mcpBefore := writeJSONFile(t, mcpPath, map[string]any{
			"mcpServers": map[string]any{
				"playwright":  map[string]any{"command": "npx"},
				"comfy-cloud": map[string]any{"command": "npx"},
			},
		})
		cfgPath := filepath.Join(cfgDir, ".claude.json")
		cfgBefore := writeJSONFile(t, cfgPath, map[string]any{"theme": "dark", "projects": map[string]any{}})
		settingsPath := filepath.Join(cfgDir, "settings.json")
		settingsBefore := writeJSONFile(t, settingsPath, map[string]any{"model": "sonnet"})

		got := ClaudeMCPCommand(base, work, work, "", env, false)
		assertDisabledServers(t, got, []string{"comfy-cloud", "playwright"})

		for path, want := range map[string][]byte{
			mcpPath:      mcpBefore,
			cfgPath:      cfgBefore,
			settingsPath: settingsBefore,
		} {
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(want) {
				t.Errorf("%s was modified: got %s, want %s", path, after, want)
			}
		}
	})

	t.Run("approved server in project settings or claude.json stays usable", func(t *testing.T) {
		cases := []struct {
			name  string
			setup func(t *testing.T, cfgDir, work, repo string)
		}{
			{
				name: "user settings enabledMcpjsonServers",
				setup: func(t *testing.T, cfgDir, _, _ string) {
					writeJSONFile(t, filepath.Join(cfgDir, "settings.json"), map[string]any{
						"enabledMcpjsonServers": []string{"playwright"},
					})
				},
			},
			{
				name: "user settings enableAllProjectMcpServers",
				setup: func(t *testing.T, cfgDir, _, _ string) {
					writeJSONFile(t, filepath.Join(cfgDir, "settings.json"), map[string]any{
						"enableAllProjectMcpServers": true,
					})
				},
			},
			{
				name: "worktree settings.json enabledMcpjsonServers",
				setup: func(t *testing.T, _, work, _ string) {
					writeJSONFile(t, filepath.Join(work, ".claude", "settings.json"), map[string]any{
						"enabledMcpjsonServers": []string{"playwright"},
					})
				},
			},
			{
				name: "worktree settings.local.json enabledMcpjsonServers",
				setup: func(t *testing.T, _, work, _ string) {
					writeJSONFile(t, filepath.Join(work, ".claude", "settings.local.json"), map[string]any{
						"enabledMcpjsonServers": []string{"playwright"},
					})
				},
			},
			{
				name: "main repo settings.local.json enabledMcpjsonServers",
				setup: func(t *testing.T, _, _, repo string) {
					writeJSONFile(t, filepath.Join(repo, ".claude", "settings.local.json"), map[string]any{
						"enabledMcpjsonServers": []string{"playwright"},
					})
				},
			},
			{
				name: "claude.json projects[repo].enabledMcpjsonServers",
				setup: func(t *testing.T, cfgDir, _, repo string) {
					writeJSONFile(t, filepath.Join(cfgDir, ".claude.json"), map[string]any{
						"projects": map[string]any{
							repo: map[string]any{"enabledMcpjsonServers": []string{"playwright"}},
						},
					})
				},
			},
			{
				name: "claude.json projects[repo].enableAllProjectMcpServers",
				setup: func(t *testing.T, cfgDir, _, repo string) {
					writeJSONFile(t, filepath.Join(cfgDir, ".claude.json"), map[string]any{
						"projects": map[string]any{
							repo: map[string]any{"enableAllProjectMcpServers": true},
						},
					})
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				home := t.TempDir()
				cfgDir := filepath.Join(home, ".claude")
				repo := filepath.Join(t.TempDir(), "repo")
				work := filepath.Join(t.TempDir(), "wt")
				if err := os.MkdirAll(repo, 0o755); err != nil {
					t.Fatal(err)
				}
				writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
					"mcpServers": map[string]any{"playwright": map[string]any{"command": "npx"}},
				})
				tc.setup(t, cfgDir, work, repo)
				t.Setenv("HOME", home)
				env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

				got := ClaudeMCPCommand(base, work, repo, "", env, false)
				assertDisabledServers(t, got, nil)
			})
		}
	})

	t.Run("mixed approved and unapproved disables only unapproved", func(t *testing.T) {
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		repo := filepath.Join(t.TempDir(), "repo")
		work := filepath.Join(t.TempDir(), "wt")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{
				"approved":   map[string]any{"command": "true"},
				"unapproved": map[string]any{"command": "true"},
			},
		})
		writeJSONFile(t, filepath.Join(cfgDir, ".claude.json"), map[string]any{
			"projects": map[string]any{
				repo: map[string]any{"enabledMcpjsonServers": []string{"approved"}},
			},
		})
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		got := ClaudeMCPCommand(base, work, repo, "", env, false)
		assertDisabledServers(t, got, []string{"unapproved"})
	})
}

func TestClaudeMCPCommand_WorktreeAndAncestorRules(t *testing.T) {
	t.Run("ancestor .mcp.json above .git is discovered", func(t *testing.T) {
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		outer := t.TempDir()
		repo := filepath.Join(outer, "repo")
		sub := filepath.Join(repo, "sub")
		if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFile(t, filepath.Join(outer, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{"outer-srv": map[string]any{"command": "true"}},
		})
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		got := ClaudeMCPCommand([]string{"claude"}, sub, repo, "", env, false)
		assertDisabledServers(t, got, []string{"outer-srv"})
	})

	t.Run("projects[worktree] does not suppress prompt when repo differs", func(t *testing.T) {
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		repo := filepath.Join(t.TempDir(), "repo")
		work := filepath.Join(t.TempDir(), "wt")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{"srv": map[string]any{"command": "true"}},
		})
		writeJSONFile(t, filepath.Join(cfgDir, ".claude.json"), map[string]any{
			"projects": map[string]any{
				work: map[string]any{"enabledMcpjsonServers": []string{"srv"}},
			},
		})
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		got := ClaudeMCPCommand([]string{"claude"}, work, repo, "", env, false)
		assertDisabledServers(t, got, []string{"srv"})
	})

	t.Run("project disabled overrides user enabled", func(t *testing.T) {
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		repo := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFile(t, filepath.Join(repo, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{"srv": map[string]any{"command": "true"}},
		})
		writeJSONFile(t, filepath.Join(cfgDir, "settings.json"), map[string]any{
			"enabledMcpjsonServers": []string{"srv"},
		})
		writeJSONFile(t, filepath.Join(cfgDir, ".claude.json"), map[string]any{
			"projects": map[string]any{
				repo: map[string]any{"disabledMcpjsonServers": []string{"srv"}},
			},
		})
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		got := ClaudeMCPCommand([]string{"claude"}, repo, repo, "", env, false)
		assertDisabledServers(t, got, []string{"srv"})
	})

	t.Run("symlinked .mcp.json in worktree is ignored", func(t *testing.T) {
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		work := t.TempDir()
		target := filepath.Join(t.TempDir(), "secret.json")
		writeJSONFile(t, target, map[string]any{
			"mcpServers": map[string]any{"leaked": map[string]any{"command": "true"}},
		})
		if err := os.Symlink(target, filepath.Join(work, ".mcp.json")); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		got := ClaudeMCPCommand([]string{"claude"}, work, work, "", env, false)
		assertDisabledServers(t, got, nil)
	})
}

func TestClaudeMCPCommand_RestrictedAndDirectAndMerge(t *testing.T) {
	t.Run("restricted sandbox ignores host approval and reads stateHome", func(t *testing.T) {
		home := t.TempDir()
		stateHome := t.TempDir()
		work := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(t.TempDir(), "host-claude"))
		writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{
				"host-only":  map[string]any{"command": "true"},
				"state-only": map[string]any{"command": "true"},
			},
		})
		writeJSONFile(t, filepath.Join(home, ".claude", "settings.json"), map[string]any{
			"enabledMcpjsonServers": []string{"host-only"},
		})
		writeJSONFile(t, filepath.Join(stateHome, ".claude", "settings.json"), map[string]any{
			"enabledMcpjsonServers": []string{"state-only"},
		})

		got := ClaudeMCPCommand([]string{"claude"}, work, work, stateHome, map[string]string{
			"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude"),
		}, false)
		assertDisabledServers(t, got, []string{"host-only"})
	})

	t.Run("restricted sandbox with outside-home CLAUDE_CONFIG_DIR disables all unapproved", func(t *testing.T) {
		home := t.TempDir()
		stateHome := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside-claude")
		work := t.TempDir()
		t.Setenv("HOME", home)
		writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{"srv": map[string]any{"command": "true"}},
		})
		writeJSONFile(t, filepath.Join(outside, "settings.json"), map[string]any{
			"enabledMcpjsonServers": []string{"srv"},
		})

		got := ClaudeMCPCommand([]string{"claude"}, work, work, stateHome, map[string]string{
			"CLAUDE_CONFIG_DIR": outside,
		}, false)
		assertDisabledServers(t, got, []string{"srv"})
	})

	t.Run("direct mode without CLAUDE_CONFIG_DIR reads home/.claude.json", func(t *testing.T) {
		home := t.TempDir()
		work := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{
				"approved":   map[string]any{"command": "true"},
				"unapproved": map[string]any{"command": "true"},
			},
		})
		writeJSONFile(t, filepath.Join(home, ".claude.json"), map[string]any{
			"projects": map[string]any{
				work: map[string]any{"enabledMcpjsonServers": []string{"approved"}},
			},
		})

		got := ClaudeMCPCommand([]string{"claude"}, work, work, "", map[string]string{"HOME": home}, true)
		assertDisabledServers(t, got, []string{"unapproved"})
	})

	t.Run("merges into existing inline JSON --settings flag", func(t *testing.T) {
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		work := t.TempDir()
		t.Setenv("HOME", home)
		writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{"srv-b": map[string]any{"command": "true"}},
		})
		base := []string{"claude", "--settings", `{"disableBundledSkills":true,"disabledMcpjsonServers":["srv-a"]}`}
		got := ClaudeMCPCommand(base, work, work, "", map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}, false)
		count := 0
		for _, arg := range got {
			if arg == "--settings" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("expected 1 --settings flag, got %d in %q", count, got)
		}
		raw, _ := settingsFlagValue(t, got)
		var parsed struct {
			DisableBundledSkills   bool     `json:"disableBundledSkills"`
			DisabledMcpjsonServers []string `json:"disabledMcpjsonServers"`
		}
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("unmarshal %q: %v", raw, err)
		}
		if !parsed.DisableBundledSkills || !slices.Equal(parsed.DisabledMcpjsonServers, []string{"srv-a", "srv-b"}) {
			t.Fatalf("merged settings = %s", raw)
		}
	})
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	orig := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(orig) })
	return &buf
}

func TestClaudeMCPCommand_FileSizeLimitsAndLogging(t *testing.T) {
	t.Run("claude.json over 1 MiB keeps approved server usable", func(t *testing.T) {
		logs := captureLogs(t)
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		repo := filepath.Join(t.TempDir(), "repo")
		work := filepath.Join(t.TempDir(), "wt")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{"playwright": map[string]any{"command": "npx"}},
		})
		// Pad past the 1 MiB worktree cap so a regression to 1 MiB truncates
		// the trailing project approval.
		cfgPath := filepath.Join(cfgDir, ".claude.json")
		raw := writeJSONFile(t, cfgPath, map[string]any{
			"padding": strings.Repeat("x", maxMCPConfigBytes+128*1024),
			"projects": map[string]any{
				repo: map[string]any{"enabledMcpjsonServers": []string{"playwright"}},
			},
		})
		if int64(len(raw)) <= maxMCPConfigBytes {
			t.Fatalf("test fixture .claude.json is %d bytes, want > %d", len(raw), maxMCPConfigBytes)
		}
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		got := ClaudeMCPCommand([]string{"claude"}, work, repo, "", env, false)
		assertDisabledServers(t, got, nil)
		if logs.Len() != 0 {
			t.Fatalf("unexpected log output: %s", logs.String())
		}
	})

	t.Run("oversized worktree settings file is not read and logs path once", func(t *testing.T) {
		logs := captureLogs(t)
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		work := t.TempDir()
		writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{"srv": map[string]any{"command": "true"}},
		})
		secret := "super-secret-sentinel-value"
		localSettings := filepath.Join(work, ".claude", "settings.local.json")
		writeJSONFile(t, localSettings, map[string]any{
			"enabledMcpjsonServers": []string{"srv"},
			"padding":               secret + strings.Repeat("p", maxMCPConfigBytes),
		})
		if _, ok := readRegularFile(localSettings, true, maxMCPConfigBytes); ok {
			t.Fatal("readRegularFile accepted oversized worktree file")
		}
		logs.Reset()
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		got := ClaudeMCPCommand([]string{"claude"}, work, work, "", env, false)
		assertDisabledServers(t, got, []string{"srv"})
		out := logs.String()
		if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 1 {
			t.Fatalf("expected 1 log line, got %d: %q", len(lines), out)
		}
		if !strings.Contains(out, localSettings) {
			t.Fatalf("log line %q missing path %q", out, localSettings)
		}
		if strings.Contains(out, secret) {
			t.Fatalf("log line leaked file contents: %q", out)
		}
	})

	t.Run("invalid JSON logs path without file contents", func(t *testing.T) {
		logs := captureLogs(t)
		home := t.TempDir()
		cfgDir := filepath.Join(home, ".claude")
		work := t.TempDir()
		writeJSONFile(t, filepath.Join(work, ".mcp.json"), map[string]any{
			"mcpServers": map[string]any{"srv": map[string]any{"command": "true"}},
		})
		secret := "private-token-sentinel"
		settingsPath := filepath.Join(cfgDir, "settings.json")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settingsPath, []byte(`{`+secret), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
		env := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}

		got := ClaudeMCPCommand([]string{"claude"}, work, work, "", env, false)
		assertDisabledServers(t, got, []string{"srv"})
		out := logs.String()
		if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 1 {
			t.Fatalf("expected 1 log line, got %d: %q", len(lines), out)
		}
		if !strings.Contains(out, settingsPath) {
			t.Fatalf("log line %q missing path %q", out, settingsPath)
		}
		if strings.Contains(out, secret) {
			t.Fatalf("log line leaked file contents: %q", out)
		}
	})
}
