package api_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jmelahman/kanban/internal/sandbox"
)

func dialBoardShell(t *testing.T, e *testEnv, boardID int64) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(e.srv.URL, "http") + fmt.Sprintf("/ws/boards/%d/shell", boardID)
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {e.srv.URL}})
	if err != nil {
		if resp != nil {
			t.Fatalf("dial board shell: %v (status %d)", err, resp.StatusCode)
		}
		t.Fatalf("dial board shell: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// runShellAndWait types command into the board shell and returns once the
// shell's answer contains want. The deadline only bounds a broken shell: a
// working one can legitimately take many seconds to start and answer when the
// machine is loaded (measured 3–12s with the suite running under a 40-process
// CPU load with -race), so it is set far above what a healthy unload run
// needs (~50ms).
func runShellAndWait(t *testing.T, conn *websocket.Conn, command, want string) {
	t.Helper()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(command+"\r")); err != nil {
		t.Fatalf("write shell command: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	var out strings.Builder
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read shell output waiting for %q: %v\noutput so far: %q", want, err, out.String())
		}
		out.Write(data)
		if strings.Contains(out.String(), want) {
			return
		}
	}
}

// waitShellExit drains the connection until the broker closes it behind the
// exiting shell. The shell's zsh wrapper flushes $HISTFILE — under the board's
// shells/ state dir — as it exits; returning before that flush lets it land
// during t.TempDir's RemoveAll, which then fails with "directory not empty"
// (seen 3 in 50 under a 40-process CPU load).
func waitShellExit(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			var ne net.Error
			if (errors.As(err, &ne) && ne.Timeout()) || errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("timed out waiting for shell exit: %v", err)
			}
			return
		}
	}
}

func TestDirectorShellStartsAtBoardCheckout(t *testing.T) {
	e := newEnv(t)

	t.Run("repo root board", func(t *testing.T) {
		b := e.seedBoard("Root Shell")
		conn := dialBoardShell(t, e, b.ID)
		want := fmt.Sprintf("__ENV_%d|%s|__", b.ID, e.repoPath)
		runShellAndWait(t, conn, `printf '__ENV_%s|%s|%s__\n' "$KANBAN_BOARD_ID" "$PWD" "$KANBAN_SESSION_ID"`, want)
		if err := conn.WriteMessage(websocket.TextMessage, []byte("exit\r")); err != nil {
			t.Fatalf("exit shell: %v", err)
		}
		waitShellExit(t, conn)
	})

	t.Run("project board", func(t *testing.T) {
		b := e.seedBoard("Project Shell")
		project := "services/api"
		if err := os.MkdirAll(filepath.Join(e.repoPath, project), 0o755); err != nil {
			t.Fatal(err)
		}
		resp := e.patch(fmt.Sprintf("/api/boards/%d", b.ID), map[string]any{"project_dir": project})
		assertStatus(t, resp, http.StatusOK)
		conn := dialBoardShell(t, e, b.ID)
		want := fmt.Sprintf("__ENV_%d|%s|__", b.ID, filepath.Join(e.repoPath, project))
		runShellAndWait(t, conn, `printf '__ENV_%s|%s|%s__\n' "$KANBAN_BOARD_ID" "$PWD" "$KANBAN_SESSION_ID"`, want)
		if err := conn.WriteMessage(websocket.TextMessage, []byte("exit\r")); err != nil {
			t.Fatalf("exit shell: %v", err)
		}
		waitShellExit(t, conn)
	})
}

func TestDirectorShellStripsSessionID(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Shell Env")
	if err := e.store.SetBoardEnvVar(context.Background(), b.ID, "KANBAN_SESSION_ID", "from-board"); err != nil {
		t.Fatalf("SetBoardEnvVar: %v", err)
	}
	t.Setenv("KANBAN_SESSION_ID", "from-server")

	conn := dialBoardShell(t, e, b.ID)
	runShellAndWait(t, conn, `if [ -n "${KANBAN_SESSION_ID+x}" ]; then printf '__LEAK_%s__\n' "$KANBAN_SESSION_ID"; else printf '__%s__\n' UNSET; fi`, "__UNSET__")
	if err := conn.WriteMessage(websocket.TextMessage, []byte("exit\r")); err != nil {
		t.Fatalf("exit shell: %v", err)
	}
	waitShellExit(t, conn)
}

func TestDirectorShellPersistsAndIsIndependentOfDirectorAgent(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Shell Lifecycle")
	dirID := -b.ID
	agentSandbox := &sandbox.Sandbox{ID: "test-director-agent", Spec: sandbox.Spec{Dir: e.repoPath, Direct: true}}
	started, err := e.sessions.StartStandalone(dirID, agentSandbox, "agy", []string{"sh", "-c", "sleep 60"}, e.repoPath)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v", started, err)
	}
	t.Cleanup(func() { e.sessions.StopAgent(context.Background(), dirID) })

	conn := dialBoardShell(t, e, b.ID)
	runShellAndWait(t, conn, `export KANBAN_SHELL_PERSIST=kept; printf '__SET_%s__\n' "$KANBAN_SHELL_PERSIST"`, "__SET_kept__")
	_ = conn.Close()

	// A new connection reattaches to the same per-board shell instead of
	// starting a fresh one.
	conn = dialBoardShell(t, e, b.ID)
	runShellAndWait(t, conn, `printf '__PERSIST_%s__\n' "$KANBAN_SHELL_PERSIST"`, "__PERSIST_kept__")

	// Stopping the director agent leaves the shell running.
	e.sessions.StopAgent(context.Background(), dirID)
	if e.sessions.AgentRunning(dirID) {
		t.Fatal("director agent still running after StopAgent")
	}
	runShellAndWait(t, conn, `printf '__STILL_%s__\n' alive`, "__STILL_alive__")
	if err := conn.WriteMessage(websocket.TextMessage, []byte("exit\r")); err != nil {
		t.Fatalf("exit shell: %v", err)
	}
	waitShellExit(t, conn)
}

func TestDirectorShellUnknownBoard(t *testing.T) {
	e := newEnv(t)
	resp := e.get("/ws/boards/9999/shell")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown board shell = %s, want 404", resp.Status)
	}
}
