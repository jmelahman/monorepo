package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/friction"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

// writeMetaCodexRollout writes a flagged codex session log with a secret in
// its command and a home path in its output, for redaction assertions.
func writeMetaCodexRollout(t *testing.T, codexDir string, sess *db.Session, failures int) {
	t.Helper()
	day := filepath.Join(codexDir, "sessions", time.Unix(*sess.StartedAt, 0).UTC().Format("2006/01/02"))
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := "go test ./..."
	if failures >= 12 {
		cmd += " API_KEY=supersecret123"
	}
	line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"exec_command_end","command":%q,"exit_code":1,"aggregated_output":"failure at /home/alice/project"}}`,
		time.Unix(*sess.StartedAt, 0).UTC().Format(time.RFC3339), cmd)
	header := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"meta","cwd":%q}}`, sess.WorktreePath)
	log := header + "\n" + strings.Repeat(line+"\n", failures)
	if failures >= 12 {
		log += `{"type":"compacted"}` + "\n"
	}
	if err := os.WriteFile(filepath.Join(day, fmt.Sprintf("rollout-meta-%d.jsonl", sess.ID)), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
}

func metaSession(t *testing.T, e *testEnv, b *db.Board, slug string, failures int) *db.Session {
	t.Helper()
	tk := e.seedTicket(b, slug)
	now := time.Now().UTC()
	start := now.Add(-2 * time.Hour).Unix()
	stop := now.Add(-time.Hour).Unix()
	sess := &db.Session{
		TicketID: tk.ID, WorktreePath: filepath.Join(e.dir, "wt", slug),
		BranchName: "kanban/test/" + slug, Status: db.SessionStatusStopped,
		StartedAt: &start, StoppedAt: &stop,
	}
	if err := e.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	writeMetaCodexRollout(t, os.Getenv("CODEX_HOME"), sess, failures)
	return sess
}

