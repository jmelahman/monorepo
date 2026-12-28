package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/systemone"
)

func TestDecisionReviewCLI(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	callID, err := store.RecordDecisionCall(t.Context(), systemone.Call{
		CallSite: systemone.SiteCheckinWorkerState,
		BoardID:  1,
		Subject:  "worker-slug",
		Backend:  "kev",
		Model:    "kev-0.8b",
		Latency:  850 * time.Millisecond,
		State:    "slug: worker-slug\nAuthorization: Bearer cli-secret\nscreen-tail:\nok\n",
		Answer: systemone.AnswerJSON(systemone.Result{
			"worker_state": {
				Type: systemone.KindChoice, Choice: "waiting_for_input", Confidence: 0.84,
				Probabilities: map[string]float64{"waiting_for_input": 0.84, "progressing": 0.16},
			},
		}),
		Status: systemone.StatusOK,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(api.NewMux(api.Deps{Store: store, Config: &config.Config{DataDir: t.TempDir()}}))
	t.Cleanup(srv.Close)

	run := func(args ...string) (string, error) {
		cmd := decisionCmd()
		var out, errBuf bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errBuf)
		cmd.SetArgs(append([]string{"--server", srv.URL}, args...))
		err := cmd.ExecuteContext(t.Context())
		return out.String(), err
	}

	// Worker session is blocked.
	t.Setenv("KANBAN_SESSION_ID", "99")
	t.Setenv("KANBAN_ACTOR", "worker")
	if _, err := run("list"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("worker list err = %v; want 403", err)
	}

	// Director can list, show, and review.
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_ACTOR", "director")

	out, err := run("list", "--site", systemone.SiteCheckinWorkerState, "--unreviewed", "--since", "24h")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, want := range []string{"worker-slug", "kev-0.8b", "waiting_for_input", "unreviewed"} {
		if !strings.Contains(out, want) {
			t.Errorf("list output missing %q:\n%s", want, out)
		}
	}

	jsonOut, err := run("list", "--json")
	if err != nil {
		t.Fatalf("list --json: %v", err)
	}
	var listed struct {
		Calls []api.DecisionCallView `json:"calls"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &listed); err != nil || len(listed.Calls) != 1 {
		t.Fatalf("list --json = %q, err=%v", jsonOut, err)
	}

	showOut, err := run("show", strconv.FormatInt(callID, 10))
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if strings.Contains(showOut, "cli-secret") || !strings.Contains(showOut, "Bearer [REDACTED]") ||
		!strings.Contains(showOut, "waiting_for_input=0.8400") {
		t.Fatalf("show output unexpected:\n%s", showOut)
	}

	revOut, err := run("review", strconv.FormatInt(callID, 10), "wrong", "--expected", "progressing", "--note", "still compiling")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	if !strings.Contains(revOut, "wrong") || !strings.Contains(revOut, "progressing") {
		t.Fatalf("review output unexpected: %q", revOut)
	}

	// Now --unreviewed is empty.
	out, err = run("list", "--unreviewed")
	if err != nil {
		t.Fatalf("list --unreviewed after review: %v", err)
	}
	if !strings.Contains(out, "no decision calls") {
		t.Fatalf("expected no unreviewed calls, got:\n%s", out)
	}

	// Reviewing a timed-out call fails with 409.
	timeoutID, err := store.RecordDecisionCall(t.Context(), systemone.Call{
		CallSite: systemone.SiteErrorPreTriage,
		Subject:  "slow-err",
		Backend:  "kev",
		Model:    "kev-4b",
		Latency:  30 * time.Second,
		Status:   systemone.StatusTimeout,
		Error:    "context deadline exceeded",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run("review", strconv.FormatInt(timeoutID, 10), "wrong"); err == nil ||
		!strings.Contains(err.Error(), "409") || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("review timeout err = %v; want 409 mentioning timeout", err)
	}

	// Keep unused import check clean when extending tests.
	_ = http.StatusOK
}
