package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/testenv"
)

// agyPromptTUI replays a real agy screen that ends on its "Run this
// command?" dialog ($1) and then sits at it, as an agy worker does when it
// stops to ask before running a command.
const agyPromptTUI = `cat "$1"; sleep 30`

// An agy worker stuck at a permission prompt fires no hook, yet it must
// show as awaiting_perm and put session.waiting in the board's activity
// feed, which is what `kanban wait` wakes the director on.
func TestAgyPermissionPromptWakesWaiters(t *testing.T) {
	for _, tc := range []struct {
		name      string
		p         float64
		fail      bool
		annotated bool
	}{
		{name: "classified", p: 0.8, annotated: true},
		{name: "below threshold", p: 0.75},
		{name: "endpoint unavailable", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testAgyPermissionNotice(t, tc.p, tc.fail, tc.annotated)
		})
	}
}

func testAgyPermissionNotice(t *testing.T, p float64, fail, annotated bool) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ctx := t.Context()
	if _, err := board.Init(dir, board.Board{Name: "Ops", Columns: []string{"Backlog", "Doing", "Review", "Done"}, Director: &board.Director{Notify: new(true)}}); err != nil {
		t.Fatal(err)
	}

	b := &db.Board{Name: "Ops", Slug: "ops", RepoPath: dir, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v", err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Ask first", Body: "List the fixture files.", Slug: "ask-first", Position: 1}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusWorking}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)
	kev := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			State     string                     `json:"state"`
			Questions map[string]json.RawMessage `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if len(req.Questions) != 1 || req.Questions["permission_class"] == nil ||
			!strings.Contains(req.State, "Requesting permission for:") || !strings.Contains(req.State, "List the fixture files") {
			t.Errorf("unexpected model request: %+v", req)
		}
		if fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"answers":{"permission_class":{"type":"choice","choice":"in-scope read-only","confidence":0.5,
			"probabilities":{"in-scope read-only":%.2f,"mutating":0,"network":0,"needs-user":%.2f}}}}`, p, 1-p)
	}))
	t.Cleanup(kev.Close)
	rec := &kanbantest.NoticeRecorder{}
	d := director.New(director.Config{Store: store, Sessions: m, AgentIO: rec, Decision: systemone.NewKev(kev.URL), PermissionThreshold: new(0.8), StateDir: t.TempDir()})
	srv := testenv.NewServer(t, api.NewMux(api.Deps{
		Store:    store,
		Director: d,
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
	waitFor(t, 8*time.Second, "director permission notice", func() bool { return len(rec.Notices()) == 1 })
	delivered := rec.Notices()[0]
	if !strings.Contains(delivered, "Waiting for permission: a prompt is on its screen") {
		t.Errorf("unexpected director notice %q", delivered)
	}
	if got := strings.Contains(delivered, "[permission advisory: in-scope read-only 0.80; verify live prompt]"); got != annotated {
		t.Errorf("annotation = %v, want %v; director output %q", got, annotated, delivered)
	}
	rows := decisionCalls(t, store, systemone.SitePermission)
	if len(rows) != 1 || (rows[0].Error != "") != fail || len(decisionCalls(t, store, systemone.SiteNoticeAttention)) != 0 {
		t.Errorf("expected one classification and no separate attention call; classifications = %+v", rows)
	}
	got, err := store.GetSession(ctx, sess.ID)
	if err != nil || got.Status != db.SessionStatusAwaitingPerm {
		t.Fatalf("classification must leave worker waiting: %+v, %v", got, err)
	}
}
