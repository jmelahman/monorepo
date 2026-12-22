package api_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/testenv"
)

func TestRunTicketRejoiningLiveHolderDeliversPrompt(t *testing.T) {
	t.Setenv("KANBAN_NO_SYSTEMD_SCOPE", "1")
	t.Setenv("TMPDIR", "/tmp")

	ctx := context.Background()
	f := newMergeFixture(t, "rejoin-prompt")

	// Point codex at a script that fails the test if a second codex is ever
	// launched instead of rejoining the live detached holder.
	binDir := t.TempDir()
	codexScript := filepath.Join(binDir, "codex")
	if err := os.WriteFile(codexScript, []byte("#!/bin/sh\necho SECOND_CODEX_STARTED\nsleep 60\n"), 0o755); err != nil {
		t.Fatalf("write codex script: %v", err)
	}
	t.Setenv("KANBAN_AGENTS_BIN", binDir)

	ptyDir := t.TempDir()
	f.e.sessions.SetPTYDir(ptyDir)
	f.e.sessions.SetHolderCmd([]string{os.Args[0], "--pty-hold"})

	// Start the session normally so its sandbox exists in f.e.sessions.
	sess, err := f.e.sessions.Start(ctx, f.sess.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	var holder *ptyhold.Client
	t.Cleanup(func() {
		// Stop the session/broker first so readLoop cannot race reconnectHolder
		// against holder.End during teardown.
		_ = f.e.sessions.Stop(context.Background(), sess.ID)
		if holder != nil {
			pids := []int{holder.HolderPid(), holder.Pid()}
			_ = holder.End(context.Background(), 2*time.Second)
			for _, pid := range pids {
				if !testenv.WaitPIDGone(pid, 3*time.Second) {
					t.Errorf("holder process pid %d still alive after cleanup", pid)
				}
			}
		}
	})

	// Start a live detached codex holder with NO in-memory broker yet (as after
	// a dropped connection or server restart).
	const origMarker = "agent-CODEX-ORIG"
	outFile := filepath.Join(t.TempDir(), "received.txt")
	c, _, err := ptyhold.Start(ptyDir, ptyhold.StartOptions{
		Argv:      []string{"sh", "-c", fmt.Sprintf(`echo "READY pid=$$ marker=$KANBAN_PTY_ID"; while IFS= read -r line; do printf '%%s\n' "$line" >> %q; done`, outFile)},
		Env:       append(os.Environ(), "KANBAN_PTY_ID="+origMarker),
		Cols:      80,
		Rows:      24,
		NoSystemd: true,
		HolderCmd: []string{os.Args[0], "--pty-hold"},
		Meta: ptyhold.Meta{
			SessionID: sess.ID,
			Kind:      "agent",
			SandboxID: *sess.ContainerID,
			Harness:   "codex",
			Marker:    origMarker,
		},
	})
	if err != nil {
		t.Fatalf("ptyhold.Start: %v", err)
	}
	holder = c
	origPID := c.Pid()
	origHolderPID := c.HolderPid()
	c.Close()

	// Dispatch via POST /api/boards/{id}/run for codex (which puts the prompt
	// in argv on fresh start). Because the live holder is rejoined, started
	// must be false and the prompt must be delivered as a message.
	const wantPrompt = "REVIEW_REJOIN_PROMPT_42"
	resp := f.e.post(fmt.Sprintf("/api/boards/%d/run", f.board.ID), map[string]any{
		"ticket":  f.tk.Slug,
		"harness": "codex",
		"prompt":  wantPrompt,
	})
	assertStatus(t, resp, 200)
	got := decodeJSON[struct {
		Started bool `json:"started"`
	}](t, resp)
	if got.Started {
		t.Fatalf("POST run returned started=true when live holder was rejoined; want false")
	}

	// Same holder and child PID, original marker, prompt delivered to live agent.
	holders := ptyhold.Discover(ptyDir)
	if len(holders) != 1 || holders[0].HolderPID != origHolderPID || holders[0].ChildPID != origPID {
		t.Fatalf("holders = %+v; want single holder=%d child=%d", holders, origHolderPID, origPID)
	}
	if marker, ok := f.e.sessions.AgentMarker(sess.ID); !ok || marker != origMarker {
		t.Fatalf("AgentMarker = %q, %v; want %q, true", marker, ok, origMarker)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(outFile)
		if strings.Contains(string(raw), wantPrompt) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	raw, _ := os.ReadFile(outFile)
	t.Fatalf("prompt %q was not delivered to rejoined codex holder; received=%q", wantPrompt, string(raw))
}

var _ = db.SessionStatusIdle
