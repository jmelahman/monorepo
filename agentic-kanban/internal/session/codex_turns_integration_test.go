package session_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// TestCodexRolloutWatcherPersistsAttributedTurns runs a stand-in Codex worker
// for a real worker session and verifies its rollout turn metadata is
// persisted with session/ticket/board attribution, requested vs observed
// models, task category snapshot, nil-vs-zero usage, no transcript content,
// and survives session deletion.
func TestCodexRolloutWatcherPersistsAttributedTurns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	dir := t.TempDir()

	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ctx := context.Background()
	b := &db.Board{Name: "Turns", Slug: "turns", RepoPath: dir, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v %v", cols, err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Persist turns", Slug: "persist-turns"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, WorktreePath: dir, BranchName: "kanban/persist-turns", Status: db.SessionStatusStopped}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionModel(ctx, sess.ID, "requested-model"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionTaskCategory(ctx, sess.ID, "bug"); err != nil {
		t.Fatal(err)
	}

	script := `
d="$HOME/.codex/sessions/$(date -u +%Y/%m/%d)"
mkdir -p "$d"
f="$d/rollout-2026-12-18T00-00-00-0190a1b2.jsonl"
printf '{"type":"session_meta","payload":{"id":"rollout-0190a1b2","cwd":"%s"}}\n' "$PWD" > "$f"
printf '{"timestamp":"2026-12-18T10:00:01Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1","started_at":1797588001}}\n' >> "$f"
printf '{"timestamp":"2026-12-18T10:00:01Z","type":"turn_context","payload":{"turn_id":"turn-1","model":"observed-a"}}\n' >> "$f"
printf '{"timestamp":"2026-12-18T10:00:02Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"SECRET_PROMPT_DO_NOT_RETAIN"}]}}\n' >> "$f"
printf '{"timestamp":"2026-12-18T10:00:03Z","type":"token_usage_record","payload":{"turn_id":"turn-1","response_id":"resp-1","model":"observed-a","usage":{"input_tokens":100,"cached_input_tokens":40,"output_tokens":20,"total_tokens":120}}}\n' >> "$f"
printf '{"timestamp":"2026-12-18T10:00:03Z","type":"token_usage_record","payload":{"turn_id":"turn-1","response_id":"resp-1","model":"observed-a","usage":{"input_tokens":100,"cached_input_tokens":40,"output_tokens":20,"total_tokens":120}}}\n' >> "$f"
printf '{"timestamp":"2026-12-18T10:01:00Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-1","started_at":1797588001,"completed_at":1797588060}}\n' >> "$f"
printf '{"timestamp":"2026-12-18T10:01:01Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-2","started_at":1797588061}}\n' >> "$f"
printf '{"timestamp":"2026-12-18T10:01:01Z","type":"turn_context","payload":{"turn_id":"turn-2","model":"observed-b"}}\n' >> "$f"
printf '{"timestamp":"2026-12-18T10:01:02Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"SECRET_RESPONSE_DO_NOT_RETAIN"}]}}\n' >> "$f"
sleep 30
`
	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)
	sb := &sandbox.Sandbox{ID: "codex-turns-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := m.StartStandalone(sess.ID, sb, "codex", []string{"bash", "-c", script}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { m.StopAgent(t.Context(), sess.ID) })

	deadline := time.Now().Add(10 * time.Second)
	var rows []db.WorkerTurn
	for {
		rows, err = store.ListWorkerTurns(ctx, []int64{b.ID})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("persisted turns = %+v after 10s; want 2", rows)
		}
		time.Sleep(50 * time.Millisecond)
	}
	byID := map[string]db.WorkerTurn{}
	for _, r := range rows {
		byID[r.TurnID] = r
	}
	one, two := byID["turn-1"], byID["turn-2"]
	if one.SessionID != sess.ID || one.BoardID != b.ID || one.TicketSlug != tk.Slug || one.TicketID == nil || *one.TicketID != tk.ID {
		t.Errorf("turn-1 attribution = %+v", one)
	}
	if one.RequestedModel != "requested-model" || one.ObservedModel != "observed-a" || one.TaskCategory != "bug" {
		t.Errorf("turn-1 models/category = requested %q observed %q category %q", one.RequestedModel, one.ObservedModel, one.TaskCategory)
	}
	if one.Status != "completed" || one.StartedAt == nil || *one.StartedAt != 1797588001 || one.EndedAt == nil || *one.EndedAt != 1797588060 {
		t.Errorf("turn-1 status/times = %+v", one)
	}
	if one.TotalTokens == nil || *one.TotalTokens != 120 || one.CachedInputTokens == nil || *one.CachedInputTokens != 40 {
		t.Errorf("turn-1 tokens = %+v", one)
	}
	if two.RequestedModel != "requested-model" || two.ObservedModel != "observed-b" || two.Status != "running" {
		t.Errorf("turn-2 = %+v", two)
	}
	if two.TotalTokens != nil || two.InputTokens != nil || two.OutputTokens != nil {
		t.Errorf("turn-2 missing usage must stay nil, got %+v", two)
	}
	if one.RolloutSessionID != "rollout-0190a1b2" {
		t.Errorf("rollout session id = %q", one.RolloutSessionID)
	}

	stored, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), "SECRET_") {
		t.Fatalf("persisted turn evidence retained transcript content: %s", stored)
	}
	var raw sql.NullString
	if err := store.DB().QueryRowContext(ctx, `SELECT group_concat(COALESCE(turn_id,'') || COALESCE(observed_model,'') || COALESCE(requested_model,''), '|') FROM worker_turns`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw.String, "SECRET_") {
		t.Fatalf("raw worker_turns table retained transcript content")
	}

	m.StopAgent(ctx, sess.ID)
	if err := store.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	after, err := store.ListWorkerTurns(ctx, []int64{b.ID})
	if err != nil || len(after) != 2 {
		t.Fatalf("turns after session deletion = %d, %v; want 2", len(after), err)
	}
}
