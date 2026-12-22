package ptyhold

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

func endHolderAndWait(t *testing.T, c *Client) {
	t.Helper()
	if c == nil {
		return
	}
	pids := []int{c.HolderPid(), c.Pid()}
	_ = c.End(context.Background(), 2*time.Second)
	for _, pid := range pids {
		if !testenv.WaitPIDGone(pid, 3*time.Second) {
			t.Errorf("holder process pid %d still alive after cleanup", pid)
		}
	}
}

func readUntil(t *testing.T, r io.Reader, substr string) string {
	t.Helper()
	const timeout = 5 * time.Second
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
	dir := testenv.ShortSocketDir(t)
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
	t.Cleanup(func() { endHolderAndWait(t, c1) })

	origPID := c1.Pid()
	if origPID <= 0 {
		t.Fatalf("expected positive child PID, got %d", origPID)
	}
	if !strings.Contains(string(initialReplay), "READY pid=") {
		readUntil(t, c1, "READY pid=")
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
	readUntil(t, c2, "ECHO:hello-after-restart")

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
	dir := testenv.ShortSocketDir(t)
	c, initialReplay, err := Start(dir, StartOptions{
		Argv:      []string{"sh", "-c", `IFS= read -r _; echo "BYE"; exit 3`},
		Meta:      Meta{SessionID: 7, Kind: "agent", SandboxID: "sbx-7", Marker: "agent-7"},
		NoSystemd: true,
		HolderCmd: testHolderCmd(),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { endHolderAndWait(t, c) })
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

func TestStartRefusesWhenHolderAlive(t *testing.T) {
	dir := testenv.ShortSocketDir(t)
	meta := Meta{
		SessionID: 55,
		Kind:      "agent",
		SandboxID: "sbx-55",
		Harness:   "sh",
		Marker:    "agent-FIRST",
	}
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
	t.Cleanup(func() { endHolderAndWait(t, c1) })
	if !strings.Contains(string(initialReplay), "READY pid=") {
		readUntil(t, c1, "READY pid=")
	}

	origPID := c1.Pid()
	origHolderPID := c1.HolderPid()
	sockPath := SocketPath(dir, 55, "agent")
	metaPath := MetaPath(dir, 55, "agent")
	origSockInfo, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}

	// Attempt to start a second holder for the same session and kind.
	c2, _, err := Start(dir, StartOptions{
		Argv:      []string{"sh", "-c", `echo "SECOND"; sleep 60`},
		Cols:      80,
		Rows:      24,
		Meta:      Meta{SessionID: 55, Kind: "agent", SandboxID: "sbx-55", Harness: "sh", Marker: "agent-SECOND"},
		NoSystemd: true,
		HolderCmd: testHolderCmd(),
	})
	if c2 != nil {
		endHolderAndWait(t, c2)
	}
	if !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("second Start err = %v; want ErrAlreadyRunning", err)
	}

	// Socket, metadata, and original connection must all be untouched.
	afterSockInfo, err := os.Stat(sockPath)
	if err != nil || !os.SameFile(origSockInfo, afterSockInfo) {
		t.Fatalf("socket was replaced (err=%v)", err)
	}
	gotMeta, ok := ReadMeta(metaPath)
	if !ok || gotMeta.HolderPID != origHolderPID || gotMeta.ChildPID != origPID || gotMeta.Marker != "agent-FIRST" {
		t.Fatalf("meta was changed: %+v (ok=%v); want holder=%d child=%d marker=agent-FIRST", gotMeta, ok, origHolderPID, origPID)
	}
	if _, err := c1.Write([]byte("still-here\n")); err != nil {
		t.Fatalf("Write to original client after refused Start: %v", err)
	}
	readUntil(t, c1, "ECHO:still-here")
}

func TestReadReportsDisconnectWithoutExit(t *testing.T) {
	dir := testenv.ShortSocketDir(t)
	meta := Meta{SessionID: 56, Kind: "agent", SandboxID: "sbx-56", Marker: "agent-56"}
	c1, _, err := Start(dir, StartOptions{
		Argv:      []string{"sh", "-c", `echo "READY pid=$$"; while IFS= read -r line; do echo "ECHO:$line"; done`},
		Meta:      meta,
		NoSystemd: true,
		HolderCmd: testHolderCmd(),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { endHolderAndWait(t, c1) })
	origPID := c1.Pid()

	// Pump output while not reading c1 so the holder hits holderWriteTimeout (5s)
	// and drops the connection without exiting the child.
	line := strings.Repeat("A", 512) + "\n"
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		for range 800 {
			if _, werr := c1.Write([]byte(line)); werr != nil {
				return
			}
		}
	}()
	time.Sleep(holderWriteTimeout + 1500*time.Millisecond)

	// Drain c1 until error; it must report ErrDisconnected (not bare io.EOF).
	tmp := make([]byte, 4096)
	var readErr error
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, readErr = c1.Read(tmp)
		if readErr != nil {
			break
		}
	}
	<-writeDone
	if !errors.Is(readErr, ErrDisconnected) {
		t.Fatalf("Read error after stall = %v; want ErrDisconnected", readErr)
	}
	if c1.Exited() {
		t.Fatalf("Exited() = true after write-timeout disconnect; want false")
	}
	if err := syscall.Kill(origPID, 0); err != nil {
		t.Fatalf("child pid %d died after disconnect: %v", origPID, err)
	}

	// Reconnecting must reach the exact same child process.
	c2, _, err := Dial(context.Background(), SocketPath(dir, 56, "agent"), MetaPath(dir, 56, "agent"), meta)
	if err != nil {
		t.Fatalf("Dial after disconnect: %v", err)
	}
	defer c2.Close()
	if c2.Pid() != origPID {
		t.Fatalf("reconnected pid = %d; want %d", c2.Pid(), origPID)
	}
	if _, err := c2.Write([]byte("after-drop\n")); err != nil {
		t.Fatalf("Write after reconnect: %v", err)
	}
	readUntil(t, c2, "ECHO:after-drop")
}

