package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

func TestRunTicketSnapshotsTaskCategoryAtDispatch(t *testing.T) {
	e := newEnv(t)
	bin := t.TempDir()
	script := "#!/bin/sh\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KANBAN_AGENTS_BIN", bin)

	b := e.seedBoard("Categories")
	cols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v %v", cols, err)
	}
	tk := &db.Ticket{
		BoardID: b.ID, ColumnID: cols[0].ID, Title: "Categorize", Slug: "categorize",
		Labels: []string{"custom", "bug", "feature"},
	}
	if err := e.store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	runPath := fmt.Sprintf("/api/boards/%d/run", b.ID)
	t.Cleanup(func() {
		if sess, err := e.store.GetSessionByTicket(t.Context(), tk.ID); err == nil {
			_ = e.sessions.Stop(t.Context(), sess.ID)
		}
	})
	type runResp struct {
		Session db.Session `json:"session"`
	}
	run := func() db.Session {
		t.Helper()
		resp := e.post(runPath, map[string]any{"ticket": tk.Slug, "prompt": "go", "harness": "codex"})
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := json.Marshal(readBody(t, resp))
			t.Fatalf("run status=%d body=%s", resp.StatusCode, body)
		}
		var out runResp
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Session
	}

	sess := run()
	if sess.TaskCategory != "bug" {
		t.Fatalf("first dispatch task_category = %q, want bug (first default-taxonomy label)", sess.TaskCategory)
	}
	stored, err := e.store.GetSession(t.Context(), sess.ID)
	if err != nil || stored.TaskCategory != "bug" {
		t.Fatalf("stored session task_category = %q, %v; want bug", stored.TaskCategory, err)
	}

	// Relabeling changes the next dispatch snapshot; the persisted category
	// is not inferred later from the current labels.
	tk.Labels = []string{"docs"}
	if err := e.store.UpdateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	if sess = run(); sess.TaskCategory != "docs" {
		t.Fatalf("second dispatch task_category = %q, want docs fallback", sess.TaskCategory)
	}
}

func TestEnsureAndSessionStartSnapshotTaskCategory(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("StartCategories")
	cols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v %v", cols, err)
	}
	tk := &db.Ticket{
		BoardID: b.ID, ColumnID: cols[0].ID, Title: "Ensure start", Slug: "ensure-start",
		Labels: []string{"feature"},
	}
	if err := e.store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	resp := e.post(fmt.Sprintf("/api/tickets/%d/session", tk.ID), nil)
	if resp.StatusCode != http.StatusCreated {
		body, _ := json.Marshal(readBody(t, resp))
		t.Fatalf("ensure status=%d body=%s", resp.StatusCode, body)
	}
	ensured := decodeJSON[db.Session](t, resp)
	if ensured.TaskCategory != "feature" {
		t.Fatalf("ensure task_category = %q, want feature", ensured.TaskCategory)
	}
	t.Cleanup(func() { _ = e.sessions.Stop(t.Context(), ensured.ID) })

	// Changing labels is reflected by the next start snapshot.
	tk.Labels = []string{"docs", "bug"}
	if err := e.store.UpdateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	resp = e.post(fmt.Sprintf("/api/sessions/%d/start", ensured.ID), nil)
	if resp.StatusCode != http.StatusOK {
		body, _ := json.Marshal(readBody(t, resp))
		t.Fatalf("start status=%d body=%s", resp.StatusCode, body)
	}
	started := decodeJSON[db.Session](t, resp)
	if started.TaskCategory != "bug" {
		t.Fatalf("start task_category = %q, want bug", started.TaskCategory)
	}
	stored, err := e.store.GetSession(t.Context(), ensured.ID)
	if err != nil || stored.TaskCategory != "bug" {
		t.Fatalf("stored session task_category = %q, %v; want bug", stored.TaskCategory, err)
	}
}

