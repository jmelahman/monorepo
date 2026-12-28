package api_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/systemonetest"
	"github.com/jmelahman/kanban/internal/testenv"
)

func commitFilesOn(t *testing.T, repoPath, branch string, files map[string]string) {
	t.Helper()
	wt := filepath.Join(t.TempDir(), "triage-commit-wt")
	mustGit(t, repoPath, "worktree", "add", "-q", wt, branch)
	paths := make([]string, 0, len(files))
	for rel, body := range files {
		full := filepath.Join(wt, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, rel)
	}
	args := append([]string{"add", "--"}, paths...)
	mustGit(t, wt, args...)
	mustGit(t, wt, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "-m", "feature work")
	mustGit(t, repoPath, "worktree", "remove", "--force", wt)
}

// triageNotes returns the ticket's notes by the "triage" author. Triage
// records its call in decision_calls instead of a ticket note, so tests pin
// that there are none.
func triageNotes(t *testing.T, a *autoBoard) []board.Note {
	t.Helper()
	ft, err := a.fs.Get(a.tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	var out []board.Note
	for _, n := range ft.Notes {
		if n.Author == "triage" {
			out = append(out, n)
		}
	}
	return out
}

// decisionCalls returns every recorded decision-model call at site.
func decisionCalls(t *testing.T, store *db.Store, site string) []db.DecisionCall {
	t.Helper()
	all, err := store.ListDecisionCalls(t.Context(), time.Unix(0, 0), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var out []db.DecisionCall
	for _, c := range all {
		if c.CallSite == site {
			out = append(out, c)
		}
	}
	return out
}

func TestFinishedWorkTriageAnnotatesNoticeAndRecordsCall(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	decision := &systemonetest.TriageDecision{
		Choice:            "full read",
		ChoiceProbability: 0.91,
		Urgency:           0.35,
	}
	a := newAutoReviewBoardWithTriage(t, rec, decision)
	writeReviewerScript(t, `printf 'LGTM\nlooks good\n'`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	commitFilesOn(t, a.e.repoPath, sess.BranchName, map[string]string{
		"internal/foo.go":       "package internal\n\nfunc Foo() {}\n",
		"docs/guide/feature.md": "# Feature\n",
	})
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "triage-tagged director notice", func() bool { return len(workerNotices(rec)) == 1 })
	notice := workerNotices(rec)[0]
	prefix := fmt.Sprintf("[triage depth=full 0.91 · urgency 0.35] [kanban] session %d (%s) finished (auto-review LGTM)", sess.ID, a.tk.Slug)
	if !strings.HasPrefix(notice, prefix) || !strings.Contains(notice, "looks good") {
		t.Fatalf("director notice = %q, want prefix %q with detail", notice, prefix)
	}

	waitFor(t, 2*time.Second, "applied triage call row", func() bool {
		rows := decisionCalls(t, a.e.store, systemone.SiteFinishedTriage)
		return len(rows) == 1 && rows[0].Applied
	})
	row := decisionCalls(t, a.e.store, systemone.SiteFinishedTriage)[0]
	if row.BoardID != a.board.ID || row.Subject != a.tk.Slug || row.Backend != "kev" || row.Error != "" {
		t.Fatalf("triage call row = %+v", row)
	}
	ans := systemone.ParseAnswer(row.Answer)
	if ans["review_depth"].Choice != "full read" || ans["attention_urgency"].Noul == nil || *ans["attention_urgency"].Noul != 0.35 {
		t.Fatalf("triage call answer = %s", row.Answer)
	}
	if notes := triageNotes(t, a); len(notes) != 0 {
		t.Fatalf("triage wrote ticket notes: %+v", notes)
	}

	calls := decision.Calls()
	if len(calls) != 1 {
		t.Fatalf("decision calls = %d, want 1", len(calls))
	}
	state := calls[0].State
	for _, want := range []string{
		`Finished worker turn for ticket "Feature" (feature).`,
		"harness: opencode",
		"auto-review: finished (auto-review LGTM) — looks good",
		"diffstat: go 1 files +3/-0",
		"docs 1 files +1/-0",
		"commits: 1",
		"ticket age:",
		"waiting-on-user=no",
		"failed-checks=unknown",
		"security-relevant-paths=none",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("decision state missing %q:\n%s", want, state)
		}
	}
	if len(state) > maxTriageStateForTest {
		t.Errorf("decision state is %d bytes, want <= %d", len(state), maxTriageStateForTest)
	}

	questions := calls[0].Questions
	if len(questions) != 2 {
		t.Fatalf("questions = %d, want 2", len(questions))
	}
	depth := questions[0]
	if depth.ID != "review_depth" || depth.Type != systemone.KindChoice {
		t.Fatalf("review_depth question = %+v", depth)
	}
	wantOptions := []string{"skim the diff", "full read", "full read plus rerun checks"}
	if len(depth.Options) != len(wantOptions) {
		t.Fatalf("review_depth options = %+v", depth.Options)
	}
	for i, label := range wantOptions {
		if depth.Options[i].Label != label {
			t.Errorf("review_depth option %d = %q, want %q", i, depth.Options[i].Label, label)
		}
	}
	urgency := questions[1]
	if urgency.ID != "attention_urgency" || urgency.Type != systemone.KindNoul {
		t.Fatalf("attention_urgency question = %+v", urgency)
	}
}

const maxTriageStateForTest = 4096

// TestFinishedWorkTriageFixtureAllowlistAndRedaction drives a synthetic
// committed fixture through a local kev HTTP endpoint, so the test covers the
// real redaction layer and the exact fields sent for finished work: summary,
// category counts, and relative security paths, never diff bodies, non-security
// paths, absolute host paths, or unredacted credentials.
func TestFinishedWorkTriageFixtureAllowlistAndRedaction(t *testing.T) {
	var sent struct {
		State string `json:"state"`
	}
	states := make(chan string, 1)
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		select {
		case states <- sent.State:
		default:
		}
		_, _ = w.Write([]byte(`{"model":"kev","answers":{
			"review_depth":{"type":"choice","choice":"full read","confidence":0.9,"probabilities":{"skim the diff":0.05,"full read":0.9,"full read plus rerun checks":0.05}},
			"attention_urgency":{"type":"noul","noul":0.4,"probabilities":{"true":0.4,"false":0.6}}
		}}`))
	}))
	defer srv.Close()

	rec := &kanbantest.NoticeRecorder{}
	a := newPlainTriageBoard(t, rec, systemone.NewKev(srv.URL))
	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	commitFilesOn(t, a.e.repoPath, sess.BranchName, map[string]string{
		".env.example":                              "DIFF-BODY-MUST-NOT-LEAVE\n",
		"docs/guide/secret-handbook.md":             "# secret handbook\n",
		"internal/auth/sk-live-pathfixture12345.go": "package auth\n",
		"internal/crypto/key_marker.go":             "package crypto\n",
		"internal/password/reset.go":                "package password\n",
		"internal/permission/check.go":              "package permission\n",
		"internal/private/notes.go":                 "package private\n",
		"internal/secret/config.go":                 "package secret\n",
		"internal/session/sandbox.go":               "package session\n",
		"migrations/001_secret_table.sql":           "create table secrets();\n",
	})
	summary := "All checks passed Authorization: Bearer synthetic-bearer-token api_key=sk-live-triage123456"
	assertStatus(t, a.e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state": "finished", "summary": summary,
	}), http.StatusNoContent)

	waitFor(t, 5*time.Second, "triage notice", func() bool { return len(workerNotices(rec)) == 1 })
	var state string
	select {
	case state = <-states:
	case <-time.After(time.Second):
		t.Fatal("decision endpoint received no state")
	}
	for _, want := range []string{
		`Finished worker turn for ticket "Feature" (` + a.tk.Slug + `).`,
		"harness: opencode",
		"auto-review: none",
		"worker summary: All checks passed Authorization: Bearer [REDACTED] api_key=[REDACTED]",
		"diffstat: go 7 files",
		"commits: 1",
		"ticket age:",
		"signals: waiting-on-user=no failed-checks=no security-relevant-paths=",
		".env.example",
		"docs/guide/secret-handbook.md",
		"internal/auth/[REDACTED].go",
		"internal/crypto/key_marker.go",
		"internal/password/reset.go",
		"internal/permission/check.go",
		"internal/secret/config.go",
		"internal/session/sandbox.go",
		"… +1 more",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("wire state missing %q:\n%s", want, state)
		}
	}
	for _, secret := range []string{
		"synthetic-bearer-token",
		"sk-live-triage123456",
		"sk-live-pathfixture12345",
		"DIFF-BODY-MUST-NOT-LEAVE",
		"internal/private/notes.go",
		"migrations/001_secret_table.sql",
		a.e.repoPath,
	} {
		if strings.Contains(state, secret) {
			t.Errorf("wire state leaked %q:\n%s", secret, state)
		}
	}
	lines := strings.Split(strings.TrimSpace(state), "\n")
	allowedFirst := true
	allowedKeys := map[string]bool{
		"harness":        true,
		"auto-review":    true,
		"worker summary": true,
		"diffstat":       true,
		"commits":        true,
		"ticket age":     true,
		"signals":        true,
	}
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "Finished worker turn for ticket ") {
		t.Fatalf("unexpected header line:\n%s", state)
	}
	for _, line := range lines[1:] {
		key, _, ok := strings.Cut(line, ":")
		if !ok || !allowedKeys[key] {
			allowedFirst = false
			t.Errorf("unexpected field line %q in wire state:\n%s", line, state)
		}
	}
	if !allowedFirst {
		t.FailNow()
	}
}

