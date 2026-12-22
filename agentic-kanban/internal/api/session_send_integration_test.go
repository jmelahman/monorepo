package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// Screens a harness TUI ends on, as printf arguments.
const (
	tuiIdle       = `\342\235\257 \r\n  ? for shortcuts`
	tuiBusy       = `* Waiting on the agent\r\n\342\235\257 \r\n  esc to interrupt`
	tuiPermission = `Bash command\r\nDo you want to proceed?\r\n\342\235\257 1. Yes\r\n  2. No\r\nEsc to cancel`
)

// startTUI runs a terminal program under harnessID's adapter for a new
// session whose hook status is status. It prints screen and logs every byte
// typed into it; if afterEscape is set, its first byte redraws that screen.
func startTUI(t *testing.T, e *testEnv, harnessID, status, screen, afterEscape string) (sess *db.Session, typed func() string) {
	t.Helper()
	sess = e.seedSession(e.seedTicket(e.seedBoard("Sends "+t.Name()), "Talk"))
	sess.Status = status
	if err := e.store.UpsertSession(context.Background(), sess); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "typed")
	script := `stty raw -echo; : >"$1"; printf '\033[2J\033[H` + screen + `'; `
	if afterEscape != "" {
		script += `dd bs=1 count=1 2>/dev/null >>"$1"; printf '\033[2J\033[H` + afterEscape + `'; `
	}
	script += `exec cat >>"$1"`
	if _, err := e.sessions.StartStandalone(sess.ID, &sandbox.Sandbox{ID: fmt.Sprintf("send-%d", sess.ID), Spec: sandbox.Spec{Dir: dir, Direct: true}}, harnessID, []string{"sh", "-c", script, "tui", log}, dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.sessions.StopAgent(context.Background(), sess.ID) })
	deadline := time.Now().Add(10 * time.Second)
	for {
		raw, _, _, err := e.sessions.AgentScreenSize(sess.ID)
		if err == nil && len(raw) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the TUI never drew: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Let the whole screen arrive.
	time.Sleep(200 * time.Millisecond)
	return sess, func() string {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func sendTo(t *testing.T, e *testEnv, id int64, text string, interrupt bool) (int, session.SendReport, string) {
	t.Helper()
	resp := e.post(fmt.Sprintf("/api/sessions/%d/send", id), map[string]any{"text": text, "interrupt": interrupt})
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var report session.SendReport
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &report); err != nil {
			t.Fatalf("report %q: %v", body, err)
		}
	}
	return resp.StatusCode, report, string(body)
}

// pasted is what a sent message leaves in the TUI's log.
func pasted(text string) string { return "\x1b[200~" + text + "\x1b[201~\r" }

func waitTyped(t *testing.T, typed func() string, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for typed() != want {
		if time.Now().After(deadline) {
			t.Fatalf("typed %q, want %q", typed(), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSendReportsDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, harness, status, screen, want string
	}{
		{"idle", "claude", db.SessionStatusIdle, tuiIdle, session.DeliveryDelivered},
		{"busy", "claude", db.SessionStatusWorking, tuiBusy, session.DeliveryQueued},
		{"permission prompt", "claude", db.SessionStatusAwaitingPerm, tuiPermission, session.DeliveryUnknown},
		{"no evidence", "claude", db.SessionStatusStarting, `loading`, session.DeliveryUnknown},
		{"harness without interrupt", "agy", db.SessionStatusWorking, `? for shortcuts\r\nthinking`, session.DeliveryQueued},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			sess, typed := startTUI(t, e, tc.harness, tc.status, tc.screen, "")
			code, report, body := sendTo(t, e, sess.ID, "hello", false)
			if code != http.StatusOK || report.Delivery != tc.want || report.Interrupted {
				t.Fatalf("send = %d %s, want delivery %q", code, body, tc.want)
			}
			// Without the flag it types the message and nothing else.
			waitTyped(t, typed, pasted("hello"))
		})
	}
}

func TestSendInterrupt(t *testing.T) {
	for _, tc := range []struct {
		name, harness, status, screen, after string
		code                                 int
		delivery, typed, refusal             string
		interrupted                          bool
	}{
		{
			name: "idle", harness: "claude", status: db.SessionStatusIdle, screen: tuiIdle,
			code: http.StatusOK, delivery: session.DeliveryDelivered, typed: pasted("stop"),
		},
		{
			name: "busy", harness: "claude", status: db.SessionStatusWorking, screen: tuiBusy, after: tuiIdle,
			code: http.StatusOK, delivery: session.DeliveryDelivered, typed: "\x1b" + pasted("stop"), interrupted: true,
		},
		{
			// An approved tool still running leaves the stored status behind.
			name: "busy after approval", harness: "claude", status: db.SessionStatusAwaitingPerm, screen: tuiBusy, after: tuiIdle,
			code: http.StatusOK, delivery: session.DeliveryDelivered, typed: "\x1b" + pasted("stop"), interrupted: true,
		},
		{
			name: "permission prompt", harness: "claude", status: db.SessionStatusWorking, screen: tuiPermission,
			code: http.StatusConflict, refusal: "permission prompt",
		},
		{
			name: "unrecognized prompt reported by hook", harness: "claude", status: db.SessionStatusAwaitingPerm, screen: `Pick one`,
			code: http.StatusConflict, refusal: "permission prompt",
		},
		{
			name: "no evidence", harness: "claude", status: db.SessionStatusStarting, screen: `loading`,
			code: http.StatusConflict, refusal: "can't tell",
		},
		{
			name: "unsupported harness", harness: "agy", status: db.SessionStatusWorking, screen: `? for shortcuts\r\nthinking`,
			code: http.StatusConflict, refusal: "no safe interrupt",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			sess, typed := startTUI(t, e, tc.harness, tc.status, tc.screen, tc.after)
			code, report, body := sendTo(t, e, sess.ID, "stop", true)
			if code != tc.code || report.Delivery != tc.delivery || report.Interrupted != tc.interrupted || !strings.Contains(body, tc.refusal) {
				t.Fatalf("interrupt = %d %s", code, body)
			}
			waitTyped(t, typed, tc.typed)
		})
	}
}