func TestCodexTurnPersistsRefreshedAttributionAfterRerunWhileRunning(t *testing.T) {
	home := t.TempDir()
	bin := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", bin)
	script := `#!/bin/sh
d="$HOME/.codex/sessions/$(date -u +%Y/%m/%d)"
mkdir -p "$d"
f="$d/rollout-2026-12-18T00-00-00-rerun.jsonl"
now=$(date +%s)
{
  printf '{"type":"session_meta","payload":{"id":"rollout-rerun","cwd":"%s"}}\n' "$PWD"
  printf '{"timestamp":"2026-12-18T10:00:01Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1","started_at":%s}}\n' "$now"
  printf '{"timestamp":"2026-12-18T10:00:01Z","type":"turn_context","payload":{"turn_id":"turn-1","model":"observed-a"}}\n'
  printf '{"timestamp":"2026-12-18T10:00:02Z","type":"token_usage_record","payload":{"turn_id":"turn-1","response_id":"resp-1","model":"observed-a","usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}\n'
  printf '{"timestamp":"2026-12-18T10:00:03Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-1","started_at":%s,"completed_at":%s}}\n' "$now" "$((now+1))"
} > "$f"
sleep 60
`
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	e := newEnv(t)
	ctx := t.Context()

	b := e.seedBoard("RerunCategories")
	tk := e.seedTicket(b, "Relabel Rerun")
	tk.Labels = []string{"bug"}
	if err := e.store.UpdateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	runPath := fmt.Sprintf("/api/boards/%d/run", b.ID)
	type runResp struct {
		Session db.Session `json:"session"`
	}
	run := func(prompt, model string) db.Session {
		t.Helper()
		resp := e.post(runPath, map[string]any{
			"ticket": tk.Slug, "prompt": prompt, "harness": "codex", "model": model,
		})
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("run status=%d body=%s", resp.StatusCode, readBody(t, resp))
		}
		var out runResp
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Session
	}
	waitRows := func(want int) []db.WorkerTurn {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			rows, err := e.store.ListWorkerTurns(ctx, []int64{b.ID})
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) == want {
				return rows
			}
			if time.Now().After(deadline) {
				t.Fatalf("persisted turns = %+v after 10s, want %d", rows, want)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	turnByID := func(rows []db.WorkerTurn, id string) db.WorkerTurn {
		for _, r := range rows {
			if r.TurnID == id {
				return r
			}
		}
		return db.WorkerTurn{}
	}

	sess := run("first", "requested-a")
	t.Cleanup(func() { e.sessions.StopAgent(ctx, sess.ID) })
	first := turnByID(waitRows(1), "turn-1")
	if first.TurnID == "" || first.TaskCategory != "bug" || first.RequestedModel != "requested-a" {
		t.Fatalf("turn-1 attribution = %+v, want bug/requested-a", first)
	}

	// Relabel and re-dispatch to the already-running worker with the same
	// model override: Start snapshots the new category on the session row
	// without replacing the running agent or its rollout watcher.
	tk.Labels = []string{"docs"}
	if err := e.store.UpdateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	rerun := run("second", "requested-a")
	if rerun.ID != sess.ID || rerun.TaskCategory != "docs" || rerun.Model != "requested-a" || !e.sessions.AgentRunning(sess.ID) {
		t.Fatalf("re-dispatch session = id %d/%d category %q model %q running=%v",
			rerun.ID, sess.ID, rerun.TaskCategory, rerun.Model, e.sessions.AgentRunning(sess.ID))
	}

	scriptHome := home
	rollout := filepath.Join(scriptHome, ".codex", "sessions", time.Now().UTC().Format("2006/01/02"), "rollout-2026-12-18T00-00-00-rerun.jsonl")
	now := time.Now().Unix()
	appendTurn := func(turnID, model string, minute int) {
		t.Helper()
		f, err := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatalf("open rollout %s: %v", rollout, err)
		}
		lines := []string{
			fmt.Sprintf(`{"timestamp":"2026-12-18T10:%02d:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"%s","started_at":%d}}`, minute, turnID, now+int64(minute)),
			fmt.Sprintf(`{"timestamp":"2026-12-18T10:%02d:00Z","type":"turn_context","payload":{"turn_id":"%s","model":"%s"}}`, minute, turnID, model),
			fmt.Sprintf(`{"timestamp":"2026-12-18T10:%02d:01Z","type":"token_usage_record","payload":{"turn_id":"%s","response_id":"resp-%s","model":"%s","usage":{"input_tokens":20,"output_tokens":5,"total_tokens":25}}}`, minute, turnID, turnID, model),
		}
		if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	appendTurn("turn-2", "observed-b", 1)
	second := turnByID(waitRows(2), "turn-2")
	if second.TurnID == "" || second.TaskCategory != "docs" || second.RequestedModel != "requested-a" {
		t.Fatalf("turn-2 attribution = %+v, want refreshed category docs and requested-a", second)
	}

	// A running watcher also picks up a later requested-model override rather
	// than keeping its first persisted value.
	if err := e.store.UpdateSessionModel(ctx, sess.ID, "requested-b"); err != nil {
		t.Fatal(err)
	}
	appendTurn("turn-3", "observed-c", 2)
	third := turnByID(waitRows(3), "turn-3")
	if third.TurnID == "" || third.TaskCategory != "docs" || third.RequestedModel != "requested-b" {
		t.Fatalf("turn-3 attribution = %+v, want category docs and refreshed requested-b", third)
	}
}
