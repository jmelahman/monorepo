package harness

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCodexHarnessRegistered(t *testing.T) {
	if !IsKnown("codex") {
		t.Fatal("codex harness not registered")
	}
	h := Get("codex")
	if h.Label != "Codex" {
		t.Errorf("label = %q, want Codex", h.Label)
	}
	// Codex's own Linux sandbox breaks nested inside kanban's bwrap. See
	// REGRESSIONS.md: "Codex's own Linux sandbox nests inside kanban bwrap".
	wantCmd := []string{"codex", "--sandbox", "danger-full-access", "--ask-for-approval", "never"}
	if !slices.Equal(h.PTYCommand, wantCmd) {
		t.Errorf("PTYCommand = %q, want %q", h.PTYCommand, wantCmd)
	}
	if !h.PromptPositional || h.PromptFlag != "" {
		t.Errorf("PromptPositional = %v, PromptFlag = %q; want positional prompt", h.PromptPositional, h.PromptFlag)
	}
	if h.ReadyMarker != "" {
		t.Errorf("ReadyMarker = %q; want none (positional prompt, like Claude)", h.ReadyMarker)
	}
	if !h.WatchPermissionPrompt {
		t.Error("WatchPermissionPrompt = false; want true as the screen backstop")
	}
	if h.CommitMsgTemplate != "" {
		t.Errorf("CommitMsgTemplate = %q, want none", h.CommitMsgTemplate)
	}
	if h.ModelFlag != "--model" {
		t.Errorf("ModelFlag = %q, want --model", h.ModelFlag)
	}
	got, inArgv := h.CommandWithPrompt(h.PTYCommand, "fix the typo")
	want := append(append([]string(nil), wantCmd...), "fix the typo")
	if !slices.Equal(got, want) || !inArgv {
		t.Errorf("CommandWithPrompt = %q, %v; want %q, true", got, inArgv, want)
	}
}

func TestCodexCommandWithModel(t *testing.T) {
	h := Get("codex")
	base := append([]string(nil), h.PTYCommand...)

	if got := h.CommandWithModel(base, ""); !slices.Equal(got, base) {
		t.Errorf("empty model = %q, want no --model flag", got)
	}
	if got := h.CommandWithModel(base, "   "); !slices.Equal(got, base) {
		t.Errorf("blank model = %q, want no --model flag", got)
	}
	if slices.Contains(base, "--model") {
		t.Fatalf("base mutated: %q", base)
	}

	got := h.CommandWithModel(base, "gpt-5.2-codex")
	want := append(append([]string(nil), base...), "--model", "gpt-5.2-codex")
	if !slices.Equal(got, want) {
		t.Errorf("CommandWithModel = %q, want %q", got, want)
	}
	if slices.Contains(base, "--model") {
		t.Errorf("base mutated by CommandWithModel: %q", base)
	}
	got, inArgv := h.CommandWithPrompt(got, "do it")
	want = append(want, "do it")
	if !slices.Equal(got, want) || !inArgv {
		t.Errorf("model + prompt = %q, %v; want %q, true", got, inArgv, want)
	}

	// Harnesses without a model flag ignore model config.
	claudeBase := append([]string(nil), Get("claude").PTYCommand...)
	if got := Get("claude").CommandWithModel(claudeBase, "some-model"); !slices.Equal(got, claudeBase) {
		t.Errorf("claude model = %q, want unchanged %q", got, claudeBase)
	}
}

func TestCodexModelForConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	t.Setenv("KANBAN_CONFIG", cfg)
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte("[harness]\ncodex_model = \"project-model\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ModelFor(repo, "codex"); got != "project-model" {
		t.Errorf("project codex model = %q, want project-model", got)
	}
	if err := os.WriteFile(cfg, []byte("[harness]\nopencode_model = \"opencode-go/other\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ModelFor(repo, "codex"); got != "project-model" {
		t.Errorf("codex model after unrelated user key = %q, want project-model", got)
	}
	if err := os.WriteFile(cfg, []byte("[harness]\ncodex_model = \"user-model\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ModelFor(repo, "codex"); got != "user-model" {
		t.Errorf("user codex model = %q, want user-model", got)
	}
	if got := ModelFor(repo, "opencode"); got != "" {
		t.Errorf("ModelFor(opencode) = %q, want empty", got)
	}

	// A monorepo subproject layer overrides the repo-root model, while the
	// user file still wins over both.
	sub := filepath.Join(repo, "services", "api")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".kanban.toml"), []byte("[harness]\ncodex_model = \"subproject-model\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if got := ModelForFrom(repo, sub, "codex"); got != "subproject-model" {
		t.Errorf("subproject codex model = %q, want subproject-model", got)
	}
	if err := os.WriteFile(cfg, []byte("[harness]\ncodex_model = \"user-model\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ModelForFrom(repo, sub, "codex"); got != "user-model" {
		t.Errorf("user beats subproject codex model = %q, want user-model", got)
	}
}

func TestProbeAllInIncludesCodexWithFakeBinary(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ name, version string }{
		{"claude", "2.1.345 (Claude Code)"},
		{"agy", "1.5.29"},
		{"opencode", "opencode v2.5.0"},
		{"codex", "codex-cli 0.120.0"},
	} {
		writeFakeBin(t, dir, tc.name, tc.version)
	}
	bin, err := ResolveBinaryIn(dir, "codex")
	if err != nil {
		t.Fatalf("ResolveBinaryIn(codex): %v", err)
	}
	if bin != filepath.Join(dir, "codex") {
		t.Errorf("resolved codex = %q", bin)
	}
	info := ProbeBinaryIn(context.Background(), dir, "codex")
	if info.Error != "" || info.Binary != bin || info.Version != "codex-cli 0.120.0" {
		t.Errorf("ProbeBinaryIn(codex) = %+v", info)
	}
	all := ProbeAllIn(context.Background(), dir)
	if len(all) != len(Registry) {
		t.Errorf("ProbeAllIn returned %d entries, want %d", len(all), len(Registry))
	}
	if got := all["codex"]; got.Error != "" || got.Version != "codex-cli 0.120.0" {
		t.Errorf("ProbeAllIn codex = %+v", got)
	}
}
