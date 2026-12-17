package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// agyCanvasTUI replays a captured agy screen ($1) and sits at it.
const agyCanvasTUI = `cat "$1"; sleep 30`

// An agy Stop hook firing while the screen still shows a running background
// task must keep the worker working and emit no session.finished; once a
// settled screen reports finished, the session goes idle and notifies.
func TestAgyBackgroundTaskDoesNotFinishWorker(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ctx := t.Context()

	b := &db.Board{Name: "Ops", Slug: "ops", RepoPath: dir, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v", err)
	}
	newSession := func(slug string) *db.Session {
		tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: slug, Slug: slug, Position: 1}
		if err := store.CreateTicket(ctx, tk); err != nil {
			t.Fatalf("CreateTicket: %v", err)
		}
		sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusWorking}
		if err := store.UpsertSession(ctx, sess); err != nil {
			t.Fatalf("UpsertSession: %v", err)
		}
		return sess
	}
	bgSess := newSession("background-task")
	settledSess := newSession("settled")

	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)
	bus := api.NewEventBus()
	var (
		mu     sync.Mutex
		events []string
	)
	bus.OnEvent(func(_ int64, typ string, _ any) {
		if typ == "session.finished" || typ == "session.waiting" {
			mu.Lock()
			events = append(events, typ)
			mu.Unlock()
		}
	})
	srv := httptest.NewServer(api.NewMux(api.Deps{
		Store:    store,
		Sessions: m,
		Hooks:    hooks.NewRunner(store),
		Config:   &config.Config{DataDir: t.TempDir()},
		Bus:      bus,
	}))
	t.Cleanup(srv.Close)

	startScreen := func(sess *db.Session, screen string, want string) {
		t.Helper()
		path, err := filepath.Abs("../session/testdata/" + screen)
		if err != nil {
			t.Fatal(err)
		}
		sb := &sandbox.Sandbox{ID: fmt.Sprintf("agy-api-%d", sess.ID), Spec: sandbox.Spec{Dir: dir, Direct: true}}
		started, err := m.StartStandalone(sess.ID, sb, "agy", []string{"bash", "-c", agyCanvasTUI, "canvas", path}, dir)
		if err != nil || !started {
			t.Fatalf("StartStandalone = %v, %v; want started", started, err)
		}
		t.Cleanup(func() { m.StopAgent(ctx, sess.ID) })
		deadline := time.Now().Add(5 * time.Second)
		for {
			raw, _ := m.AgentScreen(sess.ID)
			if strings.Contains(string(raw), want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("session %d screen never showed %q: %q", sess.ID, want, raw)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	postFinished := func(sess *db.Session, summary string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"state": "finished", "summary": summary})
		resp, err := http.Post(fmt.Sprintf("%s/api/sessions/%d/activity", srv.URL, sess.ID), "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("POST activity: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("activity status = %d, want 204", resp.StatusCode)
		}
	}

	startScreen(bgSess, "agy-background-task.raw", "task(s)")
	postFinished(bgSess, "wrote screenshots")
	got, err := store.GetSession(ctx, bgSess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != db.SessionStatusWorking {
		t.Fatalf("status after finished with a background task = %q, want %q", got.Status, db.SessionStatusWorking)
	}
	mu.Lock()
	if len(events) != 0 {
		t.Fatalf("events while background task runs = %v, want none", events)
	}
	mu.Unlock()

	startScreen(settledSess, "agy-settled.raw", "shortcuts")
	postFinished(settledSess, "all done")
	got, err = store.GetSession(ctx, settledSess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != db.SessionStatusIdle {
		t.Fatalf("status after settled finished = %q, want %q", got.Status, db.SessionStatusIdle)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 || events[0] != "session.finished" {
		t.Fatalf("events after settled finished = %v, want [session.finished]", events)
	}
}
