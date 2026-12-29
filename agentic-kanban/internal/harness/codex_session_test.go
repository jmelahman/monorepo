package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func codexTestDayDir(home string, t time.Time) string {
	return filepath.Join(home, "sessions", t.Format("2006"), t.Format("01"), t.Format("02"))
}

func TestCodexNewRolloutAndReadEvents(t *testing.T) {
	home := t.TempDir()
	day := codexTestDayDir(home, time.Now())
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
	day := codexTestDayDir(home, time.Now())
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

func TestCodexDiscoveryScansOnlyRecentDayDirs(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	recent := codexTestDayDir(home, time.Now())
	if err := os.MkdirAll(recent, 0o755); err != nil {
		t.Fatal(err)
	}
	recentPath := filepath.Join(recent, "rollout-2026-12-18T00-00-00-recent.jsonl")
	meta := `{"type":"session_meta","payload":{"id":"recent","cwd":"` + workDir + `"}}` + "\n"
	if err := os.WriteFile(recentPath, []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(recentPath, time.Now().Add(-time.Minute), time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}

	// 1000 old dated directories, each holding a rollout that would win on
	// mtime if discovery walked the whole sessions tree.
	future := time.Now().Add(time.Hour)
	base := time.Now().UTC().AddDate(-5, 0, 0)
	for i := range 1000 {
		day := codexTestDayDir(home, base.AddDate(0, 0, i))
		if err := os.MkdirAll(day, 0o755); err != nil {
			t.Fatal(err)
		}
		oldPath := filepath.Join(day, "rollout-2000-01-01T00-00-00-old.jsonl")
		if err := os.WriteFile(oldPath, []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(oldPath, future, future); err != nil {
			t.Fatal(err)
		}
	}

	got := CodexRollouts(home)
	if len(got) != 1 || !got[recentPath] {
		t.Fatalf("CodexRollouts returned %d paths, want only %q", len(got), recentPath)
	}
	if path := CodexNewRollout(home, nil, time.Now().Add(-time.Hour), workDir); path != recentPath {
		t.Fatalf("CodexNewRollout = %q, want %q", path, recentPath)
	}
	if path, _ := CodexLatestRollout(home, workDir); path != recentPath {
		t.Fatalf("CodexLatestRollout = %q, want %q", path, recentPath)
	}

	dirs := codexRecentDayDirs(home, time.Now())
	if len(dirs) < 2 || len(dirs) > 4 {
		t.Fatalf("codexRecentDayDirs = %v, want 2-4 recent day dirs", dirs)
	}
	local := time.Now().In(time.Local)
	utc := time.Now().UTC()
	for _, want := range []string{
		codexTestDayDir(home, utc),
		codexTestDayDir(home, utc.AddDate(0, 0, -1)),
		codexTestDayDir(home, local),
		codexTestDayDir(home, local.AddDate(0, 0, -1)),
	} {
		found := slices.Contains(dirs, want)
		if !found {
			t.Errorf("codexRecentDayDirs missing %q: %v", want, dirs)
		}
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

func TestCodexRolloutTurnState(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		wantState string
		wantOK    bool
	}{
		{
			name:    "empty",
			content: "",
		},
		{
			name:      "open turn after interim agent message",
			content:   `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" + `{"type":"event_msg","payload":{"type":"agent_message","message":"| f_00000.png | ok |"}}` + "\n",
			wantState: "working",
			wantOK:    true,
		},
		{
			name:      "completed turn",
			content:   `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" + `{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"done"}}` + "\n",
			wantState: "finished",
			wantOK:    true,
		},
		{
			name:      "aborted turn",
			content:   `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" + `{"type":"event_msg","payload":{"type":"turn_aborted"}}` + "\n",
			wantState: "aborted",
			wantOK:    true,
		},
		{
			name:      "next turn started after completion",
			content:   `{"type":"event_msg","payload":{"type":"task_complete"}}` + "\n" + `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n",
			wantState: "working",
			wantOK:    true,
		},
		{
			name:      "ignores trailing partial line",
			content:   `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" + `{"type":"event_msg","payload":{"type":"task_complete"}}`,
			wantState: "working",
			wantOK:    true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "rollout.jsonl")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, ok := CodexRolloutTurnState(path)
			if got != tc.wantState || ok != tc.wantOK {
				t.Fatalf("CodexRolloutTurnState = (%q, %v), want (%q, %v)", got, ok, tc.wantState, tc.wantOK)
			}
		})
	}
}
