package director

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/systemonetest"
	"github.com/jmelahman/kanban/internal/testenv"
	"github.com/jmelahman/kanban/internal/triage"
)

type askFunc func(ctx context.Context, state string, questions []systemone.Question) (systemone.Result, error)

func (f askFunc) Ask(ctx context.Context, state string, questions []systemone.Question) (systemone.Result, error) {
	return f(ctx, state, questions)
}

// fakePTY implements AgentIO in memory so noticeQueue tests can control
// output settling, user typing, and sent notices deterministically.
type fakePTY struct {
	mu   sync.Mutex
	acts map[int64]session.AgentActivity
	sent map[int64][]string
	ch   chan string
}

func newFakePTY() *fakePTY {
	return &fakePTY{
		acts: map[int64]session.AgentActivity{},
		sent: map[int64][]string{},
		ch:   make(chan string, 16),
	}
}

func (f *fakePTY) set(boardID int64, act session.AgentActivity) {
	f.mu.Lock()
	f.acts[ptyID(boardID)] = act
	f.mu.Unlock()
}

func (f *fakePTY) AgentActivity(id int64) session.AgentActivity {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acts[id]
}

func (f *fakePTY) SendAgent(id int64, text string) error {
	f.mu.Lock()
	act := f.acts[id]
	if !act.Running {
		f.mu.Unlock()
		return session.ErrAgentNotRunning
	}
	f.sent[id] = append(f.sent[id], text)
	f.mu.Unlock()
	f.ch <- text
	return nil
}

func (f *fakePTY) received(boardID int64) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent[ptyID(boardID)]...)
}

func TestFormatAnswerNotice(t *testing.T) {
	got := FormatAnswerNotice("pick-a-colour", "Red", "Red or blue?")
	want := `[kanban] answer on pick-a-colour: "Red" (question: Red or blue?)`
	if got != want {
		t.Fatalf("FormatAnswerNotice = %q, want %q", got, want)
	}

	gotClean := FormatAnswerNotice("pick-a-colour", "  Red\n\t\x1b[31mblue  ", "Red\x00 or\nblue?")
	wantClean := `[kanban] answer on pick-a-colour: "Red blue" (question: Red or blue?)`
	if gotClean != wantClean {
		t.Fatalf("FormatAnswerNotice control chars = %q, want %q", gotClean, wantClean)
	}

	gotLong := FormatAnswerNotice("s", strings.Repeat("a", 250), strings.Repeat("q", 250))
	if strings.ContainsAny(gotLong, "\r\n\t") || len([]rune(gotLong)) > 360 || !strings.Contains(gotLong, "…") {
		t.Fatalf("long answer notice not truncated to one line: %q", gotLong)
	}
}

func TestFormatNotice(t *testing.T) {
	got := FormatNotice(WorkerNotice{
		SessionID: 17,
		Slug:      "fix-bug",
		State:     "finished",
		Summary:   "  all tests\n\tpass  ",
	})
	want := "[kanban] session 17 (fix-bug) finished: all tests pass"
	if got != want {
		t.Fatalf("FormatNotice = %q, want %q", got, want)
	}

	gotNoSummary := FormatNotice(WorkerNotice{SessionID: 9, Slug: "do-it", State: "waiting"})
	if gotNoSummary != "[kanban] session 9 (do-it) waiting" {
		t.Fatalf("FormatNotice no summary = %q", gotNoSummary)
	}

	longSummary := strings.Repeat("x", 250)
	gotLong := FormatNotice(WorkerNotice{SessionID: 1, Slug: "s", State: "finished", Summary: longSummary})
	if len([]rune(gotLong)) > 200 || !strings.HasSuffix(gotLong, "…") {
		t.Fatalf("long summary not truncated cleanly: %q", gotLong)
	}

	tagged := FormatNotice(WorkerNotice{
		SessionID: 3,
		Slug:      "tagged",
		State:     "finished",
		Tag:       "[triage depth=full read 0.80 · urgency 0.90]",
	})
	wantTagged := "[triage depth=full read 0.80 · urgency 0.90] [kanban] session 3 (tagged) finished"
	if tagged != wantTagged {
		t.Fatalf("FormatNotice tag = %q, want %q", tagged, wantTagged)
	}
}

