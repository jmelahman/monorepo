package api_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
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
		// Clients order each column by ticket.position; assert that effective
		// order, not just the JSON array order.
		slices.SortStableFunc(state.Tickets, func(a, b db.Ticket) int {
			switch {
			case a.Position < b.Position:
				return -1
			case a.Position > b.Position:
				return 1
			}
			return 0
		})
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

	t.Run("default Done ordering is newest first without column_sort", func(t *testing.T) {
		sb := setup(t, nil)
		got, ranks := doneOrder(t, sb)
		if fmt.Sprint(got) != fmt.Sprint([]string{"C", "B", "A", "D"}) {
			t.Fatalf("Done order = %v, want newest-first with no-event fallback last [C B A D]", got)
		}
		for title, want := range sb.ranks {
			i := map[string]int{"D": 0, "A": 1, "B": 2, "C": 3}[title]
			if ranks[i] != want {
				t.Errorf("%s rank changed from %v to %v", title, want, ranks[i])
			}
		}
	})

	t.Run("Done default survives other explicit column_sort entries", func(t *testing.T) {
		sb := setup(t, map[string]string{"Backlog": board.ColumnSortNewestFirst})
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

	t.Run("cached order sees later ticket file and board file edits", func(t *testing.T) {
		sb := setup(t, nil)
		if got, _ := doneOrder(t, sb); fmt.Sprint(got) != fmt.Sprint([]string{"C", "B", "A", "D"}) {
			t.Fatalf("warm Done order = %v, want [C B A D]", got)
		}
		// Editing the ticket file directly (without a syncer) must re-time A
		// even though the previous /state request cached the old history.
		if _, err := sb.fs.Update(sb.slugs["A"], "test", func(tk *board.Ticket) error {
			tk.History = []board.Event{{
				At: time.Now().UTC(), Actor: "test", Kind: board.EventMoved, From: "Backlog", To: "Done",
			}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if got, _ := doneOrder(t, sb); fmt.Sprint(got) != fmt.Sprint([]string{"A", "C", "B", "D"}) {
			t.Fatalf("Done order after file edit = %v, want [A C B D]", got)
		}

		cols, err := sb.e.store.ListColumns(t.Context(), sb.board.ID)
		if err != nil {
			t.Fatal(err)
		}
		var backlogID int64
		for _, c := range cols {
			if c.Name == "Backlog" {
				backlogID = c.ID
			}
		}
		bySlug := map[string]string{}
		now := time.Now().UTC()
		for _, item := range []struct {
			title string
			at    time.Time
		}{{"X", now.Add(-2 * time.Hour)}, {"Y", now.Add(-time.Hour)}} {
			ft, err := sb.fs.Create(board.Ticket{Title: item.title, Column: "Backlog"}, "test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sb.fs.Update(ft.Slug, "test", func(tk *board.Ticket) error {
				tk.History = []board.Event{{
					At: item.at, Actor: "test", Kind: board.EventMoved, From: "Doing", To: "Backlog",
				}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			dt := &db.Ticket{BoardID: sb.board.ID, ColumnID: backlogID, Title: item.title, Slug: ft.Slug}
			if err := sb.e.store.CreateTicket(t.Context(), dt); err != nil {
				t.Fatal(err)
			}
			bySlug[ft.Slug] = item.title
		}
		backlogOrder := func() []string {
			resp := sb.e.get(fmt.Sprintf("/api/boards/%d/state", sb.board.ID))
			assertStatus(t, resp, 200)
			state := decodeJSON[struct {
				Tickets []db.Ticket `json:"tickets"`
			}](t, resp)
			slices.SortStableFunc(state.Tickets, func(a, b db.Ticket) int {
				switch {
				case a.Position < b.Position:
					return -1
				case a.Position > b.Position:
					return 1
				}
				return 0
			})
			var order []string
			for _, tk := range state.Tickets {
				if tk.ColumnID == backlogID {
					order = append(order, bySlug[tk.Slug])
				}
			}
			return order
		}
		if got := backlogOrder(); fmt.Sprint(got) != fmt.Sprint([]string{"X", "Y"}) {
			t.Fatalf("Backlog rank order before column_sort = %v, want [X Y]", got)
		}
		// A board.json column_sort edit must take effect without restarting.
		if _, err := sb.fs.UpdateBoard(func(fb *board.Board) error {
			fb.ColumnSort = map[string]string{"Backlog": board.ColumnSortNewestFirst}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if got := backlogOrder(); fmt.Sprint(got) != fmt.Sprint([]string{"Y", "X"}) {
			t.Fatalf("Backlog order after column_sort edit = %v, want [Y X]", got)
		}
	})

	t.Run("moving a Done ticket out and back through the API re-times it", func(t *testing.T) {
		e := newEnv(t)
		b := e.seedBoard("Sorted Move")
		cols, err := e.store.ListColumns(t.Context(), b.ID)
		if err != nil {
			t.Fatal(err)
		}
		colID := map[string]int64{}
		for _, c := range cols {
			colID[c.Name] = c.ID
		}
		tickets := map[string]*db.Ticket{}
		for _, title := range []string{"D", "A", "B", "C"} {
			tk := &db.Ticket{BoardID: b.ID, ColumnID: colID["Done"], Title: title, Slug: strings.ToLower(title)}
			if err := e.store.CreateTicket(t.Context(), tk); err != nil {
				t.Fatal(err)
			}
			tickets[title] = tk
		}

		// A real syncer writes the ticket files from the DB, then carries
		// moves made through the API database endpoint back into file history.
		syncer := filesync.New(e.store, api.NewEventBus(), filesync.Options{Settle: 20 * time.Millisecond})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := syncer.Run(ctx); err != nil {
				t.Error(err)
			}
		}()
		t.Cleanup(func() { cancel(); <-done })

		var fs *board.Store
		waitColumnSort(t, "ticket files synced from the database", func() bool {
			fs, err = board.Open(e.repoPath)
			if err != nil {
				return false
			}
			ts, _, err := fs.List(false)
			return err == nil && len(ts) == 4
		})
		if _, err := fs.UpdateBoard(func(b *board.Board) error {
			b.ColumnSort = map[string]string{"Done": board.ColumnSortNewestFirst}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		at := map[string]time.Time{
			"A": now.Add(-3 * time.Hour),
			"B": now.Add(-2 * time.Hour),
			"C": now.Add(-1 * time.Hour),
		}
		for title, when := range at {
			slug := strings.ToLower(title)
			if _, err := fs.Update(slug, "test", func(t *board.Ticket) error {
				t.History = []board.Event{
					{At: when.Add(-time.Minute), Actor: "test", Kind: board.EventCreated, To: "Backlog"},
					{At: when, Actor: "test", Kind: board.EventMoved, From: "Backlog", To: "Done"},
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := fs.Update("d", "test", func(t *board.Ticket) error {
			t.History = []board.Event{{At: now.Add(-4 * time.Hour), Actor: "test", Kind: board.EventCreated, To: "Done"}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		move := func(columnID int64, position int) {
			t.Helper()
			resp := e.patch(fmt.Sprintf("/api/tickets/%d/move", tickets["A"].ID), map[string]any{
				"column_id": columnID,
				"position":  position,
			})
			assertStatus(t, resp, http.StatusNoContent)
			syncer.Kick(b.ID)
		}
		move(colID["Ready"], 0)
		waitColumnSort(t, "A moved to Ready in its file", func() bool {
			ft, err := fs.Get("a")
			if err != nil || ft.Column != "Ready" || len(ft.History) == 0 {
				return false
			}
			last := ft.History[len(ft.History)-1]
			return last.Kind == board.EventMoved && last.To == "Ready"
		})
		move(colID["Done"], 0)
		waitColumnSort(t, "A moved back to Done in its file", func() bool {
			ft, err := fs.Get("a")
			if err != nil || ft.Column != "Done" || len(ft.History) == 0 {
				return false
			}
			last := ft.History[len(ft.History)-1]
			return last.Kind == board.EventMoved && last.To == "Done"
		})

		resp := e.get(fmt.Sprintf("/api/boards/%d/state", b.ID))
		assertStatus(t, resp, http.StatusOK)
		state := decodeJSON[struct {
			Tickets []db.Ticket `json:"tickets"`
		}](t, resp)
		slices.SortStableFunc(state.Tickets, func(a, b db.Ticket) int {
			switch {
			case a.Position < b.Position:
				return -1
			case a.Position > b.Position:
				return 1
			}
			return 0
		})
		var got []string
		for _, tk := range state.Tickets {
			if tk.ColumnID != colID["Done"] {
				continue
			}
			for title, original := range tickets {
				if tk.ID == original.ID {
					got = append(got, title)
					break
				}
			}
		}
		if fmt.Sprint(got) != fmt.Sprint([]string{"A", "C", "B", "D"}) {
			t.Fatalf("Done order after moving A out and back = %v, want [A C B D]", got)
		}
	})
}

func waitColumnSort(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
