//go:build linux

package sandbox

import (
	"context"
	"crypto/rand"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// running returns the pids of the live processes whose command line holds
// marker: bwrap, its pid 1 and the command all carry it.
func running(t *testing.T, marker string) []int {
	t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/cmdline")
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && strings.Contains(string(b), marker) {
			pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(f)))
			pids = append(pids, pid)
		}
	}
	return pids
}

// hangupSandbox returns a temporary sandbox with a writable directory, and a
// marker for the command lines of what a test runs in it. Anything still
// running at the end of the test is killed.
func hangupSandbox(t *testing.T) (sb *Sandbox, dir, marker string) {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap not installed")
	}
	dir = t.TempDir()
	marker = "kanban-hangup-" + rand.Text()
	t.Cleanup(func() {
		for _, pid := range running(t, marker) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return &Sandbox{Spec: Spec{Dir: dir, Binds: []string{dir}}}, dir, marker
}

func wantNothingRunning(t *testing.T, marker string, wait time.Duration) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		pids := running(t, marker)
		if len(pids) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d sandboxed processes still running: %v", len(pids), pids)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A hangup while bwrap is starting reaches a pid 1 that ignores it and has not
// yet tied itself to its parent.
func TestHangUpDuringStartLeavesNothingRunning(t *testing.T) {
	for name, hangUp := range map[string]func(*testing.T, *PTY){
		"End": func(t *testing.T, p *PTY) {
			if err := p.End(context.Background(), 2*time.Second); err != nil {
				t.Error(err)
			}
		},
		"Close": func(_ *testing.T, p *PTY) { p.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			sb, _, marker := hangupSandbox(t)
			for i := range 200 {
				p, err := sb.StartPTY([]string{"sh", "-c", "sleep 60; :", marker}, "/", nil)
				if err != nil {
					t.Fatal(err)
				}
				go func() { _, _ = io.Copy(io.Discard, p) }()
				// Every 100µs through the first 20ms of start-up.
				time.Sleep(time.Duration(i) * 100 * time.Microsecond)
				hangUp(t, p)
			}
			wantNothingRunning(t, marker, 10*time.Second)
		})
	}
}

// startTrapping runs script as a HUP handler in sb and returns once the
// handler is in place. Its output is drained, as the broker does.
func startTrapping(t *testing.T, sb *Sandbox, marker, script string) *PTY {
	t.Helper()
	up := filepath.Join(sb.Spec.Dir, "up")
	p, err := sb.StartPTY([]string{"sh", "-c",
		"trap '" + script + "' HUP; : >" + up + "; while :; do sleep 0.05; done", marker}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, p) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(up); err == nil {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatal("the sandboxed program did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHangUpGivesTheProgramItsGrace(t *testing.T) {
	for name, hangUp := range map[string]func(*PTY){
		"End":            func(p *PTY) { _ = p.End(context.Background(), 5*time.Second) },
		"Close then End": func(p *PTY) { p.Close(); _ = p.End(context.Background(), 5*time.Second) },
		"Close":          func(p *PTY) { p.Close(); <-p.Done() },
	} {
		t.Run(name, func(t *testing.T) {
			sb, dir, marker := hangupSandbox(t)
			done := filepath.Join(dir, "done")
			// Slow to exit, with more output than a terminal buffers.
			p := startTrapping(t, sb, marker, "sleep 0.5; head -c 1000000 /dev/zero; : >"+done+"; exit")
			hangUp(p)
			if _, err := os.Stat(done); err != nil {
				t.Errorf("the program was killed before it finished: %v", err)
			}
			wantNothingRunning(t, marker, 5*time.Second)
		})
	}
}

func TestEndKillsAProgramThatStays(t *testing.T) {
	sb, _, marker := hangupSandbox(t)
	p := startTrapping(t, sb, marker, ":")
	const grace = 500 * time.Millisecond
	start := time.Now()
	if err := p.End(context.Background(), grace); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < grace {
		t.Errorf("End returned after %v, before the %v grace", took, grace)
	}
	wantNothingRunning(t, marker, 5*time.Second)
}
