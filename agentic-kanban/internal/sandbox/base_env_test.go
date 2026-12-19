package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func envMap(kvs []string) map[string]string {
	m := make(map[string]string, len(kvs))
	for _, kv := range kvs {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			m[k] = v
		}
	}
	return m
}

func TestBaseEnvFromAllowlist(t *testing.T) {
	got := envMap(BaseEnvFrom([]string{
		"PATH=/bin",
		"HOME=/home/u",
		"USER=u",
		"LOGNAME=u",
		"SHELL=/bin/zsh",
		"LANG=en_US.UTF-8",
		"LC_ALL=C",
		"LC_CTYPE=UTF-8",
		"TERM=xterm",
		"COLORTERM=truecolor",
		"TZ=UTC",
		"TMPDIR=/tmp",
		"EDITOR=nvim",
		"VISUAL=code",
		"PAGER=less",
		"LOCALE_ARCHIVE=/nix/store/locale-archive",
		"TERMINFO=/nix/store/terminfo",
		"TERMINFO_DIRS=/nix/store/terminfo:/usr/share/terminfo",
		"TZDIR=/nix/store/tzdata/share/zoneinfo",
		"NIX_PATH=/nix/var/nix/profiles/per-user/root/channels",
		"NIX_PROFILES=/nix/var/nix/profiles/default",
		"NIX_SSL_CERT_FILE=/etc/ssl/certs/ca-bundle.crt",
		"SSL_CERT_FILE=/etc/ssl/certs/ca-bundle.crt",
		"SSL_CERT_DIR=/etc/ssl/certs",
		"GIT_SSL_CAINFO=/etc/ssl/certs/ca-bundle.crt",
		"XDG_RUNTIME_DIR=/run/user/1000",
		"XDG_CONFIG_HOME=/home/u/.config",
		"XDG_DATA_HOME=/home/u/.local/share",
		"XDG_CACHE_HOME=/home/u/.cache",
		"XDG_STATE_HOME=/home/u/.local/state",
		"XDG_CONFIG_DIRS=/etc/xdg",
		"XDG_DATA_DIRS=/usr/local/share:/usr/share",
		"HTTP_PROXY=http://proxy:8080",
		"HTTPS_PROXY=http://proxy:8443",
		"NO_PROXY=localhost,127.0.0.1",
		"http_proxy=http://proxy:8080",
		"https_proxy=http://proxy:8443",
		"no_proxy=localhost,127.0.0.1",
		"SSH_AUTH_SOCK=/tmp/agent.sock",
		"GH_TOKEN=secret",
		"GITHUB_TOKEN=secret",
		"AWS_SECRET_ACCESS_KEY=secret",
		"SECRET_SHOULD_NOT_LEAK=sentinel",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"DISPLAY=:0",
		"WAYLAND_DISPLAY=wayland-1",
		"SWAYSOCK=/run/user/1000/sway-ipc.sock",
		"KANBAN_SESSION_ID=7",
		"LANGUAGE=not-a-locale",
		"malformed",
	}))
	want := map[string]string{
		"PATH":              "/bin",
		"HOME":              "/home/u",
		"USER":              "u",
		"LOGNAME":           "u",
		"SHELL":             "/bin/zsh",
		"LANG":              "en_US.UTF-8",
		"LC_ALL":            "C",
		"LC_CTYPE":          "UTF-8",
		"TERM":              "xterm",
		"COLORTERM":         "truecolor",
		"TZ":                "UTC",
		"TMPDIR":            "/tmp",
		"EDITOR":            "nvim",
		"VISUAL":            "code",
		"PAGER":             "less",
		"LOCALE_ARCHIVE":    "/nix/store/locale-archive",
		"TERMINFO":          "/nix/store/terminfo",
		"TERMINFO_DIRS":     "/nix/store/terminfo:/usr/share/terminfo",
		"TZDIR":             "/nix/store/tzdata/share/zoneinfo",
		"NIX_PATH":          "/nix/var/nix/profiles/per-user/root/channels",
		"NIX_PROFILES":      "/nix/var/nix/profiles/default",
		"NIX_SSL_CERT_FILE": "/etc/ssl/certs/ca-bundle.crt",
		"SSL_CERT_FILE":     "/etc/ssl/certs/ca-bundle.crt",
		"SSL_CERT_DIR":      "/etc/ssl/certs",
		"GIT_SSL_CAINFO":    "/etc/ssl/certs/ca-bundle.crt",
		"XDG_RUNTIME_DIR":   "/run/user/1000",
		"XDG_CONFIG_HOME":   "/home/u/.config",
		"XDG_DATA_HOME":     "/home/u/.local/share",
		"XDG_CACHE_HOME":    "/home/u/.cache",
		"XDG_STATE_HOME":    "/home/u/.local/state",
		"XDG_CONFIG_DIRS":   "/etc/xdg",
		"XDG_DATA_DIRS":     "/usr/local/share:/usr/share",
		"HTTP_PROXY":        "http://proxy:8080",
		"HTTPS_PROXY":       "http://proxy:8443",
		"NO_PROXY":          "localhost,127.0.0.1",
		"http_proxy":        "http://proxy:8080",
		"https_proxy":       "http://proxy:8443",
		"no_proxy":          "localhost,127.0.0.1",
		"SSH_AUTH_SOCK":     "/tmp/agent.sock",
	}
	if len(got) != len(want) {
		t.Fatalf("BaseEnvFrom = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("BaseEnvFrom[%q] = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
}

func TestBaseEnvFromExtra(t *testing.T) {
	got := envMap(BaseEnvFrom([]string{
		"PATH=/bin",
		"MY_EXTRA=yes",
		"SECRET_SHOULD_NOT_LEAK=sentinel",
	}, "MY_EXTRA", "  "))
	want := map[string]string{"PATH": "/bin", "MY_EXTRA": "yes"}
	if len(got) != len(want) {
		t.Fatalf("BaseEnvFrom = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("BaseEnvFrom[%q] = %q, want %q", k, got[k], v)
		}
	}
}

func TestBaseEnvInheritEnvConfig(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfg, []byte("[sandbox]\ninherit_env = [\"CUSTOM_INHERITED\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_CONFIG", cfg)
	t.Setenv("CUSTOM_INHERITED", "from-config")
	t.Setenv("SECRET_SHOULD_NOT_LEAK", "sentinel")

	sb := &Sandbox{Spec: Spec{Dir: t.TempDir(), Direct: true}}
	cmd, err := sb.Command(context.Background(), []string{"sh", "-c", "true"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, ptyEnv, err := sb.PTYCommand([]string{"sh", "-c", "true"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for label, kvs := range map[string][]string{"BaseEnv": BaseEnv(), "Command().Env": cmd.Env, "PTY env": ptyEnv} {
		m := envMap(kvs)
		if m["CUSTOM_INHERITED"] != "from-config" {
			t.Errorf("%s missing [sandbox].inherit_env value: %v", label, m["CUSTOM_INHERITED"])
		}
		if _, ok := m["SECRET_SHOULD_NOT_LEAK"]; ok {
			t.Errorf("%s inherited ungranted secret", label)
		}
	}
}

func TestCommandAndPTYDoNotInheritServerSecrets(t *testing.T) {
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	t.Setenv("SECRET_SHOULD_NOT_LEAK", "sentinel")
	t.Setenv("GH_TOKEN", "ghp_secret")
	sb := &Sandbox{Spec: Spec{
		Dir:    t.TempDir(),
		Direct: true,
		Env: map[string]string{
			"SANDBOX_CONFIG_ENV": "from-sandbox-config",
			"BOARD_SECRET":       "from-board-env",
		},
	}}

	cmd, err := sb.Command(context.Background(), []string{"sh", "-c", "true"}, "", []string{"EXTRA_ENV=from-extra"})
	if err != nil {
		t.Fatal(err)
	}
	checkEnv := func(label string, kvs []string, extra bool) {
		t.Helper()
		m := envMap(kvs)
		for _, secret := range []string{"SECRET_SHOULD_NOT_LEAK", "GH_TOKEN"} {
			if _, ok := m[secret]; ok {
				t.Errorf("%s inherited %s", label, secret)
			}
		}
		if m["SANDBOX_CONFIG_ENV"] != "from-sandbox-config" {
			t.Errorf("%s missing [sandbox].env value: %v", label, m["SANDBOX_CONFIG_ENV"])
		}
		if m["BOARD_SECRET"] != "from-board-env" {
			t.Errorf("%s missing board env value: %v", label, m["BOARD_SECRET"])
		}
		if extra && m["EXTRA_ENV"] != "from-extra" {
			t.Errorf("%s missing extra env value: %v", label, m["EXTRA_ENV"])
		}
	}
	checkEnv("Command().Env", cmd.Env, true)

	_, _, ptyEnv, err := sb.PTYCommand([]string{"sh", "-c", "true"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	checkEnv("PTYCommand env", ptyEnv, false)

	out, err := sb.Run(context.Background(), []string{
		"sh", "-c", `printf '%s|%s|%s' "$(printenv SECRET_SHOULD_NOT_LEAK)" "$SANDBOX_CONFIG_ENV" "$BOARD_SECRET"`,
	}, "")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != "|from-sandbox-config|from-board-env" {
		t.Fatalf("Run output = %q, want sentinel absent and configured env present", out)
	}
}
