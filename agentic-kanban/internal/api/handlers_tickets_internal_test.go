package api

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
)

func TestResolveBoardIdentKeepsNotFound(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := &handlers{store: store}

	_, err = h.resolveBoardIdent(t.Context(), "missing-board")
	if !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("resolveBoardIdent error = %v, want db.ErrNotFound classification", err)
	}
	if !strings.Contains(err.Error(), `board "missing-board" is not known yet`) {
		t.Fatalf("resolveBoardIdent error = %q, want the board named", err)
	}
}
