package api_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

// Claude Code's input box showing a suggested reply, as printf arguments.
const tuiSuggested = `\342\224\200\342\224\200\342\224\200\r\n\342\235\257\302\240\033[7my\033[27m\033[2mes, fix those\033[22m\r\n\342\224\200\342\224\200\342\224\200\r\n  ? for shortcuts`

// A worker that finished its turn and shows a suggested reply gets Claude's
// idle reminder a minute later. It must stay idle and take a message.
func TestSendToClaudeSuggestedReply(t *testing.T) {
	e := newEnv(t)
	sess, typed := startTUI(t, e, "claude", db.SessionStatusIdle, tuiSuggested, "")
	time.Sleep(session.PromptBlockedGrace)

	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{"state": "waiting"}), http.StatusNoContent)
	got, err := e.store.GetSession(t.Context(), sess.ID)
	if err != nil || got.Status != db.SessionStatusIdle {
		t.Fatalf("status after the idle reminder = %v, %v; want idle", got, err)
	}

	code, report, body := sendTo(t, e, sess.ID, "hello", false)
	if code != http.StatusOK || report.Delivery != session.DeliveryDelivered {
		t.Fatalf("send = %d %s, want delivered", code, body)
	}
	waitTyped(t, typed, pasted("hello"))
}
