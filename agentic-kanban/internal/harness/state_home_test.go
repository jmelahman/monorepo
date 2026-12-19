package harness

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStateHomeAwareHarnessLookups(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stateHome := filepath.Join(t.TempDir(), "home")

	const id = "abcdef01-2345-6789-abcd-0123456789ab"
	claudeDir := filepath.Join(stateHome, ".claude", "projects", "-workspace")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(claudeDir, id+".jsonl")
	if err := os.WriteFile(claudePath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ClaudeTranscriptFor(stateHome, nil, id); got != claudePath {
		t.Fatalf("ClaudeTranscriptFor = %q; want %q", got, claudePath)
	}
	if got := ClaudeTranscriptFor("", nil, id); got != "" {
		t.Fatalf("ClaudeTranscriptFor(\"\") = %q; want host lookup miss", got)
	}

	agyDir := filepath.Join(stateHome, ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(agyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	agyPath := filepath.Join(agyDir, "conv-1.db")
	if err := os.WriteFile(agyPath, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := AgyConversationFor(stateHome, "conv-1"); got != agyPath {
		t.Fatalf("AgyConversationFor = %q; want %q", got, agyPath)
	}
	if !AgyIDsFor(stateHome)["conv-1"] {
		t.Fatal("AgyIDsFor missed state home conversation")
	}
	if got := AgyNewFor(stateHome, map[string]bool{}, time.Now().Add(-time.Hour)); got != "conv-1" {
		t.Fatalf("AgyNewFor = %q; want conv-1", got)
	}

	t.Setenv("XDG_DATA_HOME", "")
	wantDB := filepath.Join(stateHome, ".local", "share", "opencode", "opencode.db")
	if got := OpencodeDBPathFor(stateHome, nil); got != wantDB {
		t.Fatalf("OpencodeDBPathFor = %q; want %q", got, wantDB)
	}
}

func TestOpencodeDBPathRestrictedEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stateHome := filepath.Join(t.TempDir(), "state")

	t.Run("host XDG_DATA_HOME outside home is unavailable", func(t *testing.T) {
		t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "host-data"))
		if got := OpencodeDBPathFor(stateHome, nil); got != "" {
			t.Fatalf("OpencodeDBPathFor outside home = %q; want unavailable", got)
		}
	})

	t.Run("sandbox env override under home maps into state home", func(t *testing.T) {
		t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "host-data"))
		inside := filepath.Join(home, "custom-data")
		want := filepath.Join(stateHome, "custom-data", "opencode", "opencode.db")
		if got := OpencodeDBPathFor(stateHome, map[string]string{"XDG_DATA_HOME": inside}); got != want {
			t.Fatalf("OpencodeDBPathFor override = %q; want %q", got, want)
		}
	})

	t.Run("sandbox env override outside home is unavailable", func(t *testing.T) {
		t.Setenv("XDG_DATA_HOME", "")
		outside := filepath.Join(t.TempDir(), "outside")
		if got := OpencodeDBPathFor(stateHome, map[string]string{"XDG_DATA_HOME": outside}); got != "" {
			t.Fatalf("OpencodeDBPathFor outside override = %q; want unavailable", got)
		}
	})

	t.Run("empty sandbox override falls back to default under home", func(t *testing.T) {
		t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "host-data"))
		want := filepath.Join(stateHome, ".local", "share", "opencode", "opencode.db")
		if got := OpencodeDBPathFor(stateHome, map[string]string{"XDG_DATA_HOME": ""}); got != want {
			t.Fatalf("OpencodeDBPathFor empty override = %q; want %q", got, want)
		}
	})
}

func TestClaudeStateDirRestrictedOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stateHome := filepath.Join(t.TempDir(), "state")
	const id = "abcdef01-2345-6789-abcd-0123456789ab"

	writeTranscript := func(dir string) string {
		t.Helper()
		project := filepath.Join(dir, "projects", "-workspace")
		if err := os.MkdirAll(project, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(project, id+".jsonl")
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	defaultPath := writeTranscript(filepath.Join(stateHome, ".claude"))
	if got := ClaudeTranscriptFor(stateHome, nil, id); got != defaultPath {
		t.Fatalf("ClaudeTranscriptFor(default) = %q; want %q", got, defaultPath)
	}

	customInside := filepath.Join(home, ".claude-custom")
	customState := filepath.Join(stateHome, ".claude-custom")
	customPath := writeTranscript(customState)
	env := map[string]string{"CLAUDE_CONFIG_DIR": customInside}
	if got := ClaudeTranscriptFor(stateHome, env, id); got != customPath {
		t.Fatalf("ClaudeTranscriptFor(override under home) = %q; want %q", got, customPath)
	}

	// The server's CLAUDE_CONFIG_DIR must not steer a restricted lookup.
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude-host"))
	if got := ClaudeTranscriptFor(stateHome, nil, id); got != defaultPath {
		t.Fatalf("ClaudeTranscriptFor ignored sandbox env and read host config = %q; want %q", got, defaultPath)
	}

	// An override outside $HOME is unavailable, even when ~/.claude has a
	// matching transcript: never fall back to another directory.
	outside := filepath.Join(t.TempDir(), "outside-claude")
	if got := ClaudeTranscriptFor(stateHome, map[string]string{"CLAUDE_CONFIG_DIR": outside}, id); got != "" {
		t.Fatalf("ClaudeTranscriptFor(override outside home) = %q; want unavailable", got)
	}
	if got := ClaudeStateDir(stateHome, map[string]string{"CLAUDE_CONFIG_DIR": outside}); got != "" {
		t.Fatalf("ClaudeStateDir(override outside home) = %q; want unavailable", got)
	}
	if got := ClaudeStateDir(stateHome, env); got != customState {
		t.Fatalf("ClaudeStateDir(override under home) = %q; want %q", got, customState)
	}
}

func TestCodexStateHomeRestrictedIgnoresHostCODEXHOME(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	hostCodex := filepath.Join(t.TempDir(), "host-codex")
	t.Setenv("CODEX_HOME", hostCodex)
	stateHome := filepath.Join(t.TempDir(), "state")

	if got, want := CodexStateHome(stateHome, nil), filepath.Join(stateHome, ".codex"); got != want {
		t.Fatalf("CodexStateHome(default) = %q; want %q (must ignore host CODEX_HOME %q)", got, want, hostCodex)
	}
	custom := filepath.Join(home, "custom-codex")
	if got, want := CodexStateHome(stateHome, map[string]string{"CODEX_HOME": custom}), filepath.Join(stateHome, "custom-codex"); got != want {
		t.Fatalf("CodexStateHome(override under home) = %q; want %q", got, want)
	}
	if got := CodexStateHome(stateHome, map[string]string{"CODEX_HOME": hostCodex}); got != "" {
		t.Fatalf("CodexStateHome(override outside home) = %q; want unavailable", got)
	}
	if got := CodexStateHome("", nil); got != hostCodex {
		t.Fatalf("CodexStateHome(default profile) = %q; want host %q", got, hostCodex)
	}
	t.Setenv("HOME", "")
	if got := CodexStateHome(stateHome, nil); got != "" {
		t.Fatalf("CodexStateHome(no host home) = %q; want unavailable", got)
	}
}

func TestCodexHelpersIgnoreEmptyHome(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	// A relative sessions tree would be read if an empty home were joined
	// into "sessions/...".
	relDay := filepath.Join("sessions", time.Now().UTC().Format("2006/01/02"))
	if err := os.MkdirAll(relDay, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relDay, "rollout-empty-home.jsonl"), []byte(`{"type":"session_meta","payload":{"id":"x","cwd":"/tmp"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CodexRollouts(""); len(got) != 0 {
		t.Fatalf("CodexRollouts(\"\") = %v; want empty", got)
	}
	if got := CodexNewRollout("", nil, time.Now().Add(-time.Hour), ""); got != "" {
		t.Fatalf("CodexNewRollout(\"\") = %q; want empty", got)
	}
	if path, off := CodexLatestRollout("", ""); path != "" || off != 0 {
		t.Fatalf("CodexLatestRollout(\"\") = %q, %d; want empty", path, off)
	}
	if dirs := codexRecentDayDirs("", time.Now()); len(dirs) != 0 {
		t.Fatalf("codexRecentDayDirs(\"\") = %v; want empty", dirs)
	}
}
