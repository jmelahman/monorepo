package ptyhold

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/testenv"
)

func TestMain(m *testing.M) {
	// Allow tests to invoke this test binary as a real detached holder process
	// via HolderCmd: []string{os.Args[0], "-test.run=^$", "--pty-hold"}.
	for i, arg := range os.Args {
		if arg == "--pty-hold" {
			var specPath string
			for j := i + 1; j < len(os.Args)-1; j++ {
				if os.Args[j] == "--spec" {
					specPath = os.Args[j+1]
					break
				}
			}
			if err := Run(specPath); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	testenv.ClearKanbanEnv()
	flag.Parse()
	os.Exit(m.Run())
}

func testHolderCmd() []string {
	return []string{os.Args[0], "--pty-hold"}
}

func readUntil(t *testing.T, r io.Reader, substr string, timeout time.Duration) string {
	t.Helper()
	var buf bytes.Buffer
	done := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		tmp := make([]byte, 1024)
		for {
			n, err := r.Read(tmp)
			if n > 0 {
				buf.Write(tmp[:n])
				if strings.Contains(buf.String(), substr) {
					done <- buf.String()
					return
				}
			}
			if err != nil {
				errCh <- err
				return
			}
		}
	}()
	select {
	case out := <-done:
		return out
	case err := <-errCh:
		t.Fatalf("read failed before seeing %q (got %q): %v", substr, buf.String(), err)
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for %q (got %q)", substr, buf.String())
	}
	return ""
}

func TestDetachReattachAndEnd(t *testing.T) {
	dir := t.TempDir()
	meta := Meta{
		SessionID: 42,
		Kind:      "agent",
		SandboxID: "sbx-test-42",
		Harness:   "claude",
		Marker:    "agent-TEST",
	}

	// Start a shell that echoes lines so we can verify output produced before
	// and after detach is preserved and replayed on reconnect.
	c1, initialReplay, err := Start(dir, StartOptions{
		Argv:      []string{"sh", "-c", `echo "READY pid=$$"; while IFS= read -r line; do echo "ECHO:$line"; done`},
		Cols:      80,
		Rows:      24,
		Meta:      meta,
		NoSystemd: true,
		HolderCmd: testHolderCmd(),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = c1.End(context.Background(), 2*time.Second) })

	origPID := c1.Pid()
	if origPID <= 0 {
		t.Fatalf("expected positive child PID, got %d", origPID)
	}
	if !strings.Contains(string(initialReplay), "READY pid=") {
		readUntil(t, c1, "READY pid=", 5*time.Second)
	}

	if err := c1.Resize(100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}

	// Detach (simulating server restart). Child must stay alive!
	c1.Close()
	if err := syscall.Kill(origPID, 0); err != nil {
		t.Fatalf("child pid %d died after Close: %v", origPID, err)
	}

	// Discover should find the surviving holder.
	discovered := Discover(dir)
	if len(discovered) != 1 || discovered[0].SessionID != 42 || discovered[0].ChildPID != origPID {
		t.Fatalf("Discover = %+v; want session 42 pid %d", discovered, origPID)
	}

	// Reattach via Dial.
	c2, replay, err := Dial(context.Background(), SocketPath(dir, 42, "agent"), MetaPath(dir, 42, "agent"), discovered[0])
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	if c2.Pid() != origPID {
		t.Fatalf("reattached pid = %d; want %d", c2.Pid(), origPID)
	}
	if !strings.Contains(string(replay), "READY pid=") {
		t.Errorf("replay %q missing initial READY output", string(replay))
	}

	// Send input through the reattached connection and verify the same process responds.
	if _, err := c2.Write([]byte("hello-after-restart\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	readUntil(t, c2, "ECHO:hello-after-restart", 5*time.Second)

	// Explicitly end the session (even after Close, matching Manager.Stop).
	c2.Close()
	if err := c2.End(context.Background(), 2*time.Second); err != nil {
		t.Fatalf("End: %v", err)
	}

	// Wait briefly for kernel to reap child and holder to clean up files.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(origPID, 0); err != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := syscall.Kill(origPID, 0); err == nil {
		t.Fatalf("child pid %d still alive after End", origPID)
	}
	if got := Discover(dir); len(got) != 0 {
		t.Fatalf("Discover after End = %+v; want empty", got)
	}
}

func TestNaturalExitCleansUp(t *testing.T) {
	dir := t.TempDir()
	c, initialReplay, err := Start(dir, StartOptions{
		Argv:      []string{"sh", "-c", `IFS= read -r _; echo "BYE"; exit 3`},
		Meta:      Meta{SessionID: 7, Kind: "agent", SandboxID: "sbx-7", Marker: "agent-7"},
		NoSystemd: true,
		HolderCmd: testHolderCmd(),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	if _, err := c.Write([]byte("go\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// Drain until EOF.
	out, err := io.ReadAll(c)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	combined := string(initialReplay) + string(out)
	if !strings.Contains(combined, "BYE") {
		t.Errorf("output = %q; want BYE", combined)
	}
	if code, ok := c.ExitCode(); !ok || code != 3 {
		t.Errorf("ExitCode = %d, %v; want 3, true", code, ok)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(Discover(dir)) == 0 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("stale files remained after natural exit: %+v", Discover(dir))
}