func TestNoticeQueueOrdersByAttentionScoreWithStableTies(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 20 * time.Millisecond
	q.inputQuietWindow = 20 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond

	decision := &systemonetest.Decision{Score: func(state string) float64 {
		switch {
		case strings.Contains(state, "slug: urgent"):
			return 0.9
		case strings.Contains(state, "slug: tie-a"), strings.Contains(state, "slug: tie-b"):
			return 0.5
		case strings.Contains(state, "slug: low"):
			return 0.2
		default:
			return 0
		}
	}}
	q.decision = decision

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: true,
	})
	q.Enqueue(1, WorkerNotice{SessionID: 1, Slug: "low", State: "finished"})
	q.Enqueue(1, WorkerNotice{SessionID: 2, Slug: "tie-a", State: "finished"})
	q.Enqueue(1, WorkerNotice{SessionID: 3, Slug: "urgent", State: "waiting", Summary: "allow bash?"})
	q.Enqueue(1, WorkerNotice{SessionID: 4, Slug: "tie-b", State: "finished"})
	if got := q.Pending(1); got != 4 {
		t.Fatalf("pending = %d, want 4", got)
	}

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	})
	got := receiveNotices(t, pty, 4)
	if got := len(decision.Calls()); got != 4 {
		t.Fatalf("decision calls = %d, want 4", got)
	}
	want := []string{
		"[attention 0.90] [kanban] session 3 (urgent) waiting: allow bash?",
		"[attention 0.50] [kanban] session 2 (tie-a) finished",
		"[attention 0.50] [kanban] session 4 (tie-b) finished",
		"[attention 0.20] [kanban] session 1 (low) finished",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("delivered =\n%v\nwant\n%v", got, want)
	}
}

func TestNoticeQueueMixedScoredUnscoredFailsOpenArrivalAmongUnscored(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 20 * time.Millisecond
	q.inputQuietWindow = 20 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	q.decision = askFunc(func(_ context.Context, state string, _ []systemone.Question) (systemone.Result, error) {
		if strings.Contains(state, "slug: broken-") {
			return nil, errors.New("decision endpoint down")
		}
		p := 0.3
		if strings.Contains(state, "slug: urgent") {
			p = 0.8
		}
		return systemone.Result{"attention": {Type: systemone.KindNoul, Noul: p}}, nil
	})

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: true,
	})
	q.Enqueue(1, WorkerNotice{SessionID: 1, Slug: "normal", State: "finished"})
	q.Enqueue(1, WorkerNotice{SessionID: 2, Slug: "broken-a", State: "finished"})
	q.Enqueue(1, WorkerNotice{SessionID: 3, Slug: "urgent", State: "finished"})
	q.Enqueue(1, WorkerNotice{SessionID: 4, Slug: "broken-b", State: "finished"})

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	})
	got := receiveNotices(t, pty, 4)
	want := []string{
		"[attention 0.80] [kanban] session 3 (urgent) finished",
		"[attention 0.30] [kanban] session 1 (normal) finished",
		"[kanban] session 2 (broken-a) finished",
		"[kanban] session 4 (broken-b) finished",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("delivered =\n%v\nwant\n%v", got, want)
	}
}

func TestNoticeQueueScoreTimeoutDeliversUnscoredArrivalOrder(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 20 * time.Millisecond
	q.inputQuietWindow = 20 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	q.scoreTimeout = 25 * time.Millisecond
	q.decision = askFunc(func(ctx context.Context, _ string, _ []systemone.Question) (systemone.Result, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: true,
	})
	start := time.Now()
	q.Enqueue(1, WorkerNotice{SessionID: 1, Slug: "first", State: "finished"})
	q.Enqueue(1, WorkerNotice{SessionID: 2, Slug: "second", State: "finished"})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("enqueue held notices for %v; want bounded by score timeout", elapsed)
	}

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	})
	got := receiveNotices(t, pty, 2)
	want := []string{
		"[kanban] session 1 (first) finished",
		"[kanban] session 2 (second) finished",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("delivered =\n%v\nwant\n%v", got, want)
	}
}

func TestNoticeQueueReusesTriageUrgencyAsAttentionScore(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 20 * time.Millisecond
	q.inputQuietWindow = 20 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	var mu sync.Mutex
	calls := 0
	ask := askFunc(func(_ context.Context, state string, qs []systemone.Question) (systemone.Result, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		res := make(systemone.Result, len(qs))
		for _, qu := range qs {
			ans := systemone.Answer{Type: qu.Type, Probabilities: map[string]float64{}}
			if qu.Type == systemone.KindChoice {
				ans.Choice = "full read"
				for _, opt := range qu.Options {
					ans.Probabilities[opt.Label] = 0.1
				}
				ans.Probabilities["full read"] = 0.8
				ans.Confidence = 0.8
			} else {
				p := 0.9
				if strings.Contains(state, "low") {
					p = 0.2
				}
				ans.Noul = p
				ans.Probabilities["true"] = p
				ans.Probabilities["false"] = 1 - p
			}
			res[qu.ID] = ans
		}
		return res, nil
	})
	q.decision = ask
	triageFn := func(ctx context.Context, n WorkerNotice) (WorkerNotice, float64, bool) {
		res, err := ask.Ask(ctx, n.Slug, triage.Questions())
		if err != nil {
			return n, 0, false
		}
		depth, depthProb, ok := triage.ExtractReviewDepth(res)
		if !ok {
			return n, 0, false
		}
		urgency, ok := triage.ExtractAttentionUrgency(res)
		if !ok {
			return n, 0, false
		}
		score := triage.Score{Depth: depth, DepthProb: depthProb, Urgency: urgency, Source: "kev"}
		n.Tag = score.Tag()
		return n, urgency, true
	}

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: true,
	})
	q.enqueue(ptyID(1), WorkerNotice{SessionID: 1, Slug: "low", State: "finished"}, triageFn)
	q.enqueue(ptyID(1), WorkerNotice{SessionID: 2, Slug: "high", State: "finished"}, triageFn)

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	})
	got := receiveNotices(t, pty, 2)
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 2 {
		t.Fatalf("decision calls = %d, want 2 (one per finished notice)", gotCalls)
	}
	want := []string{
		"[triage depth=full 0.80 · urgency 0.90] [kanban] session 2 (high) finished",
		"[triage depth=full 0.80 · urgency 0.20] [kanban] session 1 (low) finished",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("delivered =\n%v\nwant\n%v", got, want)
	}
}

