package api_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// A completed OpenCode turn that was reported waiting (a stale plugin
// permission/question count, for example) sits at its normal completion
// footer on screen. The waiting verifier must recognize the idle prompt and
// turn it into finished: auto-review runs and the ticket moves to Review.
func TestOpenCodeWaitingTurnAtCompletionFooterFinishes(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	writeReviewerScript(t, "cat >/dev/null\nprintf 'LGTM\\nlooks good\\n'\n")

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)

	raw, err := filepath.Abs("../session/testdata/opencode-turn-complete.raw")
	if err != nil {
		t.Fatal(err)
	}
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("opencode-waiting-%d", sess.ID), Spec: sandbox.Spec{Dir: a.e.dir, Direct: true}}
	started, err := a.e.sessions.StartStandalone(sess.ID, sb, "opencode", []string{
		"bash", "-c", `cat "$1"; sleep 30`, "opencode-screen", raw,
	}, a.e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { a.e.sessions.StopAgent(context.Background(), sess.ID) })

	deadline := time.Now().Add(5 * time.Second)
	for {
		screen, _ := a.e.sessions.AgentScreen(sess.ID)
		if strings.Contains(string(screen), "189.2 tok/s") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("OpenCode screen never showed completion footer: %q", screen)
		}
		time.Sleep(25 * time.Millisecond)
	}

	a.activity(t, sess, "waiting")

	waitFor(t, 5*time.Second, "auto-review note after waiting OpenCode turn", func() bool {
		return findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): LGTM") != ""
	})
	prefix := fmt.Sprintf("[kanban] session %d (%s) finished (auto-review LGTM)", sess.ID, a.tk.Slug)
	waitFor(t, 5*time.Second, "finished director notice after waiting OpenCode turn", func() bool {
		for _, notice := range workerNotices(rec) {
			if strings.HasPrefix(notice, prefix) {
				return true
			}
		}
		return false
	})
	waitFor(t, 2*time.Second, "one session.finished event", func() bool {
		return len(autoReviewFinishedEvents(t, a)) == 1
	})
	waitFor(t, 2*time.Second, "session idle", func() bool {
		got, err := a.e.store.GetSession(t.Context(), sess.ID)
		return err == nil && got.Status == db.SessionStatusIdle
	})
	a.want(t, "Review")
}
