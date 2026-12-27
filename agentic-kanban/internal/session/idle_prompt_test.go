package session

import (
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

func TestIdlePromptShown(t *testing.T) {
	for _, tc := range []struct {
		name, harness, screen string
		want                  bool
	}{
		{"ready", "opencode", "Build  ctrl+p commands", true},
		{"old spinner cleared", "opencode", "⠋ esc to interrupt\r\n\x1b[2J\x1b[HBuild  ctrl+p commands", true},
		{"spinner below older prompt", "opencode", "Ask anything\r\n⠋ esc to interrupt", false},
		{"permission prompt", "opencode", "Ask anything\r\nPermission required", false},
		{"no prompt", "opencode", "loading", false},
		{"codex finished turn with approve this one and bare prompt", "codex", "› approve this one\r\nStopped for your review.\r\n›\r\n? for shortcuts", true},
		{"codex busy", "codex", "• Working (3s • esc to interrupt)\r\n› Ask Codex to do anything", false},
		{"codex approval dialog above placeholder", "codex", "Would you like to run the following command?\r\n1. Yes, proceed (y)\r\nPress enter to confirm or esc to cancel\r\n› Ask Codex to do anything\r\n? for shortcuts", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := idlePromptShown(tc.harness, []byte(tc.screen), 120, 40); got != tc.want {
				t.Errorf("idlePromptShown = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIdleAtPromptSkipsUnsafeSend(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		closed       bool
		typing       int
		recentInput  bool
		want         bool
	}{
		{name: "idle", status: db.SessionStatusIdle, want: true},
		{name: "working", status: db.SessionStatusWorking},
		{name: "awaiting permission", status: db.SessionStatusAwaitingPerm},
		{name: "reviewing", status: db.SessionStatusReviewing},
		{name: "stopped", status: db.SessionStatusStopped},
		{name: "closed PTY", status: db.SessionStatusIdle, closed: true},
		{name: "user typing", status: db.SessionStatusIdle, typing: 1},
		{name: "prompt just submitted", status: db.SessionStatusIdle, recentInput: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &sessionPTY{hasOutput: true, closed: tc.closed, typingLen: tc.typing, buf: newRingBuffer(128)}
			b.buf.Write([]byte("Ask anything"))
			if tc.recentInput {
				b.lastInput = time.Now()
			}
			if got := b.idleAtPrompt(tc.status); got != tc.want {
				t.Errorf("idleAtPrompt = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSendAgentIfIdleSkipsMissingOrAlreadySending(t *testing.T) {
	b := &sessionPTY{}
	m := &Manager{brokers: &brokerSet{perSess: map[brokerKey]*sessionPTY{{sessionID: 1, kind: "agent"}: b}}}
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	for _, id := range []int64{1, 2} {
		if err := m.SendAgentIfIdle(id, db.SessionStatusIdle, "notice"); err != nil {
			t.Errorf("SendAgentIfIdle(%d) = %v", id, err)
		}
	}
}
