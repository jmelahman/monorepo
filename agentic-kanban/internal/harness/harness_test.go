package harness

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestRenderCommitScript(t *testing.T) {
	claude := Get("claude")

	t.Run("interpolates the work dir", func(t *testing.T) {
		// The agent's cwd is the devcontainer's workspaceFolder descended
		// into the board's project_dir; a hardcoded /workspace would run the
		// commit-message pass from the wrong directory in a monorepo.
		got, err := claude.RenderCommitScript("summarize", "/workspace/services/api")
		if err != nil {
			t.Fatalf("RenderCommitScript: %v", err)
		}
		if !strings.HasPrefix(got, "cd '/workspace/services/api' &&") {
			t.Errorf("script = %q; want it to cd into the work dir first", got)
		}
	})

	t.Run("defaults to /workspace", func(t *testing.T) {
		got, err := claude.RenderCommitScript("summarize", "")
		if err != nil {
			t.Fatalf("RenderCommitScript: %v", err)
		}
		if !strings.HasPrefix(got, "cd '/workspace' &&") {
			t.Errorf("script = %q; want the /workspace default", got)
		}
	})

	t.Run("still shell-quotes the prompt", func(t *testing.T) {
		got, err := claude.RenderCommitScript("it's fine; rm -rf /", "/workspace")
		if err != nil {
			t.Fatalf("RenderCommitScript: %v", err)
		}
		// The apostrophe must be escaped, not left to close the quote early
		// and hand the rest of the prompt to the shell.
		if !strings.Contains(got, `-p 'it'\''s fine; rm -rf /'`) {
			t.Errorf("script = %q; want the prompt shell-quoted intact", got)
		}
	})

	t.Run("quotes a work dir with a space", func(t *testing.T) {
		got, err := claude.RenderCommitScript("x", "/workspace/my project")
		if err != nil {
			t.Fatalf("RenderCommitScript: %v", err)
		}
		if !strings.Contains(got, `cd '/workspace/my project'`) {
			t.Errorf("script = %q; want the work dir quoted", got)
		}
	})

	t.Run("empty template disables the script", func(t *testing.T) {
		got, err := Get("agy").RenderCommitScript("x", "/workspace/api")
		if err != nil {
			t.Fatalf("RenderCommitScript: %v", err)
		}
		if got != "" {
			t.Errorf("script = %q; want empty", got)
		}
	})
}

func TestClaudeCommandWithModel(t *testing.T) {
	h := Get("claude")
	if h.ModelFlag != "--model" || !h.SupportsModel() {
		t.Errorf("ModelFlag = %q, SupportsModel = %v; want --model, true", h.ModelFlag, h.SupportsModel())
	}
	base := append([]string(nil), h.PTYCommand...)

	if got := h.CommandWithModel(base, ""); !slices.Equal(got, base) {
		t.Errorf("empty model = %q, want unchanged %q", got, base)
	}
	if got := h.CommandWithModel(base, "   "); !slices.Equal(got, base) {
		t.Errorf("blank model = %q, want unchanged %q", got, base)
	}
	if slices.Contains(base, "--model") {
		t.Fatalf("base mutated: %q", base)
	}

	got := h.CommandWithModel(base, "opus")
	want := append(append([]string(nil), base...), "--model", "opus")
	if !slices.Equal(got, want) {
		t.Errorf("CommandWithModel = %q, want %q", got, want)
	}
	if slices.Contains(base, "--model") {
		t.Errorf("base mutated by CommandWithModel: %q", base)
	}

	got = h.CommandWithModel(base, "claude-opus-5-6")
	want = append(append([]string(nil), base...), "--model", "claude-opus-5-6")
	if !slices.Equal(got, want) {
		t.Errorf("full model ID = %q, want %q", got, want)
	}
}

func TestAgyHarnessRegistered(t *testing.T) {
	if !IsKnown("agy") {
		t.Fatal(`IsKnown("agy") = false; want true`)
	}
	h := Get("agy")
	if h.ID != "agy" {
		t.Fatalf("Get(\"agy\").ID = %q; want \"agy\"", h.ID)
	}
	if len(h.PTYCommand) < 3 || h.PTYCommand[0] != "agy" || h.PTYCommand[1] != "--settings" {
		t.Fatalf("PTYCommand = %v; want [agy --settings <json> ...]", h.PTYCommand)
	}
	var settings struct {
		AgentMode             string `json:"agentMode"`
		EnableTerminalSandbox *bool  `json:"enableTerminalSandbox"`
	}
	if err := json.Unmarshal([]byte(h.PTYCommand[2]), &settings); err != nil {
		t.Fatalf("unmarshal agy --settings %q: %v", h.PTYCommand[2], err)
	}
	if settings.EnableTerminalSandbox == nil || *settings.EnableTerminalSandbox {
		t.Errorf("enableTerminalSandbox = %v; want false", settings.EnableTerminalSandbox)
	}
	if settings.AgentMode == "auto" {
		t.Errorf("agentMode = %q; must not be \"auto\" (auto forces the nested sandbox on)", settings.AgentMode)
	}
	if !slices.Contains(h.PTYCommand, "--dangerously-skip-permissions") {
		t.Errorf("PTYCommand = %v; want --dangerously-skip-permissions", h.PTYCommand)
	}
}

