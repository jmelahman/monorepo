package harness

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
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

// codexSandboxHome resolves Codex's state directory as seen inside a sandbox
// from its env only: CODEX_HOME when set, else $HOME/.codex. It never inherits
// the server's CODEX_HOME, which the sandbox does not receive.
func codexSandboxHome(env map[string]string) string {
	if env != nil {
		if v := strings.TrimSpace(env["CODEX_HOME"]); v != "" {
			return expandHomeDir(v)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".codex")
}

// CodexStateHome resolves Codex's state directory as a host path for a
// sandbox. With a restricted state home, it maps the sandbox's CODEX_HOME
// (default $HOME/.codex) into that dedicated home and returns "" when it
// resolves outside $HOME, so host-side callers never read the host's Codex
// state by mistake.
func CodexStateHome(stateHome string, env map[string]string) string {
	if stateHome == "" {
		return CodexHome(env)
	}
	return restrictedStatePath(stateHome, codexSandboxHome(env))
}

// codexRecentDayDirs returns the sessions/YYYY/MM/DD directories for today
// and yesterday in both UTC and local time, deduplicated. Codex writes each
// rollout under the date it started, so scanning older dates is wasted work.
func codexRecentDayDirs(codexHome string, now time.Time) []string {
	if strings.TrimSpace(codexHome) == "" {
		return nil
	}
	sessions := filepath.Join(codexHome, "sessions")
	var dirs []string
	add := func(t time.Time) {
		dir := filepath.Join(sessions, t.Format("2006"), t.Format("01"), t.Format("02"))
		if slices.Contains(dirs, dir) {
			return
		}
		dirs = append(dirs, dir)
	}
	for _, t := range []time.Time{now.UTC(), now.In(time.Local)} {
		add(t)
		add(t.AddDate(0, 0, -1))
	}
	return dirs
}

// codexEachRollout calls fn for each rollout JSONL directly under the recent
// day directories. Missing or unreadable directories are skipped.
func codexEachRollout(codexHome string, now time.Time, fn func(path string, info os.FileInfo)) {
	if strings.TrimSpace(codexHome) == "" {
		return
	}
	for _, dir := range codexRecentDayDirs(codexHome, now) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			fn(filepath.Join(dir, name), info)
		}
	}
}

// CodexRollouts snapshots the rollout JSONL files already on disk under
// <codexHome>/sessions, so a newly started Codex worker can find the rollout
// it creates without mistaking an older session's file for its own.
func CodexRollouts(codexHome string) map[string]bool {
	out := map[string]bool{}
	if strings.TrimSpace(codexHome) == "" {
		return out
	}
	codexEachRollout(codexHome, time.Now(), func(path string, _ os.FileInfo) {
		out[path] = true
	})
	return out
}

// CodexNewRollout returns the newest rollout JSONL created at or after since
// that wasn't in before and whose session_meta names cwd, or "" when none has
// appeared yet. An empty cwd matches any new rollout.
func CodexNewRollout(codexHome string, before map[string]bool, since time.Time, cwd string) string {
	if strings.TrimSpace(codexHome) == "" {
		return ""
	}
	var newest string
	var newestTime time.Time
	codexEachRollout(codexHome, time.Now(), func(path string, info os.FileInfo) {
		if before[path] || info.ModTime().Before(since) {
			return
		}
		if !codexRolloutMatchesCwd(path, cwd) {
			return
		}
		if newest == "" || info.ModTime().After(newestTime) ||
			(info.ModTime().Equal(newestTime) && path > newest) {
			newest, newestTime = path, info.ModTime()
		}
	})
	return newest
}

