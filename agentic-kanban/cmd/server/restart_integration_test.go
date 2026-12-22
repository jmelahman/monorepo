package server_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// freeLoopbackAddr picks an unused loopback port and locks it for the rest of
// the test. Without the cross-process lock, a parallel test in another worktree
// could pick the same port between a restart test's two server runs. Lock files
// live in a fixed directory rather than $TMPDIR because parallel shells can
// have different TMPDIRs.
// See REGRESSIONS.md: "Tests must not race for loopback ports".
func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	lockDir := filepath.Join("/tmp", fmt.Sprintf("kanban-test-ports-%d", os.Getuid()))
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		t.Fatalf("make port lock dir: %v", err)
	}
	for range 100 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen free port: %v", err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatalf("split free addr %q: %v", addr, err)
		}
		lockPath := filepath.Join(lockDir, "port-"+port+".lock")
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("open port lock %s: %v", lockPath, err)
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			_ = f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				continue
			}
			t.Fatalf("lock test port %s: %v", port, err)
		}
		t.Cleanup(func() {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
		})
		return addr
	}
	t.Fatal("no free loopback port")
	return ""
}

func cleanServerEnv(extra ...string) []string {
	drop := map[string]bool{
		"KANBAN_SESSION_ID": true,
		"KANBAN_BOARD_ID":   true,
		"KANBAN_API_URL":    true,
		"KANBAN_DATA_DIR":   true,
		"KANBAN_PTY_ID":     true,
		"KANBAN_CONFIG":     true,
		"KANBAN_SERVER_BIN": true,
		"KANBAN_SOURCE_DIR": true,
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if drop[k] {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

func registerServerCleanup(t *testing.T, cmd *exec.Cmd) {
	t.Cleanup(func() {
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			_ = cmd.Wait()
		}
	})
}

func tryStartKanbanServer(t *testing.T, bin, addr, dataDir string, env []string) (*exec.Cmd, string, error) {
	t.Helper()
	cmd := exec.Command(bin, "serve", "--addr", addr, "--data-dir", dataDir)
	cmd.Env = env
	var logs syncBuffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		return nil, "", fmt.Errorf("start kanban serve: %w", err)
	}

	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		text := logs.String()
		if strings.Contains(text, "address already in use") || strings.Contains(text, "Error:") {
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			var waitErr error
			select {
			case waitErr = <-done:
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
				waitErr = <-done
			}
			if waitErr != nil {
				return nil, logs.String(), fmt.Errorf("server exited before becoming ready: %w", waitErr)
			}
			return nil, logs.String(), errors.New("server exited before becoming ready")
		}
		resp, err := client.Get("http://" + addr + "/api/boards")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.Contains(logs.String(), "kanban listening on") {
				return cmd, logs.String(), nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return nil, logs.String(), errors.New("server did not become ready")
}

func startKanbanServer(t *testing.T, bin, addr, dataDir string, env []string) *exec.Cmd {
	t.Helper()
	cmd, logs, err := tryStartKanbanServer(t, bin, addr, dataDir, env)
	if err != nil {
		t.Fatalf("start kanban serve at %s: %v; logs:\n%s", addr, err, logs)
	}
	registerServerCleanup(t, cmd)
	return cmd
}

// startKanbanServerOnFreeAddr starts a first server on a free port, retrying
// with a fresh port if another process grabbed it before bind. Restarts of
// that server must reuse the returned addr, because recovered sessions point
// at it.
func startKanbanServerOnFreeAddr(t *testing.T, bin string, newDataDir func() string, env []string) (*exec.Cmd, string, string) {
	t.Helper()
	for range 20 {
		addr := freeLoopbackAddr(t)
		dataDir := newDataDir()
		cmd, logs, err := tryStartKanbanServer(t, bin, addr, dataDir, env)
		if err == nil {
			registerServerCleanup(t, cmd)
			return cmd, addr, dataDir
		}
		if strings.Contains(logs, "address already in use") {
			t.Logf("test port %s was taken before startup; trying another", addr)
			continue
		}
		t.Fatalf("start kanban serve at %s: %v; logs:\n%s", addr, err, logs)
	}
	t.Fatal("could not start kanban serve on a free port")
	return nil, "", ""
}

func stopKanbanServer(t *testing.T, cmd *exec.Cmd, sig syscall.Signal) {
	t.Helper()
	if err := cmd.Process.Signal(sig); err != nil {
		t.Fatalf("signal server (%v): %v", sig, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		// Exiting on the signal is the point; how it exited doesn't matter.
		_ = err
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("server did not exit after %v", sig)
	}
}

// apiJSON POSTs body as JSON to url and decodes the 2xx reply into out.
func apiJSON(t *testing.T, url string, body any, out any) {
	t.Helper()
	const method = http.MethodPost
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s %s: %v", method, url, err)
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, url, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("%s %s: status %d: %s", method, url, resp.StatusCode, string(raw))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decode %s %s: %v (body: %s)", method, url, err, string(raw))
		}
	}
}

func dialAttachWS(t *testing.T, addr string, sessionID int64) *websocket.Conn {
	t.Helper()
	wsURL := fmt.Sprintf("ws://%s/ws/sessions/%d/pty", addr, sessionID)
	hdr := http.Header{"Origin": {"http://" + addr}}
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		if resp != nil {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("dial %s: %v (status %d: %s)", wsURL, err, resp.StatusCode, string(raw))
		}
		t.Fatalf("dial %s: %v", wsURL, err)
	}
	return conn
}

