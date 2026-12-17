package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
)

func TestBoardUpdateAndDeleteNotifyFilesync(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hookRunner := hooks.NewRunner(store)

	var (
		mu      sync.Mutex
		rebased []*db.Board
		forgot  []int64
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
		ForgetBoard: func(_ context.Context, id int64) error {
			mu.Lock()
			defer mu.Unlock()
			forgot = append(forgot, id)
			return nil
		},
	})
	srv := httptest.NewServer(mux)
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

	resp = send(http.MethodDelete, path, nil)
	assertStatus(t, resp, http.StatusNoContent)
	mu.Lock()
	if len(forgot) != 1 || forgot[0] != b.ID {
		t.Errorf("forgot = %v, want [%d]", forgot, b.ID)
	}
	mu.Unlock()
}
