package systemone

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"strings"
	"sync"
	"time"
)

// Call sites recorded with every decision-model call. They are stored as-is,
// so renaming one splits its history.
const (
	SiteFinishedTriage     = "finished_triage"
	SiteNoticeAttention    = "notice_attention"
	SitePermission         = "permission_classification"
	SiteErrorPreTriage     = "error_pretriage"
	SiteCheckinWorkerState = "checkin_worker_state"
)

// Call statuses recorded on decision_calls so timeouts and errors stay
// distinct from answered calls and never count as wrong answers.
const (
	StatusOK      = "ok"
	StatusTimeout = "timeout"
	StatusError   = "error"
)

// recordTimeout bounds a row write. The write runs on a context detached
// from the call's, so a call that timed out still records its error row.
const recordTimeout = 2 * time.Second

// Call is one recorded decision-model call.
type Call struct {
	CallSite string
	// BoardID and Subject identify what was scored: the ticket's board and
	// slug for triage and error pre-triage, the notice's board and slug for
	// notice attention. BoardID is 0 when unknown.
	BoardID int64
	Subject string
	Backend string
	Model   string
	Latency time.Duration
	// State is the bounded, already-redacted state text sent to the model.
	State string
	// Answer is AnswerJSON of the result; empty when the call failed.
	Answer string
	// Status is StatusOK, StatusTimeout or StatusError.
	Status string
	// Error is the call's error text; empty when it answered.
	Error string
	// QueueDepth is the target queue's length at scoring time, or nil when
	// the call site has no queue.
	QueueDepth *int
	At         time.Time
}

// Sink stores recorded calls. *db.Store implements it.
type Sink interface {
	RecordDecisionCall(ctx context.Context, c Call) (int64, error)
	MarkDecisionCallApplied(ctx context.Context, id int64, outcome string) error
}

// Trace carries what a call site knows about one call to the Recorder and
// lets it mark the answer applied afterwards. Set its fields before Ask.
type Trace struct {
	BoardID    int64
	Subject    string
	QueueDepth *int

	mu   sync.Mutex
	id   int64
	sink Sink
}

type traceKey struct{}

// WithTrace attaches t to ctx for the next Recorder.Ask.
func WithTrace(ctx context.Context, t *Trace) context.Context {
	return context.WithValue(ctx, traceKey{}, t)
}

// Outcomes a call site passes to Trace.Applied. Insights joins them to what
// happened next: a skim that drew CHANGES NEEDED, a wake that was noise.
const (
	OutcomeSkim  = "skim"
	OutcomeWake  = "wake"
	OutcomeBatch = "batch"
)

// Applied marks the recorded call as having changed what the call site did,
// with outcome naming what it did (one of the Outcome constants, a review
// depth, or empty). It is a no-op on a nil Trace or one whose call wrote no
// row.
func (t *Trace) Applied(outcome string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	id, sink := t.id, t.sink
	t.mu.Unlock()
	if id == 0 || sink == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordTimeout)
	defer cancel()
	if err := sink.MarkDecisionCallApplied(ctx, id, outcome); err != nil {
		log.Printf("systemone: mark decision call %d applied: %v", id, err)
	}
}

// Recorder wraps an Asker and writes one row per call, answered or failed.
// It never changes the inner Asker's result: a failed row write only logs,
// and a failed call still returns its error so callers fail open as before.
type Recorder struct {
	inner Asker
	site  string
	sink  Sink
	now   func() time.Time
}

// Record wraps inner so every call is recorded under site. A nil inner stays
// nil (decision models off) and a nil sink returns inner unchanged.
func Record(inner Asker, site string, sink Sink) Asker {
	if inner == nil {
		return nil
	}
	if sink == nil {
		return inner
	}
	if r, ok := inner.(*Recorder); ok {
		inner = r.inner
	}
	return &Recorder{inner: inner, site: site, sink: sink, now: time.Now}
}

// Source forwards the inner Asker's backend name, so call sites that gate on
// it see through the wrapper.
func (r *Recorder) Source() string {
	if s, ok := r.inner.(interface{ Source() string }); ok {
		return s.Source()
	}
	return ""
}

// Model forwards the inner Asker's model name, if it has one.
func (r *Recorder) Model() string {
	if m, ok := r.inner.(interface{ Model() string }); ok {
		return m.Model()
	}
	return ""
}

func (r *Recorder) isQueuedAsker() bool {
	if q, ok := r.inner.(queuedAsker); ok {
		return q.isQueuedAsker()
	}
	return false
}

// Ask calls the inner Asker and records the call.
func (r *Recorder) Ask(ctx context.Context, state string, questions []Question) (Result, error) {
	safeState := PrepareState(state)
	var meta callMeta
	start := r.now()
	res, err := r.inner.Ask(withCallMeta(ctx, &meta), safeState, questions)
	c := Call{
		CallSite: r.site,
		Backend:  r.Source(),
		Model:    r.Model(),
		State:    safeState,
		Latency:  r.now().Sub(start),
		At:       start,
	}
	if c.Model == "" && meta.model != "" {
		c.Model = meta.model
	}
	if c.Backend == "" {
		c.Backend = "unknown"
	}
	if err != nil {
		c.Error = err.Error()
		if IsTimeout(err, ctx.Err()) || IsTimeout(err, context.Cause(ctx)) {
			c.Status = StatusTimeout
		} else {
			c.Status = StatusError
		}
	} else {
		c.Status = StatusOK
		c.Answer = AnswerJSON(res)
	}
	tr, _ := ctx.Value(traceKey{}).(*Trace)
	if tr != nil {
		c.BoardID, c.Subject, c.QueueDepth = tr.BoardID, tr.Subject, tr.QueueDepth
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	id, werr := r.sink.RecordDecisionCall(wctx, c)
	cancel()
	if werr != nil {
		log.Printf("systemone: record %s decision call: %v", r.site, werr)
	} else if tr != nil {
		tr.mu.Lock()
		tr.id, tr.sink = id, r.sink
		tr.mu.Unlock()
	}
	return res, err
}

// RecordedAnswer is one question's answer as AnswerJSON stores it.
type RecordedAnswer struct {
	Type          Kind               `json:"type"`
	Choice        string             `json:"choice,omitempty"`
	Confidence    *float64           `json:"confidence,omitempty"`
	Noul          *float64           `json:"noul,omitempty"`
	Score         *float64           `json:"score,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
}

// AnswerJSON renders a result for storage: per question id, the chosen option
// and its confidence, the noul probability, or the score, plus the full
// probability distribution.
func AnswerJSON(res Result) string {
	out := make(map[string]RecordedAnswer, len(res))
	for id, a := range res {
		ra := RecordedAnswer{Type: a.Type}
		if len(a.Probabilities) > 0 {
			ra.Probabilities = maps.Clone(a.Probabilities)
		}
		switch a.Type {
		case KindChoice:
			ra.Choice = a.Choice
			ra.Confidence = new(a.Confidence)
		case KindNoul:
			ra.Noul = new(a.Noul)
			if len(ra.Probabilities) == 0 {
				ra.Probabilities = map[string]float64{"true": a.Noul, "false": 1 - a.Noul}
			}
		case KindScore:
			ra.Score = new(a.Score)
		}
		out[id] = ra
	}
	b, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(b)
}

// ParseAnswer decodes a stored AnswerJSON value. An empty or invalid value
// yields nil.
func ParseAnswer(s string) map[string]RecordedAnswer {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out map[string]RecordedAnswer
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}