// CodexLatestRollout returns the newest rollout JSONL whose session_meta
// names cwd and its current size, for resuming a watcher after a server
// restart without replaying turns from before the restart. It returns
// ("", 0) when no matching rollout exists yet.
func CodexLatestRollout(codexHome, cwd string) (string, int64) {
	if strings.TrimSpace(codexHome) == "" {
		return "", 0
	}
	var newest string
	var newestTime time.Time
	codexEachRollout(codexHome, time.Now(), func(path string, info os.FileInfo) {
		if !codexRolloutMatchesCwd(path, cwd) {
			return
		}
		if newest == "" || info.ModTime().After(newestTime) ||
			(info.ModTime().Equal(newestTime) && path > newest) {
			newest, newestTime = path, info.ModTime()
		}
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
	return sameCodexDir(rec.Payload.Cwd, cwd)
}

func sameCodexDir(dir, cwd string) bool {
	got, want := filepath.Clean(dir), filepath.Clean(cwd)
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
// Codex releases.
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

// CodexRolloutTurnState returns the latest turn-lifecycle state recorded in a
// Codex rollout JSONL ("working" for task_started, "finished" for
// task_complete, or "aborted" for turn_aborted). It scans from the tail with a
// widening window so active-turn checks stay cheap on large rollouts.
func CodexRolloutTurnState(path string) (string, bool) {
	if strings.TrimSpace(path) == "" {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", false
	}
	for window := int64(tailWindow); ; window *= 4 {
		start := max(info.Size()-window, 0)
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return "", false
		}
		r := bufio.NewReader(f)
		if start > 0 {
			_, _ = r.ReadBytes('\n')
		}
		state := ""
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				break
			}
			if !bytes.Contains(line, []byte(`"event_msg"`)) {
				continue
			}
			var rec struct {
				Type    string `json:"type"`
				Payload struct {
					Type string `json:"type"`
				} `json:"payload"`
			}
			if json.Unmarshal(line, &rec) != nil || rec.Type != "event_msg" {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(rec.Payload.Type)) {
			case "task_started":
				state = "working"
			case "task_complete":
				state = "finished"
			case "turn_aborted":
				state = "aborted"
			}
		}
		if state != "" {
			return state, true
		}
		if start == 0 {
			return "", false
		}
	}
}

// CodexSessionID reads the rollout header. A director needs a positive cwd
// match before persisting an ID, even if worker activity can tolerate less.
func CodexSessionID(path, cwd string) string {
	id, dir := CodexRolloutHeader(path)
	if cwd != "" && !sameCodexDir(dir, cwd) {
		return ""
	}
	return id
}

// CodexRolloutHeader reads only the first record, bounded even for a
// malformed rollout. Workers can run in subdirectories of their worktree.
func CodexRolloutHeader(path string) (id, dir string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	var meta struct {
		Type    string
		Payload struct{ ID, Cwd string }
	}
	if json.NewDecoder(io.LimitReader(f, 2<<20)).Decode(&meta) != nil || meta.Type != "session_meta" || meta.Payload.Cwd == "" || strings.HasPrefix(meta.Payload.ID, "-") {
		return "", ""
	}
	return meta.Payload.ID, meta.Payload.Cwd
}

// CodexContextTokens reports the latest context size, not cumulative usage.
func CodexContextTokens(path string) (int, error) {
	tokens, _, err := codexHistory(path, 0)
	return tokens, err
}

// CodexTail returns recent assistant messages in chronological order.
func CodexTail(path string, n int) ([]Turn, error) {
	if n <= 0 {
		n = -1
	}
	_, turns, err := codexHistory(path, n)
	return turns, err
}

// Keep these best-effort fields separate from worker activity.
func codexHistory(path string, n int) (int, []Turn, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, nil, err
	}
	for window := int64(tailWindow); ; window *= 4 {
		start := max(info.Size()-window, 0)
		if n < 0 {
			start = 0
		}
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return 0, nil, err
		}
		r := bufio.NewReader(f)
		if start > 0 {
			_, _ = r.ReadBytes('\n')
		}
		var tokens *int
		var turns []Turn
		for {
			line, err := r.ReadBytes('\n')
			if err == io.EOF {
				break
			}
			if err != nil {
				return 0, nil, err
			}
			if !bytes.Contains(line, []byte(`"event_msg"`)) {
				continue
			}
			var rec struct {
				Type    string
				Payload struct {
					Type, Message string
					Info          struct {
						Last struct {
							Total *int `json:"total_tokens"`
						} `json:"last_token_usage"`
					}
				}
			}
			if json.Unmarshal(line, &rec) != nil || rec.Type != "event_msg" {
				continue
			}
			p := rec.Payload
			if p.Type == "token_count" && p.Info.Last.Total != nil {
				tokens = p.Info.Last.Total
			}
			if n != 0 && p.Type == "agent_message" && strings.TrimSpace(p.Message) != "" {
				turns = append(turns, Turn{Role: "assistant", Text: strings.TrimSpace(p.Message)})
			}
		}
		if n == 0 && tokens != nil {
			return *tokens, nil, nil
		}
		if n > 0 && len(turns) >= n {
			return 0, turns[len(turns)-n:], nil
		}
		if start == 0 {
			return 0, turns, nil
		}
	}
}
