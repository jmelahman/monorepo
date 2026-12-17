package director

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
)

func TestDefaultAgentIsAgy(t *testing.T) {
	if got := (State{}).agent(); got != "agy" {
		t.Fatalf("default agent = %q, want %q", got, "agy")
	}
}

func TestPromptsAreInteractiveFirst(t *testing.T) {
	if strings.Contains(startPrompt, "run your loop") || strings.Contains(startPrompt, "carry on with your loop") {
		t.Errorf("start prompt still asks for an autonomous loop: %q", startPrompt)
	}
	if !strings.Contains(startPrompt, "Do not start worker sessions") {
		t.Errorf("start prompt should forbid unprompted worker sessions: %q", startPrompt)
	}
}

func flagValue(argv []string, flag string) (string, bool) {
	for i := range len(argv) - 1 {
		if argv[i] == flag {
			return argv[i+1], true
		}
	}
	return "", false
}

func TestCommandAutocompactClaudeDefault(t *testing.T) {
	d := New(Config{})
	st := State{}
	fb := &board.Board{Version: board.Version, Name: "Test", Columns: []string{"Backlog"}}
	argv, err := d.command(harness.Get("claude"), &st, fb, nil)
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	got, ok := flagValue(argv, "--autocompact")
	if !ok {
		t.Fatalf("expected --autocompact in claude argv: %v", argv)
	}
	if got != "200000" {
		t.Errorf("--autocompact = %q, want %q", got, "200000")
	}
}

func TestCommandAutocompactClaudeCustom(t *testing.T) {
	d := New(Config{})
	st := State{}
	fb := &board.Board{
		Version:  board.Version,
		Name:     "Test",
		Columns:  []string{"Backlog"},
		Director: &board.Director{AutocompactTokens: 150000},
	}
	argv, err := d.command(harness.Get("claude"), &st, fb, nil)
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	got, ok := flagValue(argv, "--autocompact")
	if !ok || got != "150000" {
		t.Errorf("--autocompact = (%q, %v), want (%q, true); argv=%v", got, ok, "150000", argv)
	}
}

func TestCommandAutocompactAgyOmitted(t *testing.T) {
	d := New(Config{})
	st := State{Agent: "agy"}
	fb := &board.Board{
		Version:  board.Version,
		Name:     "Test",
		Columns:  []string{"Backlog"},
		Director: &board.Director{AutocompactTokens: 150000},
	}
	argv, err := d.command(harness.Get("agy"), &st, fb, nil)
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	if slices.Contains(argv, "--autocompact") {
		t.Errorf("unexpected --autocompact in agy argv: %v", argv)
	}
}

func TestCommandAgyDisablesNestedSandbox(t *testing.T) {
	d := New(Config{})
	st := State{Agent: "agy"}
	fb := &board.Board{Version: board.Version, Name: "Test", Columns: []string{"Backlog"}}
	argv, err := d.command(harness.Get("agy"), &st, fb, nil)
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	if mode, ok := flagValue(argv, "--mode"); ok && mode == "auto" {
		t.Errorf("agy director argv must not pass --mode auto (re-enables nested sandbox): %v", argv)
	}
	if !slices.Contains(argv, "--dangerously-skip-permissions") {
		t.Errorf("expected --dangerously-skip-permissions in agy director argv: %v", argv)
	}
	raw, ok := flagValue(argv, "--settings")
	if !ok {
		t.Fatalf("expected --settings in agy director argv: %v", argv)
	}
	var settings struct {
		AgentMode             string `json:"agentMode"`
		EnableTerminalSandbox *bool  `json:"enableTerminalSandbox"`
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		t.Fatalf("unmarshal --settings %q: %v", raw, err)
	}
	if settings.EnableTerminalSandbox == nil || *settings.EnableTerminalSandbox {
		t.Errorf("enableTerminalSandbox = %v; want false", settings.EnableTerminalSandbox)
	}
	if settings.AgentMode == "auto" {
		t.Errorf("agentMode = %q; must not be \"auto\"", settings.AgentMode)
	}
}

