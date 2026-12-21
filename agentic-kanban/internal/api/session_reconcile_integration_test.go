package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// Startup/reconnect reconciliation must not be limited to rows stuck in
// working: an awaiting_perm row whose screen now shows the idle prompt or is
// busy again, and an idle row whose screen is busy, must all be updated.
func TestReconcileSessionActivityAppliesActiveStateTransitions(t *testing.T) {
	tests := []struct {
		name         string
		status       string
		harness      string
		command      []string
		waitFor      string
		positiveID   bool
		wantStatus   string
		wantFinished int
	}{
		{
			name:         "awaiting_perm screen now idle finishes",
			status:       db.SessionStatusAwaitingPerm,
			harness:      "codex",
			command:      []string{"bash", "-c", `cat "$1"; sleep 30`, "screen", "fixture"},
			waitFor:      "Ask Codex to do anything",
			wantStatus:   db.SessionStatusIdle,
			wantFinished: 1,
		},
		{
			name:       "awaiting_perm screen positive busy signal becomes working",
			status:     db.SessionStatusAwaitingPerm,
			harness:    "opencode",
			command:    []string{"bash", "-c", `printf '\xe2\xa0\x8b\n'; sleep 30`},
			waitFor:    "\u280b",
			wantStatus: db.SessionStatusWorking,
		},
		{
			name:       "awaiting_perm recent unrecognized output stays awaiting_perm",
			status:     db.SessionStatusAwaitingPerm,
			harness:    "claude",
			command:    []string{"bash", "-c", `printf 'Compiling main.go\n'; sleep 30`},
			waitFor:    "Compiling main.go",
			wantStatus: db.SessionStatusAwaitingPerm,
		},
		{
			name:       "idle screen busy becomes working",
			status:     db.SessionStatusIdle,
			harness:    "claude",
			command:    []string{"bash", "-c", `printf 'Building project...\n'; sleep 30`},
			waitFor:    "Building project...",
			wantStatus: db.SessionStatusWorking,
		},
		{
			name:         "idle screen still idle does not finish again",
			status:       db.SessionStatusIdle,
			harness:      "codex",
			command:      []string{"bash", "-c", `cat "$1"; sleep 30`, "screen", "fixture"},
			waitFor:      "Ask Codex to do anything",
			wantStatus:   db.SessionStatusIdle,
			wantFinished: 0,
		},
		{
			name:         "reconnect skips stopped session",
			status:       db.SessionStatusStopped,
			harness:      "codex",
			command:      []string{"bash", "-c", `cat "$1"; sleep 30`, "screen", "fixture"},
			waitFor:      "Ask Codex to do anything",
			positiveID:   true,
			wantStatus:   db.SessionStatusStopped,
			wantFinished: 0,
		},
		{
			name:         "reconnect skips errored session",
			status:       db.SessionStatusError,
			harness:      "codex",
			command:      []string{"bash", "-c", `cat "$1"; sleep 30`, "screen", "fixture"},
			waitFor:      "Ask Codex to do anything",
			positiveID:   true,
			wantStatus:   db.SessionStatusError,
			wantFinished: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			e := newEnv(t)
			board := e.seedBoard("Reconcile")
			ticket := e.seedTicket(board, "Reconcile activity")
			sess := e.seedSession(ticket)
			sess.Status = tc.status
			if err := e.store.UpsertSession(t.Context(), sess); err != nil {
				t.Fatal(err)
			}
			raw, err := filepath.Abs(filepath.Join("..", "session", "testdata", "codex-idle.raw"))
			if err != nil {
				t.Fatal(err)
			}
			cmd := append([]string(nil), tc.command...)
			for i, arg := range cmd {
				if arg == "fixture" {
					cmd[i] = raw
				}
			}
			sb := &sandbox.Sandbox{ID: fmt.Sprintf("reconcile-%d", sess.ID), Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
			started, err := e.sessions.StartStandalone(sess.ID, sb, tc.harness, cmd, e.dir)
			if err != nil || !started {
				t.Fatalf("StartStandalone = %v, %v; want started", started, err)
			}
			t.Cleanup(func() { e.sessions.StopAgent(context.Background(), sess.ID) })

			deadline := time.Now().Add(5 * time.Second)
			for {
				screen, _ := e.sessions.AgentScreen(sess.ID)
				if strings.Contains(string(screen), tc.waitFor) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("agent screen never showed %q: %q", tc.waitFor, screen)
				}
				time.Sleep(25 * time.Millisecond)
			}

			reconcileID := int64(0)
			if tc.positiveID {
				reconcileID = sess.ID
			}
			e.sessions.ReconcileActivity(t.Context(), reconcileID)
			got, err := e.store.GetSession(t.Context(), sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != tc.wantStatus {
				t.Fatalf("status after reconcile = %q, want %q", got.Status, tc.wantStatus)
			}

			// Reconciling again is a no-op: the status is already at the
			// derived target, so it must not re-emit the finished event.
			e.sessions.ReconcileActivity(t.Context(), reconcileID)
			resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/activity?kinds=session.finished", e.srv.URL, board.ID))
			if err != nil {
				t.Fatal(err)
			}
			var entries []map[string]any
			if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
				resp.Body.Close()
				t.Fatal(err)
			}
			resp.Body.Close()
			if len(entries) != tc.wantFinished {
				t.Fatalf("finished activity entries = %d, want %d: %v", len(entries), tc.wantFinished, entries)
			}
		})
	}
}
