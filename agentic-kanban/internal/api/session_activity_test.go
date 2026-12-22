package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemonetest"
	"github.com/jmelahman/kanban/internal/testenv"
)

type fakeDirectorPTY struct {
	mu      sync.Mutex
	running bool
	sent    chan string
}

func (f *fakeDirectorPTY) AgentActivity(int64) session.AgentActivity {
	f.mu.Lock()
	defer f.mu.Unlock()
	return session.AgentActivity{
		Running:    f.running,
		HasOutput:  true,
		LastOutput: time.Now().Add(-10 * time.Second),
	}
}

func (f *fakeDirectorPTY) SendAgent(_ int64, text string) error {
	f.sent <- text
	return nil
}

func TestSessionActivityEndpointEmitsEventsAndNotifiesDirector(t *testing.T) {
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	repo := t.TempDir()
	if _, err := board.Init(repo, board.Board{
		Version:  board.Version,
		Name:     "Ops",
		Columns:  []string{"Ready", "Doing", "Done"},
		Director: &board.Director{Mode: board.ModeOperator},
	}); err != nil {
		t.Fatalf("board.Init: %v", err)
	}

	b := &db.Board{Name: "Ops", Slug: "ops", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	cols, err := store.ListColumns(context.Background(), b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v", err)
	}
	tk := &db.Ticket{
		BoardID:  b.ID,
		ColumnID: cols[0].ID,
		Title:    "Notify director",
		Slug:     "notify-director",
		Position: 1,
	}
	if err := store.CreateTicket(context.Background(), tk); err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusIdle}
	if err := store.UpsertSession(context.Background(), sess); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	bus := api.NewEventBus()
	var (
		evMu   sync.Mutex
		events []string
	)
	bus.OnEvent(func(_ int64, typ string, _ any) {
		if typ == "session.finished" || typ == "session.waiting" {
			evMu.Lock()
			events = append(events, typ)
			evMu.Unlock()
		}
	})

	fakePTY := &fakeDirectorPTY{running: true, sent: make(chan string, 8)}
	dir := director.New(director.Config{
		Store:    store,
		AgentIO:  fakePTY,
		Bus:      bus,
		StateDir: t.TempDir(),
	})

	srv := testenv.NewServer(t, api.NewMux(api.Deps{
		Store:    store,
		Hooks:    hooks.NewRunner(store),
		Config:   &config.Config{DataDir: t.TempDir()},
		Bus:      bus,
		Director: dir,
	}))
	defer srv.Close()

	postActivity := func(sessionID int64, body map[string]string) *http.Response {
		raw, _ := json.Marshal(body)
		resp, err := http.Post(fmt.Sprintf("%s/api/sessions/%d/activity", srv.URL, sessionID), "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("POST activity: %v", err)
		}
		return resp
	}

	// Reject invalid state and unknown session.
	resp := postActivity(sess.ID, map[string]string{"state": "bogus"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid state status = %d, want 400", resp.StatusCode)
	}
	resp = postActivity(99999, map[string]string{"state": "finished"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown session status = %d, want 404", resp.StatusCode)
	}

	// Start a waiter for session.finished before reporting finished from idle
	// (the agy case where status was still idle when the Stop hook fired).
	waitDone := make(chan []map[string]any, 1)
	go func() {
		r, err := http.Get(fmt.Sprintf("%s/api/boards/%d/wait?consumer=test&timeout=5s&kinds=session.finished", srv.URL, b.ID))
		if err != nil {
			return
		}
		defer r.Body.Close()
		var got []map[string]any
		_ = json.NewDecoder(r.Body).Decode(&got)
		waitDone <- got
	}()
	time.Sleep(50 * time.Millisecond)

	resp = postActivity(sess.ID, map[string]string{"state": "finished", "summary": "all tests pass"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("finished status = %d, want 204", resp.StatusCode)
	}

	select {
	case got := <-waitDone:
		if len(got) != 1 || got[0]["kind"] != "session.finished" || got[0]["slug"] != "notify-director" || got[0]["text"] != "all tests pass (no closing note)" {
			t.Fatalf("wait = %v, want one session.finished for notify-director", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wait never woke on session.finished")
	}

	select {
	case notice := <-fakePTY.sent:
		want := fmt.Sprintf("[kanban] session %d (notify-director) finished: all tests pass (no closing note)", sess.ID)
		if notice != want {
			t.Fatalf("director notice = %q, want %q", notice, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("director never received finished notice")
	}

	select {
	case notice := <-fakePTY.sent:
		if !strings.HasPrefix(notice, "[kanban] idle capacity:") || !strings.Contains(notice, "queue is empty") {
			t.Fatalf("director capacity notice = %q", notice)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("director never received idle-capacity notice")
	}

	// Report working -> waiting: should update status to awaiting_perm, emit
	// exactly one session.waiting entry in the activity feed, and notify director.
	resp = postActivity(sess.ID, map[string]string{"state": "working"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("working status = %d, want 204", resp.StatusCode)
	}
	resp = postActivity(sess.ID, map[string]string{"state": "waiting", "summary": "Approve command?"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("waiting status = %d, want 204", resp.StatusCode)
	}

	updated, err := store.GetSession(context.Background(), sess.ID)
	if err != nil || updated.Status != db.SessionStatusAwaitingPerm {
		t.Fatalf("session status = %q (%v), want awaiting_perm", updated.Status, err)
	}

	// Verify activity feed has exactly one session.waiting (not duplicated by session_updated).
	r, err := http.Get(fmt.Sprintf("%s/api/boards/%d/activity?kinds=session.waiting", srv.URL, b.ID))
	if err != nil {
		t.Fatalf("GET activity: %v", err)
	}
	var waitingEntries []map[string]any
	_ = json.NewDecoder(r.Body).Decode(&waitingEntries)
	r.Body.Close()
	if len(waitingEntries) != 1 {
		t.Fatalf("waiting activity entries = %d (%v), want 1", len(waitingEntries), waitingEntries)
	}

	select {
	case notice := <-fakePTY.sent:
		if !strings.Contains(notice, fmt.Sprintf("[kanban] session %d (notify-director) waiting: Approve command?", sess.ID)) {
			t.Fatalf("director waiting notice = %q", notice)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("director never received waiting notice")
	}

	evMu.Lock()
	gotEvents := append([]string(nil), events...)
	evMu.Unlock()
	if len(gotEvents) != 2 || gotEvents[0] != "session.finished" || gotEvents[1] != "session.waiting" {
		t.Fatalf("bus events = %v, want [session.finished session.waiting]", gotEvents)
	}
}

func TestSessionActivityAcrossBoardsWhileWaitingScoreBlocked(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	seed := func(name string) int64 {
		root := t.TempDir()
		if _, err := board.Init(root, board.Board{Version: board.Version, Name: name, Columns: []string{"Doing"}, Director: &board.Director{Mode: board.ModeOperator}}); err != nil {
			t.Fatal(err)
		}
		b := &db.Board{Name: name, Slug: name, RepoPath: root, BaseBranch: "main"}
		if err := store.CreateBoard(t.Context(), b); err != nil {
			t.Fatal(err)
		}
		cols, err := store.ListColumns(t.Context(), b.ID)
		if err != nil || len(cols) == 0 {
			t.Fatalf("columns: %v", err)
		}
		tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Slug: name, Title: name, Position: 1}
		if err := store.CreateTicket(t.Context(), tk); err != nil {
			t.Fatal(err)
		}
		s := &db.Session{TicketID: tk.ID, Status: db.SessionStatusWorking}
		if err := store.UpsertSession(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	slow, fast := seed("slow"), seed("fast")
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	decision := &systemonetest.Decision{Score: func(state string) float64 {
		if strings.Contains(state, "slug: slow") {
			close(started)
			<-release
		}
		return 0.8
	}}
	pty := &fakeDirectorPTY{running: true, sent: make(chan string, 2)}
	dir := director.New(director.Config{Store: store, AgentIO: pty, Decision: decision, StateDir: t.TempDir()})
	mux := api.NewMux(api.Deps{Store: store, Hooks: hooks.NewRunner(store), Config: &config.Config{DataDir: t.TempDir()}, Bus: api.NewEventBus(), Director: dir})
	post := func(id int64) <-chan int {
		done := make(chan int, 1)
		go func() {
			req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/sessions/%d/activity", id), strings.NewReader(`{"state":"waiting","summary":"approve?"}`))
			req.Host = "localhost"
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			done <- w.Code
		}()
		return done
	}
	first := post(slow)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("waiting scorer did not start")
	}
	for _, done := range []<-chan int{post(fast), first} {
		select {
		case code := <-done:
			if code != http.StatusNoContent {
				t.Fatalf("activity returned %d", code)
			}
		case <-time.After(time.Second):
			t.Fatal("activity blocked behind waiting scorer")
		}
	}
	select {
	case line := <-pty.sent:
		if !strings.Contains(line, "(fast) waiting") {
			t.Fatal(line)
		}
	case <-time.After(time.Second):
		t.Fatal("other board's delivery blocked")
	}
}
