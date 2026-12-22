package session

import (
	"bytes"
	"log"
	"time"

	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// agentReadyTimeout bounds how long after an agent starts text typed into it
// waits for its harness's ready marker. Past it the text is typed anyway, as
// it was before there was a wait.
const agentReadyTimeout = 60 * time.Second

// readyQuiet is how long the terminal must stay quiet once the ready marker
// shows before typing, so the TUI has finished drawing its prompt;
// readyQuietMax caps that wait for a TUI that never stops redrawing.
// modelReadyWait bounds the extra wait for OpenCode's activity plugin to
// confirm the configured model has finished loading after ReadyMarker shows.
const (
	readyQuiet     = 300 * time.Millisecond
	readyQuietMax  = 3 * time.Second
	modelReadyWait = 15 * time.Second
	readyPoll      = 50 * time.Millisecond
)

// readyMarkerFor is the text an agent of harnessID shows once it reads
// typed input, or "" when there's nothing to wait for.
func readyMarkerFor(kind, harnessID string) string {
	if kind != "agent" || !harness.IsKnown(harnessID) {
		return ""
	}
	return harness.Get(harnessID).ReadyMarker
}

// waitOpencodeModelReady reports whether waitReady should hold the first
// prompt until the kanban-activity plugin confirms OpenCode loaded its
// configured model.
func waitOpencodeModelReady(kind, harnessID string, sb *sandbox.Sandbox) bool {
	if kind != "agent" || harnessID != "opencode" || sb == nil {
		return false
	}
	if sb.Spec.Env["KANBAN_API_URL"] == "" || sb.Spec.Env["KANBAN_SESSION_ID"] == "" {
		return false
	}
	return harness.OpencodeConfigHasExpectedModel(sb.Spec.Env[harness.OpencodeConfigEnv])
}

// MarkAgentModelReady records that the session's OpenCode plugin confirmed the
// configured model is loaded, unblocking SendAgent once the TUI settles.
func (m *Manager) MarkAgentModelReady(id int64) {
	b := m.brokers.get(id, "agent")
	if b == nil {
		return
	}
	b.mu.Lock()
	if !b.modelReady {
		b.modelReady = true
		b.modelReadyAt = time.Now()
	}
	b.mu.Unlock()
}

// waitReady blocks until the agent's TUI is ready for typed input: its
// ready marker is on screen and the terminal has gone quiet. For OpenCode
// sessions with the activity plugin configured, it also waits for the plugin
// to report the configured model is loaded and for the TUI to settle after
// that report so the first prompt cannot submit before OPENCODE_CONFIG_CONTENT
// applies or lose Enter during the model-update redraw.
// It gives up agentReadyTimeout after the agent started, or when it exits.
// See REGRESSIONS.md: "Text typed into a starting agent is lost"
// See REGRESSIONS.md: "OpenCode --prompt races config loading"
func (b *sessionPTY) waitReady() {
	if b.readyMarker == "" && !b.waitModelReady {
		return
	}
	want := screenText([]byte(b.readyMarker))
	deadline := b.started.Add(agentReadyTimeout)
	var seen time.Time
	for {
		b.mu.Lock()
		if b.ready || b.closed {
			b.mu.Unlock()
			return
		}
		now := time.Now()
		if seen.IsZero() && (b.readyMarker == "" || bytes.Contains(screenText(b.buf.Snapshot()), want)) {
			seen = now
		}
		modelOK := !b.waitModelReady || b.modelReady || (!seen.IsZero() && now.Sub(seen) >= modelReadyWait)
		anchor := seen
		if !seen.IsZero() && b.waitModelReady && b.modelReady && b.modelReadyAt.After(anchor) {
			anchor = b.modelReadyAt
		}
		quiet := !anchor.IsZero() && (now.Sub(b.lastOutput) >= readyQuiet || now.Sub(anchor) >= readyQuietMax)
		if b.waitModelReady && b.modelReady && now.Sub(b.modelReadyAt) < readyQuiet {
			quiet = false
		}
		if modelOK && quiet {
			if b.waitModelReady && !b.modelReady {
				log.Printf("session %d %s: opencode model-ready not reported %s after ready marker; typing anyway", b.key.sessionID, b.key.kind, modelReadyWait)
			}
			b.ready = true
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		if now.After(deadline) {
			log.Printf("session %d %s: %q not on screen %s after start; typing anyway", b.key.sessionID, b.key.kind, b.readyMarker, agentReadyTimeout)
			return
		}
		time.Sleep(readyPoll)
	}
}

// screenText reduces terminal output to its printable text, without escape
// sequences, control characters or whitespace, so a marker can be found
// however the TUI positioned its words: many draw a space as a cursor move.
func screenText(p []byte) []byte {
	out := make([]byte, 0, len(p))
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c != 0x1b {
			if c > ' ' && c != 0x7f {
				out = append(out, c)
			}
			continue
		}
		if i+1 >= len(p) {
			break
		}
		i++
		switch p[i] {
		case '[': // CSI: parameters, then a final byte in 0x40–0x7e
			for i+1 < len(p) && (p[i+1] < 0x40 || p[i+1] > 0x7e) {
				i++
			}
			i++
		case ']', 'P', '_', '^': // OSC, DCS, APC, PM: up to BEL or ST
			for i+1 < len(p) {
				i++
				if p[i] == 0x07 {
					break
				}
				if p[i] == 0x1b && i+1 < len(p) && p[i+1] == '\\' {
					i++
					break
				}
			}
		case '(', ')', '*', '+': // charset designation takes one more byte
			i++
		}
	}
	return out
}
