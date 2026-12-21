package harness

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/jmelahman/kanban/internal/jsonc"
)

// OpencodeDefaultModel is the model OpenCode workers run when the config
// names none: DeepSeek through the OpenCode Go subscription, cheap enough
// for trivial tickets.
const OpencodeDefaultModel = "opencode-go/deepseek-v4.1-flash"

// OpencodeReadyMarker is in OpenCode's footer once its TUI reads input.
const OpencodeReadyMarker = "ctrl+p commands"

// OpencodeConfigEnv names the env var OpenCode reads inline config from, on
// top of the user's own config files.
const OpencodeConfigEnv = "OPENCODE_CONFIG_CONTENT"

//go:embed opencode_plugin.js
var opencodePlugin []byte

//go:embed opencode_plugin_tui.js
var opencodePluginTUI []byte

const opencodePluginPackage = `{"name":"kanban-activity","version":"0.0.0","private":true,"type":"module","exports":{".":"./index.js","./tui":"./tui.js"}}
`

// WriteOpencodePlugin writes the kanban-activity OpenCode plugin into dir,
// leaving files that already hold the same bytes alone. OpenCode loads a
// plugin from a package directory, not a lone file. The server plugin reports
// the worker's turns and permission prompts to the kanban API, as agy's hooks
// do; the TUI plugin forwards OpenCode 2.5.0's plan limits from the client's
// own usage API.
func WriteOpencodePlugin(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, data := range map[string][]byte{
		"index.js":     opencodePlugin,
		"tui.js":       opencodePluginTUI,
		"package.json": []byte(opencodePluginPackage),
	} {
		path := filepath.Join(dir, name)
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
			continue
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		tmp, err := os.CreateTemp(dir, "."+name+".*")
		if err != nil {
			return err
		}
		_, werr := tmp.Write(data)
		if cerr := tmp.Close(); werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = os.Chmod(tmp.Name(), 0o644)
		}
		if werr == nil {
			werr = os.Rename(tmp.Name(), path)
		}
		if werr != nil {
			_ = os.Remove(tmp.Name())
			return werr
		}
	}
	return nil
}

// OpencodeConfig returns the inline OpenCode config a session runs with: the
// model (OpencodeDefaultModel when model is empty) and, when pluginDir is
// set, the activity plugin there. The user's own config files still apply
// beneath it.
func OpencodeConfig(model, pluginDir string) string {
	if model == "" {
		model = OpencodeDefaultModel
	}
	cfg := map[string]any{"model": model}
	if pluginDir != "" {
		cfg["plugins"] = []string{pluginDir}
	}
	b, _ := json.Marshal(cfg)
	return string(b)
}

// OpencodeReviewerAgent is the dedicated read-only agent auto-review runs.
const OpencodeReviewerAgent = "auto-review"

// OpencodeReviewerConfig is OpencodeConfig plus the read-only auto-review
// agent: it may read, grep and glob the supplied directory, and no other tool
// (no shell, edits, writes, web access or subagents) is permitted. OpenCode
// denies actions without a matching allow rule, and the last matching rule
// wins, so the leading deny covers every tool the later allows don't name.
// See REGRESSIONS.md: "Auto-review stays a bounded read-only reviewer".
func OpencodeReviewerConfig(model, pluginDir string) string {
	cfg := map[string]any{}
	if err := json.Unmarshal([]byte(OpencodeConfig(model, pluginDir)), &cfg); err != nil {
		return OpencodeConfig(model, pluginDir)
	}
	cfg["agents"] = map[string]any{
		OpencodeReviewerAgent: map[string]any{
			"description": "Read-only diff reviewer",
			"mode":        "primary",
			"system":      "You are a read-only code reviewer. Review only the supplied ticket, notes and diff; do not run commands, tests or builds, or search the repository.",
			"permissions": []map[string]string{
				{"action": "*", "resource": "*", "effect": "deny"},
				{"action": "read", "resource": "*", "effect": "allow"},
				{"action": "grep", "resource": "*", "effect": "allow"},
				{"action": "glob", "resource": "*", "effect": "allow"},
			},
		},
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return OpencodeConfig(model, pluginDir)
	}
	return string(b)
}

// OpencodeSessionConfig layers board settings on top of the session's inline
// config. The plugin clamps each model's input window to the requested
// threshold plus the buffer OpenCode subtracts from that window.
// See REGRESSIONS.md: "Harness config overlays merge inherited extensions".
func OpencodeSessionConfig(base, pluginDir string, tokens int, lean bool) (string, error) {
	cfg := map[string]any{}
	if base != "" {
		if err := json.Unmarshal(jsonc.Strip([]byte(base)), &cfg); err != nil {
			return "", err
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
	}
	const buffer = 16000
	if tokens > 0 {
		compaction, _ := cfg["compaction"].(map[string]any)
		if compaction == nil {
			compaction = map[string]any{}
		}
		compaction["auto"] = true
		compaction["buffer"] = buffer
		cfg["compaction"] = compaction
	}

	plugins, _ := cfg["plugins"].([]any)
	if lean {
		plugins = []any{}
		policies, _ := cfg["policies"].([]any)
		policies = append(policies,
			map[string]string{"action": "mcp.use", "resource": "*", "effect": "deny"},
			map[string]string{"action": "plugin.use", "resource": "*", "effect": "deny"},
		)
		if pluginDir != "" {
			policies = append(policies, map[string]string{"action": "plugin.use", "resource": pluginDir, "effect": "allow"})
		}
		cfg["policies"] = policies
	}
	if pluginDir != "" {
		for i, entry := range slices.Backward(plugins) {
			if pkg, ok := entry.(map[string]any); ok {
				entry = pkg["package"]
			}
			if name, ok := entry.(string); ok && name == pluginDir {
				plugins = append(plugins[:i], plugins[i+1:]...)
			}
		}
		if tokens > 0 {
			plugins = append(plugins, map[string]any{
				"package": pluginDir,
				"options": map[string]any{"inputWindow": float64(tokens) + buffer},
			})
		} else {
			plugins = append(plugins, pluginDir)
		}
	}
	if lean || pluginDir != "" {
		cfg["plugins"] = plugins
	}
	raw, err := json.Marshal(cfg)
	return string(raw), err
}
