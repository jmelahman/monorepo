package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/testenv"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func captureLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	var lb lockedBuffer
	prev := log.Writer()
	log.SetOutput(&lb)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &lb
}

func shortPTYDir(t *testing.T) string {
	t.Helper()
	t.Setenv("TMPDIR", "/tmp")
	return t.TempDir()
}

func shutdownBrokerSet(set *brokerSet) {
	if set == nil {
		return
	}
	set.mu.Lock()
	brokers := make([]*sessionPTY, 0, len(set.perSess))
	for _, b := range set.perSess {
		brokers = append(brokers, b)
	}
	set.mu.Unlock()
	for _, b := range brokers {
		b.shutdown()
	}
}

func waitHolderPIDsGone(t *testing.T, pids []int) {
	t.Helper()
	for _, pid := range pids {
		if !testenv.WaitPIDGone(pid, 3*time.Second) {
			t.Errorf("holder process pid %d still alive after cleanup", pid)
		}
	}
}

func endHolderClientAndWait(t *testing.T, c *ptyhold.Client) {
	t.Helper()
	if c == nil {
		return
	}
	pids := []int{c.HolderPid(), c.Pid()}
	_ = c.End(context.Background(), 2*time.Second)
	waitHolderPIDsGone(t, pids)
}

// cleanupHolders shuts down every broker in set before ending holders in ptyDir
// so readLoop cannot race reconnectHolder against Client.End, then waits until
// every discovered holder and child PID is gone.
func cleanupHolders(t *testing.T, set *brokerSet, ptyDir string, beforeEnd ...func()) {
	t.Helper()
	t.Cleanup(func() {
		shutdownBrokerSet(set)
		for _, fn := range beforeEnd {
			fn()
		}
		holders := ptyhold.Discover(ptyDir)
		pids := make([]int, 0, len(holders)*2)
		seenSessions := make(map[int64]bool, len(holders))
		for _, m := range holders {
			pids = append(pids, m.HolderPID, m.ChildPID)
			if !seenSessions[m.SessionID] {
				seenSessions[m.SessionID] = true
				ptyhold.EndSessionHolders(context.Background(), ptyDir, m.SessionID, 2*time.Second, false)
			}
		}
		waitHolderPIDsGone(t, pids)
	})
}

func testHolderCmd() []string {
	return []string{os.Args[0], "--pty-hold"}
}

func waitForBrokerOutput(t *testing.T, b *sessionPTY, substr string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		snap := string(b.buf.Snapshot())
		b.mu.Unlock()
		if strings.Contains(snap, substr) {
			return snap
		}
		time.Sleep(15 * time.Millisecond)
	}
	b.mu.Lock()
	snap := string(b.buf.Snapshot())
	b.mu.Unlock()
	t.Fatalf("timed out waiting for %q in broker output (tail=%q)", substr, tailString(snap, 300))
	return ""
}

func tailString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

func waitForLog(t *testing.T, logs *lockedBuffer, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(logs.String(), substr) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for log %q; got:\n%s", substr, logs.String())
}

var readyRe = regexp.MustCompile(`READY pid=(\d+) marker=(\S+)`)

func testAgentScript() string {
	return `echo "READY pid=$$ marker=$KANBAN_PTY_ID"
while IFS= read -r line; do
  case "$line" in
    FLOOD)
      i=0
      while [ "$i" -lt 2048 ]; do
        printf 'FLOOD-%04d-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n' "$i"
        i=$((i+1))
      done
      # Wait briefly while continuing to produce output so a 5s+ stall triggers
      # the holder write timeout before AFTER_STALL is printed.
      sleep 6
      echo "AFTER_STALL pid=$$ marker=$KANBAN_PTY_ID"
      ;;
    EXIT\ *)
      code=${line#EXIT }
      echo "BYE pid=$$ code=$code"
      exit "$code"
      ;;
    *)
      echo "ECHO:$line pid=$$ marker=$KANBAN_PTY_ID"
      ;;
  esac
done`
}

