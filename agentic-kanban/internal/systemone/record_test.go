package systemone

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/testenv"
)

type memSink struct {
	mu      sync.Mutex
	calls   []Call
	applied []int64
	err     error
}

func (s *memSink) RecordDecisionCall(_ context.Context, c Call) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, s.err
	}
	s.calls = append(s.calls, c)
	return int64(len(s.calls)), nil
}

func (s *memSink) MarkDecisionCallApplied(_ context.Context, id int64, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applied = append(s.applied, id)
	return nil
}

type askFunc func(ctx context.Context) (Result, error)

func (f askFunc) Ask(ctx context.Context, _ string, _ []Question) (Result, error) { return f(ctx) }

func TestRecordNilInnerAndSink(t *testing.T) {
	if Record(nil, "x", &memSink{}) != nil {
		t.Fatal("Record(nil) should stay nil so decision models stay off")
	}
	inner := askFunc(func(context.Context) (Result, error) { return Result{}, nil })
	if _, ok := Record(inner, "x", nil).(askFunc); !ok {
		t.Fatal("Record with nil sink should return inner unchanged")
	}
}

func TestRecorderWritesAnswerAndApplied(t *testing.T) {
	sink := &memSink{}
	r := Record(askFunc(func(context.Context) (Result, error) {
		return Result{"q": {Type: KindChoice, Choice: "a", Confidence: 0.75}}, nil
	}), SiteErrorPreTriage, sink)
	depth := 3
	tr := &Trace{BoardID: 7, Subject: "boom", QueueDepth: &depth}
	if _, err := r.Ask(WithTrace(context.Background(), tr), "s", nil); err != nil {
		t.Fatal(err)
	}
	tr.Applied(OutcomeWake)
	if len(sink.calls) != 1 || len(sink.applied) != 1 || sink.applied[0] != 1 {
		t.Fatalf("calls=%+v applied=%v", sink.calls, sink.applied)
	}
	c := sink.calls[0]
	if c.CallSite != SiteErrorPreTriage || c.BoardID != 7 || c.Subject != "boom" || *c.QueueDepth != 3 || c.Backend != "unknown" || c.Error != "" {
		t.Fatalf("call = %+v", c)
	}
	ans := ParseAnswer(c.Answer)
	if ans["q"].Choice != "a" || *ans["q"].Confidence != 0.75 {
		t.Fatalf("answer = %s", c.Answer)
	}
}

func TestRecorderErrorRowOnCancelledContext(t *testing.T) {
	sink := &memSink{}
	want := errors.New("down")
	r := Record(askFunc(func(ctx context.Context) (Result, error) {
		<-ctx.Done()
		return nil, want
	}), SiteNoticeAttention, sink)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	tr := &Trace{Subject: "s"}
	if _, err := r.Ask(WithTrace(ctx, tr), "s", nil); !errors.Is(err, want) {
		t.Fatalf("err = %v, want the inner error unchanged", err)
	}
	if len(sink.calls) != 1 || sink.calls[0].Error != "down" || sink.calls[0].Answer != "" {
		t.Fatalf("calls = %+v, want one error row despite the expired context", sink.calls)
	}
}

func TestRecorderSinkFailureKeepsResult(t *testing.T) {
	sink := &memSink{err: errors.New("db locked")}
	r := Record(askFunc(func(context.Context) (Result, error) {
		return Result{"n": {Type: KindNoul, Noul: 0.4}}, nil
	}), SiteFinishedTriage, sink)
	tr := &Trace{}
	res, err := r.Ask(WithTrace(context.Background(), tr), "s", nil)
	if err != nil || res["n"].Noul != 0.4 {
		t.Fatalf("res=%v err=%v", res, err)
	}
	tr.Applied("") // no row: no-op
	if len(sink.applied) != 0 {
		t.Fatal("Applied without a row should not write")
	}
}

func TestRecorderForwardsSourceAndModel(t *testing.T) {
	r, ok := Record(NewClef("acct", "clef-flash"), SiteFinishedTriage, &memSink{}).(*Recorder)
	if !ok {
		t.Fatal("Record should wrap a Clef")
	}
	if r.Source() != "clef" || r.Model() != "clef-flash" {
		t.Fatalf("source=%q model=%q", r.Source(), r.Model())
	}
	kr, ok := Record(NewKevWithModel("http://127.0.0.1:8085/v1/systemone", "kev-4b"), SiteCheckinWorkerState, &memSink{}).(*Recorder)
	if !ok {
		t.Fatal("Record should wrap a Kev")
	}
	if kr.Source() != "kev" || kr.Model() != "kev-4b" {
		t.Fatalf("kev source=%q model=%q", kr.Source(), kr.Model())
	}
}

func TestRecorderStoresRedactedStateProbabilitiesModelAndStatus(t *testing.T) {
	sink := &memSink{}
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"model": "kev-0.8b",
			"answers": {
				"worker_state": {
					"type": "choice",
					"choice": "looping",
					"confidence": 0.72,
					"probabilities": {"progressing": 0.28, "looping": 0.72}
				}
			}
		}`))
	}))
	defer srv.Close()

	// Unconfigured model falls back to response model.
	kev := NewKev(srv.URL)
	rec := Record(kev, SiteCheckinWorkerState, sink)
	rawState := "slug: fix\nAuthorization: Bearer topsecret123\n" + strings.Repeat("x", MaxStateBytes+200)
	_, err := rec.Ask(context.Background(), rawState, []Question{{
		ID: "worker_state", Type: KindChoice, Instructions: "state?",
		Options: []Option{{Label: "progressing"}, {Label: "looping"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(sink.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(sink.calls))
	}
	c := sink.calls[0]
	if c.Model != "kev-0.8b" || c.Status != StatusOK {
		t.Fatalf("model=%q status=%q; want kev-0.8b, ok", c.Model, c.Status)
	}
	if strings.Contains(c.State, "topsecret123") || !strings.Contains(c.State, "Bearer [REDACTED]") || len(c.State) > MaxStateBytes {
		t.Fatalf("stored state leaked secret or exceeded cap (len=%d): %q", len(c.State), c.State[:min(len(c.State), 120)])
	}
	ans := ParseAnswer(c.Answer)["worker_state"]
	if ans.Choice != "looping" || ans.Probabilities["looping"] != 0.72 || ans.Probabilities["progressing"] != 0.28 {
		t.Fatalf("recorded probabilities = %+v", ans)
	}

	// Timeout vs non-timeout error status classification.
	timeoutSink := &memSink{}
	tRec := Record(askFunc(func(ctx context.Context) (Result, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}), SiteFinishedTriage, timeoutSink)
	tCtx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	_, _ = tRec.Ask(tCtx, "state", nil)
	if len(timeoutSink.calls) != 1 || timeoutSink.calls[0].Status != StatusTimeout {
		t.Fatalf("timeout call = %+v; want status=timeout", timeoutSink.calls)
	}

	errSink := &memSink{}
	eRec := Record(askFunc(func(context.Context) (Result, error) {
		return nil, errors.New("http 500")
	}), SiteErrorPreTriage, errSink)
	_, _ = eRec.Ask(context.Background(), "state", nil)
	if len(errSink.calls) != 1 || errSink.calls[0].Status != StatusError {
		t.Fatalf("error call = %+v; want status=error", errSink.calls)
	}
}
