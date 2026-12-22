package harness

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/jmelahman/kanban/internal/jsonc"
)

// OpencodeDefaultModel is the model OpenCode workers run when the config
// names none: DeepSeek through the OpenCode Go subscription, cheap enough
// for trivial tickets.
const OpencodeDefaultModel = "opencode-go/deepseek-v4.1-flash"

// OpencodeReviewerFallbackModel is the default alternate-family OpenCode model
// auto-review picks when an OpenCode reviewer would otherwise run the same
// model family as the worker (such as DeepSeek reviewing DeepSeek). Effort
// (#xhigh) is explicit so OpenCode's remembered variant cannot drift.
const OpencodeReviewerFallbackModel = "opencode-go/gpt-6-luna#xhigh"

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

// OpencodeModelParts splits provider/model or provider/model#variant into its
// components. Returns ok=false when the value is not a valid OpenCode model id.
func OpencodeModelParts(model string) (providerID, modelID, variant string, ok bool) {
	model = strings.TrimSpace(model)
	if model == "" || strings.HasPrefix(model, "-") || strings.ContainsFunc(model, unicode.IsSpace) {
		return "", "", "", false
	}
	base := model
	if i := strings.IndexByte(model, '#'); i >= 0 {
		base, variant = model[:i], model[i+1:]
		if variant == "" || strings.ContainsRune(variant, '#') {
			return "", "", "", false
		}
	}
	providerID, modelID, found := strings.Cut(base, "/")
	if !found || providerID == "" || modelID == "" {
		return "", "", "", false
	}
	return providerID, modelID, variant, true
}

// ValidateOpencodeModel checks that model is in provider/model or
// provider/model#variant form accepted by OpenCode.
func ValidateOpencodeModel(model string) error {
	if _, _, _, ok := OpencodeModelParts(model); !ok {
		return fmt.Errorf("opencode model %q must be in provider/model or provider/model#variant format", model)
	}
	return nil
}

// OpencodeBaseModel returns provider/model with any #variant suffix stripped.
func OpencodeBaseModel(model string) string {
	model = strings.TrimSpace(model)
	if base, _, ok := strings.Cut(model, "#"); ok {
		return base
	}
	return model
}

// OpencodeConfigModel returns the top-level model field from an inline
// OpenCode JSON/JSONC config, or "" when unset or unparseable.
func OpencodeConfigModel(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var cfg struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(jsonc.Strip([]byte(raw)), &cfg) != nil {
		return ""
	}
	return strings.TrimSpace(cfg.Model)
}

// OpencodeConfigHasExpectedModel reports whether raw configures the kanban
// activity plugin with an expectedModel option.
func OpencodeConfigHasExpectedModel(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	var cfg struct {
		Plugins []json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(jsonc.Strip([]byte(raw)), &cfg) != nil {
		return false
	}
	for _, entry := range cfg.Plugins {
		var pkg struct {
			Options struct {
				ExpectedModel string `json:"expectedModel"`
			} `json:"options"`
		}
		if json.Unmarshal(entry, &pkg) == nil && strings.TrimSpace(pkg.Options.ExpectedModel) != "" {
			return true
		}
	}
	return false
}

// WriteOpencodeModelState writes a per-session <stateHomeDir>/opencode/model.json
// holding only model so OpenCode never reads or modifies the user's own
// ~/.local/state/opencode/model.json.
func WriteOpencodeModelState(stateHomeDir, model string) error {
	providerID, modelID, variant, ok := OpencodeModelParts(model)
	if !ok {
		return fmt.Errorf("opencode model %q must be in provider/model or provider/model#variant format", model)
	}
	type recentEntry struct {
		ProviderID string `json:"providerID"`
		ModelID    string `json:"modelID"`
		Variant    string `json:"variant,omitempty"`
	}
	variants := map[string]string{}
	if variant != "" {
		variants[providerID+"/"+modelID] = variant
	}
	doc := struct {
		Recent   []recentEntry     `json:"recent"`
		Favorite []any             `json:"favorite"`
		Variant  map[string]string `json:"variant"`
	}{
		Recent:   []recentEntry{{ProviderID: providerID, ModelID: modelID, Variant: variant}},
		Favorite: []any{},
		Variant:  variants,
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Join(stateHomeDir, "opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "model.json")
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".model.json.*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), 0o600)
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return werr
	}
	return nil
}

// OpencodeSessionConfig layers board settings on top of the session's inline
// config. The plugin clamps each model's input window to the requested
// threshold plus the buffer OpenCode subtracts from that window.
// See REGRESSIONS.md: "Harness config overlays merge inherited extensions".
func OpencodeSessionConfig(base, pluginDir string, tokens int, lean bool) (string, error) {
	return OpencodeSessionConfigWithModel(base, pluginDir, "", tokens, lean)
}

// OpencodeSessionConfigWithModel is OpencodeSessionConfig with an optional
// per-session model override. It also passes the effective base model to the
// kanban-activity plugin as expectedModel so kanban waits for OpenCode to
// finish loading that model before typing the worker's first prompt.
func OpencodeSessionConfigWithModel(base, pluginDir, modelOverride string, tokens int, lean bool) (string, error) {
	cfg := map[string]any{}
	if base != "" {
		if err := json.Unmarshal(jsonc.Strip([]byte(base)), &cfg); err != nil {
			return "", err
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
	}
	if m := strings.TrimSpace(modelOverride); m != "" {
		cfg["model"] = m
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
		opts := map[string]any{}
		if tokens > 0 {
			opts["inputWindow"] = float64(tokens) + buffer
		}
		if m, _ := cfg["model"].(string); strings.TrimSpace(m) != "" {
			opts["expectedModel"] = OpencodeBaseModel(m)
		}
		if len(opts) > 0 {
			plugins = append(plugins, map[string]any{
				"package": pluginDir,
				"options": opts,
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
