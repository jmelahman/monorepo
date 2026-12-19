package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestClaudeConfigDir(t *testing.T) {
	read := func(t *testing.T, p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	t.Run("seeds_from_home_once", func(t *testing.T) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"v":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		dir, err := ClaudeConfigDir(home)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(home, ".claude"); dir != want {
			t.Fatalf("dir = %q, want %q", dir, want)
		}
		seeded := filepath.Join(dir, ".claude.json")
		if got := read(t, seeded); got != `{"v":1}` {
			t.Fatalf("seeded = %q", got)
		}

		// A session's own writes survive later calls.
		if err := os.WriteFile(seeded, []byte(`{"v":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ClaudeConfigDir(home); err != nil {
			t.Fatal(err)
		}
		if got := read(t, seeded); got != `{"v":2}` {
			t.Fatalf("after second call = %q, want the session's copy", got)
		}
		leftovers, _ := filepath.Glob(filepath.Join(dir, ".claude.json.seed-*"))
		if len(leftovers) != 0 {
			t.Fatalf("temp files left: %v", leftovers)
		}
	})

	t.Run("no_home_config", func(t *testing.T) {
		home := t.TempDir()
		dir, err := ClaudeConfigDir(home)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".claude.json")); !os.IsNotExist(err) {
			t.Fatalf("expected no config file, stat err = %v", err)
		}
	})
}

func TestCodexBindsInDefaultHome(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "home")
	want := filepath.Join(dir, ".codex")
	var found bool
	if slices.Contains(HomeBinds(dir), want) {
		found = true
	}
	if !found {
		t.Errorf("HomeBinds(%q) = %v; missing %q for Codex auth, config and session rollouts", dir, HomeBinds(dir), want)
	}
}

func TestRestrictedStateHomeIsDedicatedAndSanitized(t *testing.T) {
	root := t.TempDir()
	a, err := RestrictedStateHome(root, "session-1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := RestrictedStateHome(root, "session-2")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatalf("distinct sandboxes share state home %q", a)
	}
	if an, err := RestrictedStateHome(root, "session-1"); err != nil || an != a {
		t.Fatalf("same key state home = %q, %v; want %q", an, err, a)
	}
	if info, err := os.Stat(a); err != nil || !info.IsDir() {
		t.Fatalf("state home %q not created: %v", a, err)
	}
	escaped, err := RestrictedStateHome(root, "../escape/../../x")
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(root, escaped)
	if err != nil {
		t.Fatal(err)
	}
	if rel == ".." || len(rel) > 3 && rel[:3] == ".."+string(filepath.Separator) {
		t.Fatalf("key escaped root: %q", escaped)
	}
}

func TestRestrictedStateKeysDoNotCollideAfterSanitizing(t *testing.T) {
	root := t.TempDir()
	pairs := [][2]string{
		{"staff-1-a/b", "staff-1-a_b"},
		{"staff-1-a/b", "staff-1-a_b-c8750d29"},
		{"lab-1-foo_", "lab-1-foo"},
		{"lab-1-foo_", "lab-1-foo-bdac1722"},
		{"session-1", "session-1-" + strings.Repeat("0", 64)},
		{"", "sandbox"},
	}
	for _, pair := range pairs {
		a, err := RestrictedStateHome(root, pair[0])
		if err != nil {
			t.Fatal(err)
		}
		b, err := RestrictedStateHome(root, pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if a == b {
			t.Fatalf("keys %q and %q share state home %q", pair[0], pair[1], a)
		}
	}
}

func TestArgsMountsStateHomeAtHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	state, err := RestrictedStateHome(t.TempDir(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	// Git config is re-mounted read-only so commits keep the user's identity.
	gitconfig := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(gitconfig, []byte("[user]\n\tname = Test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(home, ".ssh", "id_test")
	if err := os.MkdirAll(filepath.Dir(secret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	sb := &Sandbox{Spec: Spec{Dir: home, StateHome: state}}
	args, err := sb.Args([]string{"true"}, home)
	if err != nil {
		t.Fatal(err)
	}
	contains := func(want ...string) bool {
		for i := range args {
			if i+len(want) <= len(args) && slices.Equal(args[i:i+len(want)], want) {
				return true
			}
		}
		return false
	}
	if !contains("--bind", filepath.Clean(state), filepath.Clean(home)) {
		t.Fatalf("args %v missing state home mount", args)
	}
	if !contains("--ro-bind", gitconfig, filepath.Join(home, ".gitconfig")) {
		t.Fatalf("args %v missing read-only gitconfig bind", args)
	}
	for _, a := range args {
		if a == secret || a == filepath.Dir(secret) {
			t.Fatalf("args mounted private home path %q: %v", a, args)
		}
	}
}

func TestArgsFailsClosedWhenStateHomeMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	missing := filepath.Join(t.TempDir(), "missing-state-home")
	sb := &Sandbox{Spec: Spec{Dir: home, StateHome: missing}}
	args, err := sb.Args([]string{"true"}, home)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--bind", filepath.Clean(missing), filepath.Clean(home)}
	for i := range args {
		if i+len(want) <= len(args) && slices.Equal(args[i:i+len(want)], want) {
			return
		}
	}
	t.Fatalf("args %v skipped missing state home instead of failing closed", args)
}

func TestArgsFailsClosedWhenHomeUnavailable(t *testing.T) {
	t.Setenv("HOME", "")
	state, err := RestrictedStateHome(t.TempDir(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	sb := &Sandbox{Spec: Spec{Dir: state, StateHome: state}}
	args, err := sb.Args([]string{"true"}, state)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(string(filepath.Separator), "nonexistent-home")
	for i := 0; i+2 < len(args); i++ {
		if args[i] != "--bind" || args[i+2] != dest {
			continue
		}
		if args[i+1] == filepath.Clean(state) {
			t.Fatalf("args %v bound state home to unrelated destination %q", args, dest)
		}
		if _, err := os.Lstat(args[i+1]); !os.IsNotExist(err) {
			t.Fatalf("bind source %q exists (stat err = %v); bwrap would not fail closed", args[i+1], err)
		}
		return
	}
	t.Fatalf("args %v missing fail-closed bind to %q", args, dest)
}

func TestStateHostPathOutsideHomeUnavailable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	state := filepath.Join(t.TempDir(), "state")
	sb := &Spec{StateHome: state}
	out := filepath.Join(t.TempDir(), "outside")
	if got := sb.StateHostPath(out); got != "" {
		t.Fatalf("StateHostPath(outside) = %q; want unavailable", got)
	}
	if got, want := sb.StateHostPath(filepath.Join(home, "x")), filepath.Join(state, "x"); got != want {
		t.Fatalf("StateHostPath(under home) = %q; want %q", got, want)
	}
}

func TestRestrictedBindsOverlappingHomeFailClosed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stateHome := filepath.Join(t.TempDir(), "state")
	linkDir := t.TempDir()
	link := filepath.Join(linkDir, "home-link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	ancestor := filepath.Dir(home)

	tests := []struct {
		name string
		bind string
	}{
		{"home", home},
		{"ancestor", ancestor},
		{"symlink_to_home", link},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec := Spec{Dir: t.TempDir(), StateHome: stateHome, Binds: []string{tc.bind}}
			if err := spec.Validate(); err == nil {
				t.Fatalf("Spec.Validate accepted bind %q overlapping $HOME %q", tc.bind, home)
			}
			sb := &Sandbox{Spec: spec}
			if _, err := sb.Args([]string{"true"}, spec.Dir); err == nil {
				t.Fatalf("Args accepted bind %q overlapping $HOME %q", tc.bind, home)
			}
			if _, err := sb.StartPTY([]string{"true"}, spec.Dir, nil); err == nil {
				t.Fatalf("StartPTY accepted bind %q overlapping $HOME %q", tc.bind, home)
			}
		})
	}

	// Read-only binds must be rejected the same way.
	spec := Spec{Dir: t.TempDir(), StateHome: stateHome, ROBinds: []string{home}}
	if err := spec.Validate(); err == nil {
		t.Fatal("Spec.Validate accepted ro_bind equal to $HOME")
	}
	// A descendant of $HOME is allowed.
	descendant := filepath.Join(home, "project")
	spec = Spec{Dir: t.TempDir(), StateHome: stateHome, Binds: []string{descendant}}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Spec.Validate rejected descendant bind %q: %v", descendant, err)
	}
}
