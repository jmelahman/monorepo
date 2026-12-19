package director

import (
	"database/sql"
	"encoding/binary"
	"encoding/json"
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
	// agy has no --autocompact flag; the cap is enforced by a fresh-id
	// handover at resume instead.
	if slices.Contains(argv, "--autocompact") {
		t.Errorf("unexpected --autocompact in agy argv: %v", argv)
	}
	if _, ok := flagValue(argv, "-i"); !ok {
		t.Errorf("expected fresh agy start prompt via -i: %v", argv)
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
	const skillBody = "# Direct the board\n\nYou are the director."
	if !isServerPrompt(skillBody + "\n\n" + startPrompt) {
		t.Error("isServerPrompt missed startup prompt with embedded skill")
	}
	if !isServerPrompt(skillBody + "\n\n" + operatorStartPrompt + " You also direct these projects' boards: x") {
		t.Error("isServerPrompt missed startup prompt with embedded skill and projects note")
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
				plan, err := d.commandPlan(harness.Get("claude"), &st, fb, nil, root, "", nil)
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
		plan, err := d.commandPlan(harness.Get("claude"), &st, fb, nil, badRoot, "", nil)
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
		plan, err := d.commandPlan(harness.Get("agy"), &st, fb, nil, root, "", nil)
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

func TestCommandOpencode(t *testing.T) {
	d := New(Config{})
	skill, err := os.ReadFile(filepath.Join("..", "skills", "director-operator", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ := strings.Cut(strings.TrimPrefix(string(skill), "---\n"), "\n---\n")
	body = strings.TrimSpace(body)

	t.Run("fresh interactive", func(t *testing.T) {
		st := State{Agent: "opencode"}
		fb := &board.Board{Version: board.Version, Name: "Test", Columns: []string{"Backlog"}}
		argv, err := d.command(harness.Get("opencode"), &st, fb, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if !slices.Contains(argv, "--standalone") || !slices.Contains(argv, "--auto") {
			t.Errorf("opencode director argv missing flags: %v", argv)
		}
		if id, ok := flagValue(argv, "--session"); !ok || !strings.HasPrefix(id, "ses_") {
			t.Errorf("--session = (%q, %v), want a ses_ id in %v", id, ok, argv)
		} else if st.OpencodeSessionID != id {
			t.Errorf("saved session id = %q, want %q", st.OpencodeSessionID, id)
		}
		prompt, ok := flagValue(argv, "--prompt")
		if !ok || !strings.Contains(prompt, startPrompt) || !strings.Contains(prompt, "Never start worker sessions") {
			t.Errorf("--prompt = (%q, %v); want the interactive skill and start prompt", prompt, ok)
		}
	})

	t.Run("fresh operator", func(t *testing.T) {
		st := State{Agent: "opencode"}
		fb := &board.Board{
			Version:  board.Version,
			Name:     "Test",
			Columns:  []string{"Backlog"},
			Director: &board.Director{Mode: board.ModeOperator},
		}
		argv, err := d.command(harness.Get("opencode"), &st, fb, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		prompt, ok := flagValue(argv, "--prompt")
		if !ok || !strings.Contains(prompt, operatorStartPrompt) || !strings.Contains(prompt, body) {
			t.Errorf("operator opencode prompt missing skill or start prompt: %q", prompt)
		}
	})

	t.Run("resume", func(t *testing.T) {
		dataHome := t.TempDir()
		t.Setenv("XDG_DATA_HOME", dataHome)
		dbPath := harness.OpencodeDBPath()
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", "file:"+dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`CREATE TABLE session_v2 (id text PRIMARY KEY)`); err != nil {
			t.Fatal(err)
		}
		id := "ses_resume"
		if _, err := db.Exec(`INSERT INTO session_v2 (id) VALUES (?)`, id); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()

		fb := &board.Board{Version: board.Version, Name: "Test", Columns: []string{"Backlog"}}
		st := State{Agent: "opencode", OpencodeSessionID: id}
		argv, err := d.command(harness.Get("opencode"), &st, fb, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if got, ok := flagValue(argv, "--session"); !ok || got != id {
			t.Errorf("--session = (%q, %v), want %q in %v", got, ok, id, argv)
		}
		if slices.Contains(argv, "--prompt") {
			t.Errorf("interactive resume should not pass --prompt: %v", argv)
		}

		fb.Director = &board.Director{Mode: board.ModeOperator}
		argv, err = d.command(harness.Get("opencode"), &st, fb, nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if got, ok := flagValue(argv, "--prompt"); !ok || got != operatorResumePrompt {
			t.Errorf("operator resume --prompt = (%q, %v), want %q", got, ok, operatorResumePrompt)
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

func agyProtoField(num int, payload []byte) []byte {
	out := binary.AppendUvarint(nil, uint64(num<<3|2))
	out = binary.AppendUvarint(out, uint64(len(payload)))
	return append(out, payload...)
}

func TestCommandResumeHandover(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	// OpenCode fixture.
	openPath := harness.OpencodeDBPath()
	if err := os.MkdirAll(filepath.Dir(openPath), 0o755); err != nil {
		t.Fatal(err)
	}
	openDB, err := sql.Open("sqlite", "file:"+openPath)
	if err != nil {
		t.Fatal(err)
	}
	defer openDB.Close()
	for _, stmt := range []string{
		`CREATE TABLE session_v2 (id text PRIMARY KEY)`,
		`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, data text NOT NULL)`,
		`CREATE TABLE session_part (message_id text NOT NULL, session_id text NOT NULL, ordinal integer NOT NULL, type text NOT NULL, data text NOT NULL)`,
	} {
		if _, err := openDB.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	writeOpen := func(id, text string) {
		t.Helper()
		data, err := json.Marshal(map[string]string{"text": text})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := openDB.Exec(`INSERT INTO session_v2 (id) VALUES (?)`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := openDB.Exec(`INSERT INTO session_message VALUES (?, ?, 'user', 1, ?)`, id+"-m", id, string(data)); err != nil {
			t.Fatal(err)
		}
	}

	// Antigravity fixture.
	agyDir := filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(agyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAgy := func(id, text string) {
		t.Helper()
		path := filepath.Join(agyDir, id+".db")
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`CREATE TABLE steps (idx integer PRIMARY KEY, step_type integer NOT NULL, step_payload blob NOT NULL)`); err != nil {
			t.Fatal(err)
		}
		user := agyProtoField(19, agyProtoField(2, []byte(text)))
		if _, err := db.Exec(`INSERT INTO steps VALUES (0, 14, ?)`, user); err != nil {
			t.Fatal(err)
		}
	}

	const marker = "recent handover marker"
	large := marker + " " + strings.Repeat("x", 400000)
	small := "small conversation"

	capped := func(mode string) *board.Board {
		return &board.Board{
			Version:  board.Version,
			Name:     "Test",
			Columns:  []string{"Backlog"},
			Director: &board.Director{Mode: mode, AutocompactTokens: board.MinAutocompactTokens},
		}
	}

	d := New(Config{})

	t.Run("under threshold opencode resumes old id", func(t *testing.T) {
		const id = "ses_under"
		writeOpen(id, small)
		st := State{Agent: "opencode", OpencodeSessionID: id}
		argv, err := d.command(harness.Get("opencode"), &st, capped(board.ModeInteractive), nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if st.OpencodeSessionID != id {
			t.Errorf("saved id = %q, want %q", st.OpencodeSessionID, id)
		}
		if got, ok := flagValue(argv, "--session"); !ok || got != id {
			t.Errorf("--session = (%q, %v), want %q in %v", got, ok, id, argv)
		}
		if slices.Contains(argv, "--prompt") {
			t.Errorf("interactive resume should not pass --prompt: %v", argv)
		}
	})

	t.Run("over threshold opencode starts fresh with handover", func(t *testing.T) {
		const id = "ses_over"
		writeOpen(id, large)
		st := State{Agent: "opencode", OpencodeSessionID: id}
		argv, err := d.command(harness.Get("opencode"), &st, capped(board.ModeInteractive), nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if st.OpencodeSessionID == id || !strings.HasPrefix(st.OpencodeSessionID, "ses_") {
			t.Errorf("saved id = %q, want a fresh ses_ id", st.OpencodeSessionID)
		}
		if got, ok := flagValue(argv, "--session"); !ok || got != st.OpencodeSessionID {
			t.Errorf("--session = (%q, %v), want fresh %q in %v", got, ok, st.OpencodeSessionID, argv)
		}
		if slices.Contains(argv, id) {
			t.Errorf("old session id %q should not appear in argv: %v", id, argv)
		}
		got, ok := flagValue(argv, "--prompt")
		if !ok || !strings.Contains(got, startPrompt) || !strings.Contains(got, marker) || !strings.Contains(got, "handover") {
			t.Errorf("--prompt missing start prompt or handover marker: %q", got)
		}
	})

	t.Run("over threshold operator opencode keeps resume prompt", func(t *testing.T) {
		const id = "ses_over_op"
		writeOpen(id, large)
		st := State{Agent: "opencode", OpencodeSessionID: id}
		argv, err := d.command(harness.Get("opencode"), &st, capped(board.ModeOperator), nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		got, ok := flagValue(argv, "--prompt")
		if !ok || !strings.Contains(got, operatorStartPrompt) || !strings.Contains(got, operatorResumePrompt) || !strings.Contains(got, marker) {
			t.Errorf("--prompt missing operator prompts or handover marker: %q", got)
		}
	})

	t.Run("under threshold agy resumes old id", func(t *testing.T) {
		const id = "agy-under"
		writeAgy(id, small)
		st := State{Agent: "agy", AgyConversationID: id}
		argv, err := d.command(harness.Get("agy"), &st, capped(board.ModeInteractive), nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if st.AgyConversationID != id {
			t.Errorf("saved id = %q, want %q", st.AgyConversationID, id)
		}
		if got, ok := flagValue(argv, "--conversation"); !ok || got != id {
			t.Errorf("--conversation = (%q, %v), want %q in %v", got, ok, id, argv)
		}
		if slices.Contains(argv, "-i") {
			t.Errorf("interactive agy resume should not pass -i: %v", argv)
		}
	})

	t.Run("over threshold agy starts fresh with handover", func(t *testing.T) {
		const id = "agy-over"
		writeAgy(id, large)
		st := State{Agent: "agy", AgyConversationID: id}
		argv, err := d.command(harness.Get("agy"), &st, capped(board.ModeInteractive), nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if st.AgyConversationID != "" {
			t.Errorf("saved id = %q, want cleared for findAgy to refill", st.AgyConversationID)
		}
		if slices.Contains(argv, "--conversation") || slices.Contains(argv, id) {
			t.Errorf("over-threshold agy should not resume old id: %v", argv)
		}
		got, ok := flagValue(argv, "-i")
		if !ok || !strings.Contains(got, startPrompt) || !strings.Contains(got, marker) || !strings.Contains(got, "handover") {
			t.Errorf("-i missing start prompt or handover marker: %q", got)
		}
	})

	t.Run("over threshold operator agy keeps resume prompt", func(t *testing.T) {
		const id = "agy-over-op"
		writeAgy(id, large)
		st := State{Agent: "agy", AgyConversationID: id}
		argv, err := d.command(harness.Get("agy"), &st, capped(board.ModeOperator), nil)
		if err != nil {
			t.Fatalf("command: %v", err)
		}
		if slices.Contains(argv, "--conversation") {
			t.Errorf("over-threshold agy should not resume old id: %v", argv)
		}
		got, ok := flagValue(argv, "-i")
		if !ok || !strings.Contains(got, operatorStartPrompt) || !strings.Contains(got, operatorResumePrompt) || !strings.Contains(got, marker) {
			t.Errorf("-i missing operator prompts or handover marker: %q", got)
		}
	})
}

func TestAutostartDecision(t *testing.T) {
	off := false
	operator := board.Director{Mode: board.ModeOperator}
	interactive := board.Director{Mode: board.ModeInteractive}
	optOut := board.Director{Mode: board.ModeOperator, Autostart: &off}
	for _, tc := range []struct {
		name string
		in   autostartInput
		want autostartAction
	}{
		{"enabled director resumes", autostartInput{Saved: true, Enabled: true, Limits: interactive, Ordinary: true}, autostartResume},
		{"enabled operator director resumes", autostartInput{Saved: true, Enabled: true, Limits: operator, Ordinary: true}, autostartResume},
		{"autostart false skips a resume", autostartInput{Saved: true, Enabled: true, Limits: optOut, Ordinary: true}, autostartSkip},
		{"autostart false skips a fresh start", autostartInput{Limits: optOut, Ordinary: true}, autostartSkip},
		{"already running is not started twice", autostartInput{Saved: true, Enabled: true, Limits: operator, Running: true, Ordinary: true}, autostartSkip},
		{"running fresh board is not started twice", autostartInput{Limits: operator, Running: true, Ordinary: true}, autostartSkip},
		{"paused starts nothing", autostartInput{Saved: true, Enabled: true, Limits: operator, Paused: true, Ordinary: true}, autostartSkip},
		{"stopped by hand stays stopped", autostartInput{Saved: true, Limits: operator, Ordinary: true}, autostartSkip},
		{"new operator board starts fresh", autostartInput{Limits: operator, Ordinary: true}, autostartFresh},
		{"new interactive board waits for a manual start", autostartInput{Limits: interactive, Ordinary: true}, autostartSkip},
		{"server-kept board is not started fresh", autostartInput{Limits: operator}, autostartSkip},
		{"project of a running root director is not started fresh", autostartInput{Limits: operator, Ordinary: true, RootRunning: true}, autostartSkip},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := autostartDecision(tc.in); got != tc.want {
				t.Fatalf("autostartDecision(%+v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestAutostartEnabledDefaultsTrue(t *testing.T) {
	off, on := false, true
	if !(board.Director{}).AutostartEnabled() {
		t.Error("unset autostart should default to true")
	}
	if !(board.Director{Autostart: &on}).AutostartEnabled() {
		t.Error("autostart = true should be enabled")
	}
	if (board.Director{Autostart: &off}).AutostartEnabled() {
		t.Error("autostart = false should be disabled")
	}
}