func TestNoticeQueueFallsBackToAttentionWhenTriageUnscored(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 20 * time.Millisecond
	q.inputQuietWindow = 20 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	var mu sync.Mutex
	calls := 0
	ask := askFunc(func(_ context.Context, state string, qs []systemone.Question) (systemone.Result, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		res := make(systemone.Result, len(qs))
		for _, qu := range qs {
			ans := systemone.Answer{Type: qu.Type, Probabilities: map[string]float64{}}
			if qu.Type == systemone.KindChoice {
				ans.Choice = "full read"
				for _, opt := range qu.Options {
					ans.Probabilities[opt.Label] = 0.1
				}
				ans.Probabilities["full read"] = 0.8
				ans.Confidence = 0.8
			} else {
				p := 0.2
				if strings.Contains(state, "wait") {
					p = 0.8
				}
				ans.Noul = p
				ans.Probabilities["true"] = p
				ans.Probabilities["false"] = 1 - p
			}
			res[qu.ID] = ans
		}
		return res, nil
	})
	q.decision = ask
	triageFn := func(ctx context.Context, n WorkerNotice) (WorkerNotice, float64, bool) {
		if n.State == "waiting" {
			return n, 0, false
		}
		res, err := ask.Ask(ctx, n.Slug, triage.Questions())
		if err != nil {
			return n, 0, false
		}
		depth, depthProb, ok := triage.ExtractReviewDepth(res)
		if !ok {
			return n, 0, false
		}
		urgency, ok := triage.ExtractAttentionUrgency(res)
		if !ok {
			return n, 0, false
		}
		score := triage.Score{Depth: depth, DepthProb: depthProb, Urgency: urgency, Source: "kev"}
		n.Tag = score.Tag()
		return n, urgency, true
	}

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: true,
	})
	q.enqueue(ptyID(1), WorkerNotice{SessionID: 1, Slug: "wait", State: "waiting"}, triageFn)
	q.enqueue(ptyID(1), WorkerNotice{SessionID: 2, Slug: "done", State: "finished"}, triageFn)

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	})
	got := receiveNotices(t, pty, 2)
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 2 {
		t.Fatalf("decision calls = %d, want 2 (one per notice)", gotCalls)
	}
	want := []string{
		"[attention 0.80] [kanban] session 1 (wait) waiting",
		"[triage depth=full 0.80 · urgency 0.20] [kanban] session 2 (done) finished",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("delivered =\n%v\nwant\n%v", got, want)
	}
}

func TestNoticeQueueRescoresChangedPendingState(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 20 * time.Millisecond
	q.inputQuietWindow = 20 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	started := make(chan struct{})
	canceled := make(chan struct{})
	states := make(chan string, 1)
	q.decision = askFunc(func(ctx context.Context, state string, _ []systemone.Question) (systemone.Result, error) {
		if strings.Contains(state, ": v1") {
			close(started)
			<-ctx.Done()
			close(canceled)
			return attentionResult(0.1), nil
		}
		states <- state
		return attentionResult(0.75), nil
	})
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: true,
	})
	q.Enqueue(1, WorkerNotice{
		SessionID:     5,
		Slug:          "choose-schema",
		Title:         "Choose the schema",
		State:         "waiting",
		Summary:       "v1",
		Harness:       "opencode",
		WaitingOnUser: true,
	})
	awaitNoticeSignal(t, started)
	q.Enqueue(1, WorkerNotice{
		SessionID: 5,
		Slug:      "choose-schema",
		Title:     "Choose the schema",
		State:     "waiting",
		Summary:   "v2",
		Harness:   "opencode",
	})
	awaitNoticeSignal(t, canceled)
	var state string
	select {
	case state = <-states:
	case <-time.After(time.Second):
		t.Fatal("replacement not scored")
	}
	for _, want := range []string{
		"notice-kind: waiting",
		"slug: choose-schema",
		"title: Choose the schema",
		"worker-harness: opencode",
		"waiting-on-user: yes",
		"existing-tag: none",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("decision state missing %q:\n%s", want, state)
		}
	}
	if got := q.Pending(1); got != 1 {
		t.Fatalf("pending = %d, want 1", got)
	}

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	})
	got := receiveNotices(t, pty, 1)
	want := "[attention 0.75] [kanban] session 5 (choose-schema) waiting: v2"
	if got[0] != want {
		t.Fatalf("delivered = %q, want %q", got[0], want)
	}
}

