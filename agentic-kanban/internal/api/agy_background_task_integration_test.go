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
)

// agyTransitionCanvasTUI replays a captured background-task agy screen ($1),
// waits until marker $3 exists, then replays the settled screen ($2) on the
// same PTY, as agy does when a background task finishes.
const agyTransitionCanvasTUI = `
cat "$1"
while [ ! -f "$3" ]; do sleep 0.05; done
cat "$2"
sleep 30
`

// An agy Stop hook firing while the screen still shows a running background
// task must keep the worker working and emit no session.finished. Once the
// same session's screen settles, the server applies the deferred finish:
// emits session.finished, notifies, and auto-moves the ticket to Review.
func TestAgyBackgroundTaskDoesNotFinishWorker(t *testing.T) {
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
	marker := filepath.Join(a.e.dir, "settled")
	dir := a.e.dir
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("agy-bg-%d", sess.ID), Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := a.e.sessions.StartStandalone(sess.ID, sb, "agy", []string{
		"bash", "-c", agyTransitionCanvasTUI, "canvas", bgScreen, settledScreen, marker,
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
	finishedEvents := func() []map[string]any {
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

	waitScreen("task(s)")
	assertStatus(t, a.e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state":   "finished",
		"summary": "wrote screenshots",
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
	if events := finishedEvents(); len(events) != 0 {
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
		events := finishedEvents()
		if got.Status == db.SessionStatusIdle && len(events) == 1 {
			if events[0]["text"] != "wrote screenshots" {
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
