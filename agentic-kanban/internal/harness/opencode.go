package harness

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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

const opencodePluginPackage = `{"name":"kanban-activity","version":"0.0.0","private":true,"type":"module","exports":{".":"./index.js"}}
`

// WriteOpencodePlugin writes the kanban-activity OpenCode plugin into dir,
// leaving files that already hold the same bytes alone. OpenCode loads a
// plugin from a package directory, not a lone file. The plugin reports the
// worker's turns and permission prompts to the kanban API, as agy's hooks
// do.
func WriteOpencodePlugin(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, data := range map[string][]byte{
		"index.js":     opencodePlugin,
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
