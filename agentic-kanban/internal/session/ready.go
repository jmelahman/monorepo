package session

import (
	"bytes"
	"log"
	"time"

	"github.com/jmelahman/kanban/internal/harness"
)

// agentReadyTimeout bounds how long after an agent starts text typed into it
// waits for its harness's ready marker. Past it the text is typed anyway, as
// it was before there was a wait.
const agentReadyTimeout = 60 * time.Second

// readyQuiet is how long the terminal must stay quiet once the ready marker
// shows before typing, so the TUI has finished drawing its prompt;
// readyQuietMax caps that wait for a TUI that never stops redrawing.
const (
	readyQuiet    = 300 * time.Millisecond
	readyQuietMax = 3 * time.Second
	readyPoll     = 50 * time.Millisecond
)

// readyMarkerFor is the text an agent of harnessID shows once it reads
// typed input, or "" when there's nothing to wait for.
func readyMarkerFor(kind, harnessID string) string {
	if kind != "agent" || !harness.IsKnown(harnessID) {
		return ""
	}
	return harness.Get(harnessID).ReadyMarker
}

// waitReady blocks until the agent's TUI is ready for typed input: its
// ready marker is on screen and the terminal has gone quiet. A TUI drops
// what is typed before it is up, so text sent too early was lost.
// It gives up agentReadyTimeout after the agent started, or when it exits.
// See REGRESSIONS.md: "Text typed into a starting agent is lost"
func (b *sessionPTY) waitReady() {
	if b.readyMarker == "" {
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
		if seen.IsZero() && bytes.Contains(screenText(b.buf.Snapshot()), want) {
			seen = now
		}
		if !seen.IsZero() && (now.Sub(b.lastOutput) >= readyQuiet || now.Sub(seen) >= readyQuietMax) {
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