func readWSUntil(t *testing.T, conn *websocket.Conn, substr string) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var buf strings.Builder
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("ws read before %q (got %q): %v", substr, buf.String(), err)
		}
		buf.Write(data)
		if strings.Contains(buf.String(), substr) {
			return buf.String()
		}
	}
}

func TestServerShutdownWithOpenEventStreams(t *testing.T) {
	binDir := t.TempDir()
	kanbanBin := filepath.Join(binDir, "kanban")
	build := exec.Command("go", "build", "-o", kanbanBin, "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build kanban: %v\n%s", err, string(out))
	}

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	env := cleanServerEnv("KANBAN_CONFIG="+cfgPath, "KANBAN_BOARD_COMMIT=0")
	srv, addr, _ := startKanbanServerOnFreeAddr(t, kanbanBin, t.TempDir, env)
	baseURL := "http://" + addr

	var board struct {
		ID int64 `json:"id"`
	}
	apiJSON(t, baseURL+"/api/boards", map[string]any{"name": "Shutdown Test", "mount_path": t.TempDir()}, &board)

	// Keep one SSE stream and one 5-minute activity long-poll open while the
	// server receives SIGTERM. Both observe r.Context cancellation.
	eventsResp, err := http.Get(fmt.Sprintf("%s/api/events?boards=%d", baseURL, board.ID))
	if err != nil {
		t.Fatalf("open events stream: %v", err)
	}
	defer eventsResp.Body.Close()
	line, err := bufio.NewReader(eventsResp.Body).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "event: ready") {
		t.Fatalf("read events stream ready: %q, %v", line, err)
	}

	waitResp := make(chan *http.Response, 1)
	go func() {
		resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/wait?consumer=test&timeout=5m", baseURL, board.ID))
		if err != nil {
			waitResp <- nil
			return
		}
		waitResp <- resp
	}()
	time.Sleep(100 * time.Millisecond)

	if err := srv.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signal server: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("server exited with %v, want clean exit", err)
		}
	case <-time.After(3 * time.Second):
		_ = srv.Process.Kill()
		t.Fatal("server did not shut down promptly with open streams")
	}
	if resp := <-waitResp; resp != nil {
		resp.Body.Close()
	}
}

