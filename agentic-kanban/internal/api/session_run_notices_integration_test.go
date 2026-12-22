package api_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// heldDirectorIO implements director.AgentIO and lets tests hold queued
// notices behind a typing flag until explicitly released.
type heldDirectorIO struct {
	mu      sync.Mutex
	typing  bool
	notices []string
}

func (d *heldDirectorIO) AgentActivity(int64) session.AgentActivity {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	act := session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: now.Add(-10 * time.Second),
		UserTyping: d.typing,
	}
	if d.typing {
		act.LastInput = now
	}
	return act
}

func (d *heldDirectorIO) SendAgent(_ int64, text string) error {
	d.mu.Lock()
	d.notices = append(d.notices, text)
	d.mu.Unlock()
	return nil
}

func (d *heldDirectorIO) releaseTyping() {
	d.mu.Lock()
	d.typing = false
	d.mu.Unlock()
}

func (d *heldDirectorIO) workerNotices() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, n := range d.notices {
		if !strings.HasPrefix(n, "[kanban] idle capacity:") {
			out = append(out, n)
		}
	}
	return out
}

func startScriptedAgent(t *testing.T, e *testEnv, sessID int64, harnessID, script string) string {
	t.Helper()
	sb := &sandbox.Sandbox{
		ID:   fmt.Sprintf("run-notice-%s-%d-%d", harnessID, sessID, time.Now().UnixNano()),
		Spec: sandbox.Spec{Dir: e.dir, Direct: true},
	}
	started, err := e.sessions.StartStandalone(sessID, sb, harnessID, []string{"bash", "-c", script}, e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone(%s) = %v, %v; want started", harnessID, started, err)
	}
	t.Cleanup(func() { e.sessions.StopAgent(context.Background(), sessID) })
	marker, ok := e.sessions.AgentMarker(sessID)
	if !ok || marker == "" {
		t.Fatalf("AgentMarker(%d) = %q, %v; want running marker", sessID, marker, ok)
	}
	return marker
}

func initOperatorBoard(t *testing.T, e *testEnv, name string, autoReview *board.AutoReview) (*db.Board, *board.Store, *db.Ticket) {
	t.Helper()
	b := e.seedBoard(name)
	dbCols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(dbCols))
	for _, c := range dbCols {
		names = append(names, c.Name)
	}
	fs, err := board.Init(e.repoPath, board.Board{
		Name:     name,
		Columns:  names,
		Director: &board.Director{Mode: board.ModeOperator, AutoReview: autoReview},
	})
	if err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "Switch harness")
	if _, err := fs.Create(board.Ticket{Title: "Switch harness", Column: names[0], Body: "body"}, "test"); err != nil {
		t.Fatal(err)
	}
	return b, fs, tk
}

func TestStopThenRestartOnAnotherHarnessDropsOldAgentNotice(t *testing.T) {
	dio := &heldDirectorIO{}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: dio})
	_, _, tk := initOperatorBoard(t, e, "SwitchOps", nil)
	sess := e.seedSession(tk)
	sess.Status = db.SessionStatusWorking
	sess.Harness = "opencode"
	if err := e.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}

	oldMarker := startScriptedAgent(t, e, sess.ID, "opencode", `printf 'Working...\n'; sleep 30`)

	// Stop the OpenCode worker and immediately start an agy worker on the same session ID.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/stop", sess.ID), nil), http.StatusNoContent)
	sess.Status = db.SessionStatusWorking
	sess.Harness = "agy"
	if err := e.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	newMarker := startScriptedAgent(t, e, sess.ID, "agy", `printf 'agy working\n'; sleep 30`)
	if newMarker == oldMarker {
		t.Fatalf("expected distinct agent run markers, both were %q", oldMarker)
	}

	// Late finished report carrying the old OpenCode agent's marker must be ignored.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state":   "finished",
		"pty_id":  oldMarker,
		"summary": "⬝⬝⬝⬝⬝⬝⬝⬝ 80 1",
	}), http.StatusNoContent)

	time.Sleep(200 * time.Millisecond)
	if got := dio.workerNotices(); len(got) != 0 {
		t.Fatalf("old agent notice leaked after harness switch: %v", got)
	}

	// A real finish from the new agy run is still reported.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state":   "finished",
		"pty_id":  newMarker,
		"summary": "agy finished cleanly",
	}), http.StatusNoContent)

	waitFor(t, 5*time.Second, "new agy agent finish notice", func() bool {
		return len(dio.workerNotices()) == 1
	})
	want := fmt.Sprintf("[kanban] session %d (%s) finished: agy finished cleanly (no closing note)", sess.ID, tk.Slug)
	if got := dio.workerNotices()[0]; got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}
}

