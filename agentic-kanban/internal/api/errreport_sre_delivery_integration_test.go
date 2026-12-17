package api_test

import (
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/errreport"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/session"
)

// TestErrorIntakeDeliversToRealStaffSession drives the whole path: the HTTP
// error intake files a ticket, the reporter queues an alert, the real
// *director.Director.SendStaff types it into a running staff agent's PTY, and
// the scripted SRE agent replies by moving the ticket to Investigating over
// the API. A recurrence in Investigating produces no second prompt.
func TestErrorIntakeDeliversToRealStaffSession(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KANBAN_AGENTS_BIN", "")

	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hookRunner := hooks.NewRunner(store)
	sessionMgr := session.NewManager(store, hookRunner)
	sessionMgr.SetDirect(true)

	// Pre-create the database-only Errors board so the scripted SRE knows
	// the Investigating column id up front.
	errBoard := &db.Board{Name: "Errors", Slug: "errors", Kind: db.BoardKindErrors, BaseBranch: "main"}
	if err := store.CreateBoardRaw(ctx, errBoard); err != nil {
		t.Fatal(err)
	}
	cols := []db.Column{
		{BoardID: errBoard.ID, Name: "New", Position: 0},
		{BoardID: errBoard.ID, Name: "Investigating", Position: 1},
		{BoardID: errBoard.ID, Name: "Resolved", Position: 2},
	}
	for i := range cols {
		if err := store.CreateColumn(ctx, &cols[i]); err != nil {
			t.Fatal(err)
		}
	}
	investigatingID := cols[1].ID

	recvDir := t.TempDir()
	bin := t.TempDir()
	script := "#!/bin/sh\n" +
		"is_sre=\"\"\n" +
		"for a in \"$@\"; do\n" +
		"  case \"$a\" in *\"You are this board's sre staff agent\"*) is_sre=1 ;; esac\n" +
		"done\n" +
		"if [ -z \"$is_sre\" ]; then exec sleep 60; fi\n" +
		"printf ready > \"" + recvDir + "/ready\"\n" +
		"while IFS= read -r line; do\n" +
		"  printf '%s\\n' \"$line\" >> \"" + recvDir + "/alerts\"\n" +
		"  id=$(printf '%s' \"$line\" | sed -n 's/.*error ticket #\\([0-9][0-9]*\\).*/\\1/p')\n" +
		"  if [ -n \"$id\" ]; then\n" +
		"    curl -s -X PATCH \"$KANBAN_API_URL/api/tickets/$id/move\" " +
		"-H 'Content-Type: application/json' " +
		fmt.Sprintf("-d '{\"column_id\":%d,\"position\":0}' >/dev/null\n", investigatingID) +
		"    printf 'handled %s\\n' \"$id\" >> \"" + recvDir + "/replies\"\n" +
		"  fi\n" +
		"done\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(root, ".board"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".board", "sre.md"), []byte("# SRE\nTriage error alerts.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(root, board.Board{
		Name:    "Host",
		Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
		Director: &board.Director{Staff: []board.StaffAgent{
			{Name: "sre", Harness: "claude", BriefFile: ".board/sre.md"},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	host := &db.Board{Name: "Host", Slug: "host", RepoPath: root, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, host); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	apiBase := "http://" + ln.Addr().String()
	directors := director.New(director.Config{
		Store: store, Sessions: sessionMgr, StateDir: filepath.Join(dir, "director"), APIBase: apiBase,
	})
	reporter := errreport.New(store, errreport.Config{
		Enabled: true, BoardName: "Errors", NotifyStaff: "sre", NotifyBoard: "host", NotifyBatch: 100 * time.Millisecond,
	})
	reporter.SetStaffSender(directors)
	cfg := &config.Config{DataDir: dir}
	handler := api.NewMux(api.Deps{
		Store: store, Sessions: sessionMgr, Hooks: hookRunner, Config: cfg,
		Reporter: reporter, Director: directors,
	})
	srv := httptest.NewUnstartedServer(handler)
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	if _, err := directors.SetAgent(ctx, host.ID, "claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := directors.Start(ctx, host.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = directors.Stop(context.Background(), host.ID, false) })
	waitFor(t, 10*time.Second, "staff agent ready", func() bool {
		_, err := os.Stat(filepath.Join(recvDir, "ready"))
		return err == nil
	})

	stack := "at crash.ts:10\nat main.tsx:2"
	postClientError(t, srv, stack)
	waitFor(t, 10*time.Second, "SRE to receive alert and move ticket", func() bool {
		data, err := os.ReadFile(filepath.Join(recvDir, "replies"))
		if err != nil || !strings.Contains(string(data), "handled ") {
			return false
		}
		board, err := store.GetBoardBySlug(ctx, "errors")
		if err != nil {
			return false
		}
		tickets, err := store.ListTickets(ctx, board.ID)
		return err == nil && len(tickets) == 1 && tickets[0].ColumnID == investigatingID
	})
	alerts, err := os.ReadFile(filepath.Join(recvDir, "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(alerts), "error ticket #"); n != 1 {
		t.Fatalf("staff received %d alerts; want 1: %q", n, alerts)
	}
	if !strings.Contains(string(alerts), "first occurrence") {
		t.Fatalf("alert missing first-occurrence marker: %q", alerts)
	}

	// The SRE moved the ticket to Investigating. A recurrence is still
	// recorded on the ticket but must not send another prompt.
	postClientError(t, srv, stack)
	time.Sleep(300 * time.Millisecond)
	alerts2, err := os.ReadFile(filepath.Join(recvDir, "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(alerts2), "error ticket #"); n != 1 {
		t.Fatalf("repeat after Investigating sent another alert: %q", alerts2)
	}
	errBoard, err = store.GetBoardBySlug(ctx, "errors")
	if err != nil {
		t.Fatal(err)
	}
	tickets, err := store.ListTickets(ctx, errBoard.ID)
	if err != nil || len(tickets) != 1 {
		t.Fatalf("tickets = %d, %v; want 1", len(tickets), err)
	}
	if tickets[0].ColumnID != investigatingID {
		t.Fatalf("Investigating ticket moved to column %d; want %d", tickets[0].ColumnID, investigatingID)
	}
	if !strings.Contains(tickets[0].Title, "(×2)") {
		t.Fatalf("recurrence not recorded on ticket: %q", tickets[0].Title)
	}
}
