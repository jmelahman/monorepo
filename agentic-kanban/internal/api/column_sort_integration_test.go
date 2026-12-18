package api_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

func TestColumnSortNewestFirst(t *testing.T) {
	type sortedBoard struct {
		e      *testEnv
		board  *db.Board
		fs     *board.Store
		doneID int64
		slugs  map[string]string
		ranks  map[string]float64
	}

	setup := func(t *testing.T, columnSort map[string]string) *sortedBoard {
		t.Helper()
		e := newEnv(t)
		b := e.seedBoard("Sorted")
		names := []string{"Backlog", "Ready", "Doing", "Review", "Done"}
		fs, err := board.Init(e.repoPath, board.Board{
			Name:       "Sorted",
			Columns:    names,
			ColumnSort: columnSort,
		})
		if err != nil {
			t.Fatal(err)
		}
		cols, err := e.store.ListColumns(t.Context(), b.ID)
		if err != nil {
			t.Fatal(err)
		}
		colID := map[string]int64{}
		for _, c := range cols {
			colID[c.Name] = c.ID
		}
		sb := &sortedBoard{
			e: e, board: b, fs: fs, doneID: colID["Done"],
			slugs: map[string]string{}, ranks: map[string]float64{},
		}
		now := time.Now().UTC()
		create := func(title, column string, history []board.Event) {
			t.Helper()
			ft, err := fs.Create(board.Ticket{Title: title, Column: column}, "test")
			if err != nil {
				t.Fatal(err)
			}
			if history != nil {
				ft, err = fs.Update(ft.Slug, "test", func(t *board.Ticket) error {
					t.History = history
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			dt := &db.Ticket{BoardID: b.ID, ColumnID: colID[column], Title: title, Slug: ft.Slug}
			if err := e.store.CreateTicket(t.Context(), dt); err != nil {
				t.Fatal(err)
			}
			sb.slugs[title] = ft.Slug
			sb.ranks[title] = ft.Rank
		}
		// D is created directly in Done, with no move-to-Done event, and is
		// first by rank so the fallback ordering is distinct from rank order.
		create("D", "Done", nil)
		create("A", "Done", []board.Event{
			{At: now.Add(-3 * time.Hour), Actor: "test", Kind: board.EventCreated, To: "Backlog"},
			{At: now.Add(-3*time.Hour + time.Minute), Actor: "test", Kind: board.EventMoved, From: "Backlog", To: "Done"},
		})
		create("B", "Done", []board.Event{
			{At: now.Add(-4 * time.Hour), Actor: "test", Kind: board.EventCreated, To: "Backlog"},
			{At: now.Add(-2 * time.Hour), Actor: "test", Kind: board.EventMoved, From: "Backlog", To: "Done"},
		})
		create("C", "Done", []board.Event{
			{At: now.Add(-5 * time.Hour), Actor: "test", Kind: board.EventCreated, To: "Backlog"},
			{At: now.Add(-1 * time.Hour), Actor: "test", Kind: board.EventMoved, From: "Backlog", To: "Done"},
		})
		return sb
	}

	doneOrder := func(t *testing.T, sb *sortedBoard) ([]string, []float64) {
		t.Helper()
		resp := sb.e.get(fmt.Sprintf("/api/boards/%d/state", sb.board.ID))
		assertStatus(t, resp, 200)
		state := decodeJSON[struct {
			Tickets []db.Ticket `json:"tickets"`
		}](t, resp)
		nowRanks := make([]float64, 0, 4)
		for _, title := range []string{"D", "A", "B", "C"} {
			ft, err := sb.fs.Get(sb.slugs[title])
			if err != nil {
				t.Fatal(err)
			}
			nowRanks = append(nowRanks, ft.Rank)
		}
		var order []string
		for _, tk := range state.Tickets {
			if tk.ColumnID != sb.doneID {
				continue
			}
			for title, slug := range sb.slugs {
				if tk.Slug == slug {
					order = append(order, title)
					break
				}
			}
		}
		return order, nowRanks
	}

	t.Run("off keeps rank order", func(t *testing.T) {
		sb := setup(t, nil)
		got, ranks := doneOrder(t, sb)
		if fmt.Sprint(got) != fmt.Sprint([]string{"D", "A", "B", "C"}) {
			t.Fatalf("Done order = %v, want rank order [D A B C]", got)
		}
		for title, want := range sb.ranks {
			i := map[string]int{"D": 0, "A": 1, "B": 2, "C": 3}[title]
			if ranks[i] != want {
				t.Errorf("%s rank changed from %v to %v", title, want, ranks[i])
			}
		}
	})

	t.Run("on orders by last move into Done newest first", func(t *testing.T) {
		sb := setup(t, map[string]string{"Done": board.ColumnSortNewestFirst})
		got, ranks := doneOrder(t, sb)
		if fmt.Sprint(got) != fmt.Sprint([]string{"C", "B", "A", "D"}) {
			t.Fatalf("Done order = %v, want newest-first with no-event fallback last [C B A D]", got)
		}
		for title, want := range sb.ranks {
			i := map[string]int{"D": 0, "A": 1, "B": 2, "C": 3}[title]
			if ranks[i] != want {
				t.Errorf("%s file rank changed from %v to %v", title, want, ranks[i])
			}
		}
	})

	t.Run("moving a Done ticket out and back re-times it", func(t *testing.T) {
		sb := setup(t, map[string]string{"Done": board.ColumnSortNewestFirst})
		if _, err := sb.fs.Move(sb.slugs["A"], "Ready", "", "test"); err != nil {
			t.Fatal(err)
		}
		if _, err := sb.fs.Move(sb.slugs["A"], "Done", "", "test"); err != nil {
			t.Fatal(err)
		}
		got, _ := doneOrder(t, sb)
		if fmt.Sprint(got) != fmt.Sprint([]string{"A", "C", "B", "D"}) {
			t.Fatalf("Done order after moving A out and back = %v, want [A C B D]", got)
		}
	})
}
