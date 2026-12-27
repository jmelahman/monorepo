package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// CodexContextCommand adds session overrides before the prompt or resume
// subcommand. The token threshold is independent of the lean setting.
// envOverrides pins variables via shell_environment_policy.set.<KEY> so Codex's
// shell snapshot (which sources user rc files like ~/.zshrc) cannot overwrite
// the sandbox's own cache variables with read-only host paths.
func CodexContextCommand(cmd []string, tokens int, lean bool, home, dir string, envOverrides map[string]string) []string {
	// Codex's default shell_environment_policy inherits only its "core" set of
	// variables, which drops the session's KANBAN_* variables from shell
	// commands; `kanban files note --as worker` then sees no server or board.
	// Inherit the session environment as the other harnesses do. Codex's
	// default KEY/SECRET/TOKEN exclusions still apply.
	options := []string{"-c", `shell_environment_policy.inherit="all"`}
	// Pin each sandbox cache variable under shell_environment_policy.set.<KEY>:
	// Codex's shell snapshot strips keys present in shell_environment_policy.set
	// from its rendered snapshot exports and injects these values into every
	// command, while recursive TOML merging preserves unrelated user set entries.
	if len(envOverrides) > 0 {
		keys := make([]string, 0, len(envOverrides))
		for k, v := range envOverrides {
			if k != "" && v != "" {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			val, err := json.Marshal(envOverrides[k])
			if err != nil {
				continue
			}
			keyExpr := k
			if !isBareTOMLKey(k) {
				quoted, err := json.Marshal(k)
				if err != nil {
					continue
				}
				keyExpr = string(quoted)
			}
			options = append(options, "-c", "shell_environment_policy.set."+keyExpr+"="+string(val))
		}
	}
	if tokens > 0 {
		options = append(options,
			"-c", "model_auto_compact_token_limit="+strconv.Itoa(tokens),
			"-c", `model_auto_compact_token_limit_scope="total"`,
		)
	}
	if lean {
		options = append(options,
			"--disable", "plugins",
			"--disable", "apps",
			"-c", `instructions="You are a coding agent. Follow the workspace instructions and the user's request. Make focused changes and verify your work."`,
		)
		if servers := codexMCPOverrides(home, dir); servers != "" {
			options = append(options, "-c", "mcp_servers="+servers)
		}
	}
	return append(append(slices.Clone(cmd[:1]), options...), cmd[1:]...)
}

// Codex merges config tables recursively. Disable individual servers because
// an empty mcp_servers override would leave inherited servers active.
func codexMCPOverrides(home, dir string) string {
	names := map[string]bool{}
	files := []string{"/etc/codex/config.toml"}
	if home != "" {
		files = append(files, filepath.Join(home, "config.toml"))
	}
	for current := dir; filepath.IsAbs(current); current = filepath.Dir(current) {
		files = append(files, filepath.Join(current, ".codex", "config.toml"))
		if current == filepath.Dir(current) {
			break
		}
	}
	for _, file := range files {
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var cfg struct {
			Servers map[string]any `toml:"mcp_servers"`
		}
		if toml.Unmarshal(data, &cfg) == nil {
			for name := range cfg.Servers {
				names[name] = true
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	var entries []string
	for name := range names {
		key, _ := json.Marshal(name)
		entries = append(entries, string(key)+"={enabled=false}")
	}
	slices.Sort(entries)
	return "{" + strings.Join(entries, ",") + "}"
}

func isBareTOMLKey(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}
