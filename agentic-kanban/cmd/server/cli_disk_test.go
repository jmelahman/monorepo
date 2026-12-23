package server

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Approving is the user's: a session is refused and writes nothing.
func TestDiskAllowRefusesSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("KANBAN_CONFIG", "")
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".board"), 0o755); err != nil {
		t.Fatal(err)
	}
	board := `{"version":1,"name":"b","columns":["Backlog"],"clearable":[{"name":"c","path":"~/.cache/x/*"}]}`
	if err := os.WriteFile(filepath.Join(root, ".board", "board.json"), []byte(board), 0o644); err != nil {
		t.Fatal(err)
	}
	approvals := filepath.Join(home, ".config", "kanban", "clearable.json")
	allow := func() error {
		cmd := diskCmd()
		cmd.SetArgs([]string{"allow", root})
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		return cmd.Execute()
	}

	for _, v := range []string{"KANBAN_SESSION_ID", "KANBAN_ACTOR"} {
		t.Setenv("KANBAN_SESSION_ID", "")
		t.Setenv("KANBAN_ACTOR", "")
		t.Setenv(v, "x")
		if err := allow(); err == nil {
			t.Fatalf("allowed with %s set", v)
		}
		if _, err := os.Stat(approvals); !os.IsNotExist(err) {
			t.Fatalf("approvals written: %v", err)
		}
	}
	t.Setenv("KANBAN_ACTOR", "")
	if err := allow(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(approvals); err != nil {
		t.Fatal(err)
	}
}