func dialStalledWSClient(t *testing.T, wsURL string) {
	t.Helper()
	d := websocket.Dialer{
		NetDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var nd net.Dialer
			c, err := nd.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			if tc, ok := c.(*net.TCPConn); ok {
				_ = tc.SetReadBuffer(4096)
			}
			return c, nil
		},
	}
	conn, _, err := d.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("Dial ws: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
}

func TestBrokerReconnectsAfterStallWithRealHolder(t *testing.T) {
	t.Setenv("KANBAN_NO_SYSTEMD_SCOPE", "1")
	logs := captureLogs(t)
	ptyDir := shortPTYDir(t)

	set := newBrokerSet()
	set.ptyDir = ptyDir
	set.holderCmd = testHolderCmd()
	cleanupHolders(t, set, ptyDir)

	sb := &sandbox.Sandbox{
		ID: "sbx-stall-test",
		Spec: sandbox.Spec{
			Direct: true,
		},
	}
	workDir := t.TempDir()
	cmd := []string{"sh", "-c", testAgentScript()}

	b, started, err := set.attach(sb, 901, "agent", "sh", cmd, workDir)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if !started {
		t.Fatalf("initial attach returned started=false; want true")
	}

	readySnap := waitForBrokerOutput(t, b, "READY pid=", 5*time.Second)
	matches := readyRe.FindStringSubmatch(readySnap)
	if matches == nil {
		t.Fatalf("could not parse READY line from %q", readySnap)
	}
	origPID, err := strconv.Atoi(matches[1])
	if err != nil {
		t.Fatalf("parse origPID: %v", err)
	}
	origMarker := matches[2]

	// Also verify start was logged with session and pid.
	waitForLog(t, logs, fmt.Sprintf("session 901: started agent pty (pid %d", origPID), 2*time.Second)

	// Start a WebSocket server that shrinks TCP send buffers and registers
	// clients directly on b so two non-reading clients stall readLoop for ~10s,
	// past holderWriteTimeout (5s).
	wsUpgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, uerr := wsUpgrader.Upgrade(w, r, nil)
		if uerr != nil {
			return
		}
		if tc, ok := conn.UnderlyingConn().(*net.TCPConn); ok {
			_ = tc.SetWriteBuffer(4096)
		}
		if rerr := b.register(conn); rerr != nil {
			_ = conn.Close()
			return
		}
	}))
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	// Two clients that never read will stall broadcastBinaryLocked for ~2 * 5s.
	dialStalledWSClient(t, wsURL)
	dialStalledWSClient(t, wsURL)

	// Wait until both WebSocket handlers have finished registering on b so
	// the flood cannot drain before the stalled clients are attached.
	regDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(regDeadline) {
		b.mu.Lock()
		n := len(b.clients)
		b.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	b.mu.Lock()
	nClients := len(b.clients)
	b.mu.Unlock()
	if nClients != 2 {
		t.Fatalf("expected 2 registered stalled clients, got %d", nClients)
	}

	// Trigger output flood large enough to fill the Unix socket buffer and
	// hold readLoop in broadcastBinaryLocked past holderWriteTimeout (5s).
	if _, err := b.currentProc().Write([]byte("FLOOD\n")); err != nil {
		t.Fatalf("write FLOOD: %v", err)
	}

	// Keep the flood rolling past the socket buffer by writing a burst of
	// echoed lines from a goroutine while the reader is stalled.
	stopFlood := make(chan struct{})
	var stopFloodOnce sync.Once
	var floodWG sync.WaitGroup
	stopFloodFn := func() {
		stopFloodOnce.Do(func() { close(stopFlood) })
		floodWG.Wait()
	}
	t.Cleanup(stopFloodFn)
	floodWG.Go(func() {
		big := bytes.Repeat([]byte("Z"), 2048)
		big = append(big, '\n')
		for range 200 {
			select {
			case <-stopFlood:
				return
			default:
			}
			_, _ = b.currentProc().Write(big)
			time.Sleep(30 * time.Millisecond)
		}
	})

	// Wait for the drop & rejoin log lines.
	waitForLog(t, logs, fmt.Sprintf("session 901: agent pty connection dropped (pid %d", origPID), 20*time.Second)
	stopFloodFn()
	waitForLog(t, logs, fmt.Sprintf("session 901: rejoined agent pty (pid %d", origPID), 10*time.Second)

	// Broker must still be registered and running the exact same process and marker.
	cur := set.get(901, "agent")
	if cur == nil {
		t.Fatalf("broker disappeared after stall; logs:\n%s", logs.String())
	}
	if cur != b {
		t.Fatalf("broker was replaced after stall")
	}
	if cur.marker != origMarker {
		t.Fatalf("marker changed: got %q, want %q", cur.marker, origMarker)
	}
	if err := syscall.Kill(origPID, 0); err != nil {
		t.Fatalf("original agent pid %d died: %v", origPID, err)
	}
	if holders := ptyhold.Discover(ptyDir); len(holders) != 1 || holders[0].ChildPID != origPID {
		t.Fatalf("holders = %+v; want exactly one with ChildPID %d", holders, origPID)
	}

	// Output produced after the stall must be visible.
	wantAfter := fmt.Sprintf("AFTER_STALL pid=%d marker=%s", origPID, origMarker)
	waitForBrokerOutput(t, cur, wantAfter, 12*time.Second)

	// Input must still work through the reconnected holder.
	if _, err := cur.currentProc().Write([]byte("ping-after-stall\n")); err != nil {
		t.Fatalf("write after stall: %v", err)
	}
	wantEcho := fmt.Sprintf("ECHO:ping-after-stall pid=%d marker=%s", origPID, origMarker)
	waitForBrokerOutput(t, cur, wantEcho, 5*time.Second)

	// Re-attaching must return the same broker without starting a second agent.
	b2, started2, err := set.attach(sb, 901, "agent", "sh", cmd, workDir)
	if err != nil {
		t.Fatalf("second attach: %v", err)
	}
	if started2 {
		t.Fatalf("second attach returned started=true; want false")
	}
	if b2 != cur || b2.marker != origMarker {
		t.Fatalf("second attach replaced broker: got %p/%q want %p/%q", b2, b2.marker, cur, origMarker)
	}
}

