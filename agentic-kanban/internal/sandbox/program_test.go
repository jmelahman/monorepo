package sandbox

import (
	"fmt"
	"os"
	"os/exec"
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

func TestNixDevelopAllowsBareProgramName(t *testing.T) {
	const program = "kanban-devshell-only-program-9f3c"
	if _, err := exec.LookPath(program); err == nil {
		t.Skipf("%s is unexpectedly on the host PATH", program)
	}
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct=%v", direct), func(t *testing.T) {
			dir := t.TempDir()
			sb := &Sandbox{Spec: Spec{Dir: dir, Direct: direct, NixDevelop: ".#default"}}
			if _, _, _, err := sb.PTYCommand([]string{program, "--version"}, dir, []string{"PATH=" + t.TempDir()}); err != nil {
				t.Fatalf("PTYCommand rejected a devShell-provided bare program: %v", err)
			}
		})
	}
}

func TestSandboxMountsMatchArgsDefaultProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, rel := range []string{".gitconfig", ".config/opencode/opencode.json", ".local/bin/tool", ".cargo/config.toml", ".rustup/toolchains/x"} {
		writeMountTestFile(t, filepath.Join(home, filepath.FromSlash(rel)))
	}
	kanbanTarget := filepath.Join(home, ".local", "share", "kanban", "bin", "kanban-server")
	writeMountTestFile(t, kanbanTarget)
	if err := os.Chmod(kanbanTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(kanbanTarget, filepath.Join(home, ".local", "bin", "kanban")); err != nil {
		t.Fatal(err)
	}
	preRODir := t.TempDir()
	bindDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(bindDir, 0o700); err != nil {
		t.Fatal(err)
	}
	roDir := t.TempDir()
	sb := &Sandbox{Spec: Spec{
		Dir:        t.TempDir(),
		PreROBinds: []string{preRODir, filepath.Join(t.TempDir(), "missing-pre-ro")},
		Binds:      []string{bindDir},
		ROBinds:    []string{roDir},
	}}
	argv, err := sb.Args([]string{"true"}, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseMountArgs(argv)
	if err != nil {
		t.Fatal(err)
	}
	want := sb.sandboxMounts()
	if len(got) != len(want) {
		t.Fatalf("Args mounts = %v, sandboxMounts = %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("mount %d = %+v, sandboxMounts = %+v", i, got[i], want[i])
		}
	}
}

func TestSandboxMountsMatchArgs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stateHome := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateHome, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{".gitconfig", ".config/git/config"} {
		writeMountTestFile(t, filepath.Join(home, filepath.FromSlash(rel)))
	}
	if err := os.MkdirAll(filepath.Join(home, ".config", "git", "ignore"), 0o755); err != nil {
		t.Fatal(err)
	}
	bindDir := t.TempDir()
	roDir := t.TempDir()
	sb := &Sandbox{Spec: Spec{
		Dir:       t.TempDir(),
		StateHome: stateHome,
		Binds:     []string{bindDir, filepath.Join(t.TempDir(), "missing-bind")},
		ROBinds:   []string{roDir, filepath.Join(t.TempDir(), "missing-ro-bind")},
	}}
	argv, err := sb.Args([]string{"true"}, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseMountArgs(argv)
	if err != nil {
		t.Fatal(err)
	}
	want := sb.sandboxMounts()
	if len(got) != len(want) {
		t.Fatalf("Args mounts = %v, sandboxMounts = %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("mount %d = %+v, sandboxMounts = %+v", i, got[i], want[i])
		}
	}
}

func writeMountTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func parseMountArgs(argv []string) ([]mountOverlay, error) {
	if len(argv) == 0 || argv[0] != "bwrap" {
		return nil, fmt.Errorf("argv does not start with bwrap: %v", argv)
	}
	var mounts []mountOverlay
	for i := 1; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--" || arg == "--chdir" {
			break
		}
		need := func(n int) ([]string, error) {
			if i+n >= len(argv) {
				return nil, fmt.Errorf("missing arguments after %s in %v", arg, argv)
			}
			vals := argv[i+1 : i+1+n]
			i += n
			return vals, nil
		}
		switch arg {
		case "--ro-bind", "--bind", "--dev-bind":
			vals, err := need(2)
			if err != nil {
				return nil, err
			}
			mounts = append(mounts, mountOverlay{dest: filepath.Clean(vals[1]), source: filepath.Clean(vals[0])})
		case "--proc", "--tmpfs":
			vals, err := need(1)
			if err != nil {
				return nil, err
			}
			mounts = append(mounts, mountOverlay{dest: filepath.Clean(vals[0]), synthetic: true})
		}
	}
	return mounts, nil
}
