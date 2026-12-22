package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/testenv"
)

// agyTransitionCanvasTUI replays a captured background-task agy screen ($1),
// waits until marker exists (or its directory is removed), then replays the
// settled screen ($2) on the same PTY, as agy does when a background task finishes.
func agyTransitionCanvasTUI(marker string) string {
	return `
cat "$1"
` + testenv.WaitForFileShell(marker) + `
cat "$2"
sleep 30
`
}

const agyCanvasTUI = `cat "$1"; sleep 30`

func agyFinishedEvents(t *testing.T, a *autoBoard) []map[string]any {
	t.Helper()
	resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/activity?kinds=session.finished", a.e.srv.URL, a.board.ID))
	if err != nil {
		t.Fatalf("GET activity: %v", err)
	}
	defer resp.Body.Close()
	var entries []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		t.Fatalf("decode activity: %v", err)
	}
	return entries
}

// An agy Stop hook firing while the screen still shows a running background
// task must keep the worker working and emit no session.finished. Once the
// same session's screen settles, the server applies the deferred finish:
// emits session.finished, notifies, and auto-moves the ticket to Review.
func TestAgyBackgroundTaskDoesNotFinishWorker(t *testing.T) {
	bgScreen, err := filepath.Abs("../session/testdata/agy-background-task.raw")
	if err != nil {
		t.Fatal(err)
	}
	settledScreen, err := filepath.Abs("../session/testdata/agy-settled.raw")
	if err != nil {
		t.Fatal(err)
	}
	testDeferredFinish(t, "agy", bgScreen, settledScreen, "task(s)", "wrote screenshots")
}

func TestOpenCodeSpinnerDoesNotFinishWorker(t *testing.T) {
	dir := t.TempDir()
	busy, settled := filepath.Join(dir, "busy"), filepath.Join(dir, "settled")
	if err := os.WriteFile(busy, []byte("Ask anything\n\x1b[33m⠸\x1b[0m"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settled, []byte("\r\x1b[2Ktests passed"), 0o600); err != nil {
		t.Fatal(err)
	}
	testDeferredFinish(t, "opencode", busy, settled, "⠸", "")
}

func testDeferredFinish(t *testing.T, harnessID, bgScreen, settledScreen, busyMarker, summary string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	a := newAutoBoard(t, nil)
	a.put(t, "Doing")
	sess := a.session(t, db.SessionStatusWorking)
	a.commitOn(t, sess.BranchName)

	marker := filepath.Join(a.e.dir, "settled")
	dir := a.e.dir
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("agy-bg-%d", sess.ID), Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := a.e.sessions.StartStandalone(sess.ID, sb, harnessID, []string{
		"bash", "-c", agyTransitionCanvasTUI(marker), "canvas", bgScreen, settledScreen,
	}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { a.e.sessions.StopAgent(context.Background(), sess.ID) })

	waitScreen := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			raw, _ := a.e.sessions.AgentScreen(sess.ID)
			if strings.Contains(string(raw), want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("session %d screen never showed %q: %q", sess.ID, want, raw)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitScreen(busyMarker)
	assertStatus(t, a.e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state":   "finished",
		"summary": summary,
	}), http.StatusNoContent)

	// Let the settle watcher poll several times while the background task is
	// still on screen: the worker must stay working and the ticket in Doing.
	time.Sleep(700 * time.Millisecond)
	got, err := a.e.store.GetSession(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != db.SessionStatusWorking {
		t.Fatalf("status after finished with a background task = %q, want %q", got.Status, db.SessionStatusWorking)
	}
	a.want(t, "Doing")
	if events := agyFinishedEvents(t, a); len(events) != 0 {
		t.Fatalf("finished events while background task runs = %v, want none", events)
	}

	// The same PTY settles: the deferred finish lands on its own, without a
	// second Stop hook.
	if err := os.WriteFile(marker, []byte("settled\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, err = a.e.store.GetSession(t.Context(), sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		events := agyFinishedEvents(t, a)
		if got.Status == db.SessionStatusIdle && len(events) == 1 {
			if summary == "" {
				summary = "tests passed"
			}
			if events[0]["text"] != summary+" (no closing note)" {
				t.Fatalf("finished event = %v, want summary kept", events[0])
			}
			break
		}
		if time.Now().After(deadline) {
			raw, _ := a.e.sessions.AgentScreen(sess.ID)
			t.Fatalf("deferred finish never landed: status=%q events=%v screen=%q", got.Status, events, raw)
		}
		time.Sleep(100 * time.Millisecond)
	}
	a.want(t, "Review")
}

// If the agy agent exits or is stopped while its finish is deferred, the
// watcher must cancel instead of treating the missing screen as settled: no
// session.finished and no auto-move to Review, even if a new agent later
// starts in the same session.
func TestAgyDeferredFinishCancelledWhenAgentStops(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a := newAutoBoard(t, nil)
	a.put(t, "Doing")
	sess := a.session(t, db.SessionStatusWorking)
	a.commitOn(t, sess.BranchName)

	bgScreen, err := filepath.Abs("../session/testdata/agy-background-task.raw")
	if err != nil {
		t.Fatal(err)
	}
	settledScreen, err := filepath.Abs("../session/testdata/agy-settled.raw")
	if err != nil {
		t.Fatal(err)
	}
	dir := a.e.dir
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("agy-stop-%d", sess.ID), Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := a.e.sessions.StartStandalone(sess.ID, sb, "agy", []string{"bash", "-c", agyCanvasTUI, "canvas", bgScreen}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { a.e.sessions.StopAgent(context.Background(), sess.ID) })

	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, _ := a.e.sessions.AgentScreen(sess.ID)
		if strings.Contains(string(raw), "task(s)") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("screen never showed background task: %q", raw)
		}
		time.Sleep(50 * time.Millisecond)
	}
	assertStatus(t, a.e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state":   "finished",
		"summary": "crashed worker",
	}), http.StatusNoContent)

	a.e.sessions.StopAgent(context.Background(), sess.ID)
	time.Sleep(1200 * time.Millisecond)

	got, err := a.e.store.GetSession(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != db.SessionStatusWorking {
		t.Fatalf("status after agent stopped = %q, want %q", got.Status, db.SessionStatusWorking)
	}
	a.want(t, "Doing")
	if events := agyFinishedEvents(t, a); len(events) != 0 {
		t.Fatalf("finished events after agent stopped = %v, want none", events)
	}

	// Starting a fresh settled agent must not revive the cancelled watcher.
	sb2 := &sandbox.Sandbox{ID: fmt.Sprintf("agy-stop2-%d", sess.ID), Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err = a.e.sessions.StartStandalone(sess.ID, sb2, "agy", []string{"bash", "-c", agyCanvasTUI, "canvas", settledScreen}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		raw, _ := a.e.sessions.AgentScreen(sess.ID)
		if strings.Contains(string(raw), "shortcuts") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("settled screen never appeared: %q", raw)
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(900 * time.Millisecond)
	got, err = a.e.store.GetSession(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != db.SessionStatusWorking {
		t.Fatalf("status after replacement agent settled = %q, want %q", got.Status, db.SessionStatusWorking)
	}
	a.want(t, "Doing")
	if events := agyFinishedEvents(t, a); len(events) != 0 {
		t.Fatalf("finished events from cancelled watcher = %v, want none", events)
	}
}
