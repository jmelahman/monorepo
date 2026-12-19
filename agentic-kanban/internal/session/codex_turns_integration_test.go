package session_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strconv"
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

// TestCodexRolloutWatcherNamespacesSyntheticTurnIDsAcrossRollouts runs two
// separate Codex rollouts for one kanban session (as happens when a worker is
// restarted) and verifies fallback turn-1 IDs from each rollout do not
// overwrite each other, while an explicit turn ID shared by both files still
// dedupes onto one row.
func TestCodexRolloutWatcherNamespacesSyntheticTurnIDsAcrossRollouts(t *testing.T) {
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
	b := &db.Board{Name: "TwoRollouts", Slug: "two-rollouts", RepoPath: dir, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v %v", cols, err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Two rollouts", Slug: "two-rollouts", Labels: []string{"bug"}}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, WorktreePath: dir, BranchName: "kanban/two-rollouts", Status: db.SessionStatusStopped}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionModel(ctx, sess.ID, "requested-model"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionTaskCategory(ctx, sess.ID, "bug"); err != nil {
		t.Fatal(err)
	}

	rolloutScript := func(file, rolloutID, observedModel string, syntheticTotal, sharedTotal int, hour string) string {
		template := `
d="$HOME/.codex/sessions/$(date -u +%Y/%m/%d)"
mkdir -p "$d"
f="$d/__FILE__"
cat > "$f" <<EOF
{"type":"session_meta","payload":{"id":"__ROLLOUT__","cwd":"$PWD"}}
{"timestamp":"2026-12-18T__HOUR__:00:01Z","type":"event_msg","payload":{"type":"task_started"}}
{"timestamp":"2026-12-18T__HOUR__:00:01Z","type":"turn_context","payload":{"model":"__MODEL__"}}
{"timestamp":"2026-12-18T__HOUR__:00:02Z","type":"token_usage_record","payload":{"response_id":"synthetic","model":"__MODEL__","usage":{"input_tokens":__SYNTH__,"output_tokens":0,"total_tokens":__SYNTH__}}}
{"timestamp":"2026-12-18T__HOUR__:01:00Z","type":"event_msg","payload":{"type":"task_complete"}}
{"timestamp":"2026-12-18T__HOUR__:01:01Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-shared"}}
{"timestamp":"2026-12-18T__HOUR__:01:01Z","type":"turn_context","payload":{"turn_id":"turn-shared","model":"__MODEL__"}}
{"timestamp":"2026-12-18T__HOUR__:01:02Z","type":"token_usage_record","payload":{"turn_id":"turn-shared","response_id":"shared","model":"__MODEL__","usage":{"input_tokens":__SHARED__,"output_tokens":0,"total_tokens":__SHARED__}}}
{"timestamp":"2026-12-18T__HOUR__:02:00Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-shared"}}
EOF
sleep 30
`
		return strings.NewReplacer(
			"__FILE__", file,
			"__ROLLOUT__", rolloutID,
			"__MODEL__", observedModel,
			"__SYNTH__", strconv.Itoa(syntheticTotal),
			"__SHARED__", strconv.Itoa(sharedTotal),
			"__HOUR__", hour,
		).Replace(template)
	}
	waitRows := func(want int) []db.WorkerTurn {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			rows, err := store.ListWorkerTurns(ctx, []int64{b.ID})
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) == want {
				return rows
			}
			if time.Now().After(deadline) {
				t.Fatalf("persisted turns = %+v after 10s; want %d", rows, want)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)
	sb := &sandbox.Sandbox{ID: "codex-two-rollouts", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	first := rolloutScript("rollout-2026-12-18T00-00-00-aaaa.jsonl", "rollout-a", "observed-a", 100, 10, "10")
	started, err := m.StartStandalone(sess.ID, sb, "codex", []string{"bash", "-c", first}, dir)
	if err != nil || !started {
		t.Fatalf("first StartStandalone = %v, %v; want started", started, err)
	}
	firstRows := waitRows(2)
	if len(firstRows) != 2 {
		t.Fatalf("first rollout rows = %d, want 2", len(firstRows))
	}
	m.StopAgent(ctx, sess.ID)

	// The first watcher goroutine stops via closed; use a fresh manager with a
	// new broker for the second rollout without disturbing the store.
	m2 := session.NewManager(store, hooks.NewRunner(store))
	m2.SetDirect(true)
	sb2 := &sandbox.Sandbox{ID: "codex-two-rollouts-2", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	second := rolloutScript("rollout-2026-12-18T00-00-01-bbbb.jsonl", "rollout-b", "observed-b", 200, 20, "11")
	started, err = m2.StartStandalone(sess.ID, sb2, "codex", []string{"bash", "-c", second}, dir)
	if err != nil || !started {
		t.Fatalf("second StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { m2.StopAgent(t.Context(), sess.ID) })
	rows := waitRows(3)
	var shared []db.WorkerTurn
	var synthetic []db.WorkerTurn
	for _, r := range rows {
		if r.TurnID == "turn-shared" {
			shared = append(shared, r)
		} else if strings.HasSuffix(r.TurnID, ":turn-1") {
			synthetic = append(synthetic, r)
		}
	}
	if len(shared) != 1 {
		t.Fatalf("explicit shared turn rows = %+v, want exactly one deduped row", shared)
	}
	if shared[0].ObservedModel != "observed-b" || shared[0].TotalTokens == nil || *shared[0].TotalTokens != 20 {
		t.Errorf("shared row after second rollout = %+v, want observed-b total 20", shared[0])
	}
	if len(synthetic) != 2 {
		t.Fatalf("synthetic rows = %+v, want two distinct namespaced rows", synthetic)
	}
	ids := map[string]bool{}
	for _, r := range synthetic {
		ids[r.TurnID] = true
		if r.TaskCategory != "bug" || r.RequestedModel != "requested-model" {
			t.Errorf("synthetic row lost attribution: %+v", r)
		}
	}
	if ids["turn-1"] {
		t.Errorf("synthetic fallback was persisted unnamespaced: %v", ids)
	}
	if !ids["rollout-2026-12-18T00-00-00-aaaa:turn-1"] || !ids["rollout-2026-12-18T00-00-01-bbbb:turn-1"] {
		t.Errorf("synthetic turn IDs = %v, want rollout namespaced IDs", ids)
	}
}
