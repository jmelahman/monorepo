package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeBin(t *testing.T, dir, name, version string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	body := "#!/bin/sh\necho " + ShellQuote(version) + "\n"
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake bin %s: %v", name, err)
	}
	return p
}

func TestResolveBinaryIn_BinDirSet(t *testing.T) {
	dir := t.TempDir()
	want := writeFakeBin(t, dir, "claude", "2.1.345 (Claude Code)")

	got, err := ResolveBinaryIn(dir, "claude")
	if err != nil {
		t.Fatalf("ResolveBinaryIn: %v", err)
	}
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// Missing binary in configured binDir must error clearly (not fall back to PATH).
	pathDir := t.TempDir()
	writeFakeBin(t, pathDir, "opencode", "opencode v2.5.0")
	t.Setenv("PATH", pathDir)

	if _, err := ResolveBinaryIn(dir, "opencode"); err == nil {
		t.Fatal("expected error when binary is missing from configured binDir, got nil")
	} else if !strings.Contains(err.Error(), "opencode") || !strings.Contains(err.Error(), dir) {
		t.Errorf("error %q should name both binary and binDir", err)
	}

	// Non-executable file in binDir must also fail.
	nonExec := filepath.Join(dir, "agy")
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveBinaryIn(dir, "agy"); err == nil {
		t.Fatal("expected error for non-executable file in binDir")
	}
}

func TestResolveBinaryIn_BinDirUnsetFallsBackToPATH(t *testing.T) {
	pathDir := t.TempDir()
	want := writeFakeBin(t, pathDir, "opencode", "opencode v2.5.0")
	t.Setenv("PATH", pathDir)

	got, err := ResolveBinaryIn("", "opencode")
	if err != nil {
		t.Fatalf("ResolveBinaryIn (PATH fallback): %v", err)
	}
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	if _, err := ResolveBinaryIn("", "missing-agent"); err == nil {
		t.Fatal("expected error when binary is missing from PATH")
	} else if !strings.Contains(err.Error(), "missing-agent") {
		t.Errorf("error %q should name missing binary", err)
	}
}

func TestResolveCommandIn(t *testing.T) {
	dir := t.TempDir()
	wantBin := writeFakeBin(t, dir, "agy", "1.5.29")

	orig := []string{"agy", "--settings", `{"agentMode":"accept-edits"}`}
	got, err := ResolveCommandIn(dir, orig)
	if err != nil {
		t.Fatalf("ResolveCommandIn: %v", err)
	}
	if got[0] != wantBin || got[1] != "--settings" || got[2] != orig[2] {
		t.Errorf("got %v, want [%s --settings %s]", got, wantBin, orig[2])
	}
	if orig[0] != "agy" {
		t.Errorf("ResolveCommandIn mutated input slice: %v", orig)
	}
}

func TestAgentsBinDir_Precedence(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("[agents]\nbin_dir = \"/from/toml\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_CONFIG", cfgPath)
	t.Setenv(AgentsBinEnv, "")

	if got := AgentsBinDir(); got != "/from/toml" {
		t.Errorf("AgentsBinDir from toml = %q, want /from/toml", got)
	}

	t.Setenv(AgentsBinEnv, "/from/env")
	if got := AgentsBinDir(); got != "/from/env" {
		t.Errorf("AgentsBinDir with env override = %q, want /from/env", got)
	}
}

func TestPrependAgentsBin(t *testing.T) {
	if got := PrependAgentsBin("/usr/bin:/bin", ""); got != "/usr/bin:/bin" {
		t.Errorf("empty binDir: got %q", got)
	}
	if got := PrependAgentsBin("", "/agents/bin"); got != "/agents/bin" {
		t.Errorf("empty PATH: got %q", got)
	}
	if got := PrependAgentsBin("/usr/bin:/bin", "/agents/bin"); got != "/agents/bin:/usr/bin:/bin" {
		t.Errorf("prepend: got %q", got)
	}
	if got := PrependAgentsBin("/agents/bin:/usr/bin", "/agents/bin"); got != "/agents/bin:/usr/bin" {
		t.Errorf("dedupe leading: got %q", got)
	}
}

func TestProbeBinaryIn(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeBin(t, dir, "claude", "2.1.345 (Claude Code)")

	info := ProbeBinaryIn(context.Background(), dir, "claude")
	if info.Error != "" {
		t.Fatalf("unexpected error: %s", info.Error)
	}
	if info.Binary != bin {
		t.Errorf("Binary = %q, want %q", info.Binary, bin)
	}
	if info.Version != "2.1.345 (Claude Code)" {
		t.Errorf("Version = %q, want %q", info.Version, "2.1.345 (Claude Code)")
	}

	missing := ProbeBinaryIn(context.Background(), dir, "opencode")
	if missing.Error == "" || missing.Binary != "" {
		t.Errorf("missing binary info = %+v, want non-empty Error and empty Binary", missing)
	}
}
