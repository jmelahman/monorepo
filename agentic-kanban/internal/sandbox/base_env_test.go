package sandbox

import (
	"context"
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
		"LANG=en_US.UTF-8",
		"LC_ALL=C",
		"LC_CTYPE=UTF-8",
		"TERM=xterm",
		"COLORTERM=truecolor",
		"TZ=UTC",
		"TMPDIR=/tmp",
		"SSH_AUTH_SOCK=/tmp/agent.sock",
		"GH_TOKEN=secret",
		"GITHUB_TOKEN=secret",
		"AWS_SECRET_ACCESS_KEY=secret",
		"SECRET_SHOULD_NOT_LEAK=sentinel",
		"KANBAN_SESSION_ID=7",
		"LANGUAGE=not-a-locale",
		"malformed",
	}))
	want := map[string]string{
		"PATH":          "/bin",
		"HOME":          "/home/u",
		"USER":          "u",
		"LANG":          "en_US.UTF-8",
		"LC_ALL":        "C",
		"LC_CTYPE":      "UTF-8",
		"TERM":          "xterm",
		"COLORTERM":     "truecolor",
		"TZ":            "UTC",
		"TMPDIR":        "/tmp",
		"SSH_AUTH_SOCK": "/tmp/agent.sock",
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

func TestCommandAndPTYDoNotInheritServerSecrets(t *testing.T) {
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

	cmd := sb.Command(context.Background(), []string{"sh", "-c", "true"}, "", []string{"EXTRA_ENV=from-extra"})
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

	_, _, ptyEnv := sb.PTYCommand([]string{"sh", "-c", "true"}, "", nil)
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
