package harness

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestOpencodeModels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	at := time.Unix(1_800_000_000, 0)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE session_v2 (id TEXT, parent_id TEXT, directory TEXT)`)
	exec(`CREATE TABLE session_message (session_id TEXT, type TEXT, time_created INTEGER, data TEXT)`)
	exec(`INSERT INTO session_v2 VALUES ('own',NULL,'/wt/a/sub'),('sub','own','/wt/a/sub'),('next',NULL,'/wt/ab'),('review',NULL,'/wt/a/sub')`)
	msg := func(session string, after time.Duration, agent, model, variant string) {
		exec(`INSERT INTO session_message VALUES (?,'assistant',?,json_object('agent',?,'model',json_object('providerID','p','id',?,'variant',?)))`,
			session, at.Add(after).UnixMilli(), agent, model, variant)
	}
	msg("own", -time.Hour, "build", "before", "")
	msg("own", time.Second, "build", "first", "high")
	msg("own", 2*time.Second, "build", "second", "default")
	msg("sub", 3*time.Second, "explore", "subagent", "")
	msg("next", 3*time.Second, "build", "other-worktree", "")
	msg("review", 3*time.Second, OpencodeReviewerAgent, "reviewer", "")
	got, err := OpencodeModels(t.Context(), path, "/wt/a", at, at.Add(time.Minute))
	if want := []string{"p/first#high", "p/second"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %q, %v; want %q", got, err, want)
	}
}

func TestClaudeModels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"assistant","timestamp":"2026-12-01T09:00:00Z","message":{"model":"before"}}
{"type":"user","timestamp":"2026-12-01T10:00:01Z","message":{"content":"\"model\""}}
{"type":"assistant","timestamp":"2026-12-01T10:00:01Z","message":{"model":"opus"}}
{"type":"assistant","timestamp":"2026-12-01T10:00:02Z","isSidechain":true,"message":{"model":"haiku"}}
{"type":"assistant","timestamp":"2026-12-01T10:00:03Z","message":{"model":"<synthetic>"}}
{"type":"assistant","timestamp":"2026-12-01T10:00:04Z","message":{"model":"sonnet"}}
{"type":"assistant","timestamp":"2026-12-01T10:00:05Z","message":{"model":"opus"}}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	got, err := ClaudeModels(path, since, since.Add(time.Minute))
	if want := []string{"sonnet", "opus"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %q, %v; want %q", got, err, want)
	}
}