func TestQueuedNoticeDroppedAtStop(t *testing.T) {
	dio := &heldDirectorIO{typing: true}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: dio})
	_, _, tk := initOperatorBoard(t, e, "QueuedStop", nil)
	sess := e.seedSession(tk)
	sess.Status = db.SessionStatusWorking
	sess.Harness = "opencode"
	if err := e.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}

	oldMarker := startScriptedAgent(t, e, sess.ID, "opencode", `printf 'old line\n'; sleep 30`)

	// Queue a finished notice while the director is typing (simulating the 1-3m hold).
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state":   "finished",
		"pty_id":  oldMarker,
		"summary": "old run summary",
	}), http.StatusNoContent)

	// Stop the session and restart on agy before the queued notice is flushed.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/stop", sess.ID), nil), http.StatusNoContent)
	sess.Status = db.SessionStatusWorking
	sess.Harness = "agy"
	if err := e.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	startScriptedAgent(t, e, sess.ID, "agy", `printf 'new agy turn\n'; sleep 30`)

	dio.releaseTyping()
	// Deliver a canary finish on a second session to prove the notice queue
	// flushed past quietWindow without emitting the dropped pre-stop notice.
	tk2 := e.seedTicket(tkBoard(t, e, tk.BoardID), "Canary")
	sess2 := e.seedSession(tk2)
	sess2.Status = db.SessionStatusWorking
	if err := e.store.UpsertSession(t.Context(), sess2); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess2.ID), map[string]string{
		"state":   "finished",
		"summary": "canary delivered",
	}), http.StatusNoContent)
	waitFor(t, 5*time.Second, "canary finish notice", func() bool {
		return len(dio.workerNotices()) >= 1
	})
	if got := dio.workerNotices(); len(got) != 1 || !strings.Contains(got[0], "canary delivered") {
		t.Fatalf("queued notice from before stop leaked after restart: %v", got)
	}
}

