package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/testenv"
)

// Worker completion assertions exclude the separate board capacity line.
func workerNotices(rec *kanbantest.NoticeRecorder) []string {
	notices := rec.Notices()
	return slices.DeleteFunc(notices, func(line string) bool {
		return strings.HasPrefix(line, "[kanban] idle capacity:")
	})
}

func newAutoReviewBoard(t *testing.T, rec *kanbantest.NoticeRecorder) *autoBoard {
	t.Helper()
	return newAutoReviewBoardWithTriage(t, rec, nil)
}

func newAutoReviewBoardWithTriage(t *testing.T, rec *kanbantest.NoticeRecorder, asker systemone.Asker) *autoBoard {
	t.Helper()
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec, Triage: asker, Decision: asker})
	b := e.seedBoard("AutoReview")
	dbCols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	a := &autoBoard{e: e, board: b, cols: map[string]int64{}}
	names := make([]string, 0, len(dbCols))
	for _, c := range dbCols {
		a.cols[c.Name] = c.ID
		names = append(names, c.Name)
	}
	a.fs, err = board.Init(e.repoPath, board.Board{
		Name:     "AutoReview",
		Columns:  names,
		Director: &board.Director{Mode: board.ModeOperator, AutoReview: &board.AutoReview{Enabled: true, For: []string{"opencode"}, Reviewer: "opencode", MaxRounds: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.tk = e.seedTicket(b, "Feature")
	if _, err := a.fs.Create(board.Ticket{Title: "Feature", Column: names[0], Body: "TICKET-BODY-MARKER"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.fs.AddNote(a.tk.Slug, board.Note{Author: "user", Text: "TICKET-NOTE-MARKER"}); err != nil {
		t.Fatal(err)
	}
	return a
}

func writeReviewerScript(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_AGENTS_BIN", dir)
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func autoReviewFinishedEvents(t *testing.T, a *autoBoard) []map[string]any {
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

func autoReviewQueue(t *testing.T, a *autoBoard) api.QueueSummary {
	t.Helper()
	resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/queue", a.e.srv.URL, a.board.ID))
	if err != nil {
		t.Fatalf("GET queue: %v", err)
	}
	defer resp.Body.Close()
	var q api.QueueSummary
	if err := json.NewDecoder(resp.Body).Decode(&q); err != nil {
		t.Fatalf("decode queue: %v", err)
	}
	return q
}

func autoReviewStateSessions(t *testing.T, a *autoBoard) []db.Session {
	t.Helper()
	resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/state", a.e.srv.URL, a.board.ID))
	if err != nil {
		t.Fatalf("GET state: %v", err)
	}
	defer resp.Body.Close()
	var st struct {
		Sessions []db.Session `json:"sessions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	return st.Sessions
}

func autoReviewNotes(t *testing.T, a *autoBoard) []board.Note {
	t.Helper()
	ft, err := a.fs.Get(a.tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	return ft.Notes
}

func findAutoReviewNote(notes []board.Note, prefix string) string {
	for _, n := range notes {
		if n.Author == "auto-review" && strings.HasPrefix(n.Text, prefix) {
			return n.Text
		}
	}
	return ""
}

func shellQuote(s string) string {
	return testenv.ShellQuote(s)
}

func useHarness(t *testing.T, a *autoBoard, sess *db.Session) *db.Session {
	t.Helper()
	if err := a.e.store.UpdateSessionHarness(t.Context(), sess.ID, "opencode"); err != nil {
		t.Fatal(err)
	}
	sess.Harness = "opencode"
	return sess
}

func startWorkerAgent(t *testing.T, a *autoBoard, sess *db.Session, inputFile string) {
	t.Helper()
	script := fmt.Sprintf(`#!/bin/sh
stty -echo 2>/dev/null || true
printf 'ctrl+p commands\n'
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %s
done
`, shellQuote(inputFile))
	path := filepath.Join(a.e.dir, fmt.Sprintf("worker-%d.sh", sess.ID))
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("worker-agent-%d", sess.ID), Spec: sandbox.Spec{Dir: a.e.dir, Direct: true}}
	started, err := a.e.sessions.StartStandalone(sess.ID, sb, "opencode", []string{path}, a.e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v", started, err)
	}
	t.Cleanup(func() { a.e.sessions.StopAgent(context.Background(), sess.ID) })
}

func TestAutoReviewLGTMRoundOne(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	input := filepath.Join(a.e.dir, "review-input.txt")
	started := filepath.Join(a.e.dir, "review-started")
	release := filepath.Join(a.e.dir, "review-release")
	pidFile := filepath.Join(a.e.dir, "review.pids")
	t.Cleanup(func() {
		// Release the fake reviewer and wait for it to exit before t.TempDir removes a.e.dir.
		_ = os.WriteFile(release, []byte("go\n"), 0o644)
		testenv.StopPIDsFromFile(t, pidFile, 2*time.Second)
	})
	writeReviewerScript(t, `
`+testenv.RecordPIDShell(pidFile)+`
cat > `+shellQuote(input)+`
: > `+shellQuote(started)+`
`+testenv.WaitForFileShell(release)+`
printf 'LGTM\nlooks good\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "reviewer to start", func() bool {
		_, err := os.Stat(started)
		return err == nil
	})
	if notices := rec.Notices(); len(notices) != 0 {
		t.Fatalf("director was notified while review ran: %v", notices)
	}
	if events := autoReviewFinishedEvents(t, a); len(events) != 0 {
		t.Fatalf("session.finished emitted while review ran: %v", events)
	}
	q := autoReviewQueue(t, a)
	if q.ReviewingWorkers != 1 {
		t.Fatalf("reviewing_workers = %d, want 1 (queue=%+v)", q.ReviewingWorkers, q)
	}
	foundWorker := false
	for _, w := range q.Workers {
		if w.SessionID == sess.ID && w.Activity == "reviewing" {
			foundWorker = true
		}
	}
	if !foundWorker {
		t.Fatalf("queue workers = %+v, want session %d reviewing", q.Workers, sess.ID)
	}
	foundState := false
	for _, s := range autoReviewStateSessions(t, a) {
		if s.ID == sess.ID && s.Status == "reviewing" && s.Activity == "reviewing" {
			foundState = true
		}
	}
	if !foundState {
		t.Fatalf("board state did not expose session %d as reviewing", sess.ID)
	}
	a.want(t, "Doing")

	usageResp, err := http.Get(a.e.srv.URL + "/api/usage")
	if err != nil {
		t.Fatalf("GET usage: %v", err)
	}
	defer usageResp.Body.Close()
	var usage api.UsageResponse
	if err := json.NewDecoder(usageResp.Body).Decode(&usage); err != nil {
		t.Fatalf("decode usage: %v", err)
	}
	foundUsageWorker := false
	for _, w := range usage.Workers {
		if w.SessionID == sess.ID && w.Activity == "reviewing" && w.Harness == "opencode" {
			foundUsageWorker = true
		}
	}
	if !foundUsageWorker {
		t.Fatalf("usage workers = %+v, want session %d reviewing on opencode", usage.Workers, sess.ID)
	}
	foundUsageHarness := false
	for _, h := range usage.Harnesses {
		if h.ID == "opencode" && h.Used >= 1 {
			foundUsageHarness = true
		}
	}
	if !foundUsageHarness {
		t.Fatalf("usage harnesses = %+v, want opencode used >= 1", usage.Harnesses)
	}

	rawInput, err := os.ReadFile(input)
	if err != nil {
		t.Fatalf("reviewer stdin: %v", err)
	}
	prompt := string(rawInput)
	for _, want := range []string{"TICKET-BODY-MARKER", "TICKET-NOTE-MARKER", "work.txt", "+done"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("reviewer prompt missing %q:\n%s", want, prompt)
		}
	}
	if err := os.WriteFile(release, []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	waitFor(t, 5*time.Second, "director notice", func() bool { return len(workerNotices(rec)) == 1 })
	notice := workerNotices(rec)[0]
	prefix := fmt.Sprintf("[kanban] session %d (%s) finished (auto-review LGTM)", sess.ID, a.tk.Slug)
	if !strings.HasPrefix(notice, prefix) || !strings.Contains(notice, "looks good") {
		t.Fatalf("director notice = %q, want prefix %q with detail", notice, prefix)
	}
	waitFor(t, 5*time.Second, "idle-capacity notice after review", func() bool {
		return slices.ContainsFunc(rec.Notices(), func(line string) bool {
			return strings.HasPrefix(line, "[kanban] idle capacity:") && strings.Contains(line, "queue is empty")
		})
	})
	note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): LGTM")
	if note == "" || !strings.Contains(note, "looks good") {
		t.Fatalf("auto-review note = %q", note)
	}
	a.want(t, "Review")
	waitFor(t, 2*time.Second, "one session.finished event", func() bool {
		return len(autoReviewFinishedEvents(t, a)) == 1
	})
	time.Sleep(150 * time.Millisecond)
	if got := workerNotices(rec); len(got) != 1 {
		t.Fatalf("director notices = %v, want exactly one", got)
	}
}

// checkVerdicts checks the review rounds recorded for the ticket, which are
// what Insights counts.
func checkVerdicts(t *testing.T, a *autoBoard, want ...string) {
	t.Helper()
	records, err := a.e.store.BoardVerdicts(t.Context(), []int64{a.board.ID})
	if err != nil {
		t.Fatal(err)
	}
	verdicts := records[db.TicketKey{BoardID: a.board.ID, Slug: a.tk.Slug}]
	got := make([]string, 0, len(verdicts))
	for _, v := range verdicts {
		if v.Source != db.VerdictFromAutoReview || v.Round != len(got)+1 {
			t.Errorf("verdict = %+v, want auto-review round %d", v, len(got)+1)
		}
		got = append(got, v.Verdict)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("verdicts = %v, want %v", got, want)
	}
}

func TestAutoReviewChangesThenLGTM(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	reviewInput := filepath.Join(a.e.dir, "review-input.txt")
	reviewCount := filepath.Join(a.e.dir, "review-count")
	workerInput := filepath.Join(a.e.dir, "worker-input.txt")
	writeReviewerScript(t, `
n=0
if [ -f `+shellQuote(reviewCount)+` ]; then n=$(cat `+shellQuote(reviewCount)+`); fi
n=$((n+1))
echo "$n" > `+shellQuote(reviewCount)+`
cat >> `+shellQuote(reviewInput)+`
printf '\n---\n' >> `+shellQuote(reviewInput)+`
if [ "$n" -eq 1 ]; then
  printf 'preamble %1500s\n' x
  printf 'CHANGES NEEDED\nReason: bug\n- fix the bug in foo.go\n'
else
  printf 'LGTM\nfixed and verified\n'
fi
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	startWorkerAgent(t, a, sess, workerInput)
	a.commitOn(t, sess.BranchName)
	first := gitOut(t, a.e.repoPath, "rev-parse", sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "findings fed back to worker", func() bool {
		b, err := os.ReadFile(workerInput)
		return err == nil && strings.Contains(string(b), "fix the bug in foo.go")
	})
	if notices := rec.Notices(); len(notices) != 0 {
		t.Fatalf("director notified during CHANGES NEEDED: %v", notices)
	}
	if events := autoReviewFinishedEvents(t, a); len(events) != 0 {
		t.Fatalf("session.finished emitted during CHANGES NEEDED: %v", events)
	}
	a.want(t, "Doing")

	a.activity(t, sess, "working")
	findings := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): CHANGES NEEDED")
	if !strings.Contains(findings, first) || !strings.Contains(findings, "fix the bug in foo.go") || strings.Contains(findings, "preamble") {
		t.Fatalf("round 1 note = %q", findings)
	}
	tree := gitOut(t, a.e.repoPath, "rev-parse", first+"^{tree}")
	second := gitOut(t, a.e.repoPath, "commit-tree", tree, "-p", first, "-m", "fix")
	mustGit(t, a.e.repoPath, "update-ref", "refs/heads/"+sess.BranchName, second, first)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "director notice after round two", func() bool { return len(workerNotices(rec)) == 1 })
	notice := workerNotices(rec)[0]
	prefix := fmt.Sprintf("[kanban] session %d (%s) finished (auto-review LGTM)", sess.ID, a.tk.Slug)
	if !strings.HasPrefix(notice, prefix) || !strings.Contains(notice, "fixed and verified") {
		t.Fatalf("director notice = %q, want %q", notice, prefix)
	}
	note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 2): LGTM")
	checkVerdicts(t, a, db.VerdictChanges, db.VerdictApproved)
	if !strings.Contains(note, second) || !strings.Contains(note, "fixed and verified") {
		t.Fatalf("round 2 note = %q", note)
	}
	vs := ticketVerdicts(t, a.e, a.tk.ID)
	if len(vs) != 2 {
		t.Fatalf("verdicts = %+v, want one per round", vs)
	}
	for i, want := range []db.Verdict{
		{Round: 1, Commit: first, Verdict: db.VerdictChanges, Reason: "bug"},
		{Round: 2, Commit: second, Verdict: db.VerdictApproved},
	} {
		if v := vs[i]; v.Round != want.Round || v.Commit != want.Commit || v.Verdict != want.Verdict || v.Reason != want.Reason ||
			v.Source != db.VerdictFromAutoReview || v.ReviewerHarness != "opencode" || v.RunID == "" {
			t.Errorf("verdict %d = %+v, want %+v by opencode on the worker's attempt", i, v, want)
		}
	}
	a.want(t, "Review")
	waitFor(t, 2*time.Second, "one session.finished event", func() bool {
		return len(autoReviewFinishedEvents(t, a)) == 1
	})
	rawCount, err := os.ReadFile(reviewCount)
	if err != nil || strings.TrimSpace(string(rawCount)) != "2" {
		t.Fatalf("reviewer ran %q times (%v), want 2", rawCount, err)
	}
}

func TestAutoReviewSendBackShowsWorkerFixingWait(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	workerInput := filepath.Join(a.e.dir, "worker-input.txt")
	writeReviewerScript(t, `
printf 'CHANGES NEEDED\n- fix the send-back wait state\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	startWorkerAgent(t, a, sess, workerInput)
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "findings fed back to worker", func() bool {
		b, err := os.ReadFile(workerInput)
		return err == nil && strings.Contains(string(b), "fix the send-back wait state")
	})

	// Sending findings back ends the live review and marks the worker as
	// fixing, so the published progress must carry worker-fixing rather than
	// an active auto-review round.
	var wait db.TicketWait
	waitFor(t, 2*time.Second, "worker-fixing wait progress", func() bool {
		resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/state", a.e.srv.URL, a.board.ID))
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false
		}
		var st struct {
			Tickets []db.Ticket `json:"tickets"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
			return false
		}
		for _, tk := range st.Tickets {
			if tk.ID != a.tk.ID || tk.Progress == nil || tk.Progress.Wait == nil {
				continue
			}
			wait = *tk.Progress.Wait
			return wait.Kind == "worker-fixing"
		}
		return false
	})
	if wait.Kind != "worker-fixing" {
		t.Fatalf("wait after send-back = %+v, want worker-fixing", wait)
	}
	for _, s := range autoReviewStateSessions(t, a) {
		if s.ID == sess.ID && (s.Status == "reviewing" || s.Activity == "reviewing") {
			t.Fatalf("session %d still reviewing after send-back: %+v", sess.ID, s)
		}
	}
	if notices := rec.Notices(); len(notices) != 0 {
		t.Fatalf("director notified on send-back: %v", notices)
	}
}

func TestAutoReviewMaxRoundsEscalation(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	reviewCount := filepath.Join(a.e.dir, "review-count")
	workerInput := filepath.Join(a.e.dir, "worker-input.txt")
	writeReviewerScript(t, `
n=0
if [ -f `+shellQuote(reviewCount)+` ]; then n=$(cat `+shellQuote(reviewCount)+`); fi
n=$((n+1))
echo "$n" > `+shellQuote(reviewCount)+`
printf 'preamble %1500s\n' x
printf 'CHANGES NEEDED\n- still broken\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	startWorkerAgent(t, a, sess, workerInput)
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "round one findings fed back", func() bool {
		b, err := os.ReadFile(workerInput)
		return err == nil && strings.Contains(string(b), "still broken")
	})
	if notices := rec.Notices(); len(notices) != 0 {
		t.Fatalf("director notified before max_rounds: %v", notices)
	}

	a.activity(t, sess, "working")
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "escalation notice", func() bool { return len(workerNotices(rec)) == 1 })
	notice := workerNotices(rec)[0]
	prefix := fmt.Sprintf("[kanban] session %d (%s) finished (auto-review needs attention after 2 rounds)", sess.ID, a.tk.Slug)
	if !strings.HasPrefix(notice, prefix) || !strings.Contains(notice, "still broken") {
		t.Fatalf("director notice = %q, want prefix %q", notice, prefix)
	}
	note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 2): CHANGES NEEDED")
	checkVerdicts(t, a, db.VerdictChanges, db.VerdictChanges)
	if strings.Contains(note, "preamble") || !strings.Contains(note, "still broken") {
		t.Fatalf("max-rounds note = %q", note)
	}
	a.want(t, "Review")
	waitFor(t, 2*time.Second, "one session.finished event", func() bool {
		return len(autoReviewFinishedEvents(t, a)) == 1
	})
	time.Sleep(150 * time.Millisecond)
	if got := workerNotices(rec); len(got) != 1 {
		t.Fatalf("director notices = %v, want one", got)
	}
}

func TestAutoReviewCancelledWhenWorkerStoppedOrRestarted(t *testing.T) {
	for _, tc := range []struct {
		name       string
		action     string
		want       string
		wantStatus int
	}{
		{name: "stopped", action: "stop", want: db.SessionStatusStopped, wantStatus: http.StatusNoContent},
		{name: "restarted", action: "restart", want: db.SessionStatusIdle, wantStatus: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &kanbantest.NoticeRecorder{}
			a := newAutoReviewBoard(t, rec)
			input := filepath.Join(a.e.dir, "review-input.txt")
			started := filepath.Join(a.e.dir, "review-started")
			writeReviewerScript(t, `
cat > `+shellQuote(input)+`
: > `+shellQuote(started)+`
sleep 30
printf 'LGTM\nlate verdict\n'
`)

			a.put(t, "Doing")
			sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
			if err := os.MkdirAll(sess.WorktreePath, 0o755); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = a.e.sessions.Stop(context.Background(), sess.ID) })
			a.commitOn(t, sess.BranchName)
			a.activity(t, sess, "finished")

			waitFor(t, 5*time.Second, "reviewer to start", func() bool {
				_, err := os.Stat(started)
				return err == nil
			})
			resp := a.e.post(fmt.Sprintf("/api/sessions/%d/%s", sess.ID, tc.action), nil)
			assertStatus(t, resp, tc.wantStatus)
			resp.Body.Close()

			waitFor(t, 5*time.Second, "session status "+tc.want, func() bool {
				got, err := a.e.store.GetSession(t.Context(), sess.ID)
				return err == nil && got.Status == tc.want
			})
			waitFor(t, 5*time.Second, "reviewing overlay cleared", func() bool {
				for _, s := range autoReviewStateSessions(t, a) {
					if s.ID == sess.ID && (s.Status == "reviewing" || s.Activity == "reviewing") {
						return false
					}
				}
				return true
			})
			time.Sleep(250 * time.Millisecond)
			if notices := rec.Notices(); len(notices) != 0 {
				t.Fatalf("stale director notice after %s: %v", tc.action, notices)
			}
			if events := autoReviewFinishedEvents(t, a); len(events) != 0 {
				t.Fatalf("stale session.finished after %s: %v", tc.action, events)
			}
		})
	}
}

func TestAutoReviewDuplicateFinishedDuringAwaitingFix(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	reviewCount := filepath.Join(a.e.dir, "review-count")
	workerInput := filepath.Join(a.e.dir, "worker-input.txt")
	writeReviewerScript(t, `
n=0
if [ -f `+shellQuote(reviewCount)+` ]; then n=$(cat `+shellQuote(reviewCount)+`); fi
n=$((n+1))
echo "$n" > `+shellQuote(reviewCount)+`
if [ "$n" -eq 1 ]; then
  printf 'CHANGES NEEDED\n- fix the duplicate hook bug\n'
else
  printf 'LGTM\nnow fixed\n'
fi
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	startWorkerAgent(t, a, sess, workerInput)
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "findings fed back", func() bool {
		b, err := os.ReadFile(workerInput)
		return err == nil && strings.Contains(string(b), "fix the duplicate hook bug")
	})
	before, err := os.ReadFile(reviewCount)
	if err != nil || strings.TrimSpace(string(before)) != "1" {
		t.Fatalf("reviewer count after round 1 = %q (%v), want 1", before, err)
	}

	// A duplicate finished hook before the worker starts or commits must not
	// start round 2 against the unchanged branch.
	a.activity(t, sess, "finished")
	time.Sleep(200 * time.Millisecond)
	after, err := os.ReadFile(reviewCount)
	if err != nil || strings.TrimSpace(string(after)) != "1" {
		t.Fatalf("reviewer count after duplicate finished = %q (%v), want 1", after, err)
	}
	if notices := rec.Notices(); len(notices) != 0 {
		t.Fatalf("director notified on duplicate finished: %v", notices)
	}
	if events := autoReviewFinishedEvents(t, a); len(events) != 0 {
		t.Fatalf("session.finished emitted on duplicate finished: %v", events)
	}
	a.want(t, "Doing")

	a.activity(t, sess, "working")
	a.activity(t, sess, "finished")
	waitFor(t, 5*time.Second, "director notice after round two", func() bool { return len(workerNotices(rec)) == 1 })
	notice := workerNotices(rec)[0]
	prefix := fmt.Sprintf("[kanban] session %d (%s) finished (auto-review LGTM)", sess.ID, a.tk.Slug)
	if !strings.HasPrefix(notice, prefix) || !strings.Contains(notice, "now fixed") {
		t.Fatalf("director notice = %q, want %q", notice, prefix)
	}
	a.want(t, "Review")
}

func TestAutoReviewDuplicateFinishedAfterSettled(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	reviewCount := filepath.Join(a.e.dir, "review-count")
	writeReviewerScript(t, `
n=0
if [ -f `+shellQuote(reviewCount)+` ]; then n=$(cat `+shellQuote(reviewCount)+`); fi
n=$((n+1))
echo "$n" > `+shellQuote(reviewCount)+`
printf 'LGTM\nlooks good\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "director notice", func() bool { return len(workerNotices(rec)) == 1 })
	waitFor(t, 2*time.Second, "one finished event", func() bool {
		return len(autoReviewFinishedEvents(t, a)) == 1
	})
	notesBefore := len(autoReviewNotes(t, a))

	// A repeated finished hook at the same HEAD after settling must not
	// re-review, add another note, emit another event, or re-notify.
	a.activity(t, sess, "finished")
	time.Sleep(200 * time.Millisecond)
	rawCount, err := os.ReadFile(reviewCount)
	if err != nil || strings.TrimSpace(string(rawCount)) != "1" {
		t.Fatalf("reviewer count after duplicate settled finished = %q (%v), want 1", rawCount, err)
	}
	if got := workerNotices(rec); len(got) != 1 {
		t.Fatalf("director notices = %v, want one", got)
	}
	if events := autoReviewFinishedEvents(t, a); len(events) != 1 {
		t.Fatalf("finished events = %v, want one", events)
	}
	if got := len(autoReviewNotes(t, a)); got != notesBefore {
		t.Fatalf("notes grew from %d to %d on duplicate finished", notesBefore, got)
	}
	a.want(t, "Review")
}

func TestAutoReviewCancelledOnHarnessSwitch(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	input := filepath.Join(a.e.dir, "review-input.txt")
	started := filepath.Join(a.e.dir, "review-started")
	writeReviewerScript(t, `
cat > `+shellQuote(input)+`
: > `+shellQuote(started)+`
sleep 30
printf 'LGTM\nlate verdict\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")
	waitFor(t, 5*time.Second, "reviewer to start", func() bool {
		_, err := os.Stat(started)
		return err == nil
	})

	resp := a.e.put(fmt.Sprintf("/api/sessions/%d/harness", sess.ID), map[string]string{"harness": "claude"})
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	waitFor(t, 5*time.Second, "reviewing overlay cleared", func() bool {
		for _, s := range autoReviewStateSessions(t, a) {
			if s.ID == sess.ID && (s.Status == "reviewing" || s.Activity == "reviewing") {
				return false
			}
		}
		return true
	})
	time.Sleep(250 * time.Millisecond)
	if notices := rec.Notices(); len(notices) != 0 {
		t.Fatalf("stale director notice after harness switch: %v", notices)
	}
	if events := autoReviewFinishedEvents(t, a); len(events) != 0 {
		t.Fatalf("stale session.finished after harness switch: %v", events)
	}
}

func TestAutoReviewConfiguredTimeout(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	const timeout = 750 * time.Millisecond
	if _, err := a.fs.UpdateDirector(func(d *board.Director) {
		d.AutoReview.Timeout = timeout
	}); err != nil {
		t.Fatalf("set auto_review.timeout: %v", err)
	}
	started := filepath.Join(a.e.dir, "review-started")
	writeReviewerScript(t, `
: > `+shellQuote(started)+`
sleep 30
printf 'LGTM\nlate verdict\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")
	waitFor(t, 5*time.Second, "reviewer to start", func() bool {
		_, err := os.Stat(started)
		return err == nil
	})
	waitFor(t, 10*time.Second, "director notice", func() bool { return len(workerNotices(rec)) == 1 })
	want := "reviewer timed out after " + timeout.String()
	if notice := workerNotices(rec)[0]; !strings.Contains(notice, want) {
		t.Fatalf("director notice = %q, want %q", notice, want)
	}
	note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): error")
	checkVerdicts(t, a, db.VerdictError)
	if !strings.Contains(note, gitOut(t, a.e.repoPath, "rev-parse", sess.BranchName)) || !strings.Contains(note, want) {
		t.Fatalf("auto-review note = %q, want %q", note, want)
	}
}

func TestAutoReviewSendBackDropsTranscriptAndCapsFindings(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	workerInput := filepath.Join(a.e.dir, "worker-input.txt")
	writeReviewerScript(t, `
cat > /dev/null
printf 'CHANGES NEEDED\n'
i=0
while [ "$i" -lt 200 ]; do printf '$ cmd %d\n' "$i"; i=$((i+1)); done
i=0
while [ "$i" -lt 120 ]; do printf -- '- finding %d: tighten the error handling in foo.go\n' "$i"; i=$((i+1)); done
printf -- '- LAST FINDING: add a regression test\n'
echo 'reviewer progress on stderr' >&2
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	startWorkerAgent(t, a, sess, workerInput)
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	// Wait for the closing bracketed-paste marker so we do not observe a
	// partial write of the 4 KiB send-back message at the PTY buffer boundary.
	var sent string
	waitFor(t, 5*time.Second, "findings fed back to worker", func() bool {
		b, err := os.ReadFile(workerInput)
		sent = string(b)
		return err == nil && strings.Contains(sent, "\x1b[201~")
	})
	sent = strings.NewReplacer("\x1b[200~", "", "\x1b[201~", "").Replace(sent)
	sent = strings.TrimSpace(sent)
	if strings.Contains(sent, "$ ") || strings.Contains(sent, "stderr") {
		t.Fatalf("send-back carries transcript or stderr lines:\n%s", sent)
	}
	if len(sent) > 4096 {
		t.Fatalf("send-back is %d bytes, want at most 4096", len(sent))
	}
	if !strings.Contains(sent, "Auto-review (round 1) found changes needed") || !strings.Contains(sent, "finding 119") || !strings.Contains(sent, "LAST FINDING: add a regression test") {
		t.Fatalf("send-back lost its header or findings:\n%s", sent)
	}

	// SendAgent runs before addAutoReviewNote (internal/api/auto_review.go),
	// so the worker can write workerInput before the note file lands on disk.
	// Poll for the note itself instead of reading it once; 5s is the failure
	// deadline used throughout this file, not a fixed sleep.
	var note string
	waitFor(t, 5*time.Second, "round 1 review note", func() bool {
		note = findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): CHANGES NEEDED")
		return note != ""
	})
	if strings.Contains(note, "$ ") || !strings.Contains(note, "finding 0: tighten") {
		t.Fatalf("round 1 note = %q", note)
	}
	if notices := rec.Notices(); len(notices) != 0 {
		t.Fatalf("director notified during CHANGES NEEDED: %v", notices)
	}
}

func TestAutoReviewRetriesTimeoutWithoutUsingARound(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	const timeout = 750 * time.Millisecond
	if _, err := a.fs.UpdateDirector(func(d *board.Director) {
		d.AutoReview.Timeout = timeout
		d.AutoReview.MaxRounds = 1
	}); err != nil {
		t.Fatalf("set auto_review: %v", err)
	}
	reviewCount := filepath.Join(a.e.dir, "review-count")
	writeReviewerScript(t, `
cat > /dev/null
n=0
if [ -f `+shellQuote(reviewCount)+` ]; then n=$(cat `+shellQuote(reviewCount)+`); fi
n=$((n+1))
echo "$n" > `+shellQuote(reviewCount)+`
if [ "$n" -eq 1 ]; then sleep 30; fi
printf 'LGTM\nanswered on retry\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 10*time.Second, "director notice", func() bool { return len(workerNotices(rec)) == 1 })
	prefix := fmt.Sprintf("[kanban] session %d (%s) finished (auto-review LGTM)", sess.ID, a.tk.Slug)
	if notice := workerNotices(rec)[0]; !strings.HasPrefix(notice, prefix) || !strings.Contains(notice, "answered on retry") {
		t.Fatalf("director notice = %q, want prefix %q", notice, prefix)
	}
	rawCount, err := os.ReadFile(reviewCount)
	if err != nil || strings.TrimSpace(string(rawCount)) != "2" {
		t.Fatalf("reviewer ran %q times (%v), want 2", rawCount, err)
	}
	note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): LGTM")
	if note == "" {
		t.Fatalf("no round 1 LGTM note in %+v", autoReviewNotes(t, a))
	}
	if !regexp.MustCompile(`\[reviewer [0-9.]+m?s, 2 attempts, prompt [1-9][0-9]* bytes, diff [0-9]+ lines\]`).MatchString(note) {
		t.Fatalf("note lacks duration and prompt bytes: %q", note)
	}
	checkVerdicts(t, a, db.VerdictApproved)
	a.want(t, "Review")
}
