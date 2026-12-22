package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestProgram(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestPTYCommandRejectsProgramHiddenByRestrictedHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stateHome, err := RestrictedStateHome(t.TempDir(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(home, ".local", "share", "kanban", "agents", "claude")
	writeTestProgram(t, program)
	sb := &Sandbox{Spec: Spec{
		Dir:       home,
		StateHome: stateHome,
	}}

	_, _, _, err = sb.PTYCommand([]string{program, "--version"}, home, nil)
	if err == nil {
		t.Fatal("PTYCommand accepted a program hidden by the restricted state home")
	}
	for _, want := range []string{program, "restricted", stateHome} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if _, err := sb.StartPTY([]string{program}, home, nil); err == nil {
		t.Fatal("StartPTY accepted a hidden program")
	} else if !strings.Contains(err.Error(), program) {
		t.Errorf("StartPTY error %q does not name the program path", err)
	}

	// The same path backed inside the dedicated state home is visible and
	// accepted.
	rel, err := filepath.Rel(home, program)
	if err != nil {
		t.Fatal(err)
	}
	writeTestProgram(t, filepath.Join(stateHome, rel))
	if _, _, _, err := sb.PTYCommand([]string{program}, home, nil); err != nil {
		t.Fatalf("PTYCommand rejected program present in the state home: %v", err)
	}
}

func TestPTYCommandMissingDirectProgramNamesPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-agent")
	sb := &Sandbox{Spec: Spec{Dir: t.TempDir(), Direct: true}}
	_, _, _, err := sb.PTYCommand([]string{missing}, "", nil)
	if err == nil {
		t.Fatal("PTYCommand accepted a missing program")
	}
	for _, want := range []string{missing, "not executable"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