func TestCommandWithPrompt(t *testing.T) {
	base := []string{"tool", "--flag"}
	for _, tc := range []struct {
		name   string
		h      Harness
		prompt string
		want   []string
		inArgv bool
	}{
		{"positional", Harness{PromptPositional: true}, "go", []string{"tool", "--flag", "go"}, true},
		{"flag", Harness{PromptFlag: "-i"}, "go", []string{"tool", "--flag", "-i", "go"}, true},
		{"typed", Harness{}, "go", base, false},
		{"no prompt", Harness{PromptFlag: "-i"}, "", base, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, inArgv := tc.h.CommandWithPrompt(base, tc.prompt)
			if !slices.Equal(got, tc.want) || inArgv != tc.inArgv {
				t.Errorf("CommandWithPrompt = %q, %v; want %q, %v", got, inArgv, tc.want, tc.inArgv)
			}
		})
	}
	if len(base) != 2 {
		t.Errorf("base modified: %q", base)
	}
	// agy loses typed text sent before its TUI is up: it must take the
	// prompt on its command line, and have a marker to wait for otherwise.
	if agy := Get("agy"); agy.PromptFlag == "" || agy.ReadyMarker == "" {
		t.Errorf("agy PromptFlag = %q, ReadyMarker = %q; want both set", agy.PromptFlag, agy.ReadyMarker)
	}
}

// TestWorkerStartCarriesInstruction checks that every harness's worker start
// command carries the standing worker instruction: Claude Code as an
// appended system prompt, the rest ahead of the first message.
func TestWorkerStartCarriesInstruction(t *testing.T) {
	for _, h := range Registry {
		t.Run(h.ID, func(t *testing.T) {
			base := slices.Clone(h.PTYCommand)
			cmd, prompt := h.WorkerStart(base, "do the ticket")
			argv, inArgv := h.CommandWithPrompt(cmd, prompt)
			if !slices.Equal(base, h.PTYCommand) {
				t.Fatalf("WorkerStart changed its input: %q", base)
			}
			if h.ID == "opencode" {
				// OpenCode types its first prompt after ReadyMarker and the
				// plugin's model-ready report to avoid its --prompt race.
				if inArgv {
					t.Fatalf("opencode must not pass prompt on argv: %q", argv)
				}
				if !strings.Contains(prompt, WorkerInstruction) || !strings.Contains(prompt, "do the ticket") {
					t.Fatalf("opencode typed prompt lacks instruction or brief: %q", prompt)
				}
				return
			}
			if !inArgv {
				t.Fatalf("%s takes no prompt on its command line; the instruction would be typed: %q", h.ID, argv)
			}
			joined := strings.Join(argv, "\x00")
			if !strings.Contains(joined, WorkerInstruction) || !strings.Contains(joined, "do the ticket") {
				t.Fatalf("argv lacks the instruction or the brief: %q", argv)
			}
			if h.ID == "claude" {
				i := slices.Index(argv, "--append-system-prompt")
				if i < 0 || argv[i+1] != WorkerInstruction || prompt != "do the ticket" {
					t.Fatalf("claude argv = %q, prompt = %q", argv, prompt)
				}
			} else if !strings.HasPrefix(prompt, WorkerInstruction) {
				t.Fatalf("prompt = %q, want the instruction first", prompt)
			}
		})
	}
	if n := strings.Count(WorkerInstruction, "\n") + 1; n > 6 {
		t.Fatalf("WorkerInstruction is %d lines, keep it to at most 6", n)
	}
	for _, phrase := range []string{"kanban files note", "kanban friction report", "kanban job submit", "--expect", "kanban job wait <id>", "--timeout", "Never end your turn while waiting on your own job.", "allowed and expected", "direct HTTP to 127.0.0.1:7474", "kanban.service", "~/.local/bin", "kanban server deploy"} {
		if !strings.Contains(WorkerInstruction, phrase) {
			t.Errorf("WorkerInstruction missing %q", phrase)
		}
	}
}

// A Codex worker's non-TTY command can be killed under it, so only Codex is
// told to ask for a TTY (see codexCommandInstruction).
func TestWorkerStartTellsOnlyCodexToUseTTY(t *testing.T) {
	for _, h := range Registry {
		argv, prompt := h.WorkerStart(nil, "do the ticket")
		got := strings.Contains(strings.Join(argv, " ")+prompt, "tty: true")
		if want := h.ID == "codex"; got != want {
			t.Errorf("%s: told to use tty = %v, want %v", h.ID, got, want)
		}
	}
}
