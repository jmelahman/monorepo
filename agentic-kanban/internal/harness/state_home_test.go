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
	if got := ClaudeTranscriptFor(stateHome, id); got != claudePath {
		t.Fatalf("ClaudeTranscriptFor = %q; want %q", got, claudePath)
	}
	if got := ClaudeTranscriptFor("", id); got != "" {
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