func TestAutoReviewNoticeIncludesCommitAndDropsStaleReviewOnNewTurn(t *testing.T) {
	t.Run("long LGTM detail keeps reviewed commit SHA", func(t *testing.T) {
		rec := &kanbantest.NoticeRecorder{}
		a := newAutoReviewBoard(t, rec)
		longDetail := strings.Repeat("solid change ", 20)
		writeReviewerScript(t, "cat >/dev/null\nprintf 'LGTM\\n"+longDetail+"\\n'\n")

		a.put(t, "Doing")
		sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
		a.commitOn(t, sess.BranchName)
		out, err := exec.Command("git", "-C", a.e.repoPath, "rev-parse", "--short=7", sess.BranchName).Output()
		if err != nil {
			t.Fatalf("git rev-parse %s: %v", sess.BranchName, err)
		}
		short := strings.TrimSpace(string(out))
		a.activity(t, sess, "finished")

		waitFor(t, 5*time.Second, "auto-review notice", func() bool {
			return len(workerNotices(rec)) == 1
		})
		notice := workerNotices(rec)[0]
		wantCommit := "(reviewed " + short + ")"
		if !strings.Contains(notice, wantCommit) {
			t.Fatalf("auto-review notice = %q, want %q", notice, wantCommit)
		}
	})

	t.Run("new turn via session run cancels in-flight auto-review", func(t *testing.T) {
		dio := &heldDirectorIO{typing: true}
		e := newEnvWith(t, kanbantest.Options{DirectorIO: dio})
		b, fs, tk := initOperatorBoard(t, e, "StaleReview", &board.AutoReview{
			Enabled:   true,
			For:       []string{"opencode"},
			Reviewer:  "opencode",
			MaxRounds: 2,
		})
		// Create a git commit on the session branch.
		sess := e.seedSession(tk)
		sess.Status = db.SessionStatusWorking
		sess.Harness = "opencode"
		if err := e.store.UpsertSession(t.Context(), sess); err != nil {
			t.Fatal(err)
		}
		mustGit(t, e.repoPath, "branch", sess.BranchName)
		commitFilesOn(t, e.repoPath, sess.BranchName, map[string]string{"a.txt": "hello\n"})
		writeReviewerScript(t, "cat >/dev/null\nprintf 'LGTM\\npre-feedback review\\n'\n")

		startScriptedAgent(t, e, sess.ID, "opencode", `printf 'Ready\nAsk anything\nctrl+p commands\n'; stty -echo 2>/dev/null || true; cat >/dev/null`)
		// Trigger auto-review; the LGTM notice is queued while director is typing.
		assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
			"state": "finished",
		}), http.StatusNoContent)

		// Wait until the auto-review note is written (meaning the LGTM notice is queued).
		waitFor(t, 5*time.Second, "auto-review LGTM note", func() bool {
			ft, err := fs.Get(tk.Slug)
			if err != nil {
				return false
			}
			for _, n := range ft.Notes {
				if n.Author == "auto-review" && strings.Contains(n.Text, "LGTM") {
					return true
				}
			}
			return false
		})

		// Send review feedback via POST /api/boards/{id}/run (starts a new turn).
		assertStatus(t, e.post(fmt.Sprintf("/api/boards/%d/run", b.ID), map[string]string{
			"ticket": tk.Slug,
			"prompt": "Please address this review feedback.",
		}), http.StatusOK)

		// Release typing and wait for a canary notice so we know the queue flushed.
		dio.releaseTyping()
		tk2 := e.seedTicket(b, "Canary run")
		sess2 := e.seedSession(tk2)
		sess2.Status = db.SessionStatusWorking
		if err := e.store.UpsertSession(t.Context(), sess2); err != nil {
			t.Fatal(err)
		}
		assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess2.ID), map[string]string{
			"state":   "finished",
			"summary": "canary after feedback",
		}), http.StatusNoContent)
		waitFor(t, 5*time.Second, "canary after feedback", func() bool {
			return len(dio.workerNotices()) >= 1
		})
		if got := dio.workerNotices(); len(got) != 1 || !strings.Contains(got[0], "canary after feedback") {
			t.Fatalf("stale pre-feedback auto-review notice leaked: %v", got)
		}
	})

	t.Run("working hook drops queued auto-review notice", func(t *testing.T) {
		dio := &heldDirectorIO{typing: true}
		e := newEnvWith(t, kanbantest.Options{DirectorIO: dio})
		_, fs, tk := initOperatorBoard(t, e, "WorkingDropsReview", &board.AutoReview{
			Enabled:   true,
			For:       []string{"opencode"},
			Reviewer:  "opencode",
			MaxRounds: 2,
		})
		sess := e.seedSession(tk)
		sess.Status = db.SessionStatusWorking
		sess.Harness = "opencode"
		if err := e.store.UpsertSession(t.Context(), sess); err != nil {
			t.Fatal(err)
		}
		if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "opencode"); err != nil {
			t.Fatal(err)
		}
		mustGit(t, e.repoPath, "branch", sess.BranchName)
		commitFilesOn(t, e.repoPath, sess.BranchName, map[string]string{"b.txt": "world\n"})
		writeReviewerScript(t, "cat >/dev/null\nprintf 'LGTM\\nold commit review\\n'\n")

		assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
			"state": "finished",
		}), http.StatusNoContent)

		waitFor(t, 5*time.Second, "auto-review LGTM note", func() bool {
			ft, err := fs.Get(tk.Slug)
			if err != nil {
				return false
			}
			for _, n := range ft.Notes {
				if n.Author == "auto-review" && strings.Contains(n.Text, "LGTM") {
					return true
				}
			}
			return false
		})

		assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
			"state": "working",
		}), http.StatusNoContent)
		dio.releaseTyping()
		tk2 := e.seedTicket(tkBoard(t, e, tk.BoardID), "Canary working")
		sess2 := e.seedSession(tk2)
		sess2.Status = db.SessionStatusWorking
		if err := e.store.UpsertSession(t.Context(), sess2); err != nil {
			t.Fatal(err)
		}
		assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess2.ID), map[string]string{
			"state":   "finished",
			"summary": "canary after working",
		}), http.StatusNoContent)
		waitFor(t, 5*time.Second, "canary after working", func() bool {
			return len(dio.workerNotices()) >= 1
		})
		if got := dio.workerNotices(); len(got) != 1 || !strings.Contains(got[0], "canary after working") {
			t.Fatalf("stale auto-review notice leaked after working hook: %v", got)
		}
	})
}

