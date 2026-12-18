package harness

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CodexHome resolves the directory Codex writes state under: CODEX_HOME from
// the sandbox env when set, else the server's CODEX_HOME, else ~/.codex.
func CodexHome(specEnv map[string]string) string {
	if specEnv != nil {
		if v := strings.TrimSpace(specEnv["CODEX_HOME"]); v != "" {
			return expandHomeDir(v)
		}
	}
	if v := strings.TrimSpace(os.Getenv("CODEX_HOME")); v != "" {
		return expandHomeDir(v)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

// CodexRollouts snapshots the rollout JSONL files already on disk under
// <codexHome>/sessions, so a newly started Codex worker can find the rollout
// it creates without mistaking an older session's file for its own.
func CodexRollouts(codexHome string) map[string]bool {
	out := map[string]bool{}
	_ = filepath.WalkDir(filepath.Join(codexHome, "sessions"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // best-effort scan; skip unreadable entries
		}
		name := d.Name()
		if strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl") {
			out[path] = true
		}
		return nil
	})
	return out
}

// CodexNewRollout returns the newest rollout JSONL created at or after since
// that wasn't in before and whose session_meta names cwd, or "" when none has
// appeared yet. An empty cwd matches any new rollout.
func CodexNewRollout(codexHome string, before map[string]bool, since time.Time, cwd string) string {
	var newest string
	var newestTime time.Time
	_ = filepath.WalkDir(filepath.Join(codexHome, "sessions"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // best-effort scan; skip unreadable entries
		}
		name := d.Name()
		if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") || before[path] {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.ModTime().Before(since) {
			return nil //nolint:nilerr // best-effort scan; skip entries without stat
		}
		if !codexRolloutMatchesCwd(path, cwd) {
			return nil
		}
		if newest == "" || info.ModTime().After(newestTime) ||
			(info.ModTime().Equal(newestTime) && path > newest) {
			newest, newestTime = path, info.ModTime()
		}
		return nil
	})
	return newest
}

// CodexLatestRollout returns the newest rollout JSONL whose session_meta
// names cwd and its current size, for resuming a watcher after a server
// restart without replaying turns from before the restart. It returns
// ("", 0) when no matching rollout exists yet.
func CodexLatestRollout(codexHome, cwd string) (string, int64) {
	var newest string
	var newestTime time.Time
	_ = filepath.WalkDir(filepath.Join(codexHome, "sessions"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // best-effort scan; skip unreadable entries
		}
		name := d.Name()
		if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil || !codexRolloutMatchesCwd(path, cwd) {
			return nil //nolint:nilerr // best-effort scan; skip entries without stat
		}
		if newest == "" || info.ModTime().After(newestTime) ||
			(info.ModTime().Equal(newestTime) && path > newest) {
			newest, newestTime = path, info.ModTime()
		}
		return nil
	})
	if newest == "" {
		return "", 0
	}
	if info, err := os.Stat(newest); err == nil {
		return newest, info.Size()
	}
	return newest, 0
}

func codexRolloutMatchesCwd(path, cwd string) bool {
	if cwd == "" {
		return true
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	if !sc.Scan() {
		return false // session_meta not written yet
	}
	var rec struct {
		Type    string `json:"type"`
		Payload struct {
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(sc.Bytes(), &rec) != nil || rec.Type != "session_meta" || rec.Payload.Cwd == "" {
		return true
	}
	got, want := filepath.Clean(rec.Payload.Cwd), filepath.Clean(cwd)
	if resolved, err := filepath.EvalSymlinks(got); err == nil {
		got = resolved
	}
	if resolved, err := filepath.EvalSymlinks(want); err == nil {
		want = resolved
	}
	return got == want
}

// CodexEvent is one turn-lifecycle signal read from a Codex rollout:
// "working" (task_started) or "finished" (task_complete). Only those two
// event_msg records are read: the rest of the rollout schema varies across
// Codex releases. See REGRESSIONS.md: "Codex's rollout JSONL schema varies
// across releases".
type CodexEvent struct {
	State   string
	Summary string
}

// CodexReadEvents reads complete JSONL records appended to path after offset
// and returns the lifecycle events plus the offset to continue from. A partial
// trailing line is left for the next call.
func CodexReadEvents(path string, offset int64) ([]CodexEvent, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, offset, err
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() < offset {
		offset = 0
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil, offset, err
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, offset, err
	}
	var events []CodexEvent
	consumed := 0
	for {
		i := bytes.IndexByte(data[consumed:], '\n')
		if i < 0 {
			break
		}
		line := data[consumed : consumed+i]
		consumed += i + 1
		if ev, ok := parseCodexEvent(line); ok {
			events = append(events, ev)
		}
	}
	return events, offset + int64(consumed), nil
}

func parseCodexEvent(line []byte) (CodexEvent, bool) {
	var rec struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	}
	if len(bytes.TrimSpace(line)) == 0 || json.Unmarshal(line, &rec) != nil {
		return CodexEvent{}, false
	}
	if rec.Type != "event_msg" {
		return CodexEvent{}, false
	}
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(rec.Payload, &head) != nil {
		return CodexEvent{}, false
	}
	switch strings.ToLower(head.Type) {
	case "task_started":
		return CodexEvent{State: "working"}, true
	case "task_complete":
		// The summary field is best-effort: if a release changes it, the
		// lifecycle record still reports finished and the summary falls back
		// to the worker's screen.
		var p struct {
			LastAgentMessage string `json:"last_agent_message"`
		}
		_ = json.Unmarshal(rec.Payload, &p)
		return CodexEvent{State: "finished", Summary: strings.TrimSpace(p.LastAgentMessage)}, true
	}
	return CodexEvent{}, false
}
