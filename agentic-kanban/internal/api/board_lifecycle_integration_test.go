package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/testenv"
)

func TestBoardUpdateAndDeleteNotifyFilesync(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hookRunner := hooks.NewRunner(store)

	var (
		mu            sync.Mutex
		rebased       []*db.Board
		forgot        []int64
		forgotMissing bool
	)
	mux := api.NewMux(api.Deps{
		Store:  store,
		Hooks:  hookRunner,
		Config: &config.Config{DataDir: t.TempDir()},
		Reboard: func(_ context.Context, b *db.Board) error {
			mu.Lock()
			defer mu.Unlock()
			copied := *b
			rebased = append(rebased, &copied)
			return nil
		},
		ForgetBoard: func(ctx context.Context, id int64) error {
			_, err := store.GetBoard(ctx, id)
			mu.Lock()
			defer mu.Unlock()
			forgot = append(forgot, id)
			if err != nil {
				forgotMissing = true
			}
			return nil
		},
	})
	srv := testenv.NewServer(t, mux)
	t.Cleanup(srv.Close)

	b := &db.Board{Name: "Move", Slug: "move", RepoPath: t.TempDir(), BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	send := func(method, path string, body any) *http.Response {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	path := fmt.Sprintf("/api/boards/%d", b.ID)

	newRoot := t.TempDir()
	resp := send(http.MethodPatch, path, map[string]any{"name": "Renamed"})
	assertStatus(t, resp, http.StatusOK)
	mu.Lock()
	if len(rebased) != 0 {
		t.Errorf("name-only update called Reboard %d times", len(rebased))
	}
	mu.Unlock()

	resp = send(http.MethodPatch, path, map[string]any{"repo_path": newRoot})
	assertStatus(t, resp, http.StatusOK)
	mu.Lock()
	if len(rebased) != 1 || rebased[0].RepoPath != newRoot {
		t.Errorf("rebased = %+v, want one call with repo_path %q", rebased, newRoot)
	}
	mu.Unlock()

	// A failing board delete must re-adopt the root and leave the board in
	// place for a retry.
	if _, err := store.DB().Exec(`CREATE TRIGGER block_board_delete BEFORE DELETE ON boards BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}
	resp = send(http.MethodDelete, path, nil)
	assertStatus(t, resp, http.StatusInternalServerError)
	mu.Lock()
	if len(forgot) != 1 || len(rebased) != 2 || rebased[1].ID != b.ID {
		t.Errorf("after failed delete: forgot = %v, rebased = %d; want 1 and 2", forgot, len(rebased))
	}
	mu.Unlock()
	if _, err := store.GetBoard(t.Context(), b.ID); err != nil {
		t.Fatalf("board gone after failed delete: %v", err)
	}
	if _, err := store.DB().Exec(`DROP TRIGGER block_board_delete`); err != nil {
		t.Fatal(err)
	}

	resp = send(http.MethodDelete, path, nil)
	assertStatus(t, resp, http.StatusNoContent)
	mu.Lock()
	if len(forgot) != 2 || forgot[1] != b.ID {
		t.Errorf("forgot = %v, want [%d, %d]", forgot, b.ID, b.ID)
	}
	if forgotMissing {
		t.Error("ForgetBoard ran after the board DB row was deleted")
	}
	mu.Unlock()
}