func TestParseSessionScopeUnits(t *testing.T) {
	raw := strings.Join([]string{
		"kanban-pty-36-agent-aaaa1111.scope  loaded active running foo",
		"kanban-pty-361-agent-bbbb2222.scope loaded active running bar",
		"kanban-pty-36-shell-cccc3333.scope  loaded active running baz",
		"kanban-pty-360-agent-dddd4444.scope loaded active running qux",
		"other-service.scope                 loaded active running nope",
		"",
	}, "\n")
	got := parseSessionScopeUnits(raw, 36)
	want := []string{"kanban-pty-36-agent-aaaa1111.scope", "kanban-pty-36-shell-cccc3333.scope"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("parseSessionScopeUnits(36) = %v; want %v", got, want)
	}
}

func TestReusedPIDDoesNotBlockStartOrGetSignalled(t *testing.T) {
	t.Setenv("KANBAN_NO_SYSTEMD_SCOPE", "1")

	// Start an unrelated process whose PID will be written into stale metadata
	// (simulating PID reuse after a holder exited or was killed).
	decoy := exec.Command("sleep", "60")
	if err := decoy.Start(); err != nil {
		t.Fatalf("start decoy: %v", err)
	}
	t.Cleanup(func() {
		if decoy.Process != nil {
			_ = decoy.Process.Kill()
			_ = decoy.Wait()
		}
	})
	decoyPID := decoy.Process.Pid
	decoyTicks, ok := processStartTicks(decoyPID)
	if !ok {
		t.Fatalf("processStartTicks(%d) failed", decoyPID)
	}

	cases := []struct {
		name string
		meta Meta
	}{
		{
			name: "mismatched_start_ticks",
			meta: Meta{
				SessionID:        77,
				Kind:             "agent",
				SandboxID:        "sbx-77",
				Marker:           "agent-OLD-77",
				HolderPID:        decoyPID,
				HolderStartTicks: decoyTicks + 999,
				ChildPID:         decoyPID,
				ChildStartTicks:  decoyTicks + 999,
			},
		},
		{
			name: "legacy_meta_without_start_ticks",
			meta: Meta{
				SessionID: 78,
				Kind:      "agent",
				SandboxID: "sbx-78",
				Marker:    "agent-OLD-78",
				HolderPID: decoyPID,
				ChildPID:  decoyPID,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := testenv.ShortSocketDir(t)
			metaPath := MetaPath(dir, tc.meta.SessionID, tc.meta.Kind)
			sockPath := SocketPath(dir, tc.meta.SessionID, tc.meta.Kind)
			if err := writeMetaAtomic(metaPath, tc.meta); err != nil {
				t.Fatalf("writeMetaAtomic: %v", err)
			}
			// Create a placeholder file at sockPath (not a live listener) so
			// holderProcessAlive is exercised too.
			if err := os.WriteFile(sockPath, nil, 0o600); err != nil {
				t.Fatalf("write placeholder sock: %v", err)
			}

			// EndSessionHolders must leave the unrelated process alive.
			EndSessionHolders(context.Background(), dir, tc.meta.SessionID, 500*time.Millisecond, false)
			if !processAlive(decoyPID) {
				t.Fatalf("unrelated process pid %d was killed by EndSessionHolders", decoyPID)
			}

			// Client.End fallback must also leave the unrelated process alive.
			c := &Client{
				sockPath:  sockPath,
				metaPath:  metaPath,
				meta:      tc.meta,
				holderPID: decoyPID,
				childPID:  decoyPID,
			}
			_ = c.End(context.Background(), 500*time.Millisecond)
			if !processAlive(decoyPID) {
				t.Fatalf("unrelated process pid %d was killed by Client.End fallback", decoyPID)
			}

			// Re-create the stale metadata with a stale Unix socket path and
			// confirm Start treats the reused PID as stale and launches cleanly.
			_ = os.Remove(sockPath)
			if err := writeMetaAtomic(metaPath, tc.meta); err != nil {
				t.Fatalf("writeMetaAtomic 2: %v", err)
			}
			started, _, err := Start(dir, StartOptions{
				Argv:      []string{"sh", "-c", "sleep 60"},
				Meta:      Meta{SessionID: tc.meta.SessionID, Kind: tc.meta.Kind, SandboxID: "sbx-new", Marker: "agent-NEW"},
				NoSystemd: true,
				HolderCmd: testHolderCmd(),
			})
			if err != nil {
				t.Fatalf("Start failed against reused PID: %v", err)
			}
			t.Cleanup(func() { endHolderAndWait(t, started) })
			if !processAlive(decoyPID) {
				t.Fatalf("unrelated process pid %d was killed by Start", decoyPID)
			}
			if started.HolderPid() == decoyPID {
				t.Fatalf("new holder unexpectedly has decoy pid %d", decoyPID)
			}
			if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("%d-%s.json", tc.meta.SessionID, tc.meta.Kind))); err != nil {
				t.Fatalf("expected new meta file: %v", err)
			}
		})
	}
}
