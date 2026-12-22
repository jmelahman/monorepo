package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// A captured OpenCode (opentui) home screen positions almost every piece with
// absolute cursor moves on the alternate screen. The screen endpoint must
// replay those moves through terminal state so the reader sees the TUI's
// actual layout, not one fragment (or character) per line.
func TestSessionScreenRendersOpenCodeTUIScreen(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("OpenCode Screen")
	sess := e.seedSession(e.seedTicket(b, "Readable screen"))

	raw, err := filepath.Abs("../vtscreen/testdata/opencode-home.raw")
	if err != nil {
		t.Fatal(err)
	}
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("opencode-screen-%d", sess.ID), Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
	started, err := e.sessions.StartStandalone(sess.ID, sb, "opencode", []string{
		"bash", "-c", `cat "$1"; sleep 30`, "opencode-screen", raw,
	}, e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { e.sessions.StopAgent(context.Background(), sess.ID) })

	url := fmt.Sprintf("%s/api/sessions/%d/screen?lines=40", e.srv.URL, sess.ID)
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(url)
		if err != nil {
			t.Fatalf("GET screen: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && strings.Contains(string(body), "Ask anything") {
			got := string(body)
			for _, want := range []string{"shift+tab", "commands", "/workspace", "OpenCode"} {
				if !strings.Contains(got, want) {
					t.Errorf("screen missing %q:\n%s", want, got)
				}
			}
			if n := len(strings.Split(strings.TrimRight(got, "\n"), "\n")); n > 40 {
				t.Errorf("screen has %d lines; want at most 40:\n%s", n, got)
			}
			for line := range strings.SplitSeq(got, "\n") {
				if strings.Contains(line, "Ask anything") && !strings.Contains(line, `"What is the tech stack of this project?"`) {
					t.Errorf("input hint split across lines: %q", line)
				}
			}
			// Raw session state still holds the stream for other consumers.
			if rawBytes, err := e.sessions.AgentScreen(sess.ID); err != nil || !strings.Contains(string(rawBytes), "\x1b[") {
				t.Errorf("raw AgentScreen lost escape sequences: err=%v len=%d", err, len(rawBytes))
			}
			return
		}
		if time.Now().After(deadline) {
			rawBytes, _ := e.sessions.AgentScreen(sess.ID)
			t.Fatalf("screen never rendered OpenCode UI; last body:\n%s\nraw:\n%q", body, rawBytes)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The finished notice's fallback summary (when the harness sends no summary)
// must come from the rendered terminal screen too, not stripped cursor moves,
// and must skip OpenCode's version and footer status-bar lines.
func TestSessionFinishedNoticeUsesRenderedOpenCodeLine(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("OpenCode Notice")
	sess := e.seedSession(e.seedTicket(b, "Readable notice"))
	sess.Status = db.SessionStatusIdle
	if err := e.store.UpsertSession(context.Background(), sess); err != nil {
		t.Fatal(err)
	}

	raw, err := filepath.Abs("../vtscreen/testdata/opencode-home.raw")
	if err != nil {
		t.Fatal(err)
	}
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("opencode-notice-%d", sess.ID), Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
	started, err := e.sessions.StartStandalone(sess.ID, sb, "opencode", []string{
		"bash", "-c", `cat "$1"; sleep 30`, "opencode-notice", raw,
	}, e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { e.sessions.StopAgent(context.Background(), sess.ID) })

	screenURL := fmt.Sprintf("%s/api/sessions/%d/screen?lines=40", e.srv.URL, sess.ID)
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(screenURL)
		if err != nil {
			t.Fatalf("GET screen: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && strings.Contains(string(body), "2.5.0") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("screen never rendered OpenCode UI; last body:\n%s", body)
		}
		time.Sleep(50 * time.Millisecond)
	}

	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state": "finished",
	}), http.StatusNoContent)

	resp := e.get(fmt.Sprintf("/api/boards/%d/activity?kinds=session.finished", b.ID))
	defer resp.Body.Close()
	var entries []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		t.Fatalf("decode activity: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("finished entries = %d (%v), want 1", len(entries), entries)
	}
	want := `┃  Ask anything… "What is the tech stack of this project?"`
	if got := entries[0]["text"]; got != want {
		t.Fatalf("finished notice line = %q, want the last non-status visible line %q", got, want)
	}
}
