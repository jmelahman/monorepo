package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/hooks"
)

// A ticket created right after its board used to be deleted by the board's
// first sync: the next rescan adopted the board with the ticket already in the
// database, so its absence from the files read as a deletion.
func TestNewBoardKeepsTicketsCreatedBeforeItsFirstSync(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	// A repo board that exists at startup: its files appearing shows that
	// the syncer is running.
	first := &db.Board{Name: "First", Slug: "first", RepoPath: t.TempDir(), BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), first); err != nil {
		t.Fatal(err)
	}

	bus := api.NewEventBus()
	syncer := filesync.New(store, bus, filesync.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := syncer.Run(ctx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(first.RepoPath, ".board", "board.json")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the syncer never adopted the first board")
		}
		time.Sleep(10 * time.Millisecond)
	}

	srv := httptest.NewServer(api.NewMux(api.Deps{
		Store:       store,
		Bus:         bus,
		Hooks:       hooks.NewRunner(store),
		Config:      &config.Config{DataDir: t.TempDir()},
		ForgetBoard: syncer.ForgetBoard,
		Reboard:     syncer.Reboard,
	}))
	t.Cleanup(srv.Close)

	// The repo already has a board file, as a cloned one would.
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "--initial-branch=main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".board", "tickets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".board", "board.json"),
		[]byte(`{"version":1,"name":"second","columns":["Backlog","Done"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	post := func(path string, body, out any) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		assertStatus(t, resp, http.StatusCreated)
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	var board db.Board
	post("/api/boards", map[string]any{"name": "Second", "repo_path": repo}, &board)
	var ticket db.Ticket
	post("/api/boards/second/tickets", map[string]any{"title": "Keep me"}, &ticket)

	if err := syncer.Sync(t.Context(), board.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetTicket(t.Context(), ticket.ID); err != nil {
		t.Errorf("the ticket is gone from the database: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".board", "tickets", ticket.Slug+".json")); err != nil {
		t.Errorf("the ticket was not written to the files: %v", err)
	}
}