func TestServerRestartWithOpenEventStreamsExits75(t *testing.T) {
	binDir := t.TempDir()
	kanbanBin := filepath.Join(binDir, "kanban")
	build := exec.Command("go", "build", "-o", kanbanBin, "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build kanban: %v\n%s", err, string(out))
	}

	// Rollback only needs regular files at <bin> and <bin>.prev; the running
	// server was started from kanbanBin, so this temp path is untouched until
	// the rollback swaps it.
	serverBin := filepath.Join(t.TempDir(), "kanban-server")
	for _, path := range []string{serverBin, serverBin + ".prev"} {
		if err := os.WriteFile(path, []byte("dummy"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	env := cleanServerEnv(
		"KANBAN_CONFIG="+cfgPath,
		"KANBAN_BOARD_COMMIT=0",
		"KANBAN_SERVER_BIN="+serverBin,
	)
	srv, addr, _ := startKanbanServerOnFreeAddr(t, kanbanBin, t.TempDir, env)
	baseURL := "http://" + addr

	var board struct {
		ID int64 `json:"id"`
	}
	apiJSON(t, baseURL+"/api/boards", map[string]any{"name": "Restart Test", "mount_path": t.TempDir()}, &board)

	eventsResp, err := http.Get(fmt.Sprintf("%s/api/events?boards=%d", baseURL, board.ID))
	if err != nil {
		t.Fatalf("open events stream: %v", err)
	}
	defer eventsResp.Body.Close()
	line, err := bufio.NewReader(eventsResp.Body).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "event: ready") {
		t.Fatalf("read events stream ready: %q, %v", line, err)
	}
	waitResp := make(chan *http.Response, 1)
	go func() {
		resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/wait?consumer=test&timeout=5m", baseURL, board.ID))
		if err != nil {
			waitResp <- nil
			return
		}
		waitResp <- resp
	}()
	time.Sleep(100 * time.Millisecond)

	// A self-deploy/rollback schedules a restart; with open streams shutdown
	// must still finish cleanly and return restartError (exit 75).
	apiJSON(t, baseURL+"/api/server/rollback", nil, nil)

	done := make(chan error, 1)
	go func() { done <- srv.Wait() }()
	select {
	case err := <-done:
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 75 {
			t.Fatalf("server exit = %v, want exit code 75", err)
		}
	case <-time.After(3 * time.Second):
		_ = srv.Process.Kill()
		t.Fatal("server did not restart promptly with open streams")
	}
	if resp := <-waitResp; resp != nil {
		resp.Body.Close()
	}
}

func TestServerRestartKeepsWorkerAgentRunning(t *testing.T) {
	// Keep Unix socket paths below sun_path's limit in Nix shells, whose TMPDIR
	// can itself be long. Set this before the first t.TempDir call.
	t.Setenv("TMPDIR", "/tmp")
	binDir := t.TempDir()
	kanbanBin := filepath.Join(binDir, "kanban")
	build := exec.Command("go", "build", "-o", kanbanBin, "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build kanban: %v\n%s", err, string(out))
	}

	// Place an interactive agent script named "claude" on PATH so the default
	// harness launches it without needing an external LLM CLI.
	agentScript := filepath.Join(binDir, "claude")
	script := "#!/bin/sh\necho \"WORKER_READY pid=$$\"\nwhile IFS= read -r line; do\n  echo \"WORKER_ECHO:$line pid=$$\"\ndone\n"
	if err := os.WriteFile(agentScript, []byte(script), 0o755); err != nil {
		t.Fatalf("write agent script: %v", err)
	}

	for _, tc := range []struct {
		name string
		sig  syscall.Signal
	}{
		{name: "graceful_sigterm", sig: syscall.SIGTERM},
		{name: "crash_sigkill", sig: syscall.SIGKILL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projDir, ".kanban.toml"), []byte("[sandbox]\nenabled = false\n"), 0o644); err != nil {
				t.Fatalf("write .kanban.toml: %v", err)
			}

			cfgPath := filepath.Join(t.TempDir(), "config.toml")
			env := cleanServerEnv(
				"TMPDIR=/tmp",
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"KANBAN_CONFIG="+cfgPath,
				"KANBAN_BOARD_COMMIT=0",
				"KANBAN_NO_SYSTEMD_SCOPE=1",
			)

			// 1. Start the first server instance, create a board/ticket/session, and attach.
			srv1, addr, dataDir := startKanbanServerOnFreeAddr(t, kanbanBin, t.TempDir, env)
			baseURL := "http://" + addr

			var board struct {
				ID int64 `json:"id"`
			}
			apiJSON(t, baseURL+"/api/boards", map[string]any{
				"name":       "Restart Test",
				"mount_path": projDir,
			}, &board)

			var ticket struct {
				ID int64 `json:"id"`
			}
			apiJSON(t, fmt.Sprintf("%s/api/boards/%d/tickets", baseURL, board.ID), map[string]any{
				"title": "Survive server restart",
			}, &ticket)

			var sess struct {
				ID          int64  `json:"id"`
				Status      string `json:"status"`
				ContainerID string `json:"container_id"`
			}
			apiJSON(t, fmt.Sprintf("%s/api/tickets/%d/session", baseURL, ticket.ID), nil, &sess)
			apiJSON(t, fmt.Sprintf("%s/api/sessions/%d/start", baseURL, sess.ID), nil, &sess)
			if sess.ContainerID == "" {
				t.Fatalf("expected non-empty container_id after start, got %+v", sess)
			}
			origContainerID := sess.ContainerID

			ws1 := dialAttachWS(t, addr, sess.ID)
			readyOut := readWSUntil(t, ws1, "WORKER_READY pid=")
			m := regexp.MustCompile(`WORKER_READY pid=(\d+)`).FindStringSubmatch(readyOut)
			if len(m) < 2 {
				t.Fatalf("could not parse agent pid from %q", readyOut)
			}
			agentPID, err := strconv.Atoi(m[1])
			if err != nil || agentPID <= 0 {
				t.Fatalf("invalid agent pid %q", m[1])
			}
			t.Cleanup(func() {
				_ = syscall.Kill(-agentPID, syscall.SIGKILL)
			})

			if err := ws1.WriteMessage(websocket.BinaryMessage, []byte("before-restart\n")); err != nil {
				t.Fatalf("ws1 write: %v", err)
			}
			readWSUntil(t, ws1, fmt.Sprintf("WORKER_ECHO:before-restart pid=%d", agentPID))
			_ = ws1.Close()

			// 2. Stop/kill the first server and confirm the worker agent stays alive.
			stopKanbanServer(t, srv1, tc.sig)
			if err := syscall.Kill(agentPID, 0); err != nil {
				t.Fatalf("worker agent pid %d died when server stopped (%v): %v", agentPID, tc.sig, err)
			}

			// 3. Start a second server against the same data dir and verify recovery.
			srv2 := startKanbanServer(t, kanbanBin, addr, dataDir, env)

			// Reconcile (triggered by Ensure) must see the recovered sandbox as live.
			var afterSess struct {
				ID          int64  `json:"id"`
				Status      string `json:"status"`
				ContainerID string `json:"container_id"`
			}
			apiJSON(t, fmt.Sprintf("%s/api/tickets/%d/session", baseURL, ticket.ID), nil, &afterSess)
			if afterSess.Status == "stopped" || afterSess.Status == "error" {
				t.Fatalf("session marked %q after server restart; want running", afterSess.Status)
			}
			if afterSess.ContainerID != origContainerID {
				t.Fatalf("container_id = %q after restart; want %q", afterSess.ContainerID, origContainerID)
			}

			// Reattaching via WebSocket must replay prior output and talk to the exact same PID.
			ws2 := dialAttachWS(t, addr, sess.ID)
			replayOut := readWSUntil(t, ws2, "WORKER_ECHO:before-restart")
			if !strings.Contains(replayOut, fmt.Sprintf("WORKER_READY pid=%d", agentPID)) {
				t.Errorf("reattached replay missing original READY line: %q", replayOut)
			}
			if err := ws2.WriteMessage(websocket.BinaryMessage, []byte("after-restart\n")); err != nil {
				t.Fatalf("ws2 write: %v", err)
			}
			readWSUntil(t, ws2, fmt.Sprintf("WORKER_ECHO:after-restart pid=%d", agentPID))
			_ = ws2.Close()

			// 4. Stopping the session on the new server must actually terminate the worker.
			apiJSON(t, fmt.Sprintf("%s/api/sessions/%d/stop", baseURL, sess.ID), nil, nil)
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if err := syscall.Kill(agentPID, 0); err != nil {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			if err := syscall.Kill(agentPID, 0); err == nil {
				t.Fatalf("worker agent pid %d still alive after session stop", agentPID)
			}

			stopKanbanServer(t, srv2, syscall.SIGTERM)
		})
	}
}

