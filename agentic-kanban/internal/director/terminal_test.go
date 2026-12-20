package director

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

func TestBoardShellHistoryEnvUsesWritableBind(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	ctx := context.Background()

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	b := &db.Board{Name: "Shell History", Slug: "shell-history", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(store, nil)
	d := New(Config{Store: store, Sessions: sessions, StateDir: t.TempDir()})

	sb, _, err := d.boardShellSandbox(ctx, b.ID)
	if err != nil {
		t.Fatalf("boardShellSandbox: %v", err)
	}
	hist := sb.Spec.Env["HISTFILE"]
	if hist == "" {
		t.Fatal("board shell env has no HISTFILE")
	}
	if hist == filepath.Join(home, ".zsh_history") {
		t.Fatalf("HISTFILE = %q; must not point at the read-only ~/.zsh_history", hist)
	}
	dir := filepath.Dir(hist)
	if dir == home {
		t.Fatalf("HISTFILE = %q; must not live directly in $HOME", hist)
	}
	if !slices.Contains(sb.Spec.Binds, dir) {
		t.Fatalf("HISTFILE dir %q is not a sandbox bind (binds: %v)", dir, sb.Spec.Binds)
	}
	rel, err := filepath.Rel(dir, hist)
	if err != nil || rel == ".." || filepath.IsAbs(rel) || rel == "." {
		t.Fatalf("HISTFILE %q is not inside bind %q", hist, dir)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("HISTFILE dir %q: %v", dir, err)
	}
	if err := os.WriteFile(hist, []byte("echo ok\n"), 0o600); err != nil {
		t.Fatalf("write HISTFILE %q: %v", hist, err)
	}

	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not available")
	}
	// The user's .zshrc and .zlogin point HISTFILE back at ~/.zsh_history,
	// which is read-only in the sandbox; the board shell's ZDOTDIR wrappers
	// must win for the shell, login startup, and nested zsh.
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("HISTFILE=$HOME/.zsh_history\nHISTSIZE=100\nSAVEHIST=100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".zlogin"), []byte("HISTFILE=$HOME/.zsh_history\nexport KANBAN_ZLOGIN_LOADED=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".zsh_history"), []byte("old-host-history\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hist); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0o700) })

	env := boardShellZshEnv(home, sb.Spec.Env)
	session1Input := strings.Join([]string{
		`print -r -- "HISTPATH:$HISTFILE"`,
		`print -s first-session-cmd`,
		`printf '%s\n' 'print -r -- "NEST_HISTPATH:$HISTFILE"' 'print -s nested-session-cmd' 'exit' | zsh -i`,
		`exit`,
	}, "\n") + "\n"
	out1, stderr1 := runZsh(t, zsh, []string{"-i"}, env, session1Input)
	if !strings.Contains(out1, "HISTPATH:"+hist) {
		t.Fatalf("effective HISTFILE: want %q\nstdout: %s\nstderr: %s", hist, out1, stderr1)
	}
	if !strings.Contains(out1, "NEST_HISTPATH:"+hist) {
		t.Fatalf("nested zsh effective HISTFILE: want %q\nstdout: %s\nstderr: %s", hist, out1, stderr1)
	}
	if strings.Contains(stderr1, "locking failed") {
		t.Fatalf("zsh printed a locking warning: %s", stderr1)
	}
	data, err := os.ReadFile(hist)
	if err != nil {
		t.Fatalf("read history: %v", err)
	}
	for _, want := range []string{"first-session-cmd", "nested-session-cmd"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("history file %q = %q, want %s", hist, data, want)
		}
	}

	// A fresh login shell for the same board reuses the persistent history
	// file and re-pins HISTFILE after the user's .zlogin.
	sb2, _, err := d.boardShellSandbox(ctx, b.ID)
	if err != nil {
		t.Fatalf("second boardShellSandbox: %v", err)
	}
	env2 := boardShellZshEnv(home, sb2.Spec.Env)
	session2Input := strings.Join([]string{
		`print -r -- "HISTPATH:$HISTFILE"`,
		`print -r -- "ZLOGIN:$KANBAN_ZLOGIN_LOADED"`,
		`fc -l 1`,
		`exit`,
	}, "\n") + "\n"
	out2, stderr2 := runZsh(t, zsh, []string{"-l", "-i"}, env2, session2Input)
	if !strings.Contains(out2, "HISTPATH:"+hist) {
		t.Fatalf("second session effective HISTFILE: want %q\nstdout: %s\nstderr: %s", hist, out2, stderr2)
	}
	if !strings.Contains(out2, "ZLOGIN:1") {
		t.Fatalf("login shell did not run the wrapped user .zlogin\nstdout: %s\nstderr: %s", out2, stderr2)
	}
	for _, want := range []string{"first-session-cmd", "nested-session-cmd"} {
		if !strings.Contains(out2, want) {
			t.Fatalf("second session did not load prior history %q\nstdout: %s\nstderr: %s", want, out2, stderr2)
		}
	}
	if strings.Contains(stderr2, "locking failed") {
		t.Fatalf("second zsh printed a locking warning: %s", stderr2)
	}
}

func boardShellZshEnv(home string, specEnv map[string]string) []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "HOME" || k == "ZDOTDIR" || k == "HISTFILE" || k == "TERM" {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"HOME="+home,
		"ZDOTDIR="+specEnv["ZDOTDIR"],
		"HISTFILE="+specEnv["HISTFILE"],
		"TERM=dumb",
	)
}

func runZsh(t *testing.T, zsh string, args, env []string, input string) (string, string) {
	t.Helper()
	cmd := exec.Command(zsh, args...)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("zsh %v: %v\nstdout: %s\nstderr: %s", args, err, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}
