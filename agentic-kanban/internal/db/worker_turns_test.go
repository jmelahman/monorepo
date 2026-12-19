package db

import (
	"context"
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
}
