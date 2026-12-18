package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexNewRolloutAndReadEvents(t *testing.T) {
	home := t.TempDir()
	day := filepath.Join(home, "sessions", "2026", "12", "18")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(day, "rollout-2026-12-18T00-00-00-old.jsonl")
	if err := os.WriteFile(old, []byte(`{"type":"session_meta","payload":{"cwd":"/old"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := CodexRollouts(home)
	if !before[old] {
		t.Fatalf("snapshot missing old rollout: %v", before)
	}

	workDir := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(day, "rollout-2026-12-18T00-00-01-other.jsonl")
	if err := os.WriteFile(other, []byte(`{"type":"session_meta","payload":{"cwd":"/somewhere/else"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(-time.Second)
	newPath := filepath.Join(day, "rollout-2026-12-18T00-00-02-new.jsonl")
	meta, err := json.Marshal(map[string]any{
		"type":    "session_meta",
		"payload": map[string]any{"id": "abc", "cwd": workDir},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte(
		string(meta)+"\n"+
			`{"type":"event_msg","payload":{"type":"task_started"}}`+"\n"+
			// Non-lifecycle records are ignored: their schema varies too much
			// across Codex releases to depend on.
			`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"working on it"}]}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"go"}]}}`+"\n"+
			`{"type":"event_msg","payload":{"type":"agent_message","message":"intermediate"}}`+"\n"+
			`{"type":"event_msg","payload":{"type":"user_message","message":"go"}}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CodexNewRollout(home, before, since, workDir); got != newPath {
		t.Fatalf("CodexNewRollout = %q, want %q", got, newPath)
	}
	if got := CodexNewRollout(home, before, since, "/another/cwd"); got != "" {
		t.Fatalf("CodexNewRollout other cwd = %q, want none", got)
	}

	events, offset, err := CodexReadEvents(newPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].State != "working" {
		t.Fatalf("events = %+v, want only task_started as working", events)
	}

	// A partial line is left for the next read.
	f, err := os.OpenFile(newPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"all done"}}`); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	events, next, err := CodexReadEvents(newPath, offset)
	if err != nil || len(events) != 0 || next != offset {
		t.Fatalf("partial read = %+v, %d, %v; want none at offset %d", events, next, err, offset)
	}
	f, err = os.OpenFile(newPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	events, _, err = CodexReadEvents(newPath, offset)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].State != "finished" || events[0].Summary != "all done" {
		t.Fatalf("finish event = %+v", events)
	}
}

func TestCodexLatestRolloutAndSchemaTolerance(t *testing.T) {
	home := t.TempDir()
	day := filepath.Join(home, "sessions", "2026", "12", "18")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	path := filepath.Join(day, "rollout-2026-12-18T00-00-00-latest.jsonl")
	content := `{"type":"session_meta","payload":{"cwd":"` + workDir + `"}}` + "\n" +
		`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":{"unexpected":"shape"}}}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	gotPath, offset := CodexLatestRollout(home, workDir)
	if gotPath != path || offset != int64(len(content)) {
		t.Fatalf("CodexLatestRollout = %q, %d; want %q, %d", gotPath, offset, path, len(content))
	}
	if gotPath, _ := CodexLatestRollout(home, "/elsewhere"); gotPath != "" {
		t.Fatalf("CodexLatestRollout(other cwd) = %q, want none", gotPath)
	}
	// A task_complete record still reports finished even if the summary field
	// changed shape; the summary falls back to the worker's screen.
	events, _, err := CodexReadEvents(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].State != "finished" || events[0].Summary != "" {
		t.Fatalf("events = %+v, want finished with empty summary", events)
	}
}

func TestCodexHomePrefersSandboxCODEXHOME(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", "")
	if got := CodexHome(map[string]string{"CODEX_HOME": dir}); got != dir {
		t.Errorf("CodexHome(spec) = %q, want %q", got, dir)
	}
	want := filepath.Join(t.TempDir(), ".codex")
	t.Setenv("HOME", filepath.Dir(want))
	if got := CodexHome(nil); got != want {
		t.Errorf("CodexHome(nil) = %q, want %q", got, want)
	}
}

func TestCodexDirectorHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	data := `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":250000}}}}
{"type":"event_msg","payload":{"type":"agent_message","message":"older"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":4200},"total_token_usage":{"total_tokens":500000}}}}
{"type":"event_msg","payload":{"type":"token_count","info":null}}
{"type":"event_msg","payload":{"type":"agent_message","message":" latest "}}
{"type":"response_item","payload":{"type":"agent_message","message":"ignored"}}
{"type":"event_msg","payload":`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := CodexContextTokens(path); err != nil || got != 4200 {
		t.Fatalf("tokens %d, %v", got, err)
	}
	if got, err := CodexTail(path, 1); err != nil || len(got) != 1 || got[0] != (Turn{Role: "assistant", Text: "latest"}) {
		t.Fatalf("tail %v, %v", got, err)
	}
}