func TestBrokerRealExitRecordedWithRealHolder(t *testing.T) {
	t.Setenv("KANBAN_NO_SYSTEMD_SCOPE", "1")
	ptyDir := shortPTYDir(t)

	exitCh := make(chan int, 1)
	set := newBrokerSet()
	set.ptyDir = ptyDir
	set.holderCmd = testHolderCmd()
	cleanupHolders(t, set, ptyDir)
	set.onAgentExit = func(_ int64, code *int) {
		if code != nil {
			select {
			case exitCh <- *code:
			default:
			}
		}
	}

	sb := &sandbox.Sandbox{
		ID:   "sbx-exit-test",
		Spec: sandbox.Spec{Direct: true},
	}
	b, started, err := set.attach(sb, 902, "agent", "sh", []string{"sh", "-c", testAgentScript()}, t.TempDir())
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if !started {
		t.Fatalf("attach returned started=false; want true")
	}
	waitForBrokerOutput(t, b, "READY pid=", 5*time.Second)

	if _, err := b.currentProc().Write([]byte("EXIT 7\n")); err != nil {
		t.Fatalf("write EXIT: %v", err)
	}
	select {
	case code := <-exitCh:
		if code != 7 {
			t.Fatalf("exit code = %d, want 7", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for real agent exit to be recorded")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if set.get(902, "agent") == nil && len(ptyhold.Discover(ptyDir)) == 0 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("broker or holder files remained after exit: broker=%v holders=%+v", set.get(902, "agent"), ptyhold.Discover(ptyDir))
}

func TestBrokerAttachRejoinsLiveHolderInsteadOfReplacing(t *testing.T) {
	t.Setenv("KANBAN_NO_SYSTEMD_SCOPE", "1")
	logs := captureLogs(t)
	ptyDir := shortPTYDir(t)

	meta := ptyhold.Meta{
		SessionID: 903,
		Kind:      "agent",
		SandboxID: "sbx-rejoin-test",
		Harness:   "sh",
		Marker:    "agent-ORIGINAL",
	}
	c, _, err := ptyhold.Start(ptyDir, ptyhold.StartOptions{
		Argv:      []string{"sh", "-c", testAgentScript()},
		Env:       append(os.Environ(), ptyMarkerEnv+"=agent-ORIGINAL"),
		Cols:      80,
		Rows:      24,
		Meta:      meta,
		NoSystemd: true,
		HolderCmd: testHolderCmd(),
	})
	if err != nil {
		t.Fatalf("ptyhold.Start: %v", err)
	}
	origPID := c.Pid()
	origHolderPID := c.HolderPid()
	t.Cleanup(func() { endHolderClientAndWait(t, c) })
	c.Close()

	set := newBrokerSet()
	set.ptyDir = ptyDir
	set.holderCmd = testHolderCmd()
	cleanupHolders(t, set, ptyDir)

	sb := &sandbox.Sandbox{
		ID:   "sbx-rejoin-test",
		Spec: sandbox.Spec{Direct: true},
	}
	b, started, err := set.attach(sb, 903, "agent", "sh", []string{"sh", "-c", testAgentScript()}, t.TempDir())
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if started {
		t.Fatalf("attach returned started=true on rejoin; want false")
	}
	t.Cleanup(func() { b.shutdown() })

	if b.marker != "agent-ORIGINAL" {
		t.Fatalf("attach replaced live holder: marker = %q, want %q", b.marker, "agent-ORIGINAL")
	}
	holders := ptyhold.Discover(ptyDir)
	if len(holders) != 1 || holders[0].HolderPID != origHolderPID || holders[0].ChildPID != origPID {
		t.Fatalf("holders = %+v; want holder=%d child=%d", holders, origHolderPID, origPID)
	}
	waitForLog(t, logs, fmt.Sprintf("session 903: rejoined agent pty (pid %d", origPID), 2*time.Second)
	waitForBrokerOutput(t, b, fmt.Sprintf("READY pid=%d marker=agent-ORIGINAL", origPID), 5*time.Second)
}

func TestStopEndsExtraLiveHolder(t *testing.T) {
	t.Setenv("KANBAN_NO_SYSTEMD_SCOPE", "1")
	ctx := context.Background()
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	board := &db.Board{Name: "Test", Slug: "test"}
	if err := store.CreateBoard(ctx, board); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	cols, err := store.ListColumns(ctx, board.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v", err)
	}
	ticket := &db.Ticket{BoardID: board.ID, ColumnID: cols[0].ID, Title: "Extra holder", Slug: "extra-holder"}
	if err := store.CreateTicket(ctx, ticket); err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	sess := &db.Session{
		TicketID:     ticket.ID,
		WorktreePath: t.TempDir(),
		Status:       db.SessionStatusIdle,
	}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	ptyDir := shortPTYDir(t)
	mgr := NewManager(store, hooks.NewRunner(store))
	mgr.SetPTYDir(ptyDir)
	mgr.SetHolderCmd(testHolderCmd())
	cleanupHolders(t, mgr.brokers, ptyDir)

	// Start an unattached "primary" holder for this session (not in mgr.brokers).
	c1, _, err := ptyhold.Start(ptyDir, ptyhold.StartOptions{
		Argv:      []string{"sh", "-c", "sleep 60"},
		Meta:      ptyhold.Meta{SessionID: sess.ID, Kind: "agent", SandboxID: "sbx-extra", Harness: "sh", Marker: "agent-ONE"},
		NoSystemd: true,
		HolderCmd: testHolderCmd(),
	})
	if err != nil {
		t.Fatalf("Start primary holder: %v", err)
	}
	t.Cleanup(func() { endHolderClientAndWait(t, c1) })
	c1.Close()

	// Start an extra "orphan" holder in a separate subdir whose metadata is
	// copied into ptyDir (simulating an orphan left behind after metadata
	// divergence with its own holder/child PIDs).
	orphanDir := shortPTYDir(t)
	c2, _, err := ptyhold.Start(orphanDir, ptyhold.StartOptions{
		Argv:      []string{"sh", "-c", "sleep 60"},
		Meta:      ptyhold.Meta{SessionID: sess.ID, Kind: "agent", SandboxID: "sbx-extra", Harness: "sh", Marker: "agent-ORPHAN"},
		NoSystemd: true,
		HolderCmd: testHolderCmd(),
	})
	if err != nil {
		t.Fatalf("Start orphan holder: %v", err)
	}
	t.Cleanup(func() { endHolderClientAndWait(t, c2) })
	orphanMeta := c2.Meta()
	c2.Close()

	raw, err := json.Marshal(orphanMeta)
	if err != nil {
		t.Fatalf("marshal orphan meta: %v", err)
	}
	orphanMetaPath := filepath.Join(ptyDir, fmt.Sprintf("%d-agent-orphan.json", sess.ID))
	if err := os.WriteFile(orphanMetaPath, raw, 0o600); err != nil {
		t.Fatalf("write orphan meta: %v", err)
	}

	if err := mgr.Stop(ctx, sess.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	for name, pid := range map[string]int{
		"primary child":  c1.Pid(),
		"primary holder": c1.HolderPid(),
		"orphan child":   c2.Pid(),
		"orphan holder":  c2.HolderPid(),
	} {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && pidAlive(pid) {
			time.Sleep(25 * time.Millisecond)
		}
		if pidAlive(pid) {
			t.Errorf("%s pid %d still alive after Stop", name, pid)
		}
	}
	if holders := ptyhold.Discover(ptyDir); len(holders) != 0 {
		t.Errorf("Discover after Stop = %+v; want empty", holders)
	}
}

func pidAlive(pid int) bool {
	return testenv.PIDAlive(pid)
}

func TestStartAgentRejoiningOpenCodeSkipsStartupAndPreservesState(t *testing.T) {
	t.Setenv("KANBAN_NO_SYSTEMD_SCOPE", "1")
	ptyDir := shortPTYDir(t)
	ctx := context.Background()
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	board := &db.Board{Name: "OpenCode", Slug: "opencode"}
	if err := store.CreateBoard(ctx, board); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	cols, err := store.ListColumns(ctx, board.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v", err)
	}
	ticket := &db.Ticket{BoardID: board.ID, ColumnID: cols[0].ID, Title: "OC rejoin", Slug: "oc-rejoin"}
	if err := store.CreateTicket(ctx, ticket); err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	containerID := "sbx-oc-rejoin"
	sess := &db.Session{
		TicketID:     ticket.ID,
		WorktreePath: t.TempDir(),
		ContainerID:  &containerID,
		Model:        "provider/other",
		Status:       db.SessionStatusIdle,
	}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	stateHome := t.TempDir()
	home := t.TempDir()
	_, stateWriteDir := opencodeStateDirFor(stateHome, home, containerID)
	if err := harness.WriteOpencodeModelState(stateWriteDir, "custom/keep-me"); err != nil {
		t.Fatalf("WriteOpencodeModelState: %v", err)
	}
	modelStatePath := filepath.Join(stateWriteDir, "opencode", "model.json")
	origState, err := os.ReadFile(modelStatePath)
	if err != nil {
		t.Fatalf("read model.json: %v", err)
	}

	// Start a live OpenCode holder with no in-memory broker.
	const origMarker = "agent-OPENCODE-ORIG"
	c, _, err := ptyhold.Start(ptyDir, ptyhold.StartOptions{
		Argv:      []string{"sh", "-c", testAgentScript()},
		Env:       append(os.Environ(), ptyMarkerEnv+"="+origMarker),
		Cols:      80,
		Rows:      24,
		NoSystemd: true,
		HolderCmd: testHolderCmd(),
		Meta: ptyhold.Meta{
			SessionID: sess.ID,
			Kind:      "agent",
			SandboxID: containerID,
			Harness:   "opencode",
			Marker:    origMarker,
		},
	})
	if err != nil {
		t.Fatalf("ptyhold.Start: %v", err)
	}
	t.Cleanup(func() { endHolderClientAndWait(t, c) })
	c.Close()

	mgr := NewManager(store, hooks.NewRunner(store))
	mgr.SetPTYDir(ptyDir)
	mgr.SetHolderCmd(testHolderCmd())
	cleanupHolders(t, mgr.brokers, ptyDir)
	mgr.sbMu.Lock()
	mgr.sandboxes[sess.ID] = &sandbox.Sandbox{
		ID: containerID,
		Spec: sandbox.Spec{
			Direct:    true,
			StateHome: stateHome,
			Env: map[string]string{
				"HOME":                    home,
				"KANBAN_API_URL":          "http://127.0.0.1:1",
				"KANBAN_SESSION_ID":       strconv.FormatInt(sess.ID, 10),
				harness.OpencodeConfigEnv: `{"model":"provider/other"}`,
			},
		},
	}
	mgr.sbMu.Unlock()

	started, err := mgr.StartAgent(ctx, sess, "opencode", []string{"sleep", "60"}, sess.WorktreePath)
	if err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	if started {
		t.Fatalf("StartAgent returned started=true on rejoin; want false")
	}
	b := mgr.brokers.get(sess.ID, "agent")
	if b == nil {
		t.Fatal("broker missing after rejoin")
	}
	t.Cleanup(func() { b.shutdown() })
	if b.marker != origMarker {
		t.Fatalf("marker = %q; want %q", b.marker, origMarker)
	}
	b.mu.Lock()
	ready, readyMarker, waitModel := b.ready, b.readyMarker, b.waitModelReady
	b.mu.Unlock()
	if !ready || readyMarker != "" || waitModel {
		t.Fatalf("rejoined OpenCode broker state = ready:%v readyMarker:%q waitModelReady:%v; want true, \"\", false", ready, readyMarker, waitModel)
	}
	afterState, err := os.ReadFile(modelStatePath)
	if err != nil {
		t.Fatalf("read model.json after rejoin: %v", err)
	}
	if !bytes.Equal(origState, afterState) {
		t.Fatalf("model.json was modified on rejoin:\nbefore: %s\nafter:  %s", origState, afterState)
	}

	// SendAgent must deliver immediately without waiting for model-ready or 15s fallback.
	sendDone := make(chan error, 1)
	go func() {
		sendDone <- mgr.SendAgent(sess.ID, "hello-rejoined")
	}()
	select {
	case err := <-sendDone:
		if err != nil {
			t.Fatalf("SendAgent: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SendAgent blocked waiting for startup/model-ready on rejoined OpenCode agent")
	}
	waitForBrokerOutput(t, b, fmt.Sprintf("ECHO:\x1b[200~hello-rejoined\x1b[201~ pid=%d marker=%s", c.Pid(), origMarker), 5*time.Second)
}

func waitForProcessState(t *testing.T, pid int, want byte, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
			if idx := bytes.LastIndexByte(stat, ')'); idx >= 0 && idx+2 < len(stat) && stat[idx+2] == want {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	t.Fatalf("timed out waiting for pid %d state %q (stat=%q)", pid, want, string(stat))
}

func TestBrokerKeepsRetryingLiveHolderPastFastWindow(t *testing.T) {
	t.Setenv("KANBAN_NO_SYSTEMD_SCOPE", "1")
	logs := captureLogs(t)
	ptyDir := shortPTYDir(t)

	set := newBrokerSet()
	set.ptyDir = ptyDir
	set.holderCmd = testHolderCmd()
	var frozenHolderPID atomic.Int64
	cleanupHolders(t, set, ptyDir, func() {
		if pid := int(frozenHolderPID.Load()); pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGCONT)
		}
	})
	set.reconnect = reconnectTiming{
		fastWindow:   250 * time.Millisecond,
		initialDelay: 25 * time.Millisecond,
		maxFastDelay: 50 * time.Millisecond,
		slowDelay:    100 * time.Millisecond,
		dialTimeout:  150 * time.Millisecond,
	}

	sb := &sandbox.Sandbox{
		ID:   "sbx-slow-retry",
		Spec: sandbox.Spec{Direct: true},
	}
	b, started, err := set.attach(sb, 904, "agent", "sh", []string{"sh", "-c", testAgentScript()}, t.TempDir())
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if !started {
		t.Fatalf("attach returned started=false; want true")
	}
	oldClient, ok := b.currentProc().(*ptyhold.Client)
	if !ok {
		t.Fatalf("expected *ptyhold.Client, got %T", b.currentProc())
	}
	holderPID := oldClient.HolderPid()
	origPID := oldClient.Pid()
	t.Cleanup(func() {
		// Shut down the broker before waking/ending the holder so readLoop
		// cannot race into a spurious reconnect during teardown.
		b.shutdown()
		_ = syscall.Kill(holderPID, syscall.SIGCONT)
		endHolderClientAndWait(t, oldClient)
	})

	waitForBrokerOutput(t, b, fmt.Sprintf("READY pid=%d", origPID), 5*time.Second)

	// Freeze the real holder and wait until the kernel actually places it in
	// stopped state ('T') before invoking reconnectHolder, so the initial Dial
	// cannot race ahead of SIGSTOP delivery and kick oldClient off readLoop.
	frozenHolderPID.Store(int64(holderPID))
	if err := syscall.Kill(holderPID, syscall.SIGSTOP); err != nil {
		t.Fatalf("SIGSTOP holder: %v", err)
	}
	waitForProcessState(t, holderPID, 'T', 5*time.Second)

	type reconnectResult struct {
		client *ptyhold.Client
		err    error
	}
	resCh := make(chan reconnectResult, 1)
	go func() {
		c, _, rerr := b.reconnectHolder(oldClient)
		resCh <- reconnectResult{client: c, err: rerr}
	}()

	waitForLog(t, logs, "continuing slow reconnect", 5*time.Second)

	// Stay frozen well past fastWindow: reconnectHolder must NOT give up.
	select {
	case res := <-resCh:
		if res.client != nil {
			res.client.Close()
		}
		stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", holderPID))
		t.Fatalf("reconnectHolder gave up while verified holder was alive: %v (stat=%q, logs:\n%s)", res.err, string(stat), logs.String())
	case <-time.After(300 * time.Millisecond):
	}
	if b.isClosed() || set.get(904, "agent") != b {
		t.Fatal("broker closed while holder was still alive")
	}

	// Unfreeze the holder; reconnectHolder must succeed on its next slow retry.
	if err := syscall.Kill(holderPID, syscall.SIGCONT); err != nil {
		t.Fatalf("SIGCONT holder: %v", err)
	}
	select {
	case res := <-resCh:
		if res.err != nil {
			t.Fatalf("reconnectHolder failed after holder recovered: %v", res.err)
		}
		defer res.client.Close()
		if res.client.Pid() != origPID {
			t.Fatalf("reconnected pid = %d; want %d", res.client.Pid(), origPID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for reconnectHolder to recover after SIGCONT")
	}
}
