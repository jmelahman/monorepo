package db

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerTurnsIdempotentAndSurviveDeletionAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kanban.db")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx := context.Background()
	b := &Board{Name: "Turns", Slug: "turns", BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	tk := &Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Turn ticket", Slug: "turn-ticket"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sess := &Session{TicketID: tk.ID, WorktreePath: "/tmp/wt", BranchName: "kanban/turn-ticket", Status: SessionStatusStopped}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionModel(ctx, sess.ID, "requested-model"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionTaskCategory(ctx, sess.ID, "bug"); err != nil {
		t.Fatal(err)
	}
	gotSess, err := store.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotSess.Model != "requested-model" || gotSess.TaskCategory != "bug" {
		t.Fatalf("session model/category = %q/%q, want requested-model/bug", gotSess.Model, gotSess.TaskCategory)
	}

	start, end := int64(100), int64(160)
	zero := int64(0)
	total := int64(120)
	first := WorkerTurn{
		SessionID: sess.ID, BoardID: b.ID, TicketID: &tk.ID, TicketSlug: tk.Slug,
		RolloutSessionID: "rollout-1", TurnID: "turn-1",
		RequestedModel: "requested-model", ObservedModel: "observed-a", ObservedModels: []string{"observed-a"},
		TaskCategory: "bug", Status: "completed", StartedAt: &start, EndedAt: &end,
		InputTokens: &total, CachedInputTokens: &zero, OutputTokens: &zero, TotalTokens: &total,
	}
	if err := store.UpsertWorkerTurns(ctx, []WorkerTurn{first}); err != nil {
		t.Fatal(err)
	}
	// Re-emitting the same turn (e.g. after a restart reading the rollout
	// from the beginning) must update in place, not duplicate or relabel.
	dup := first
	dup.RequestedModel = "later-requested"
	dup.TaskCategory = "chore"
	dup.ObservedModel = "observed-a"
	if err := store.UpsertWorkerTurns(ctx, []WorkerTurn{dup}); err != nil {
		t.Fatal(err)
	}
	// A second turn with unavailable usage must stay nil, not zero.
	second := WorkerTurn{
		SessionID: sess.ID, BoardID: b.ID, TicketID: &tk.ID, TicketSlug: tk.Slug,
		TurnID: "turn-2", RequestedModel: "requested-model", ObservedModel: "observed-a",
		TaskCategory: "bug", Status: "unknown",
	}
	if err := store.UpsertWorkerTurns(ctx, []WorkerTurn{second}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store.Close()
	rows, err := store.ListWorkerTurns(ctx, nil)
	if err != nil {
		t.Fatalf("ListWorkerTurns: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("turns = %d, want 2: %+v", len(rows), rows)
	}
	var one, two WorkerTurn
	for _, r := range rows {
		switch r.TurnID {
		case "turn-1":
			one = r
		case "turn-2":
			two = r
		}
	}
	if one.RequestedModel != "requested-model" || one.TaskCategory != "bug" {
		t.Errorf("first-insert attribution was overwritten: %+v", one)
	}
	if one.TotalTokens == nil || *one.TotalTokens != 120 || one.CachedInputTokens == nil || *one.CachedInputTokens != 0 {
		t.Errorf("turn-1 usage lost nil-vs-zero distinction: %+v", one)
	}
	if len(one.ObservedModels) != 1 || one.ObservedModels[0] != "observed-a" {
		t.Errorf("turn-1 observed models = %v", one.ObservedModels)
	}
	if two.TotalTokens != nil || two.InputTokens != nil || two.OutputTokens != nil {
		t.Errorf("turn-2 missing usage became non-nil: %+v", two)
	}

	// Session deletion, worktree cleanup and even raw ticket/board deletion
	// must not discard turn evidence.
	if err := store.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(ctx, `DELETE FROM tickets WHERE id=?`, tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(ctx, `DELETE FROM boards WHERE id=?`, b.ID); err != nil {
		t.Fatal(err)
	}
	rows, err = store.ListWorkerTurns(ctx, []int64{b.ID})
	if err != nil {
		t.Fatalf("ListWorkerTurns after delete: %v", err)
	}
	if len(rows) != 2 || rows[0].TicketSlug != "turn-ticket" || rows[0].BoardID != b.ID {
		t.Fatalf("evidence after deletion = %+v, want 2 attributed turns", rows)
	}
	raw, _ := store.DB().QueryContext(ctx, `SELECT turn_id, COALESCE(observed_model,''), COALESCE(ticket_slug,'') FROM worker_turns`)
	defer raw.Close()
	for raw.Next() {
		var turnID, model, slug string
		if err := raw.Scan(&turnID, &model, &slug); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(turnID+model+slug, "SECRET") {
			t.Fatalf("unexpected transcript data persisted: %q %q %q", turnID, model, slug)
		}
	}
}

func TestTicketTaskCategoryNotInUpsertSession(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	b := &Board{Name: "B", Slug: "b", BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, _ := store.ListColumns(ctx, b.ID)
	tk := &Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "T", Slug: "t"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sess := &Session{TicketID: tk.ID, WorktreePath: "/tmp/wt", BranchName: "kanban/t", Status: SessionStatusStopped}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionTaskCategory(ctx, sess.ID, "feature"); err != nil {
		t.Fatal(err)
	}
	sess.Status = SessionStatusWorking
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TaskCategory != "feature" {
		t.Fatalf("UpsertSession clobbered task_category: %q", got.TaskCategory)
	}

	second := &Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "T2", Slug: "t2"}
	if err := store.CreateTicket(ctx, second); err != nil {
		t.Fatal(err)
	}
	var started int64 = 123
	sess.StartedAt, sess.PRTitle = &started, "first PR"
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSession(ctx, &Session{TicketID: second.ID, Status: SessionStatusWorking}); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ListSessionsByBoardSince(ctx, b.ID, 100)
	if err != nil || len(rows) != 2 {
		t.Fatalf("board sessions = %+v, %v; want both sessions", rows, err)
	}
	for _, row := range rows {
		if row.TaskCategory != "" {
			t.Errorf("board projection includes task_category: %q", row.TaskCategory)
		}
		if row.TicketSlug == "t" {
			if row.StartedAt == nil || *row.StartedAt != started || row.PRTitle != "first PR" {
				t.Errorf("first session lost scan values: %+v", row)
			}
		} else if row.TicketSlug != "t2" || row.StartedAt != nil || row.PRTitle != "" {
			t.Errorf("second session has unexpected scan values: %+v", row)
		}
	}
}

func TestListWorkerTurnsInWindowFiltersAndUsesIndexes(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	ptr := func(v int64) *int64 { return &v }
	turns := []WorkerTurn{
		// Older than since but still included because the ticket landed.
		{SessionID: 1, BoardID: 10, TicketSlug: "landed", TurnID: "landed-old", Status: "completed", StartedAt: ptr(0), EndedAt: ptr(10)},
		{SessionID: 1, BoardID: 10, TicketSlug: "other", TurnID: "old-completed", Status: "completed", StartedAt: ptr(0), EndedAt: ptr(50)},
		{SessionID: 1, BoardID: 10, TicketSlug: "other", TurnID: "running-old", Status: "running", StartedAt: ptr(10)},
		{SessionID: 1, BoardID: 10, TicketSlug: "other", TurnID: "in-window", Status: "completed", StartedAt: ptr(50), EndedAt: ptr(150)},
		{SessionID: 1, BoardID: 10, TicketSlug: "other", TurnID: "future", Status: "running", StartedAt: ptr(250)},
		{SessionID: 1, BoardID: 10, TicketSlug: "other", TurnID: "null-old", Status: "running"},
		{SessionID: 1, BoardID: 10, TicketSlug: "other", TurnID: "null-future", Status: "running"},
		// Same landed slug on another board must not leak across board scope.
		{SessionID: 1, BoardID: 11, TicketSlug: "landed", TurnID: "other-board-landed", Status: "completed", StartedAt: ptr(0), EndedAt: ptr(10)},
	}
	if err := store.UpsertWorkerTurns(ctx, turns); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(ctx, `UPDATE worker_turns SET first_seen_at = 10 WHERE turn_id = 'null-old'`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(ctx, `UPDATE worker_turns SET first_seen_at = 250 WHERE turn_id = 'null-future'`); err != nil {
		t.Fatal(err)
	}

	rows, err := store.ListWorkerTurnsInWindow(ctx, []int64{10}, 100, 200, []WorkerTurnTicket{
		{BoardID: 10, TicketSlug: "landed"},
		{BoardID: 11, TicketSlug: "landed"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range rows {
		got[r.TurnID] = true
	}
	for _, id := range []string{"landed-old", "running-old", "in-window", "null-old"} {
		if !got[id] {
			t.Errorf("window rows missing %q: %v", id, got)
		}
	}
	for _, id := range []string{"old-completed", "future", "null-future", "other-board-landed"} {
		if got[id] {
			t.Errorf("window rows unexpectedly included %q: %v", id, got)
		}
	}
	if len(rows) != 4 {
		t.Errorf("window rows = %d (%v), want 4", len(rows), got)
	}

	query, args := workerTurnsInWindowQuery([]int64{10}, 100, 200, []WorkerTurnTicket{{BoardID: 10, TicketSlug: "landed"}})
	planRows, err := store.DB().QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer planRows.Close()
	var plan []string
	for planRows.Next() {
		var id, parent, notused int
		var detail string
		if err := planRows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := planRows.Err(); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plan, "\n")
	for _, want := range []string{"idx_worker_turns_board_started", "idx_worker_turns_board_ticket"} {
		if !strings.Contains(joined, want) {
			t.Errorf("query plan did not use %s:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "SCAN worker_turns") {
		t.Errorf("query plan scanned worker_turns:\n%s", joined)
	}
}

func TestListWorkerTurnsInWindowManyLandedTicketsUsesOneParameterAndIndexes(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	ptr := func(v int64) *int64 { return &v }

	const landedCount = 2500
	turns := make([]WorkerTurn, 0, landedCount+2)
	landed := make([]WorkerTurnTicket, 0, landedCount+10)
	for i := range landedCount {
		slug := fmt.Sprintf("landed-%04d", i)
		turns = append(turns, WorkerTurn{
			SessionID: int64(i + 1), BoardID: 10, TicketSlug: slug,
			TurnID: fmt.Sprintf("landed-turn-%04d", i), Status: "completed",
			StartedAt: ptr(0), EndedAt: ptr(10),
		})
		landed = append(landed, WorkerTurnTicket{BoardID: 10, TicketSlug: slug})
	}
	// Duplicates and other-board keys must not add bind variables or leak rows.
	for range 5 {
		landed = append(landed, WorkerTurnTicket{BoardID: 10, TicketSlug: "landed-0000"})
	}
	landed = append(landed, WorkerTurnTicket{BoardID: 11, TicketSlug: "other-board"})
	turns = append(turns,
		WorkerTurn{SessionID: 9001, BoardID: 10, TicketSlug: "not-landed", TurnID: "not-landed-turn", Status: "completed", StartedAt: ptr(0), EndedAt: ptr(10)},
		WorkerTurn{SessionID: 9002, BoardID: 11, TicketSlug: "other-board", TurnID: "other-board-turn", Status: "completed", StartedAt: ptr(0), EndedAt: ptr(10)},
	)
	if err := store.UpsertWorkerTurns(ctx, turns); err != nil {
		t.Fatal(err)
	}

	rows, err := store.ListWorkerTurnsInWindow(ctx, []int64{10}, 100, 200, landed)
	if err != nil {
		t.Fatalf("ListWorkerTurnsInWindow with %d landed tickets: %v", len(landed), err)
	}
	if len(rows) != landedCount {
		t.Fatalf("window rows = %d, want %d landed turns", len(rows), landedCount)
	}

	query, args := workerTurnsInWindowQuery([]int64{10}, 100, 200, landed)
	if len(args) != 7 {
		t.Fatalf("query binds %d args, want 7 (two board/window branches plus one landed JSON parameter) independent of landed count", len(args))
	}
	planRows, err := store.DB().QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer planRows.Close()
	var plan []string
	for planRows.Next() {
		var id, parent, notused int
		var detail string
		if err := planRows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := planRows.Err(); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plan, "\n")
	for _, want := range []string{"idx_worker_turns_board_started", "idx_worker_turns_board_ticket"} {
		if !strings.Contains(joined, want) {
			t.Errorf("query plan did not use %s:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "SCAN worker_turns") {
		t.Errorf("query plan scanned worker_turns:\n%s", joined)
	}
}

func TestListWorkerTurnsInWindowEmptyBoardsReturnsNoTurns(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	start := int64(50)
	if err := store.UpsertWorkerTurns(ctx, []WorkerTurn{{
		SessionID: 1, BoardID: 10, TicketSlug: "landed", TurnID: "orphan-turn",
		Status: "running", StartedAt: &start,
	}}); err != nil {
		t.Fatal(err)
	}
	landed := []WorkerTurnTicket{{BoardID: 10, TicketSlug: "landed"}}
	for _, boards := range [][]int64{nil, {}} {
		rows, err := store.ListWorkerTurnsInWindow(ctx, boards, 0, 100, landed)
		if err != nil {
			t.Fatalf("ListWorkerTurnsInWindow(%#v): %v", boards, err)
		}
		if len(rows) != 0 {
			t.Fatalf("ListWorkerTurnsInWindow(%#v) = %+v, want no turns for empty board selection", boards, rows)
		}
	}
	query, args := workerTurnsInWindowQuery(nil, 0, 100, landed)
	rows, err := store.queryWorkerTurns(ctx, query, args...)
	if err != nil {
		t.Fatalf("empty-board query failed: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("empty-board query = %+v, want none", rows)
	}
}

func TestListWorkerTurnsInWindowIgnoresEvidenceFromRecreatedBoardAndTicket(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	ptr := func(v int64) *int64 { return &v }

	b := &Board{Name: "Reuse", Slug: "reuse", BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v %v", cols, err)
	}
	oldTicket := &Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Same", Slug: "same"}
	if err := store.CreateTicket(ctx, oldTicket); err != nil {
		t.Fatal(err)
	}
	oldTurn := WorkerTurn{
		SessionID: 1, BoardID: b.ID, TicketID: &oldTicket.ID, TicketSlug: oldTicket.Slug,
		TurnID: "old-ticket-turn", Status: "completed", StartedAt: ptr(10), EndedAt: ptr(20),
	}
	if err := store.UpsertWorkerTurns(ctx, []WorkerTurn{oldTurn}); err != nil {
		t.Fatal(err)
	}
	storedOld, err := store.ListWorkerTurns(ctx, []int64{b.ID})
	if err != nil || len(storedOld) != 1 {
		t.Fatalf("stored old turns = %+v, %v", storedOld, err)
	}
	if storedOld[0].BoardUID == "" || storedOld[0].TicketUID == "" {
		t.Fatalf("old turn missing identity snapshot: %+v", storedOld[0])
	}
	if err := store.DeleteTicket(ctx, oldTicket.ID); err != nil {
		t.Fatal(err)
	}
	newTicket := &Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Same", Slug: "same"}
	if err := store.CreateTicket(ctx, newTicket); err != nil {
		t.Fatal(err)
	}
	if newTicket.ID != oldTicket.ID {
		t.Fatalf("fixture did not reuse ticket rowid: old %d new %d", oldTicket.ID, newTicket.ID)
	}
	newTurn := WorkerTurn{
		SessionID: 2, BoardID: b.ID, TicketID: &newTicket.ID, TicketSlug: newTicket.Slug,
		TurnID: "new-ticket-turn", Status: "completed", StartedAt: ptr(30), EndedAt: ptr(40),
	}
	if err := store.UpsertWorkerTurns(ctx, []WorkerTurn{newTurn}); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ListWorkerTurnsInWindow(ctx, []int64{b.ID}, 0, 100, []WorkerTurnTicket{{BoardID: b.ID, TicketSlug: "same"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].TurnID != "new-ticket-turn" {
		t.Fatalf("turns after ticket delete/recreate = %+v, want only new-ticket-turn", rows)
	}
	all, err := store.ListWorkerTurns(ctx, []int64{b.ID})
	if err != nil || len(all) != 2 {
		t.Fatalf("retained turns after ticket delete = %d, %v; want 2", len(all), err)
	}
	var newStored WorkerTurn
	for _, row := range all {
		if row.TurnID == "new-ticket-turn" {
			newStored = row
		}
	}
	if newStored.TicketUID == "" || newStored.TicketUID == storedOld[0].TicketUID || newStored.BoardUID != storedOld[0].BoardUID {
		t.Fatalf("recreated ticket identity did not change within board: old %+v new %+v", storedOld[0], newStored)
	}

	oldBoardUID := storedOld[0].BoardUID
	if err := store.DeleteBoard(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	recreated := &Board{Name: "Reuse", Slug: "reuse", BaseBranch: "main"}
	if err := store.CreateBoard(ctx, recreated); err != nil {
		t.Fatal(err)
	}
	if recreated.ID != b.ID {
		t.Fatalf("fixture did not reuse board rowid: old %d new %d", b.ID, recreated.ID)
	}
	cols, err = store.ListColumns(ctx, recreated.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("recreated columns: %v %v", cols, err)
	}
	tk := &Ticket{BoardID: recreated.ID, ColumnID: cols[0].ID, Title: "Same", Slug: "same"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	freshTurn := WorkerTurn{
		SessionID: 3, BoardID: recreated.ID, TicketID: &tk.ID, TicketSlug: tk.Slug,
		TurnID: "recreated-board-turn", Status: "completed", StartedAt: ptr(50), EndedAt: ptr(60),
	}
	if err := store.UpsertWorkerTurns(ctx, []WorkerTurn{freshTurn}); err != nil {
		t.Fatal(err)
	}
	rows, err = store.ListWorkerTurnsInWindow(ctx, []int64{recreated.ID}, 0, 100, []WorkerTurnTicket{{BoardID: recreated.ID, TicketSlug: "same"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].TurnID != "recreated-board-turn" {
		t.Fatalf("turns after board delete/recreate = %+v, want only recreated-board-turn", rows)
	}
	if rows[0].BoardUID == "" || rows[0].BoardUID == oldBoardUID {
		t.Fatalf("recreated board identity did not change: old %q new %q", oldBoardUID, rows[0].BoardUID)
	}
}
