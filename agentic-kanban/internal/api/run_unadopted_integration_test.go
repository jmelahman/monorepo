package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/secrets"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/testenv"
)

// A ticket whose board has not been scanned yet is still found by running it:
// the sync lookup adopts the board on demand instead of returning 404 until
// the rescan ticker fires.
func TestRunTicketAdoptsUnadoptedBoardFiles(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	key, err := secrets.NewRandomKey()
	if err != nil {
		t.Fatal(err)
	}
	box, err := secrets.NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	store.SetEnvCipher(box)

	repo := filepath.Join(t.TempDir(), "repo")
	kanbantest.MustGit(t, "", "init", "-q", "-b", "main", repo)
	kanbantest.MustGit(t, repo, "config", "user.email", "test@example.com")
	kanbantest.MustGit(t, repo, "config", "user.name", "Test")
	kanbantest.MustGit(t, repo, "commit", "--allow-empty", "-q", "-m", "init")

	dataDir := t.TempDir()
	hookRunner := hooks.NewRunner(store)
	mgr := session.NewManager(store, hookRunner)
	mgr.SetDirect(true)
	bus := api.NewEventBus()
	syncer := filesync.New(store, bus, filesync.Options{Rescan: time.Hour, Settle: 20 * time.Millisecond})
	runCtx, cancelRun := context.WithCancel(context.Background())

	// Create the sentinel before Run starts so its initial scan is guaranteed
	// to see it; its mirrored board.json then proves that scan has completed.
	sentinelRoot := t.TempDir()
	sentinel := &db.Board{Name: "Sentinel", Slug: "sentinel", RepoPath: sentinelRoot, BaseBranch: "main"}
	if err := store.CreateBoard(runCtx, sentinel); err != nil {
		t.Fatal(err)
	}
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		if err := syncer.Run(runCtx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { cancelRun(); <-runDone })

	deadline := time.Now().Add(45 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(sentinelRoot, ".board", "board.json")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the syncer's initial scan")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// This board is created after the scan, and its files are written without
	// any watcher yet. The 1h rescan will not reach it during the test.
	late := &db.Board{
		Name: "Late", Slug: "late", RepoPath: repo, BaseBranch: "main",
		WorktreeRoot: filepath.Join(dataDir, "worktrees", "late"),
	}
	if err := store.CreateBoard(runCtx, late); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(repo, board.Board{Name: "Late", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: "From file", Column: "Backlog"}, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetTicketBySlug(runCtx, late.ID, "from-file"); err == nil {
		t.Fatal("ticket was already in the database before run")
	}

	dir := director.New(director.Config{Store: store, Sessions: mgr, StateDir: t.TempDir()})
	handler := api.NewMux(api.Deps{
		Context:     runCtx,
		Store:       store,
		Sessions:    mgr,
		Hooks:       hookRunner,
		Config:      &config.Config{DataDir: dataDir},
		Bus:         bus,
		Director:    dir,
		Syncer:      syncer,
		Sync:        syncer.Sync,
		Kick:        syncer.Kick,
		Reboard:     syncer.Reboard,
		ForgetBoard: syncer.ForgetBoard,
	})
	srv := testenv.NewServer(t, handler)
	t.Cleanup(srv.Close)
	kanbantest.RecordAgentArgv(t, "claude")

	body := `{"ticket":"from-file","prompt":"go","harness":"claude"}`
	resp, err := http.Post(srv.URL+fmt.Sprintf("/api/boards/%d/run", late.ID), "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		t.Fatalf("run from-file = %d %v, want 200", resp.StatusCode, out)
	}
	tk, err := store.GetTicketBySlug(runCtx, late.ID, "from-file")
	if err != nil {
		t.Fatalf("ticket was not imported from the board files: %v", err)
	}
	sess, err := store.GetSessionByTicket(runCtx, tk.ID)
	if err != nil {
		t.Fatalf("session for from-file: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = mgr.Stop(stopCtx, sess.ID)
	})
}