func TestFinishedWorkTriageFailsOpen(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	decision := &systemonetest.TriageDecision{Err: errors.New("decision endpoint down")}
	a := newAutoReviewBoardWithTriage(t, rec, decision)
	writeReviewerScript(t, `printf 'LGTM\nlooks good\n'`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "untagged director notice", func() bool { return len(workerNotices(rec)) == 1 })
	notice := workerNotices(rec)[0]
	prefix := fmt.Sprintf("[kanban] session %d (%s) finished (auto-review LGTM)", sess.ID, a.tk.Slug)
	if !strings.HasPrefix(notice, prefix) {
		t.Fatalf("fail-open notice changed: %q, want prefix %q", notice, prefix)
	}
	if strings.Contains(notice, "[triage") {
		t.Fatalf("fail-open notice has triage tag: %q", notice)
	}
	time.Sleep(150 * time.Millisecond)
	if notes := triageNotes(t, a); len(notes) != 0 {
		t.Fatalf("fail-open wrote triage notes: %+v", notes)
	}
	// One failed triage call, then the fallback attention call on the same backend.
	if calls := decision.Calls(); len(calls) != 2 {
		t.Fatalf("decision calls = %d, want 2", len(calls))
	}
}

func TestFinishedWorkTriagePlainFinishNotice(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	decision := &systemonetest.TriageDecision{
		Choice:            "full read plus rerun checks",
		ChoiceProbability: 0.83,
		Urgency:           0.72,
	}
	a := newPlainTriageBoard(t, rec, decision)

	a.put(t, "Doing")
	sess := a.session(t, db.SessionStatusWorking)
	assertStatus(t, a.e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{
		"state": "finished", "summary": "Tests failed in the API package",
	}), http.StatusNoContent)

	waitFor(t, 5*time.Second, "plain triage notice", func() bool { return len(workerNotices(rec)) == 1 })
	notice := workerNotices(rec)[0]
	prefix := fmt.Sprintf("[triage depth=full+checks 0.83 · urgency 0.72] [kanban] session %d (%s) finished", sess.ID, a.tk.Slug)
	if !strings.HasPrefix(notice, prefix) {
		t.Fatalf("director notice = %q, want prefix %q", notice, prefix)
	}
	waitFor(t, 2*time.Second, "plain triage call row", func() bool {
		rows := decisionCalls(t, a.e.store, systemone.SiteFinishedTriage)
		return len(rows) == 1 && rows[0].Applied
	})
	if notes := triageNotes(t, a); len(notes) != 0 {
		t.Fatalf("triage wrote ticket notes: %+v", notes)
	}
	calls := decision.Calls()
	if len(calls) != 1 {
		t.Fatalf("decision calls = %d, want 1", len(calls))
	}
	if !strings.Contains(calls[0].State, "failed-checks=yes") {
		t.Errorf("missing failed checks in plain finish: %s", calls[0].State)
	}
	if !strings.Contains(calls[0].State, "auto-review: none") {
		t.Errorf("plain finish state missing auto-review: none:\n%s", calls[0].State)
	}
}

