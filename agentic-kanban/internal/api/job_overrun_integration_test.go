package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

// The worker is told while it is busy (not only at an idle prompt, since it is
// usually in `kanban job wait`), and so is the director.
func TestJobOverrunNotifiesWorkerAndDirector(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusStopped))
	input := filepath.Join(a.e.dir, "worker-input.txt")
	sess.WorktreePath = t.TempDir()
	if err := a.e.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	// Starting the session gives it the sandbox its jobs run in a copy of.
	assertStatus(t, a.e.post(fmt.Sprintf("/api/sessions/%d/start", sess.ID), nil), http.StatusOK)
	t.Cleanup(func() { a.e.post(fmt.Sprintf("/api/sessions/%d/stop", sess.ID), nil) })
	startWorkerAgent(t, a, sess, input)

	submit := func(body map[string]any) jobs.Job {
		t.Helper()
		body["session_id"], body["resource"] = sess.ID, "unreal"
		resp := a.e.post("/api/jobs", body)
		assertStatus(t, resp, http.StatusCreated)
		j := decodeJSON[jobs.Job](t, resp)
		t.Cleanup(func() { a.e.post(fmt.Sprintf("/api/jobs/%d/cancel", j.ID), nil) })
		return j
	}
	slow := submit(map[string]any{"name": "cook", "expect_sec": 1, "command": "sleep 30"})
	submit(map[string]any{"name": "next", "command": "true"})

	want := fmt.Sprintf("[kanban] job %d (cook) on unreal has run ", slow.ID)
	waitFor(t, 10*time.Second, "director and worker overrun notices", func() bool {
		typed, _ := os.ReadFile(input)
		return strings.Contains(string(typed), want) && strings.Contains(strings.Join(rec.Notices(), "\n"), want)
	})
	typed, _ := os.ReadFile(input)
	if !strings.Contains(string(typed), "expected 1s; 1 job waits for it") {
		t.Fatalf("worker was told %q", typed)
	}
}