// A worker whose turn finishes while the server is down must get exactly one
// finish notice after the server restarts: recovery re-derives its state from
// the rendered screen, then autostart has the director running to receive it.
// A later restart sees the idle status and sends nothing again.
func TestServerRestartReconcilesIdleWorkerAndNotifiesOnce(t *testing.T) {
	// Keep Unix socket paths below sun_path's limit in Nix shells, whose
	// TMPDIR can itself be long. Set this before the first t.TempDir call.
	t.Setenv("TMPDIR", "/tmp")
	projDir := t.TempDir()
	kanbantest.MustGit(t, "", "init", "-q", "-b", "main", projDir)
	kanbantest.MustGit(t, projDir, "config", "user.email", "test@example.com")
	kanbantest.MustGit(t, projDir, "config", "user.name", "Test")
	kanbantest.MustGit(t, projDir, "commit", "--allow-empty", "-q", "-m", "init")
	if err := os.WriteFile(filepath.Join(projDir, ".kanban.toml"), []byte("[sandbox]\nenabled = false\n"), 0o644); err != nil {
		t.Fatalf("write .kanban.toml: %v", err)
	}

	binDir := t.TempDir()
	kanbanBin := filepath.Join(binDir, "kanban")
	build := exec.Command("go", "build", "-o", kanbanBin, "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build kanban: %v\n%s", err, string(out))
	}

	recv := filepath.Join(t.TempDir(), "director-input")
	idleMarker := filepath.Join(t.TempDir(), "worker-idle")
	idledMarker := filepath.Join(t.TempDir(), "worker-idled")
	pidsDir := t.TempDir()
	script := `#!/bin/sh
printf '%s\n' "$$" >> "` + pidsDir + `/pids"
case "$KANBAN_ACTOR" in
director)
  printf '> Type your message\n'
  while IFS= read -r line; do
    printf '%s\n' "$line" >> "` + recv + `"
  done
  ;;
*)
  printf 'WORKER_STARTED\n'
  while [ ! -f "` + idleMarker + `" ]; do sleep 0.05; done
  printf '\033[2J\033[1;1H› Ask Codex to do anything\n'
  : > "` + idledMarker + `"
  sleep 60
  ;;
esac
`
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(script), 0o755); err != nil {
			t.Fatalf("write fake %s: %v", name, err)
		}
	}
	// The server samples harness quotas on the activity reports below; answer
	// `agy usage --json` from the fake instead of a host CLI so the test never
	// reads this machine's real account state.
	// See REGRESSIONS.md: "Host usage limits change dispatch and notices".
	agyScript := "#!/bin/sh\nif [ \"$1\" = usage ] && [ \"$2\" = --json ]; then printf '%s' '{\"status\":\"SUCCESS\",\"command\":{\"name\":\"usage\",\"data\":{\"groups\":[]}}}'; exit 0; fi\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(agyScript), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}
	t.Cleanup(func() {
		data, _ := os.ReadFile(filepath.Join(pidsDir, "pids"))
		for line := range strings.FieldsSeq(string(data)) {
			if pid, err := strconv.Atoi(line); err == nil && pid > 0 {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	env := cleanServerEnv(
		"TMPDIR=/tmp",
		"HOME="+t.TempDir(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"KANBAN_CONFIG="+cfgPath,
		"KANBAN_BOARD_COMMIT=0",
		"KANBAN_NO_SYSTEMD_SCOPE=1",
	)

	srv1, addr, dataDir := startKanbanServerOnFreeAddr(t, kanbanBin, t.TempDir, env)
	baseURL := "http://" + addr
	var boardRow struct {
		ID int64 `json:"id"`
	}
	apiJSON(t, baseURL+"/api/boards", map[string]any{
		"name":        "Restart Notices",
		"repo_path":   projDir,
		"base_branch": "main",
	}, &boardRow)

	var ticket struct {
		ID int64 `json:"id"`
	}
	apiJSON(t, fmt.Sprintf("%s/api/boards/%d/tickets", baseURL, boardRow.ID), map[string]any{
		"title": "Finish while server down",
	}, &ticket)

	var sess struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	// Materialize the .board mirror before changing director settings so the
	// restarted server's filesync finds the same board and ticket.
	resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/files", baseURL, boardRow.ID))
	if err != nil {
		t.Fatalf("GET board files: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET board files: status %d", resp.StatusCode)
	}
	req, err := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/boards/%d/director/limits", baseURL, boardRow.ID), strings.NewReader(`{"mode":"operator"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PATCH director limits: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH director limits: status %d", resp.StatusCode)
	}

	apiJSON(t, fmt.Sprintf("%s/api/tickets/%d/session", baseURL, ticket.ID), map[string]string{"harness": "codex"}, &sess)
	apiJSON(t, fmt.Sprintf("%s/api/sessions/%d/start", baseURL, sess.ID), nil, &sess)

	ws1 := dialAttachWS(t, addr, sess.ID)
	readWSUntil(t, ws1, "WORKER_STARTED")
	_ = ws1.Close()

	// A worker turn reported itself working before the outage. The fake agent
	// has no lifecycle hooks, so the DB status stays working until startup
	// reconciliation derives the finished turn from its screen.
	apiJSON(t, fmt.Sprintf("%s/api/sessions/%d/activity", baseURL, sess.ID), map[string]string{"state": "working"}, nil)

	apiJSON(t, fmt.Sprintf("%s/api/boards/%d/director/agent", baseURL, boardRow.ID), map[string]string{"agent": "claude"}, nil)
	apiJSON(t, fmt.Sprintf("%s/api/boards/%d/director/start", baseURL, boardRow.ID), nil, nil)

	stopKanbanServer(t, srv1, syscall.SIGTERM)

	// The worker finishes while no server is listening.
	if err := os.WriteFile(idleMarker, []byte("idle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFile(t, idledMarker, 5*time.Second)
	time.Sleep(200 * time.Millisecond)

	srv2 := startKanbanServer(t, kanbanBin, addr, dataDir, env)
	waitForNoticeCount := func(want int, timeout time.Duration) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for {
			data, _ := os.ReadFile(recv)
			if n := strings.Count(string(data), "[kanban] session"); n >= want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("director received %d finish notices, want %d; input:\n%s", strings.Count(string(data), "[kanban] session"), want, data)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitForNoticeCount(1, 15*time.Second)

	// Reconnecting while the persisted state is already idle must not send
	// the delivered notice again, even with the websocket still open.
	ws2 := dialAttachWS(t, addr, sess.ID)
	readWSUntil(t, ws2, "Ask Codex to do anything")
	time.Sleep(1500 * time.Millisecond)
	data, _ := os.ReadFile(recv)
	if got := strings.Count(string(data), "[kanban] session"); got != 1 {
		t.Fatalf("finish notices after restart = %d, want exactly 1; input:\n%s", got, data)
	}
	if !strings.Contains(string(data), fmt.Sprintf("[kanban] session %d", sess.ID)) || !strings.Contains(string(data), "finished") {
		t.Fatalf("director input missing finished notice for session %d: %q", sess.ID, data)
	}
	_ = ws2.Close()

	// Put the session back into a stale working state on the same idle
	// screen, clear the delivered notices, then reconnect and keep the
	// websocket open while waiting for the newly reconciled finish notice.
	if err := os.WriteFile(recv, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	apiJSON(t, fmt.Sprintf("%s/api/sessions/%d/activity", baseURL, sess.ID), map[string]string{"state": "working"}, nil)
	ws3 := dialAttachWS(t, addr, sess.ID)
	readWSUntil(t, ws3, "Ask Codex to do anything")
	waitForNoticeCount(1, 10*time.Second)
	time.Sleep(300 * time.Millisecond)
	data, _ = os.ReadFile(recv)
	var sessionNotices []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.Contains(line, "[kanban] session") {
			sessionNotices = append(sessionNotices, strings.TrimSpace(line))
		}
	}
	if len(sessionNotices) != 1 {
		t.Fatalf("session notices after reconnect = %d, want exactly 1; input:\n%s", len(sessionNotices), data)
	}
	line := sessionNotices[0]
	if !strings.Contains(line, fmt.Sprintf("[kanban] session %d", sess.ID)) || !strings.Contains(line, "finished") {
		t.Fatalf("reconnect notice = %q, want finished notice for session %d", line, sess.ID)
	}
	resp, err = http.Get(fmt.Sprintf("%s/api/boards/%d/sessions", baseURL, boardRow.ID))
	if err != nil {
		t.Fatalf("GET board sessions: %v", err)
	}
	var boardSessions []struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&boardSessions); err != nil {
		resp.Body.Close()
		t.Fatalf("decode board sessions: %v", err)
	}
	resp.Body.Close()
	status := ""
	for _, s := range boardSessions {
		if s.ID == sess.ID {
			status = s.Status
			break
		}
	}
	if status != "idle" {
		t.Fatalf("session %d status after reconnect = %q, want idle", sess.ID, status)
	}
	_ = ws3.Close()

	// Reconcile persisted the finished state, so the next restart sends no
	// duplicate notice.
	stopKanbanServer(t, srv2, syscall.SIGTERM)
	if err := os.WriteFile(recv, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	srv3 := startKanbanServer(t, kanbanBin, addr, dataDir, env)
	t.Cleanup(func() { stopKanbanServer(t, srv3, syscall.SIGTERM) })

	deadline := time.Now().Add(10 * time.Second)
	for {
		var st struct {
			Running bool `json:"running"`
		}
		resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/director", baseURL, boardRow.ID))
		if err == nil {
			_ = json.NewDecoder(resp.Body).Decode(&st)
			resp.Body.Close()
		}
		if st.Running || time.Now().After(deadline) {
			if !st.Running {
				t.Fatal("director did not autostart on the third server")
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(2 * time.Second)
	data, _ = os.ReadFile(recv)
	if strings.Contains(string(data), "[kanban] session") {
		t.Fatalf("second restart sent a duplicate notice: %q", data)
	}
}

func waitFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("file %s was not created within %s", path, timeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
