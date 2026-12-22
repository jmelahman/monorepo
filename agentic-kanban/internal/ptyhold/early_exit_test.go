package ptyhold

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/testenv"
)

func TestHolderEarlyExitReportsProgramAndRedactsOutput(t *testing.T) {
	dir := testenv.ShortSocketDir(t)
	specPath := filepath.Join(dir, "spec.json")
	errPath := filepath.Join(dir, "error.txt")
	const secret = "super-secret-board-token-123"
	spec := LaunchSpec{
		Argv:     []string{"sh", "-c", `printf 'token=%s\n' "$BOARD_TOKEN" >&2; printf 'bwrap: execvp /missing/agent: No such file or directory\n' >&2; exit 127`},
		Program:  "/missing/agent",
		Env:      []string{"BOARD_TOKEN=" + secret, "PATH=" + os.Getenv("PATH")},
		SockPath: filepath.Join(dir, "holder.sock"),
		ErrPath:  errPath,
		Cols:     80,
		Rows:     24,
		Meta:     Meta{SessionID: 1, Kind: "agent"},
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(specPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Run(specPath); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgRaw, err := os.ReadFile(errPath)
	if err != nil {
		t.Fatalf("read errPath: %v", err)
	}
	msg := string(msgRaw)
	for _, want := range []string{"/missing/agent", "status 127", "bwrap: execvp /missing/agent: No such file or directory", "[redacted]"} {
		if !strings.Contains(msg, want) {
			t.Errorf("holder error %q does not mention %q", msg, want)
		}
	}
	if strings.Contains(msg, secret) {
		t.Errorf("holder error leaked an environment secret: %q", msg)
	}
}

func TestStartHolderExitsBeforeListeningNamesProgram(t *testing.T) {
	program := "/some/path/missing-agent"
	_, _, err := Start(testenv.ShortSocketDir(t), StartOptions{
		Argv:      []string{program},
		Program:   program,
		NoSystemd: true,
		HolderCmd: []string{"sh", "-c", "exit 0"},
		Meta:      Meta{SessionID: 1, Kind: "agent"},
	})
	if err == nil {
		t.Fatal("Start succeeded after holder exited")
	}
	for _, want := range []string{program, "pty holder exited before listening"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Start error %q does not mention %q", err, want)
		}
	}
}
