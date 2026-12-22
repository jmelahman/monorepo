package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestOpencodeConfigWritesPluginUnderHome(t *testing.T) {
	home := t.TempDir()
	model := "opencode-go/picked"
	var cfg struct {
		Model   string   `json:"model"`
		Plugins []string `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(opencodeConfig(home, &kanbantoml.HarnessSection{OpencodeModel: &model})), &cfg); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".cache", "kanban", "opencode-plugin")
	if cfg.Model != model || len(cfg.Plugins) != 1 || cfg.Plugins[0] != want {
		t.Fatalf("config = %+v; want model %q and plugin %q", cfg, model, want)
	}
	if _, err := os.Stat(filepath.Join(want, "index.js")); err != nil {
		t.Fatalf("plugin not written: %v", err)
	}

	if err := json.Unmarshal([]byte(opencodeConfig(home, nil)), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Model != harness.OpencodeDefaultModel {
		t.Errorf("model without config = %q; want the default", cfg.Model)
	}
}

func TestConfigureAgentWithModelIsolatesOpencodeState(t *testing.T) {
	home := t.TempDir()
	userState := filepath.Join(home, ".local", "state", "opencode")
	if err := os.MkdirAll(userState, 0o755); err != nil {
		t.Fatal(err)
	}
	userModel := []byte(`{"recent":[{"providerID":"opencode-go","modelID":"glm-5.3","variant":"high"}],"favorite":[],"variant":{"opencode-go/glm-5.3":"high"}}`)
	if err := os.WriteFile(filepath.Join(userState, "model.json"), userModel, 0o600); err != nil {
		t.Fatal(err)
	}
	baseSB := &sandbox.Sandbox{
		ID: "sbx-test-42",
		Spec: sandbox.Spec{
			Env: map[string]string{
				"HOME":                    home,
				"XDG_STATE_HOME":          filepath.Join(home, ".local", "state"),
				harness.OpencodeConfigEnv: `{"model":"opencode-go/deepseek-v4.1-flash"}`,
			},
		},
	}
	agentSB, _, err := ConfigureAgentWithModel(baseSB, "opencode", []string{"opencode", "--standalone", "--auto"}, t.TempDir(), board.Director{}, "opencode-go/custom#low")
	if err != nil {
		t.Fatal(err)
	}
	// Base sandbox keeps original XDG_STATE_HOME and model.
	if baseSB.Spec.Env["XDG_STATE_HOME"] != filepath.Join(home, ".local", "state") {
		t.Fatalf("base sandbox XDG_STATE_HOME mutated: %q", baseSB.Spec.Env["XDG_STATE_HOME"])
	}
	if got := harness.OpencodeConfigModel(baseSB.Spec.Env[harness.OpencodeConfigEnv]); got != "opencode-go/deepseek-v4.1-flash" {
		t.Fatalf("base sandbox model mutated: %q", got)
	}
	// Agent sandbox gets override model, expectedModel, and isolated model.json.
	if got := harness.OpencodeConfigModel(agentSB.Spec.Env[harness.OpencodeConfigEnv]); got != "opencode-go/custom#low" {
		t.Fatalf("agent model = %q, want opencode-go/custom#low", got)
	}
	if !harness.OpencodeConfigHasExpectedModel(agentSB.Spec.Env[harness.OpencodeConfigEnv]) {
		t.Fatalf("agent config missing expectedModel: %s", agentSB.Spec.Env[harness.OpencodeConfigEnv])
	}
	stateHome := agentSB.Spec.Env["XDG_STATE_HOME"]
	if stateHome == "" || stateHome == filepath.Join(home, ".local", "state") {
		t.Fatalf("agent XDG_STATE_HOME not isolated: %q", stateHome)
	}
	raw, err := os.ReadFile(filepath.Join(stateHome, "opencode", "model.json"))
	if err != nil {
		t.Fatalf("per-session model.json missing: %v", err)
	}
	var doc struct {
		Recent []struct {
			ProviderID string `json:"providerID"`
			ModelID    string `json:"modelID"`
			Variant    string `json:"variant"`
		} `json:"recent"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Recent) != 1 || doc.Recent[0].ProviderID != "opencode-go" || doc.Recent[0].ModelID != "custom" || doc.Recent[0].Variant != "low" {
		t.Fatalf("per-session model.json = %+v", doc.Recent)
	}
	// User's own model.json is untouched.
	gotUser, err := os.ReadFile(filepath.Join(userState, "model.json"))
	if err != nil || string(gotUser) != string(userModel) {
		t.Fatalf("user model.json changed: %q err=%v", gotUser, err)
	}
}

func TestWaitReadyRequiresMarkerEvenAfterModelReady(t *testing.T) {
	b := &sessionPTY{
		readyMarker:    harness.OpencodeReadyMarker,
		waitModelReady: true,
		modelReady:     true,
		modelReadyAt:   time.Now().Add(-time.Second),
		lastOutput:     time.Now().Add(-time.Second),
		started:        time.Now(),
		buf:            newRingBuffer(4096),
	}
	done := make(chan struct{})
	go func() {
		b.waitReady()
		close(done)
	}()
	// Without ReadyMarker on screen, waitReady must stay blocked even though
	// modelReady arrived earlier and output is quiet.
	select {
	case <-done:
		t.Fatal("waitReady returned before ReadyMarker appeared on screen")
	case <-time.After(200 * time.Millisecond):
	}
	// Drawing ReadyMarker lets it return once output settles.
	b.mu.Lock()
	b.buf.Write([]byte("ctrl+p commands"))
	b.lastOutput = time.Now().Add(-time.Second)
	b.mu.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("waitReady did not return after ReadyMarker appeared")
	}
}

// A loaded machine can take far longer than the TUI's first draw to load the
// configured model, and OpenCode drops a prompt typed before it has.
func TestWaitReadyHoldsForALateModelReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &sessionPTY{
			readyMarker:    harness.OpencodeReadyMarker,
			waitModelReady: true,
			started:        time.Now(),
			buf:            newRingBuffer(4096),
		}
		b.buf.Write([]byte(harness.OpencodeReadyMarker))
		done := make(chan struct{})
		go func() {
			b.waitReady()
			close(done)
		}()

		time.Sleep(agentReadyTimeout - 10*time.Second)
		select {
		case <-done:
			t.Fatal("waitReady returned before the model was reported loaded")
		default:
		}

		b.mu.Lock()
		b.modelReady, b.modelReadyAt = true, time.Now()
		b.mu.Unlock()
		time.Sleep(2 * readyQuiet)
		select {
		case <-done:
		default:
			t.Fatal("waitReady still blocked after the model was reported loaded")
		}
	})
}
