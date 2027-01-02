//go:build linux

package ptyhold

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

	"github.com/jmelahman/kanban/internal/sandbox"
)

// running returns the pids of the live processes whose command line holds
// marker: the holder's sandbox and what runs in it.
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

// startHeld starts script, as a sandboxed program, under a holder, with binds
// mounted as well as dir.
func startHeld(t *testing.T, sessionID int64, dir, marker, script string, binds ...string) (*Client, []byte) {
	t.Helper()
	sb := &sandbox.Sandbox{Spec: sandbox.Spec{Dir: dir, Binds: append([]string{dir}, binds...)}}
	argv, cmdDir, env, err := sb.PTYCommand([]string{"sh", "-c", script, marker}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// A Unix socket path is limited to about 100 bytes, which t.TempDir can
	// use up.
	ptyDir, err := os.MkdirTemp("/tmp", "kh") //nolint:usetesting // t.TempDir is too long
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ptyDir) })
	c, replay, err := Start(ptyDir, StartOptions{
		Argv: argv, Dir: cmdDir, Env: env, NoSystemd: true, HolderCmd: testHolderCmd(),
		Meta: Meta{SessionID: sessionID, Kind: "agent"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, replay
}

func holderTest(t *testing.T) (dir, marker string) {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap not installed")
	}
	marker = "kanban-holder-hangup-" + rand.Text()
	t.Cleanup(func() {
		for _, pid := range running(t, marker) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return t.TempDir(), marker
}

func wantNothingRunning(t *testing.T, marker string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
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

func TestHolderEndDuringStartLeavesNothingRunning(t *testing.T) {
	dir, marker := holderTest(t)
	// Start returns some ms into bwrap's start-up, by when it is usually
	// done. Many mounts keep it at it for longer.
	binds := make([]string, 400)
	for i := range binds {
		binds[i] = filepath.Join(dir, strconv.Itoa(i))
		if err := os.Mkdir(binds[i], 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 100 {
		c, _ := startHeld(t, int64(i+1), dir, marker, "sleep 60; :", binds...)
		time.Sleep(time.Duration(i%50) * 500 * time.Microsecond)
		if err := c.End(context.Background(), 2*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	wantNothingRunning(t, marker)
}

func TestHolderEndGivesTheProgramItsGrace(t *testing.T) {
	dir, marker := holderTest(t)
	done := filepath.Join(dir, "done")
	c, replay := startHeld(t, 1, dir, marker,
		"trap 'sleep 0.5; head -c 1000000 /dev/zero; : >"+done+"; exit' HUP; echo ready; while :; do sleep 0.05; done")
	if !strings.Contains(string(replay), "ready") {
		readUntil(t, c, "ready")
	}
	go func() { _, _ = io.Copy(io.Discard, c) }()
	if err := c.End(context.Background(), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(done); err != nil {
		t.Errorf("the program was killed before it finished: %v", err)
	}
	wantNothingRunning(t, marker)
}
