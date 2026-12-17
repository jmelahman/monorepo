package sandbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func unsetEnvForTest(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		// t.Setenv registers cleanup that restores k's original presence/value;
		// Unsetenv then clears it for the duration of the test.
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatalf("unsetenv %s: %v", k, err)
		}
	}
}

func readPTYOutput(t *testing.T, p *PTY) string {
	t.Helper()
	defer p.Close()
	var buf bytes.Buffer
	tmp := make([]byte, 1024)
	for {
		n, err := p.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO) {
				break
			}
			t.Fatalf("pty read: %v", err)
		}
	}
	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for PTY process to exit")
	}
	return strings.TrimSpace(buf.String())
}

func TestStartPTY_UnsetEnv(t *testing.T) {
	t.Setenv("KANBAN_SESSION_ID", "inherited")
	sb := &Sandbox{Spec: Spec{
		Dir:    t.TempDir(),
		Direct: true,
		Env:    map[string]string{"KANBAN_SESSION_ID": "overlay"},
		Unset:  []string{"KANBAN_SESSION_ID"},
	}}
	p, err := sb.StartPTY(
		[]string{"sh", "-c", `if [ -n "${KANBAN_SESSION_ID+x}" ]; then echo set; else echo unset; fi`},
		"",
		nil,
	)
	if err != nil {
		t.Fatalf("StartPTY: %v", err)
	}
	if got := readPTYOutput(t, p); got != "unset" {
		t.Fatalf("PTY output = %q, want %q", got, "unset")
	}
}

func TestStartPTY_ColorTermEnv(t *testing.T) {
	unsetEnvForTest(t, "TERM", "COLORTERM")
	dir := t.TempDir()

	t.Run("pty_gets_color_defaults", func(t *testing.T) {
		sb := &Sandbox{Spec: Spec{Dir: dir, Direct: true}}
		p, err := sb.StartPTY([]string{"sh", "-c", `echo "$TERM $COLORTERM"`}, "", nil)
		if err != nil {
			t.Fatalf("StartPTY: %v", err)
		}
		got := readPTYOutput(t, p)
		if got != "xterm-256color truecolor" {
			t.Fatalf("PTY output = %q, want %q", got, "xterm-256color truecolor")
		}
	})

	t.Run("headless_run_stays_plain", func(t *testing.T) {
		sb := &Sandbox{Spec: Spec{Dir: dir, Direct: true}}
		out, err := sb.Run(context.Background(), []string{"sh", "-c", `printf '%s|%s' "$(printenv TERM)" "$(printenv COLORTERM)"`}, "")
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if out != "|" {
			t.Fatalf("headless Run output = %q, want %q", out, "|")
		}
	})

	t.Run("spec_env_overrides_defaults", func(t *testing.T) {
		sb := &Sandbox{Spec: Spec{
			Dir:    dir,
			Direct: true,
			Env: map[string]string{
				"TERM":      "vt100",
				"COLORTERM": "24bit",
			},
		}}
		p, err := sb.StartPTY([]string{"sh", "-c", `echo "$TERM $COLORTERM"`}, "", nil)
		if err != nil {
			t.Fatalf("StartPTY: %v", err)
		}
		got := readPTYOutput(t, p)
		if got != "vt100 24bit" {
			t.Fatalf("PTY output = %q, want %q", got, "vt100 24bit")
		}
	})

	t.Run("extra_env_overrides_defaults", func(t *testing.T) {
		sb := &Sandbox{Spec: Spec{Dir: dir, Direct: true}}
		p, err := sb.StartPTY([]string{"sh", "-c", `echo "$TERM $COLORTERM"`}, "", []string{"TERM=dumb"})
		if err != nil {
			t.Fatalf("StartPTY: %v", err)
		}
		got := readPTYOutput(t, p)
		if got != "dumb truecolor" {
			t.Fatalf("PTY output = %q, want %q", got, "dumb truecolor")
		}
	})

	t.Run("bwrap_passes_color_defaults_through", func(t *testing.T) {
		if err := Available(); err != nil {
			t.Skipf("bwrap not available: %v", err)
		}
		sb := &Sandbox{Spec: Spec{Dir: "/"}}
		if _, err := sb.Run(context.Background(), []string{"true"}, ""); err != nil {
			t.Skipf("bwrap cannot run in this environment: %v", err)
		}
		p, err := sb.StartPTY([]string{"sh", "-c", `echo "$TERM $COLORTERM"`}, "", nil)
		if err != nil {
			t.Fatalf("StartPTY (bwrap): %v", err)
		}
		got := readPTYOutput(t, p)
		if got != "xterm-256color truecolor" {
			t.Fatalf("bwrap PTY output = %q, want %q", got, "xterm-256color truecolor")
		}
	})
}