func TestRealFinishBeforeUnrequestedExitDeliversAndSkipsStatusLines(t *testing.T) {
	dio := &heldDirectorIO{typing: true}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: dio})
	_, _, tk := initOperatorBoard(t, e, "RealFinish", nil)
	sess := e.seedSession(tk)
	sess.Status = db.SessionStatusWorking
	sess.Harness = "claude"
	if err := e.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}

	// Screen has real output above a spinner/progress bar and OpenCode status lines.
	screenFile := filepath.Join(t.TempDir(), "screen.txt")
	screen := "Committed the fix.\nBuild · DeepSeek V4.1 Flash OpenCode Go\n╹▀▀▀▀▀▀▀▀▀▀▀▀\n/workspace  10.8K (1%) · $0  ctrl+p commands\n⬝⬝⬝⬝⬝⬝⬝⬝ 80 1\n"
	if err := os.WriteFile(screenFile, []byte(screen), 0o644); err != nil {
		t.Fatal(err)
	}
	marker := startScriptedAgent(t, e, sess.ID, "claude", fmt.Sprintf("cat %q; sleep 30", screenFile))
	waitFor(t, 5*time.Second, "screen output", func() bool {
		raw, err := e.sessions.AgentScreen(sess.ID)
		return err == nil && strings.Contains(string(raw), "Committed the fix.")
	})

	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state":  "finished",
		"pty_id": marker,
	}), http.StatusNoContent)

	// Simulate an unrequested exit (process stopped directly without POST /stop).
	e.sessions.StopAgent(context.Background(), sess.ID)
	dio.releaseTyping()

	waitFor(t, 5*time.Second, "real finish notice after unrequested exit", func() bool {
		return len(dio.workerNotices()) == 1
	})
	want := fmt.Sprintf("[kanban] session %d (%s) finished: Committed the fix. (no closing note)", sess.ID, tk.Slug)
	if got := dio.workerNotices()[0]; got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}

	// When the screen holds only spinner/status-bar lines, the summary must be empty.
	onlyNoise := filepath.Join(t.TempDir(), "noise.txt")
	if err := os.WriteFile(onlyNoise, []byte("⬝⬝⬝⬝⬝⬝⬝⬝ 80 1\nctrl+p commands\n2.5.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess2 := e.seedSession(e.seedTicket(tkBoard(t, e, tk.BoardID), "Noise only"))
	sess2.Status = db.SessionStatusWorking
	sess2.Harness = "claude"
	if err := e.store.UpsertSession(t.Context(), sess2); err != nil {
		t.Fatal(err)
	}
	m2 := startScriptedAgent(t, e, sess2.ID, "claude", fmt.Sprintf("cat %q; sleep 30", onlyNoise))
	waitFor(t, 5*time.Second, "noise screen output", func() bool {
		raw, err := e.sessions.AgentScreen(sess2.ID)
		return err == nil && strings.Contains(string(raw), "2.5.0")
	})
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess2.ID), map[string]string{
		"state":  "finished",
		"pty_id": m2,
	}), http.StatusNoContent)
	waitFor(t, 5*time.Second, "noise-only finish notice", func() bool {
		return len(dio.workerNotices()) == 2
	})
	want2 := fmt.Sprintf("[kanban] session %d (noise-only) finished: no closing note", sess2.ID)
	if got := dio.workerNotices()[1]; got != want2 {
		t.Fatalf("noise-only notice = %q, want %q", got, want2)
	}
}

func tkBoard(t *testing.T, e *testEnv, boardID int64) *db.Board {
	t.Helper()
	b, err := e.store.GetBoard(t.Context(), boardID)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