func TestCommandSelectsSkillAndPromptByMode(t *testing.T) {
	d := New(Config{})

	t.Run("default interactive claude", func(t *testing.T) {
		st := State{Agent: "claude"}
		fb := &board.Board{Version: board.Version, Name: "Test", Columns: []string{"Backlog"}}
		argv, err := d.command(harness.Get("claude"), &st, fb, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		sysPrompt, ok := flagValue(argv, "--append-system-prompt")
		if !ok {
			t.Fatalf("missing --append-system-prompt in %v", argv)
		}
		if !strings.Contains(sysPrompt, "Never start worker sessions or submit jobs unprompted") {
			t.Errorf("expected interactive skill in system prompt, got %q", sysPrompt)
		}
		if !slices.Contains(argv, startPrompt) {
			t.Errorf("expected interactive startPrompt in argv: %v", argv)
		}
	})

	t.Run("operator claude", func(t *testing.T) {
		st := State{Agent: "claude"}
		fb := &board.Board{
			Version:  board.Version,
			Name:     "Test",
			Columns:  []string{"Backlog"},
			Director: &board.Director{Mode: board.ModeOperator},
		}
		argv, err := d.command(harness.Get("claude"), &st, fb, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		sysPrompt, ok := flagValue(argv, "--append-system-prompt")
		if !ok {
			t.Fatalf("missing --append-system-prompt in %v", argv)
		}
		if !strings.Contains(sysPrompt, "Keep a constant queue") {
			t.Errorf("expected operator skill in system prompt, got %q", sysPrompt)
		}
		if !slices.Contains(argv, operatorStartPrompt) {
			t.Errorf("expected operatorStartPrompt in argv: %v", argv)
		}
	})

	t.Run("operator agy", func(t *testing.T) {
		st := State{Agent: "agy"}
		fb := &board.Board{
			Version:  board.Version,
			Name:     "Test",
			Columns:  []string{"Backlog"},
			Director: &board.Director{Mode: board.ModeOperator},
		}
		argv, err := d.command(harness.Get("agy"), &st, fb, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		initial, ok := flagValue(argv, "-i")
		if !ok {
			t.Fatalf("missing -i in agy argv: %v", argv)
		}
		if !strings.Contains(initial, "Keep a constant queue") || !strings.Contains(initial, operatorStartPrompt) {
			t.Errorf("agy operator prompt missing skill or start prompt: %q", initial)
		}
	})

	for _, p := range []string{startPrompt, operatorStartPrompt, operatorResumePrompt} {
		if !isServerPrompt(p) {
			t.Errorf("isServerPrompt(%q) = false, want true", p)
		}
	}
	if isServerPrompt("Please triage Ready") {
		t.Error("isServerPrompt matched user text")
	}
}

func TestCommandLeanContext(t *testing.T) {
	d := New(Config{})
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".claude", "settings.json"), `{
		"model": "opus",
		"enabledPlugins": {
			"astral@astral-sh": true,
			"gopls-lsp@claude-plugins-official": true,
			"off@marketplace": false,
			"weird@marketplace": "not-a-bool"
		}
	}`)
	write(filepath.Join(root, ".claude", "settings.json"), `{
		"enabledPlugins": {
			"rust-analyzer-lsp@claude-plugins-official": true,
			"astral@astral-sh": true
		}
	}`)
	write(filepath.Join(root, ".claude", "settings.local.json"), `{
		"enabledPlugins": {"local-only@marketplace": true},
		"hooks": {}
	}`)
	wantSettings := `{"disableBundledSkills":true,"enabledPlugins":{"astral@astral-sh":false,"gopls-lsp@claude-plugins-official":false,"local-only@marketplace":false,"rust-analyzer-lsp@claude-plugins-official":false}}`

	modes := []struct {
		name string
		mode string
	}{
		{"interactive", board.ModeInteractive},
		{"operator", board.ModeOperator},
	}
	for _, m := range modes {
		for _, lean := range []bool{true, false} {
			name := m.name + "/lean"
			if !lean {
				name = m.name + "/full"
			}
			t.Run(name, func(t *testing.T) {
				leanOn := lean
				fb := &board.Board{
					Version:  board.Version,
					Name:     "Test",
					Columns:  []string{"Backlog"},
					Director: &board.Director{Mode: m.mode, LeanContext: &leanOn},
				}
				st := State{Agent: "claude"}
				plan, err := d.commandPlan(harness.Get("claude"), &st, fb, nil, root)
				if err != nil {
					t.Fatalf("commandPlan: %v", err)
				}
				argv := plan.argv
				// These flags are never safe for the director: --bare skips the
				// resume hook, --disable-slash-commands removes /compact and
				// /context, and --setting-sources would discard the user's
				// model, env and permission settings.
				for _, flag := range []string{"--bare", "--disable-slash-commands", "--setting-sources"} {
					if slices.Contains(argv, flag) {
						t.Errorf("%s must not be in argv: %v", flag, argv)
					}
				}
				if !lean {
					for _, flag := range []string{"--strict-mcp-config", "--settings", "--tools"} {
						if slices.Contains(argv, flag) {
							t.Errorf("%s present when lean_context is false: %v", flag, argv)
						}
					}
					return
				}
				if !slices.Contains(argv, "--strict-mcp-config") {
					t.Errorf("missing --strict-mcp-config: %v", argv)
				}
				if got, ok := flagValue(argv, "--settings"); !ok || got != wantSettings {
					t.Errorf("--settings = (%q, %v), want (%q, true); argv=%v", got, ok, wantSettings, argv)
				}
				if got, ok := flagValue(argv, "--tools"); !ok || got != "Bash,Read,Grep,Glob,REPL" {
					t.Errorf("--tools = (%q, %v), want (Bash,Read,Grep,Glob,REPL, true); argv=%v", got, ok, argv)
				}
				// The skill's allowed tools must still be passed.
				for _, tool := range []string{"Bash(kanban:*)", "Read"} {
					if !slices.Contains(argv, tool) {
						t.Errorf("missing allowed tool %q: %v", tool, argv)
					}
				}
			})
		}
	}

	t.Run("missing and unparseable settings", func(t *testing.T) {
		emptyHome := t.TempDir()
		t.Setenv("HOME", emptyHome)
		badRoot := t.TempDir()
		write(filepath.Join(badRoot, ".claude", "settings.json"), `not json`)
		write(filepath.Join(badRoot, ".claude", "settings.local.json"), `{"enabledPlugins":`)
		leanOn := true
		fb := &board.Board{
			Version:  board.Version,
			Name:     "Test",
			Columns:  []string{"Backlog"},
			Director: &board.Director{LeanContext: &leanOn},
		}
		st := State{Agent: "claude"}
		plan, err := d.commandPlan(harness.Get("claude"), &st, fb, nil, badRoot)
		if err != nil {
			t.Fatalf("commandPlan: %v", err)
		}
		want := `{"disableBundledSkills":true,"enabledPlugins":{}}`
		if got, ok := flagValue(plan.argv, "--settings"); !ok || got != want {
			t.Errorf("--settings = (%q, %v), want (%q, true); argv=%v", got, ok, want, plan.argv)
		}
	})

	t.Run("agy ignores lean_context", func(t *testing.T) {
		leanOn := true
		fb := &board.Board{
			Version:  board.Version,
			Name:     "Test",
			Columns:  []string{"Backlog"},
			Director: &board.Director{LeanContext: &leanOn},
		}
		st := State{Agent: "agy"}
		plan, err := d.commandPlan(harness.Get("agy"), &st, fb, nil, root)
		if err != nil {
			t.Fatalf("commandPlan: %v", err)
		}
		argv := plan.argv
		for _, flag := range []string{"--strict-mcp-config", "--setting-sources", "--tools"} {
			if slices.Contains(argv, flag) {
				t.Errorf("%s should not be passed to agy: %v", flag, argv)
			}
		}
		for _, arg := range argv {
			if strings.Contains(arg, "disableBundledSkills") || strings.Contains(arg, "enabledPlugins") {
				t.Errorf("lean settings should not be passed to agy: %v", argv)
			}
		}
	})
}

func TestCommandResume(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	claudeID := "11111111-1111-4111-8111-111111111111"
	claudeFile := filepath.Join(home, ".claude", "projects", "test", claudeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(claudeFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeFile, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	agyID := "agy-conv-123"
	agyFile := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", agyID+".db")
	if err := os.MkdirAll(filepath.Dir(agyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agyFile, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}

	projects := []db.Board{{ID: 2, ProjectDir: "subproj"}}
	d := New(Config{})

	t.Run("interactive claude resumes with no prompt", func(t *testing.T) {
		st := State{Agent: "claude", ClaudeSessionID: claudeID}
		fb := &board.Board{Version: board.Version, Name: "Test", Columns: []string{"Backlog"}}
		h := harness.Get("claude")
		argv, err := d.command(h, &st, fb, projects)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		rest := argv[len(h.PTYCommand):]
		if len(rest) < 2 || rest[0] != "--resume" || rest[1] != claudeID {
			t.Errorf("expected --resume %s with no positional prompt, got %v", claudeID, rest)
		}
		for _, a := range rest {
			if strings.Contains(a, "subproj") {
				t.Errorf("resume argv should not include projects note: %v", rest)
			}
		}
	})

	t.Run("interactive agy resumes with no prompt", func(t *testing.T) {
		st := State{Agent: "agy", AgyConversationID: agyID}
		fb := &board.Board{Version: board.Version, Name: "Test", Columns: []string{"Backlog"}}
		h := harness.Get("agy")
		argv, err := d.command(h, &st, fb, projects)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		got, ok := flagValue(argv, "--conversation")
		if !ok || got != agyID {
			t.Errorf("expected --conversation %s in %v", agyID, argv)
		}
		if slices.Contains(argv, "-i") {
			t.Errorf("interactive agy resume should not pass -i: %v", argv)
		}
	})

	t.Run("operator claude resumes with neutral prompt and no projects note", func(t *testing.T) {
		st := State{Agent: "claude", ClaudeSessionID: claudeID}
		fb := &board.Board{
			Version:  board.Version,
			Name:     "Test",
			Columns:  []string{"Backlog"},
			Director: &board.Director{Mode: board.ModeOperator},
		}
		h := harness.Get("claude")
		argv, err := d.command(h, &st, fb, projects)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		rest := argv[len(h.PTYCommand):]
		if len(rest) < 3 || rest[0] != operatorResumePrompt || rest[1] != "--resume" || rest[2] != claudeID {
			t.Errorf("expected [%q --resume %s], got %v", operatorResumePrompt, claudeID, rest)
		}
	})

	t.Run("operator agy resumes with neutral prompt and no projects note", func(t *testing.T) {
		st := State{Agent: "agy", AgyConversationID: agyID}
		fb := &board.Board{
			Version:  board.Version,
			Name:     "Test",
			Columns:  []string{"Backlog"},
			Director: &board.Director{Mode: board.ModeOperator},
		}
		h := harness.Get("agy")
		argv, err := d.command(h, &st, fb, projects)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		gotConv, ok := flagValue(argv, "--conversation")
		if !ok || gotConv != agyID {
			t.Errorf("expected --conversation %s in %v", agyID, argv)
		}
		gotPrompt, ok := flagValue(argv, "-i")
		if !ok || gotPrompt != operatorResumePrompt {
			t.Errorf("expected -i %q, got (%q, %v) in %v", operatorResumePrompt, gotPrompt, ok, argv)
		}
	})
}

func TestCommandResumeCompactsLargeConversation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	claudeID := "22222222-2222-4222-8222-222222222222"
	transcript := filepath.Join(home, ".claude", "projects", "test", claudeID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTokens := func(tokens int) {
		t.Helper()
		line := fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":"done","usage":{"input_tokens":%d,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}`+"\n", tokens)
		if err := os.WriteFile(transcript, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	agyID := "agy-conv-compact"
	agyFile := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", agyID+".db")
	if err := os.MkdirAll(filepath.Dir(agyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agyFile, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}

	d := New(Config{})
	interactive := &board.Board{Version: board.Version, Name: "Test", Columns: []string{"Backlog"}}
	operator := &board.Board{
		Version:  board.Version,
		Name:     "Test",
		Columns:  []string{"Backlog"},
		Director: &board.Director{Mode: board.ModeOperator},
	}
	intPtr := func(v int) *int { return &v }

	hasCompact := func(argv []string) bool { return slices.Contains(argv, compactPrompt) }
	positional := func(argv []string) []string {
		rest := argv[len(harness.Get("claude").PTYCommand):]
		var out []string
		for i := range rest {
			if rest[i] == "--resume" {
				break
			}
			out = append(out, rest[i])
		}
		return out
	}

	t.Run("at threshold interactive starts with compact", func(t *testing.T) {
		writeTokens(board.DefaultResumeCompactTokens)
		st := State{Agent: "claude", ClaudeSessionID: claudeID}
		argv, err := d.command(harness.Get("claude"), &st, interactive, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if pos := positional(argv); len(pos) != 1 || pos[0] != compactPrompt {
			t.Errorf("positional prompt = %q, want [%q]; argv=%v", pos, compactPrompt, argv)
		}
	})

	t.Run("at threshold operator compacts then resumes", func(t *testing.T) {
		writeTokens(board.DefaultResumeCompactTokens)
		st := State{Agent: "claude", ClaudeSessionID: claudeID}
		plan, err := d.commandPlan(harness.Get("claude"), &st, operator, nil, "")
		if err != nil {
			t.Fatalf("commandPlan: %v", err)
		}
		if pos := positional(plan.argv); len(pos) != 1 || pos[0] != compactPrompt {
			t.Errorf("positional prompt = %q, want [%q]; argv=%v", pos, compactPrompt, plan.argv)
		}
		if plan.followUp != operatorResumePrompt {
			t.Errorf("followUp = %q, want %q", plan.followUp, operatorResumePrompt)
		}
	})

	t.Run("below threshold uses plain resume prompt", func(t *testing.T) {
		writeTokens(board.DefaultResumeCompactTokens - 1)
		st := State{Agent: "claude", ClaudeSessionID: claudeID}
		argv, err := d.command(harness.Get("claude"), &st, interactive, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if hasCompact(argv) || len(positional(argv)) != 0 {
			t.Errorf("interactive resume should have no positional prompt: %v", argv)
		}
		plan, err := d.commandPlan(harness.Get("claude"), &st, operator, nil, "")
		if err != nil {
			t.Fatalf("commandPlan: %v", err)
		}
		if pos := positional(plan.argv); len(pos) != 1 || pos[0] != operatorResumePrompt {
			t.Errorf("operator positional prompt = %q, want [%q]", pos, operatorResumePrompt)
		}
		if plan.followUp != "" {
			t.Errorf("below threshold followUp = %q, want empty", plan.followUp)
		}
	})

	t.Run("zero disables compaction", func(t *testing.T) {
		writeTokens(500000)
		st := State{Agent: "claude", ClaudeSessionID: claudeID}
		disabled := &board.Board{
			Version:  board.Version,
			Name:     "Test",
			Columns:  []string{"Backlog"},
			Director: &board.Director{ResumeCompactTokens: intPtr(0)},
		}
		argv, err := d.command(harness.Get("claude"), &st, disabled, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if hasCompact(argv) || len(positional(argv)) != 0 {
			t.Errorf("disabled compact should leave interactive resume with no prompt: %v", argv)
		}
		disabledOp := &board.Board{
			Version: board.Version, Name: "Test", Columns: []string{"Backlog"},
			Director: &board.Director{Mode: board.ModeOperator, ResumeCompactTokens: intPtr(0)},
		}
		plan, err := d.commandPlan(harness.Get("claude"), &st, disabledOp, nil, "")
		if err != nil {
			t.Fatalf("commandPlan: %v", err)
		}
		if pos := positional(plan.argv); len(pos) != 1 || pos[0] != operatorResumePrompt || plan.followUp != "" {
			t.Errorf("disabled compact operator = pos %q followUp %q; argv=%v", pos, plan.followUp, plan.argv)
		}
	})

	t.Run("missing transcript resumes normally", func(t *testing.T) {
		missing := "33333333-3333-4333-8333-333333333333"
		st := State{Agent: "claude", ClaudeSessionID: missing}
		argv, err := d.command(harness.Get("claude"), &st, operator, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if slices.Contains(argv, "--resume") || hasCompact(argv) {
			t.Errorf("missing transcript should fresh-start, not compact or resume: %v", argv)
		}
		if !slices.Contains(argv, operatorStartPrompt) || !slices.Contains(argv, "--session-id") {
			t.Errorf("missing transcript should use operator start prompt and --session-id: %v", argv)
		}
	})

	t.Run("agy resume unchanged", func(t *testing.T) {
		writeTokens(500000)
		st := State{Agent: "agy", AgyConversationID: agyID}
		plan, err := d.commandPlan(harness.Get("agy"), &st, operator, nil, "")
		if err != nil {
			t.Fatalf("commandPlan: %v", err)
		}
		if slices.Contains(plan.argv, compactPrompt) || plan.followUp != "" {
			t.Errorf("agy should not compact: argv=%v followUp=%q", plan.argv, plan.followUp)
		}
		if got, ok := flagValue(plan.argv, "-i"); !ok || got != operatorResumePrompt {
			t.Errorf("agy resume prompt = (%q, %v), want %q", got, ok, operatorResumePrompt)
		}
	})
}
