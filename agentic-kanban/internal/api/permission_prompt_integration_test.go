package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// agyPromptTUI replays a real agy screen that ends on its "Run this
// command?" dialog ($1) and then sits at it, as an agy worker does when it
// stops to ask before running a command.
const agyPromptTUI = `cat "$1"; sleep 30`

// An agy worker stuck at a permission prompt fires no hook, yet it must
// show as awaiting_perm and put session.waiting in the board's activity
// feed, which is what `kanban wait` wakes the director on.
func TestAgyPermissionPromptWakesWaiters(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ctx := context.Background()

	b := &db.Board{Name: "Ops", Slug: "ops", RepoPath: dir, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v", err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Ask first", Slug: "ask-first", Position: 1}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusWorking}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)
	srv := httptest.NewServer(api.NewMux(api.Deps{
		Store:    store,
		Sessions: m,
		Hooks:    hooks.NewRunner(store),
		Config:   &config.Config{DataDir: t.TempDir()},
	}))
	t.Cleanup(srv.Close)

	screen, err := filepath.Abs("../session/testdata/agy-run-command-prompt.raw")
	if err != nil {
		t.Fatal(err)
	}
	sb := &sandbox.Sandbox{ID: "perm-api-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := m.StartStandalone(sess.ID, sb, "agy", []string{"bash", "-c", agyPromptTUI, "prompttui", screen}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { m.StopAgent(context.Background(), sess.ID) })

	deadline := time.Now().Add(10 * time.Second)
	for {
		got, err := store.GetSession(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == db.SessionStatusAwaitingPerm {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session status = %q; want %q", got.Status, db.SessionStatusAwaitingPerm)
		}
		time.Sleep(100 * time.Millisecond)
	}

	resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/activity?kinds=session.waiting", srv.URL, b.ID))
	if err != nil {
		t.Fatalf("GET activity: %v", err)
	}
	defer resp.Body.Close()
	var entries []struct {
		Kind      string `json:"kind"`
		SessionID int64  `json:"session_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		t.Fatalf("decode activity: %v", err)
	}
	if len(entries) != 1 || entries[0].Kind != "session.waiting" || entries[0].SessionID != sess.ID {
		t.Fatalf("activity = %+v; want one session.waiting for session %d", entries, sess.ID)
	}
}
