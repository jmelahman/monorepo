package api_test

import (
	"context"
	"encoding/json"
	"errors"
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
	tuiAgyTask    = `> \r\n  \342\227\217 [08:53:11] bash tests/run.sh running\r\n  ? for shortcuts \302\267 accept-edits \302\267 1 task(s)`
	tuiAgyTaskCmd = `> \r\n  \342\227\217 [08:53:11] bash -c "echo (y/n)" running\r\n  ? for shortcuts \302\267 accept-edits \302\267 1 task(s)`
	// Emit agy's ReadyMarker first so waitReady returns immediately, then
	// clear and draw the permission prompt as a live session would.
	tuiAgyPerm           = `? for shortcuts\033[2J\033[HRequesting permission for:\r\n   ls\r\nRun this command?\r\n> 1. Yes, run command\r\n  2. No, cancel\r\n  \342\227\217 [08:53:11] bash tests/run.sh running\r\nesc to cancel \302\267 1 task(s)`
	tuiCodexIdleFinished = `\342\200\272 Please review and approve this one.\r\n\342\200\242 Checked changes\r\n\r\nStopped for your review.\r\n\r\nFriction: interrupted shell sessions and a read-only Go cache; resolved and reported.\r\n\r\n\342\200\272\r\n               ? for shortcuts`
	tuiCodexIdleFooter   = `\342\200\272 Please review and approve this one.\r\n\342\200\242 Checked changes\r\n\r\nStopped for your review.\r\n\r\nFriction: interrupted shell sessions and a read-only Go cache; resolved and reported.\r\n\r\n               ? for shortcuts`
	tuiCodexPerm         = `Would you like to run the following command?\r\n$ rm -rf node_modules\r\n\r\n1. Yes, proceed (y)\r\n2. No, and tell Codex what to do differently (esc)\r\n\r\nPress enter to confirm or esc to cancel\r\n\r\n  \342\200\272 Ask Codex to do anything\r\n\r\n  ? for shortcuts`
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
		{"prompt dismissed without a hook", "claude", db.SessionStatusAwaitingPerm, tuiIdle, session.DeliveryUnknown},
		{"transcript quoting a prompt", "claude", db.SessionStatusIdle, `Do you want to proceed?\r\n` + tuiIdle, session.DeliveryUnknown},
		{"no evidence", "claude", db.SessionStatusStarting, `loading`, session.DeliveryUnknown},
		{"harness without interrupt", "agy", db.SessionStatusWorking, `? for shortcuts\r\nthinking`, session.DeliveryQueued},
		{"agy background task row", "agy", db.SessionStatusWorking, tuiAgyTask, session.DeliveryQueued},
		{"agy background task row over stale awaiting_perm", "agy", db.SessionStatusAwaitingPerm, tuiAgyTask, session.DeliveryQueued},
		{"agy background task row echoing prompt words", "agy", db.SessionStatusWorking, tuiAgyTaskCmd, session.DeliveryQueued},
		{"codex finished turn with approve this one and bare prompt", "codex", db.SessionStatusIdle, tuiCodexIdleFinished, session.DeliveryDelivered},
		{"codex finished turn with approve this one and footer only", "codex", db.SessionStatusIdle, tuiCodexIdleFooter, session.DeliveryUnknown},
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

func TestSendRefusedByDialog(t *testing.T) {
	for _, tc := range []struct{ name, harness, status, screen string }{
		{"permission prompt", "claude", db.SessionStatusWorking, tuiPermission},
		{"prompt only the hook knows", "claude", db.SessionStatusAwaitingPerm, `Pick one`},
		{"agy permission prompt alongside background task", "agy", db.SessionStatusWorking, tuiAgyPerm},
		{"codex permission prompt above Ask Codex placeholder", "codex", db.SessionStatusWorking, tuiCodexPerm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			sess, typed := startTUI(t, e, tc.harness, tc.status, tc.screen, "")
			code, _, body := sendTo(t, e, sess.ID, "hello", false)
			if code != http.StatusConflict || !strings.Contains(body, "permission prompt") || !strings.Contains(body, "--answer") {
				t.Fatalf("send = %d %s, want a refusal", code, body)
			}
			if err := e.sessions.SendAgent(sess.ID, "hello"); !errors.Is(err, session.ErrPermissionPrompt) {
				t.Fatalf("SendAgent = %v, want ErrPermissionPrompt", err)
			}
			if err := e.sessions.SendAgentIfIdle(sess.ID, tc.status, "hello"); !errors.Is(err, session.ErrPermissionPrompt) {
				t.Fatalf("SendAgentIfIdle = %v, want ErrPermissionPrompt", err)
			}
			time.Sleep(200 * time.Millisecond)
			if got := typed(); got != "" {
				t.Fatalf("typed %q into the dialog", got)
			}
		})
	}
}