func TestFinishedWorkTriageTimeoutFailsOpen(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	decision := &systemonetest.TriageDecision{Block: true}
	timeout := 250 * time.Millisecond
	a := newPlainTriageBoardWith(t, kanbantest.Options{
		DirectorIO:   rec,
		Triage:       decision,
		Decision:     decision,
		ScoreTimeout: &timeout,
	})

	a.put(t, "Doing")
	sess := a.session(t, db.SessionStatusWorking)
	start := time.Now()
	a.activity(t, sess, "finished")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("activity finish blocked on triage for %s, want request path unblocked", elapsed)
	}

	// The scoring goroutine times out after the configured ScoreTimeout and
	// delivers the notice unchanged.
	waitFor(t, 2*time.Second, "fail-open notice after triage timeout", func() bool { return len(workerNotices(rec)) == 1 })
	if elapsed := time.Since(start); elapsed < 200*time.Millisecond {
		t.Fatalf("notice arrived after %s, want decision timeout before failing open", elapsed)
	}
	notice := workerNotices(rec)[0]
	prefix := fmt.Sprintf("[kanban] session %d (%s) finished", sess.ID, a.tk.Slug)
	if !strings.HasPrefix(notice, prefix) {
		t.Fatalf("timeout notice = %q, want prefix %q", notice, prefix)
	}
	if strings.Contains(notice, "[triage") {
		t.Fatalf("timeout notice has triage tag: %q", notice)
	}
	if notes := triageNotes(t, a); len(notes) != 0 {
		t.Fatalf("timeout wrote triage notes: %+v", notes)
	}
	if calls := decision.Calls(); len(calls) != 1 {
		t.Fatalf("decision calls = %d, want 1", len(calls))
	}
	waitFor(t, 2*time.Second, "timeout error row", func() bool {
		return len(decisionCalls(t, a.e.store, systemone.SiteFinishedTriage)) == 1
	})
	if row := decisionCalls(t, a.e.store, systemone.SiteFinishedTriage)[0]; row.Error == "" || row.EffectiveStatus() != systemone.StatusTimeout || row.Applied || row.Answer != "" {
		t.Fatalf("timed-out triage row = %+v, want an unapplied timeout row", row)
	}
}