func TestWaitingNoticeFixtureAllowlistAndRedaction(t *testing.T) {
	var sent struct {
		State string `json:"state"`
	}
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{"model":"kev","answers":{"attention":{"type":"noul","noul":0.8}}}`))
	}))
	defer srv.Close()

	n := WorkerNotice{
		SessionID:     17,
		Slug:          "synthetic-wait",
		Title:         "Synthetic waiting\nTitle",
		State:         "waiting",
		Summary:       "approve with token=sk-live-waiting12345",
		Harness:       "opencode",
		WaitingOnUser: true,
		Staff:         "staff-must-stay-private",
		Tag:           "[triage depth=full 0.9 · urgency 0.3]",
	}
	line := FormatNotice(n)
	state := renderNoticeState(n, line)
	client := systemone.NewKev(srv.URL)
	res, err := client.Ask(context.Background(), state, attentionQuestions())
	if err != nil {
		t.Fatal(err)
	}
	if p := res["attention"].Noul; p != 0.8 {
		t.Fatalf("attention score = %v; want 0.8", p)
	}
	wire := sent.State
	for _, want := range []string{
		"notice-kind: waiting",
		"slug: synthetic-wait",
		"title: Synthetic waiting Title",
		"worker-harness: opencode",
		"waiting-on-user: yes",
		"existing-tag: [triage depth=full 0.9 · urgency 0.3]",
		"notice-line: [triage depth=full 0.9 · urgency 0.3] [kanban] session 17 (synthetic-wait) waiting: approve with token=[REDACTED]",
	} {
		if !strings.Contains(wire, want) {
			t.Errorf("wire state missing %q:\n%s", want, wire)
		}
	}
	for _, secret := range []string{"sk-live-waiting12345", "staff-must-stay-private"} {
		if strings.Contains(wire, secret) {
			t.Errorf("wire state leaked %q:\n%s", secret, wire)
		}
	}
	lines := strings.Split(strings.TrimSpace(wire), "\n")
	allowed := map[string]bool{
		"Pending worker notice queued for the board's director.": true,
		"notice-kind":     true,
		"slug":            true,
		"title":           true,
		"worker-harness":  true,
		"waiting-on-user": true,
		"existing-tag":    true,
		"notice-line":     true,
	}
	if len(lines) != len(allowed) {
		t.Fatalf("wire state has %d lines, want exactly %d allowed fields:\n%s", len(lines), len(allowed), wire)
	}
	for _, line := range lines {
		key, _, ok := strings.Cut(line, ":")
		if !ok {
			key = line
		}
		if !allowed[key] {
			t.Errorf("unexpected field %q in wire state:\n%s", key, wire)
		}
	}
}

func TestNotifyWorkerEnrichesAttentionStateFromStoreAndBoard(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()
	ctx := context.Background()

	repo := t.TempDir()
	if _, err := board.Init(repo, board.Board{
		Version:  board.Version,
		Name:     "Enrich",
		Columns:  []string{"Ready", "Doing", "Done"},
		Director: &board.Director{Mode: board.ModeOperator},
	}); err != nil {
		t.Fatalf("board.Init: %v", err)
	}
	fs, err := board.Open(repo)
	if err != nil {
		t.Fatalf("board.Open: %v", err)
	}
	ft, err := fs.Create(board.Ticket{
		Title:     "Choose the schema",
		Column:    "Ready",
		NeedsUser: &board.Question{Question: "Allow bash?", Asked: time.Now()},
	}, "director")
	if err != nil {
		t.Fatalf("create file ticket: %v", err)
	}
	b := &db.Board{Name: "Enrich", Slug: "enrich", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v", err)
	}
	tk := &db.Ticket{
		BoardID:  b.ID,
		ColumnID: cols[0].ID,
		Title:    ft.Title,
		Slug:     ft.Slug,
		Position: 1,
	}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusIdle}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}
	if err := store.UpdateSessionHarness(ctx, sess.ID, "opencode"); err != nil {
		t.Fatalf("UpdateSessionHarness: %v", err)
	}

	pty := newFakePTY()
	pty.set(b.ID, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	})
	decision := &systemonetest.Decision{WakeProbability: 0.7}
	d := New(Config{Store: store, AgentIO: pty, Decision: decision, StateDir: t.TempDir()})
	d.notices.quietWindow = 10 * time.Millisecond
	d.notices.inputQuietWindow = 10 * time.Millisecond
	d.notices.pollInterval = 5 * time.Millisecond

	if !d.NotifyWorker(ctx, b.ID, WorkerNotice{
		SessionID: sess.ID,
		Slug:      ft.Slug,
		State:     "finished",
		Summary:   "done",
	}) {
		t.Fatal("expected notice to be queued")
	}
	select {
	case got := <-pty.ch:
		want := "[attention 0.70] [kanban] session 1 (" + ft.Slug + ") finished: done"
		if got != want {
			t.Fatalf("delivered = %q, want %q", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for enriched notice")
	}
	calls := decision.Calls()
	if len(calls) != 1 {
		t.Fatalf("decision calls = %d, want 1", len(calls))
	}
	for _, want := range []string{
		"title: Choose the schema",
		"worker-harness: opencode",
		"waiting-on-user: yes",
	} {
		if !strings.Contains(calls[0].State, want) {
			t.Errorf("decision state missing %q:\n%s", want, calls[0].State)
		}
	}
}

func receiveNotices(t *testing.T, pty *fakePTY, n int) []string {
	t.Helper()
	var got []string
	for range n {
		select {
		case msg := <-pty.ch:
			got = append(got, msg)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %d notices; got %v", n, got)
		}
	}
	return got
}

func TestNoticeQueueWaitsForIdlePromptAndNeverInterruptsTyping(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 30 * time.Millisecond
	q.inputQuietWindow = 30 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond

	now := time.Now()
	// Director is running, has output, but user is mid-typing.
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: now.Add(-time.Second),
		LastInput:  now.Add(-time.Second),
		UserTyping: true,
	})

	q.Enqueue(1, WorkerNotice{SessionID: 17, Slug: "fix-bug", State: "finished", Summary: "done"})

	select {
	case got := <-pty.ch:
		t.Fatalf("delivered notice while user was mid-typing: %q", got)
	case <-time.After(60 * time.Millisecond):
	}
	if q.Pending(1) != 1 {
		t.Fatalf("pending = %d, want 1", q.Pending(1))
	}

	// User submits their message and the director starts streaming output.
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now(),
		LastInput:  time.Now(),
		UserTyping: false,
	})
	// Keep refreshing output briefly so it stays busy.
	time.Sleep(15 * time.Millisecond)
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now(),
		LastInput:  time.Now().Add(-time.Second),
		UserTyping: false,
	})
	select {
	case got := <-pty.ch:
		t.Fatalf("delivered notice while director output was still active: %q", got)
	case <-time.After(15 * time.Millisecond):
	}

	// Now let output settle past quietWindow: notice should be typed.
	select {
	case got := <-pty.ch:
		want := "[kanban] session 17 (fix-bug) finished: done"
		if got != want {
			t.Fatalf("delivered = %q, want %q", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for notice after director settled")
	}
}

func TestNoticeQueueDeduplicatesAndOrdersFIFO(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 25 * time.Millisecond
	q.inputQuietWindow = 25 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond

	// Hold notices while user is typing.
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: true,
	})
	q.Enqueue(1, WorkerNotice{SessionID: 10, Slug: "first", State: "finished", Summary: "v1"})
	q.Enqueue(1, WorkerNotice{SessionID: 10, Slug: "first", State: "finished", Summary: "v2"})
	q.Enqueue(1, WorkerNotice{SessionID: 11, Slug: "second", State: "waiting", Summary: "allow bash?"})

	if got := q.Pending(1); got != 2 {
		t.Fatalf("pending = %d, want 2 (duplicate coalesced)", got)
	}

	// Release: both notices should arrive in FIFO order.
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: false,
	})
	var got []string
	for range 2 {
		select {
		case msg := <-pty.ch:
			got = append(got, msg)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for notices; got %v", got)
		}
	}
	want := []string{
		"[kanban] session 10 (first) finished: v2",
		"[kanban] session 11 (second) waiting: allow bash?",
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivered = %v, want %v", got, want)
	}
}

func TestNotifyWorkerRespectsBoardConfigAndOperatorDefault(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	makeBoard := func(name string, dirCfg *board.Director) *db.Board {
		root := t.TempDir()
		_, err := board.Init(root, board.Board{
			Version:  board.Version,
			Name:     name,
			Columns:  []string{"Ready", "Doing", "Done"},
			Director: dirCfg,
		})
		if err != nil {
			t.Fatalf("board.Init: %v", err)
		}
		b := &db.Board{
			Name:       name,
			Slug:       strings.ToLower(name),
			RepoPath:   root,
			BaseBranch: "main",
		}
		if err := store.CreateBoard(context.Background(), b); err != nil {
			t.Fatalf("CreateBoard: %v", err)
		}
		return b
	}

	boolPtr := func(v bool) *bool { return &v }

	interactiveDefault := makeBoard("Interactive", nil)
	interactiveOn := makeBoard("InteractiveOn", &board.Director{Mode: board.ModeInteractive, Notify: boolPtr(true)})
	operatorDefault := makeBoard("Operator", &board.Director{Mode: board.ModeOperator})
	operatorOff := makeBoard("OperatorOff", &board.Director{Mode: board.ModeOperator, Notify: boolPtr(false)})

	pty := newFakePTY()
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	d.notices.quietWindow = 10 * time.Millisecond
	d.notices.inputQuietWindow = 10 * time.Millisecond
	d.notices.pollInterval = 5 * time.Millisecond

	settled := session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	}
	for _, b := range []*db.Board{interactiveDefault, interactiveOn, operatorDefault, operatorOff} {
		pty.set(b.ID, settled)
	}

	notice := WorkerNotice{SessionID: 42, Slug: "task", State: "finished", Summary: "ok"}
	if d.NotifyWorker(context.Background(), interactiveDefault.ID, notice) {
		t.Error("interactive mode with notify unset should not notify")
	}
	if !d.NotifyWorker(context.Background(), interactiveOn.ID, notice) {
		t.Error("interactive mode with notify=true should notify")
	}
	if !d.NotifyWorker(context.Background(), operatorDefault.ID, notice) {
		t.Error("operator mode with notify unset should notify by default")
	}
	if d.NotifyWorker(context.Background(), operatorOff.ID, notice) {
		t.Error("operator mode with notify=false should not notify")
	}

	// Both enabled boards receive their finish and idle-capacity notices.
	for range 4 {
		select {
		case <-pty.ch:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for queued director notices")
		}
	}
	if got := len(pty.received(interactiveOn.ID)); got != 2 {
		t.Errorf("interactiveOn received %d notices, want 2", got)
	}
	if got := len(pty.received(operatorDefault.ID)); got != 2 {
		t.Errorf("operatorDefault received %d notices, want 2", got)
	}
}

func TestNotifyWorkerRoutesSubprojectToRepoRootDirector(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	repo := t.TempDir()
	if _, err := board.Init(repo, board.Board{
		Version:  board.Version,
		Name:     "Root",
		Columns:  []string{"Ready", "Done"},
		Director: &board.Director{Mode: board.ModeOperator},
	}); err != nil {
		t.Fatalf("init root board: %v", err)
	}
	subDir := filepath.Join(repo, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if _, err := board.Init(subDir, board.Board{
		Version: board.Version,
		Name:    "Sub",
		Columns: []string{"Ready", "Done"},
	}); err != nil {
		t.Fatalf("init sub board: %v", err)
	}

	rootBoard := &db.Board{Name: "Root", Slug: "root", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), rootBoard); err != nil {
		t.Fatalf("create root board: %v", err)
	}
	subBoard := &db.Board{Name: "Sub", Slug: "sub", RepoPath: repo, BaseBranch: "main", ProjectDir: "sub"}
	if err := store.CreateBoard(context.Background(), subBoard); err != nil {
		t.Fatalf("create sub board: %v", err)
	}

	pty := newFakePTY()
	pty.set(rootBoard.ID, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	})
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	d.notices.quietWindow = 10 * time.Millisecond
	d.notices.inputQuietWindow = 10 * time.Millisecond
	d.notices.pollInterval = 5 * time.Millisecond

	if !d.NotifyWorker(context.Background(), subBoard.ID, WorkerNotice{SessionID: 7, Slug: "sub-task", State: "finished"}) {
		t.Fatal("expected subproject worker notice to route to repo-root operator director")
	}
	select {
	case got := <-pty.ch:
		if got != "[kanban] session 7 (sub-task) finished" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for routed notice")
	}
}

func attentionResult(p float64) systemone.Result {
	return systemone.Result{"attention": {Type: systemone.KindNoul, Noul: p}}
}

func awaitNoticeSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for notice scorer")
	}
}

func TestNoticeQueueDelayedWaitingAcrossBoardsAndDirectorStop(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	root := t.TempDir()
	if _, err := board.Init(root, board.Board{Version: board.Version, Name: "Stop", Columns: []string{"Ready"}, Director: &board.Director{Mode: board.ModeOperator}}); err != nil {
		t.Fatal(err)
	}
	b := &db.Board{Name: "Stop", Slug: "stop", RepoPath: root, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	pty := newFakePTY()
	ready := session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Minute)}
	pty.set(b.ID, ready)
	pty.set(b.ID+1, ready)
	started, canceled, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	scorer := askFunc(func(ctx context.Context, state string, _ []systemone.Question) (systemone.Result, error) {
		if strings.Contains(state, "old turn") {
			close(started)
			<-ctx.Done()
			close(canceled)
			return attentionResult(1), nil
		}
		return attentionResult(0.2), nil
	})
	d := New(Config{Store: store, Sessions: session.NewManager(store, nil), AgentIO: pty, Decision: scorer, StateDir: t.TempDir()})
	q := d.notices
	defer q.Clear(b.ID)
	go func() {
		d.NotifyWorker(t.Context(), b.ID, WorkerNotice{SessionID: 7, State: "waiting", Summary: "old turn"})
		close(returned)
	}()
	awaitNoticeSignal(t, started)
	awaitNoticeSignal(t, returned)
	if q.Pending(b.ID) != 1 {
		t.Fatal("waiting notice missing during scoring")
	}
	q.Enqueue(b.ID+1, WorkerNotice{SessionID: 8, State: "waiting"})
	if got := receiveNotices(t, pty, 1)[0]; !strings.Contains(got, "session 8") {
		t.Fatal(got)
	}
	if _, err := d.Stop(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	awaitNoticeSignal(t, canceled)
	if q.Pending(b.ID) != 0 {
		t.Fatal("stop left pending notices")
	}
	q.Enqueue(b.ID, WorkerNotice{SessionID: 7, State: "waiting", Summary: "new turn"})
	if got := receiveNotices(t, pty, 1)[0]; got != "[attention 0.20] [kanban] session 7 waiting: new turn" {
		t.Fatal(got)
	}
}

func TestNoticeQueueRepeatFinishRecoversAfterTimeout(t *testing.T) {
	pty := newFakePTY()
	pty.set(1, session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Minute)})
	q := newNoticeQueue(pty)
	q.quietWindow = 0
	q.scoreTimeout = 80 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	q.decision = askFunc(func(_ context.Context, state string, _ []systemone.Question) (systemone.Result, error) {
		switch {
		case strings.Contains(state, "slow"):
			<-release // Ignore cancellation to exercise the queue's own deadline.
		case strings.Contains(state, "routine"):
			return attentionResult(0.1), nil
		}
		return attentionResult(0.95), nil
	})
	for _, tc := range []struct{ summary, prefix string }{{"routine", "[attention 0.10] "}, {"slow", ""}, {"blocked", "[attention 0.95] "}} {
		n := WorkerNotice{SessionID: 7, State: "finished", Summary: tc.summary}
		q.Enqueue(1, n)
		if got := receiveNotices(t, pty, 1)[0]; got != tc.prefix+FormatNotice(n) {
			t.Fatalf("%s: %s", tc.summary, got)
		}
	}
}

func TestNoticeQueueSaturationPreservesFallbackOrder(t *testing.T) {
	pty := newFakePTY()
	pty.set(1, session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Minute)})
	q := newNoticeQueue(pty)
	q.quietWindow = 0
	q.slots = make(chan struct{}, 1)
	started, release := make(chan struct{}), make(chan struct{})
	q.decision = askFunc(func(ctx context.Context, state string, _ []systemone.Question) (systemone.Result, error) {
		if !strings.Contains(state, "session 1 ") {
			t.Errorf("unexpected scoring under saturation: %s", state)
			return attentionResult(1), nil
		}
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, errors.New("unavailable")
	})
	defer q.Clear(1)
	q.Enqueue(1, WorkerNotice{SessionID: 1, State: "finished"})
	awaitNoticeSignal(t, started)
	q.Enqueue(1, WorkerNotice{SessionID: 2, State: "waiting"})
	q.Enqueue(1, WorkerNotice{SessionID: 3, State: "finished"})
	close(release)
	got := receiveNotices(t, pty, 3)
	want := []string{"[kanban] session 1 finished", "[kanban] session 2 waiting", "[kanban] session 3 finished"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("delivery order = %v", got)
	}
}

func TestNoticeQueueUnreadyStaffDoesNotDelayDirector(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 20 * time.Millisecond
	q.inputQuietWindow = 20 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond

	const boardID int64 = 1
	staffPTY := staffPTYID(boardID, 0)
	settled := session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	}
	pty.mu.Lock()
	pty.acts[ptyID(boardID)] = settled
	unready := settled
	unready.UserTyping = true
	pty.acts[staffPTY] = unready
	pty.mu.Unlock()

	// The unready staff notice arrives first; it must not hold up the director.
	q.enqueue(staffPTY, WorkerNotice{SessionID: 2, Slug: "staff-task", State: "finished"}, nil)
	q.Enqueue(boardID, WorkerNotice{SessionID: 1, Slug: "director-task", State: "finished"})

	if got := receiveNotices(t, pty, 1)[0]; got != "[kanban] session 1 (director-task) finished" {
		t.Fatalf("delivered = %q, want director notice", got)
	}
	if got := q.pendingTarget(staffPTY); got != 1 {
		t.Fatalf("staff pending = %d, want 1", got)
	}

	pty.mu.Lock()
	pty.acts[staffPTY] = settled
	pty.mu.Unlock()
	if got := receiveNotices(t, pty, 1)[0]; got != "[kanban] session 2 (staff-task) finished" {
		t.Fatalf("delivered = %q, want staff notice", got)
	}
	if got := q.pendingTarget(staffPTY); got != 0 {
		t.Fatalf("staff pending = %d, want 0", got)
	}
}

func TestStopDirectorKeepsStaffNotices(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".board"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".board", "scout.md"), []byte("# Scout\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(root, board.Board{
		Version:  board.Version,
		Name:     "StaffStop",
		Columns:  []string{"Ready", "Done"},
		Director: &board.Director{Mode: board.ModeOperator, Staff: []board.StaffAgent{{Name: "scout", Harness: "claude", BriefFile: ".board/scout.md"}}},
	}); err != nil {
		t.Fatalf("board.Init: %v", err)
	}
	b := &db.Board{Name: "StaffStop", Slug: "staff-stop", RepoPath: root, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}

	pty := newFakePTY()
	staffPTY := staffPTYID(b.ID, 7)
	unready := session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: true,
	}
	pty.mu.Lock()
	pty.acts[ptyID(b.ID)] = unready
	pty.acts[staffPTY] = unready
	pty.mu.Unlock()
	d := New(Config{Store: store, Sessions: session.NewManager(store, nil), AgentIO: pty, StateDir: t.TempDir()})
	d.staff[staffKey{b.ID, "scout"}] = staffRun{pty: staffPTY}
	d.notices.quietWindow = 10 * time.Millisecond
	d.notices.inputQuietWindow = 10 * time.Millisecond
	d.notices.pollInterval = 5 * time.Millisecond

	ctx := context.Background()
	if !d.NotifyWorker(ctx, b.ID, WorkerNotice{SessionID: 1, Slug: "director-task", State: "finished"}) {
		t.Fatal("director notice was not queued")
	}
	if !d.NotifyWorker(ctx, b.ID, WorkerNotice{SessionID: 2, Slug: "staff-task", State: "finished", Staff: "scout"}) {
		t.Fatal("staff notice was not queued")
	}
	if got := d.notices.Pending(b.ID); got != 2 {
		t.Fatalf("director pending = %d, want finish and capacity notices", got)
	}
	if got := d.notices.pendingTarget(staffPTY); got != 1 {
		t.Fatalf("staff pending = %d, want 1", got)
	}

	if _, err := d.Stop(ctx, b.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := d.notices.Pending(b.ID); got != 0 {
		t.Fatalf("director pending after stop = %d, want 0", got)
	}
	if got := d.notices.pendingTarget(staffPTY); got != 1 {
		t.Fatalf("staff pending after stop = %d, want 1", got)
	}

	pty.mu.Lock()
	pty.acts[staffPTY] = session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	}
	pty.mu.Unlock()
	if got := receiveNotices(t, pty, 1)[0]; got != "[kanban] session 2 (staff-task) finished" {
		t.Fatalf("delivered = %q, want staff notice", got)
	}
}

func TestNoticeQueueSlowCallDoesNotBlockAnswersOrOtherNotices(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 5 * time.Millisecond
	q.inputQuietWindow = 5 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	q.scoreTimeout = 2 * time.Second

	releaseSlow := make(chan struct{})
	slowStarted := make(chan struct{}, 1)
	q.decision = askFunc(func(ctx context.Context, state string, _ []systemone.Question) (systemone.Result, error) {
		if strings.Contains(state, "slug: slow-finish") {
			select {
			case slowStarted <- struct{}{}:
			default:
			}
			select {
			case <-releaseSlow:
				return systemone.Result{"attention": {Type: systemone.KindNoul, Noul: 0.4}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return systemone.Result{"attention": {Type: systemone.KindNoul, Noul: 0.9}}, nil
	})
	pty.set(1, session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Second)})

	// Enqueue a slow finished notice; it holds its own scoring goroutine.
	q.Enqueue(1, WorkerNotice{SessionID: 1, Slug: "slow-finish", State: "finished"})
	<-slowStarted

	// While slow-finish waits on Kev, a user answer and a permission notice must
	// both be delivered immediately without waiting for slow-finish.
	start := time.Now()
	q.enqueueUrgentLine(ptyID(1), "answer:user-q", FormatAnswerNotice("user-q", "yes", "proceed?"))
	q.Enqueue(1, WorkerNotice{SessionID: 2, Slug: "perm-worker", State: "waiting", WaitingOnUser: true, Summary: "Waiting for permission: allow bash?"})

	gotTwo := receiveNotices(t, pty, 2)
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("answer/permission waited %v behind slow call; want immediate delivery", elapsed)
	}
	joined := strings.Join(gotTwo, "\n")
	if !strings.Contains(joined, "user-q") || !strings.Contains(joined, "perm-worker") {
		t.Fatalf("expected user answer and permission prompt first, got:\n%s", joined)
	}

	// Releasing the slow stub delivers slow-finish at once with its score.
	close(releaseSlow)
	gotThird := receiveNotices(t, pty, 1)
	if !strings.Contains(gotThird[0], "[attention 0.40]") || !strings.Contains(gotThird[0], "slow-finish") {
		t.Fatalf("slow notice after release = %q", gotThird[0])
	}
}

func TestNoticeQueueErrorReleasesImmediately(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 5 * time.Millisecond
	q.inputQuietWindow = 5 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	q.scoreTimeout = 30 * time.Second
	q.decision = askFunc(func(context.Context, string, []systemone.Question) (systemone.Result, error) {
		return nil, errors.New("connection refused")
	})
	pty.set(1, session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Second)})

	start := time.Now()
	q.Enqueue(1, WorkerNotice{SessionID: 5, Slug: "err-fast", State: "finished"})
	got := receiveNotices(t, pty, 1)
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("error took %v to release notice; want immediate release", elapsed)
	}
	if got[0] != "[kanban] session 5 (err-fast) finished" {
		t.Fatalf("notice = %q", got[0])
	}
}