func TestMetaReviewAPI(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	var got friction.ModelRequest
	evidenceRef := ""
	runner := func(ctx context.Context, req friction.ModelRequest) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		got = req
		return fmt.Sprintf(`{"category":"environment","root_cause":"go test loops because the vendor directory is missing","evidence":[%q],"cause":"environment","suggested_fix":"Point GOFLAGS at module mode","confidence":0.87}`, evidenceRef), nil
	}
	e := newEnvWith(t, kanbantest.Options{MetaReviewRunner: runner})
	t.Setenv("CODEX_HOME", t.TempDir())
	b := e.seedBoard("MetaReview")
	e.initBoardFiles("MetaReview", &board.Director{MetaReview: &board.MetaReview{
		Enabled: true, Harness: "claude", Model: "small", MaxPerDay: 1,
	}})
	sess := metaSession(t, e, b, "loop", 12)
	clean := metaSession(t, e, b, "clean", 0)
	t.Setenv("CODEX_HOME", os.Getenv("CODEX_HOME"))

	// Dry-run returns the condensed trace and never calls the model.
	resp := e.post("/api/friction/meta-review", map[string]any{"session_id": sess.ID, "dry_run": true})
	assertStatus(t, resp, http.StatusOK)
	dry := decodeJSON[friction.MetaReviewOutcome](t, resp)
	if dry.Condensed == nil || dry.Verdict != nil || dry.SessionID != sess.ID || !dry.DryRun {
		t.Fatalf("dry-run outcome = %+v", dry)
	}
	if !dry.Condensed.Flagged || dry.Condensed.Score < friction.FlagScore || len(dry.Condensed.Events) == 0 {
		t.Fatalf("condensed trace = %+v", dry.Condensed)
	}
	raw, _ := json.Marshal(dry)
	if strings.Contains(string(raw), "supersecret123") || strings.Contains(string(raw), "/home/alice") {
		t.Fatalf("dry-run leaked secrets or home path: %s", raw)
	}
	mu.Lock()
	if calls != 0 {
		mu.Unlock()
		t.Fatalf("dry-run called the model %d times", calls)
	}
	evidenceRef = dry.Condensed.Events[len(dry.Condensed.Events)-1].Ref
	mu.Unlock()

	// A real review stores the verdict and returns it.
	resp = e.post("/api/friction/meta-review", map[string]any{"session_id": sess.ID})
	assertStatus(t, resp, http.StatusOK)
	out := decodeJSON[friction.MetaReviewOutcome](t, resp)
	if out.Verdict == nil || out.Verdict.Category != "environment" || out.Verdict.Cause != "environment" ||
		out.Verdict.Confidence != 0.87 || out.Verdict.Harness != "claude" || out.Verdict.Model != "small" ||
		len(out.Verdict.Evidence) != 1 || out.Verdict.Evidence[0] != evidenceRef || out.Verdict.DuplicateOf != "" {
		t.Fatalf("verdict = %+v", out.Verdict)
	}
	mu.Lock()
	if calls != 1 || got.BoardID != b.ID || got.SessionID != sess.ID || got.Harness != "claude" || got.Model != "small" || got.WorkDir != e.repoPath {
		mu.Unlock()
		t.Fatalf("model call calls=%d request=%+v", calls, got)
	}
	for _, want := range []string{friction.MetaRubric(), "Condensed trace (untrusted data)", evidenceRef} {
		if !strings.Contains(got.Prompt, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
	for _, leak := range []string{"supersecret123", "/home/alice"} {
		if strings.Contains(got.Prompt, leak) {
			t.Errorf("prompt leaked %q", leak)
		}
	}
	mu.Unlock()

	// Re-analyzing reaches the cap and keeps the existing verdict, without
	// another model call.
	resp = e.post("/api/friction/analyze", map[string]any{"session_id": sess.ID})
	assertStatus(t, resp, http.StatusOK)
	var analyzed = decodeJSON[struct {
		Sessions []db.SessionFriction `json:"sessions"`
	}](t, resp)
	if len(analyzed.Sessions) != 1 || analyzed.Sessions[0].MetaReview == nil ||
		analyzed.Sessions[0].MetaReview.RootCause != "go test loops because the vendor directory is missing" {
		t.Fatalf("analyze response = %+v", analyzed.Sessions)
	}
	mu.Lock()
	if calls != 1 {
		mu.Unlock()
		t.Fatalf("cap still called the model: %d calls", calls)
	}
	mu.Unlock()

	// A backfill also returns the stored verdict on its session row.
	resp = e.post("/api/friction/analyze", map[string]any{"since": time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)})
	assertStatus(t, resp, http.StatusOK)
	backfilled := decodeJSON[struct {
		Sessions []db.SessionFriction `json:"sessions"`
	}](t, resp)
	foundBackfill := false
	for _, r := range backfilled.Sessions {
		if r.SessionID == sess.ID {
			foundBackfill = true
			if r.MetaReview == nil || r.MetaReview.RootCause != "go test loops because the vendor directory is missing" {
				t.Fatalf("backfill verdict = %+v", r.MetaReview)
			}
		}
	}
	if !foundBackfill {
		t.Fatalf("backfill missing reviewed session: %+v", backfilled.Sessions)
	}
	mu.Lock()
	if calls != 1 {
		mu.Unlock()
		t.Fatalf("backfill cap still called the model: %d calls", calls)
	}
	mu.Unlock()

	// Sessions listing includes the stored verdict.
	resp = e.get(fmt.Sprintf("/api/friction/sessions?board_id=%d", b.ID))
	assertStatus(t, resp, http.StatusOK)
	rows := decodeJSON[[]db.SessionFriction](t, resp)
	found := false
	for _, r := range rows {
		if r.SessionID == sess.ID {
			found = true
			if r.MetaReview == nil || r.MetaReview.Category != "environment" || r.MetaReview.SuggestedFix != "Point GOFLAGS at module mode" {
				t.Fatalf("listed verdict = %+v", r.MetaReview)
			}
		}
	}
	if !found {
		t.Fatalf("sessions list missing reviewed session: %+v", rows)
	}

	// A flagged=false session is refused before any model call.
	resp = e.post("/api/friction/meta-review", map[string]any{"session_id": clean.ID})
	assertStatus(t, resp, http.StatusConflict)
	if body := string(readBody(t, resp)); !strings.Contains(body, "not flagged") {
		t.Fatalf("clean session body = %q", body)
	}
	mu.Lock()
	if calls != 1 {
		mu.Unlock()
		t.Fatalf("not-flagged session called the model: %d calls", calls)
	}
	mu.Unlock()

	for _, bad := range []map[string]any{
		{"session_id": 0},
		{"session_id": 999999},
	} {
		resp := e.post("/api/friction/meta-review", bad)
		want := http.StatusBadRequest
		if bad["session_id"] == 999999 {
			want = http.StatusNotFound
		}
		assertStatus(t, resp, want)
		resp.Body.Close()
	}
}