func TestSlowDecisionStubDoesNotBlockUserAnswer(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`{"model":"kev-4b","answers":{
			"review_depth":{"type":"choice","choice":"full read","confidence":0.8,"probabilities":{"skim the diff":0.1,"full read":0.8,"full read plus rerun checks":0.1}},
			"attention_urgency":{"type":"noul","noul":0.4}
		}}`))
	}))
	defer srv.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	kev := systemone.NewKevWithModel(srv.URL+"/v1/systemone", "kev-4b")
	timeout := 10 * time.Second
	a := newPlainTriageBoardWith(t, kanbantest.Options{
		DirectorIO:   rec,
		Triage:       kev,
		Decision:     kev,
		ScoreTimeout: &timeout,
	})
	a.put(t, "Doing")
	sess := a.session(t, db.SessionStatusWorking)

	// Trigger a finished notice that stalls on the slow kev stub.
	a.activity(t, sess, "finished")
	<-started

	// While triage waits on the slow stub, answering a ticket question must
	// deliver the user answer notice to the director right away (only bounded
	// by the 1.5s director quiet window, never the 10s decision timeout).
	if _, err := a.fs.Ask(a.tk.Slug, "Ship now?", nil, "worker"); err != nil {
		t.Fatal(err)
	}
	ansStart := time.Now()
	resp := a.e.post(fmt.Sprintf("/api/boards/%d/files/%s/answer", a.board.ID, a.tk.Slug), map[string]string{"text": "yes"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("answer status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	waitFor(t, 4*time.Second, "user answer notice while triage waits", func() bool {
		for _, line := range rec.Notices() {
			if strings.Contains(line, "answer on "+a.tk.Slug) && strings.Contains(line, `"yes"`) {
				return true
			}
		}
		return false
	})
	if elapsed := time.Since(ansStart); elapsed > 4*time.Second {
		t.Fatalf("user answer waited %v behind slow triage", elapsed)
	}

	// Releasing the slow stub delivers the triaged finish notice immediately.
	close(release)
	waitFor(t, 4*time.Second, "triaged finish notice after release", func() bool {
		for _, line := range workerNotices(rec) {
			if strings.Contains(line, "[triage depth=full") {
				return true
			}
		}
		return false
	})
}

func newPlainTriageBoard(t *testing.T, rec *kanbantest.NoticeRecorder, asker systemone.Asker) *autoBoard {
	t.Helper()
	return newPlainTriageBoardWith(t, kanbantest.Options{DirectorIO: rec, Triage: asker, Decision: asker})
}

func newPlainTriageBoardWith(t *testing.T, opts kanbantest.Options) *autoBoard {
	t.Helper()
	e := newEnvWith(t, opts)
	b := e.seedBoard("PlainTriage")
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
	a.fs, err = board.Init(e.repoPath, board.Board{Name: "PlainTriage", Columns: names, Director: &board.Director{Mode: board.ModeOperator}})
	if err != nil {
		t.Fatal(err)
	}
	a.tk = e.seedTicket(b, "Feature")
	if _, err := a.fs.Create(board.Ticket{Title: "Feature", Column: names[0]}, "test"); err != nil {
		t.Fatal(err)
	}
	return a
}
