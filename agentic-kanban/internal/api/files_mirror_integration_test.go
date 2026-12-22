package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/testenv"
)

// Deleting the whole mirror and immediately reading through the API restores
// it through the syncer's locked path, keeping board settings and every
// database ticket ID intact.
func TestAPIRestoreKeepsBoardSettingsAndTicketIDs(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	root := t.TempDir()
	b := &db.Board{Name: "Settings", Slug: "settings", RepoPath: root, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for i, slug := range []string{"first", "second"} {
		tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[i%len(cols)].ID, Title: "Ticket " + slug, Slug: slug}
		if err := store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		ids[slug] = tk.ID
	}

	syncer := filesync.New(store, api.NewEventBus(), filesync.Options{Settle: 20 * time.Millisecond})
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := syncer.Run(ctx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })

	deadline := time.Now().Add(5 * time.Second)
	for {
		fs, err := board.Open(root)
		if err == nil {
			if _, errA := fs.Get("first"); errA == nil {
				if _, errB := fs.Get("second"); errB == nil {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the mirror")
		}
		time.Sleep(10 * time.Millisecond)
	}
	fs, err := board.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	autoOff := false
	if _, err := fs.UpdateBoard(func(bb *board.Board) error {
		bb.Lanes = []string{"Environment", "Life"}
		bb.AutoColumns = &autoOff
		bb.ColumnSort = map[string]string{"Done": board.ColumnSortNewestFirst}
		bb.Director = &board.Director{Mode: board.ModeOperator, MaxSessions: 4, Forbid: []string{board.ActWorkers}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := syncer.Sync(ctx, b.ID); err != nil {
		t.Fatal(err)
	}

	srv := testenv.NewServer(t, api.NewMux(api.Deps{
		Store:  store,
		Hooks:  hooks.NewRunner(store),
		Config: &config.Config{DataDir: t.TempDir()},
		Bus:    api.NewEventBus(),
		Syncer: syncer,
		Sync:   syncer.Sync,
		Kick:   syncer.Kick,
	}))
	t.Cleanup(srv.Close)

	if err := os.RemoveAll(filepath.Join(root, board.Dir)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(srv.URL + "/api/boards/" + itoa(b.ID) + "/files?all=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /files = %d, want 200", resp.StatusCode)
	}
	var listed struct {
		Tickets []struct {
			ID   int64  `json:"id"`
			Slug string `json:"slug"`
		} `json:"tickets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Tickets) != 2 {
		t.Fatalf("tickets = %+v, want 2", listed.Tickets)
	}
	for _, tk := range listed.Tickets {
		if ids[tk.Slug] == 0 || tk.ID != ids[tk.Slug] {
			t.Errorf("%s id = %d, want %d", tk.Slug, tk.ID, ids[tk.Slug])
		}
	}
	active, err := store.ListTickets(ctx, b.ID)
	if err != nil || len(active) != 2 {
		t.Fatalf("database tickets = %+v, %v; want 2", active, err)
	}
	for _, tk := range active {
		if tk.ID != ids[tk.Slug] {
			t.Errorf("database %s id = %d, want %d", tk.Slug, tk.ID, ids[tk.Slug])
		}
	}

	restored, err := board.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := restored.Board()
	if err != nil {
		t.Fatal(err)
	}
	if len(rb.Lanes) != 2 || rb.Lanes[0] != "Environment" || rb.Lanes[1] != "Life" {
		t.Errorf("lanes = %v, want Environment, Life", rb.Lanes)
	}
	if rb.AutoColumns == nil || *rb.AutoColumns {
		t.Errorf("auto_columns = %v, want false", rb.AutoColumns)
	}
	if rb.ColumnSort["Done"] != board.ColumnSortNewestFirst {
		t.Errorf("column_sort = %v", rb.ColumnSort)
	}
	if rb.Director == nil || rb.Director.Mode != board.ModeOperator || rb.Director.MaxSessions != 4 || len(rb.Director.Forbid) != 1 {
		t.Errorf("director = %+v", rb.Director)
	}
}

func itoa(n int64) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = digits[n%10]
		n /= 10
	}
	return string(b[i:])
}