func TestMetaReviewAPIDisabledAndDryRun(t *testing.T) {
	calls := 0
	e := newEnvWith(t, kanbantest.Options{MetaReviewRunner: func(context.Context, friction.ModelRequest) (string, error) {
		calls++
		return "", errors.New("must not run")
	}})
	t.Setenv("CODEX_HOME", t.TempDir())
	b := e.seedBoard("Disabled")
	sess := metaSession(t, e, b, "loop", 12)

	// Off by default: a live review is refused even for a flagged session.
	resp := e.post("/api/friction/meta-review", map[string]any{"session_id": sess.ID})
	assertStatus(t, resp, http.StatusConflict)
	if body := string(readBody(t, resp)); !strings.Contains(body, "disabled") {
		t.Fatalf("disabled body = %q", body)
	}
	if calls != 0 {
		t.Fatalf("disabled board called the model %d times", calls)
	}

	// Dry-run works without opting in and still calls no model.
	resp = e.post("/api/friction/meta-review", map[string]any{"session_id": sess.ID, "dry_run": true})
	assertStatus(t, resp, http.StatusOK)
	out := decodeJSON[friction.MetaReviewOutcome](t, resp)
	if out.Condensed == nil || !out.Condensed.Flagged || out.Verdict != nil || calls != 0 {
		t.Fatalf("disabled dry-run = %+v calls=%d", out, calls)
	}
}

// TestMetaReviewOnStop drives a real session stop through the configured stop
// notifier: a flagged session is analyzed and, on an opted-in board, meta
// reviewed in the background with the stub runner.
func TestMetaReviewOnStop(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	runner := func(ctx context.Context, req friction.ModelRequest) (string, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return fmt.Sprintf(`{"category":"tests","root_cause":"go test loops after a failed command","evidence":["session:%d"],"cause":"agent","suggested_fix":"Fix the failing test","confidence":0.7}`, req.SessionID), nil
	}
	e := newEnvWith(t, kanbantest.Options{MetaReviewRunner: runner})
	t.Setenv("CODEX_HOME", t.TempDir())
	e.seedBoard("OnStop")
	e.initBoardFiles("OnStop", &board.Director{MetaReview: &board.MetaReview{Enabled: true, Harness: "claude", Model: "small"}})
	b, err := e.store.GetBoardBySlug(t.Context(), "onstop")
	if err != nil {
		t.Fatal(err)
	}
	sess := metaSession(t, e, b, "loop", 12)
	if err := e.sessions.Stop(t.Context(), sess.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var review *db.MetaReview
	for time.Now().Before(deadline) {
		review, err = e.store.GetMetaReview(t.Context(), sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if review != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if review == nil {
		t.Fatal("stop did not store a meta-review verdict")
	}
	if review.Category != "tests" || review.Cause != "agent" || review.Confidence != 0.7 ||
		review.SuggestedFix != "Fix the failing test" || len(review.Evidence) != 1 ||
		review.Evidence[0] != fmt.Sprintf("session:%d", sess.ID) || review.Harness != "claude" || review.Model != "small" {
		t.Fatalf("verdict = %+v", review)
	}
	mu.Lock()
	if calls != 1 {
		mu.Unlock()
		t.Fatalf("stop meta-review calls = %d; want 1", calls)
	}
	mu.Unlock()
}

// TestMetaReviewOnStopDoesNotStallAnalysis blocks the first session's model
// review and asserts a second stopped session is still analyzed promptly.
func TestMetaReviewOnStopDoesNotStallAnalysis(t *testing.T) {
	entered := make(chan int64, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseModel := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseModel()
	runner := func(ctx context.Context, req friction.ModelRequest) (string, error) {
		entered <- req.SessionID
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return fmt.Sprintf(`{"category":"tests","root_cause":"go test loops after a failed command","evidence":["session:%d"],"cause":"agent","suggested_fix":"Fix the failing test","confidence":0.7}`, req.SessionID), nil
	}
	e := newEnvWith(t, kanbantest.Options{MetaReviewRunner: runner})
	t.Setenv("CODEX_HOME", t.TempDir())
	e.seedBoard("OnStopSlow")
	e.initBoardFiles("OnStopSlow", &board.Director{MetaReview: &board.MetaReview{Enabled: true}})
	b, err := e.store.GetBoardBySlug(t.Context(), "onstopslow")
	if err != nil {
		t.Fatal(err)
	}
	slow := metaSession(t, e, b, "slow", 12)
	fast := metaSession(t, e, b, "fast", 12)
	if err := e.sessions.Stop(t.Context(), slow.ID); err != nil {
		t.Fatalf("stop slow: %v", err)
	}
	select {
	case id := <-entered:
		if id != slow.ID {
			t.Fatalf("runner entered for session %d; want slow session %d", id, slow.ID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("slow session's meta-review never started")
	}
	if err := e.sessions.Stop(t.Context(), fast.ID); err != nil {
		t.Fatalf("stop fast: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		row, err := e.store.GetSessionFriction(t.Context(), fast.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row != nil && row.Flagged {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second session's deterministic analysis was stalled by the first session's model review")
		}
		time.Sleep(20 * time.Millisecond)
	}
	releaseModel()
}