// A Claude prompt showing only a suggested reply takes a message, which is all
// that gets typed: the suggestion is never accepted into it.
func TestSendOverClaudeSuggestion(t *testing.T) {
	fixture, err := filepath.Abs("../session/testdata/claude-suggestion-partial-repaint.raw")
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	sess, typed := startTUI(t, e, "claude", db.SessionStatusAwaitingPerm, `'; cat "`+fixture+`"; printf '`, "")
	code, _, body := sendTo(t, e, sess.ID, "carry on", false)
	if code != http.StatusOK {
		t.Fatalf("send = %d %s", code, body)
	}
	waitTyped(t, typed, pasted("carry on"))
}

// Captured agy 1.5.29 busy screens queue messages instead of being refused as
// open dialogs, while a real captured agy permission prompt is still refused.
func TestSendCapturedAgyScreens(t *testing.T) {
	for _, tc := range []struct {
		name, file, status string
		wantCode           int
		wantDelivery       string
	}{
		{"running command with background task", "../session/testdata/agy-running-command-with-bg-task.raw", db.SessionStatusWorking, http.StatusOK, session.DeliveryQueued},
		{"running turn with bare composer", "../session/testdata/agy-running-turn-bare-prompt.raw", db.SessionStatusWorking, http.StatusOK, session.DeliveryQueued},
		{"run command permission prompt", "../session/testdata/agy-run-command-prompt.raw", db.SessionStatusWorking, http.StatusConflict, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture, err := filepath.Abs(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			e := newEnv(t)
			screen := `? for shortcuts\033[2J\033[H'; cat "` + fixture + `"; printf '`
			sess, typed := startTUI(t, e, "agy", tc.status, screen, "")
			code, report, body := sendTo(t, e, sess.ID, "carry on", false)
			if code != tc.wantCode {
				t.Fatalf("send = %d %s, want %d", code, body, tc.wantCode)
			}
			if tc.wantCode == http.StatusOK {
				if report.Delivery != tc.wantDelivery {
					t.Fatalf("delivery = %q, want %q (%s)", report.Delivery, tc.wantDelivery, body)
				}
				waitTyped(t, typed, pasted("carry on"))
				return
			}
			if !strings.Contains(body, "permission prompt") || !strings.Contains(body, "--answer") {
				t.Fatalf("refusal = %s, want permission prompt refusal", body)
			}
			time.Sleep(200 * time.Millisecond)
			if got := typed(); got != "" {
				t.Fatalf("typed %q into the dialog", got)
			}
		})
	}
}

// --answer answers the prompt, and a message held for it follows once it
// closes.
func TestSendAnswerThenHeldMessage(t *testing.T) {
	e := newEnv(t)
	sess, typed := startTUI(t, e, "claude", db.SessionStatusAwaitingPerm, tuiPermission, tuiIdle)
	held := make(chan error, 1)
	go func() { held <- e.sessions.SendAgentWhenClear(sess.ID, "findings") }()
	time.Sleep(time.Second)
	if got := typed(); got != "" {
		t.Fatalf("typed %q into the dialog", got)
	}

	resp := e.post(fmt.Sprintf("/api/sessions/%d/send", sess.ID), map[string]any{"text": "1", "answer": true})
	assertStatus(t, resp, http.StatusOK)

	select {
	case err := <-held:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the held message was never sent")
	}
	waitTyped(t, typed, pasted("1")+pasted("findings"))
}

func TestSendAnswerCannotInterrupt(t *testing.T) {
	e := newEnv(t)
	assertStatus(t, e.post("/api/sessions/1/send", map[string]any{"text": "1", "answer": true, "interrupt": true}), http.StatusBadRequest)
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
