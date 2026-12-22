package filesync

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// TestEstimatesReachTheDatabaseAndBack sizes a ticket in its file, then loses
// the files and checks the exported ones still have the estimate and who set it.
func TestEstimatesReachTheDatabaseAndBack(t *testing.T) {
	f := newFixture(t)
	f.newTicket("First", "first", "Backlog")
	f.start()
	f.eventually("the ticket file", func() bool {
		_, err := f.files().Get("first")
		return err == nil
	})
	if _, err := f.files().SetDifficulty("first", "M", "director"); err != nil {
		t.Fatal(err)
	}
	estimates := func() []db.Estimate {
		tk, ok := f.dbTicket("first")
		if !ok {
			return nil
		}
		uid, err := f.db.GetTicketUID(context.Background(), tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		es, err := f.db.TicketEstimates(context.Background(), uid)
		if err != nil {
			t.Fatal(err)
		}
		return es
	}
	f.eventually("the estimate in the database", func() bool { return len(estimates()) == 1 })
	if es := estimates(); es[0].Difficulty != "M" || es[0].SetBy != "director" || es[0].Backfilled {
		t.Errorf("estimate = %+v", es[0])
	}
	select {
	case <-f.watchReady:
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not become ready")
	}
	if err := os.RemoveAll(filepath.Join(f.root, board.Dir)); err != nil {
		t.Fatal(err)
	}
	f.eventually("the estimate restored to the file", func() bool {
		s, err := board.Open(f.root)
		if err != nil {
			return false
		}
		tk, err := s.Get("first")
		if err != nil {
			return false
		}
		es := tk.Estimates()
		return tk.Difficulty == "M" && len(es) == 1 && es[0].Actor == "director"
	})
	if es := estimates(); len(es) != 1 {
		t.Errorf("estimates after the restore = %+v, want the same one", es)
	}
}
