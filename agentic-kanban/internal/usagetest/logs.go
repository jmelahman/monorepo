package usagetest

import (
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/usage"
)

// Call is one made-up model call. The counts don't overlap, except that Output
// includes Reasoning.
type Call struct {
	ID    string
	At    time.Time
	Model string

	Input, CacheRead, CacheWrite, CacheWriteLong, Output, Reasoning int64
}

// Logs writes made-up logs of each harness under Home, in the shape the
// harnesses give them.
type Logs struct {
	T    *testing.T
	Home string
}

func (l Logs) check(err error) {
	l.T.Helper()
	if err != nil {
		l.T.Fatal(err)
	}
}

func (l Logs) append(path string, lines ...any) {
	l.T.Helper()
	l.check(os.MkdirAll(filepath.Dir(path), 0o700))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	l.check(err)
	enc := json.NewEncoder(f)
	for _, line := range lines {
		l.check(enc.Encode(line))
	}
	l.check(f.Close())
}

type object = map[string]any

// Claude appends to the transcript of a conversation in dir, and returns its
// path. Like Claude Code it writes each answer on two lines with the same id
// and usage. A non-empty agent makes it a subagent's transcript; headless is
// how the automatic reviewer runs.
func (l Logs) Claude(dir, session, agent string, headless bool, calls ...Call) string {
	l.T.Helper()
	project := filepath.Join(l.Home, ".claude", "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(dir, "-"))
	path := filepath.Join(project, session+".jsonl")
	if agent != "" {
		path = filepath.Join(project, session, "subagents", "agent-"+agent+".jsonl")
	}
	entrypoint := "cli"
	if headless {
		entrypoint = "sdk-cli"
	}
	l.append(path, object{"type": "user", "cwd": dir, "sessionId": session, "entrypoint": entrypoint})
	for _, c := range calls {
		line := object{
			"type": "assistant", "cwd": dir, "sessionId": session, "entrypoint": entrypoint, "timestamp": c.At.UTC(),
			"message": object{"id": c.ID, "model": c.Model, "usage": object{
				"input_tokens": c.Input, "cache_read_input_tokens": c.CacheRead,
				"cache_creation_input_tokens": c.CacheWrite + c.CacheWriteLong,
				"cache_creation":              object{"ephemeral_5m_input_tokens": c.CacheWrite, "ephemeral_1h_input_tokens": c.CacheWriteLong},
				"output_tokens":               c.Output,
			}},
		}
		l.append(path, line, line)
	}
	return path
}

func (l Logs) exec(path string, run func(db *sql.DB)) {
	l.T.Helper()
	l.check(os.MkdirAll(filepath.Dir(path), 0o700))
	db, err := sql.Open("sqlite", path)
	l.check(err)
	defer db.Close()
	run(db)
}

// Opencode adds a session in dir, with what agent answered in it. parent is the
// session that started it, "" for none. Models are "provider/model".
func (l Logs) Opencode(dir, session, parent, agent string, calls ...Call) {
	l.T.Helper()
	l.exec(usage.OpencodeDBPath(l.Home), func(db *sql.DB) {
		_, err := db.Exec(`CREATE TABLE IF NOT EXISTS session_v2 (id TEXT PRIMARY KEY, parent_id TEXT, directory TEXT NOT NULL,
  cost REAL, tokens_input INTEGER, tokens_output INTEGER, tokens_reasoning INTEGER, tokens_cache_read INTEGER,
  tokens_cache_write INTEGER, time_updated INTEGER);
CREATE TABLE IF NOT EXISTS session_message (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, type TEXT NOT NULL,
  time_created INTEGER NOT NULL, data TEXT NOT NULL)`)
		l.check(err)
		_, err = db.Exec(`INSERT INTO session_v2 (id, parent_id, directory) VALUES (?, NULLIF(?,''), ?)`, session, parent, dir)
		l.check(err)
		for _, c := range calls {
			provider, model := filepath.Split(c.Model)
			data, err := json.Marshal(object{
				"agent": agent, "model": object{"providerID": filepath.Clean(provider), "id": model},
				"tokens": object{
					"input": c.Input, "output": c.Output - c.Reasoning, "reasoning": c.Reasoning,
					"cache": object{"read": c.CacheRead, "write": c.CacheWrite},
				},
			})
			l.check(err)
			_, err = db.Exec(`INSERT INTO session_message VALUES (?, ?, 'assistant', ?, ?)`, c.ID, session, c.At.UnixMilli(), data)
			l.check(err)
		}
	})
}

func number(field, v uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(nil, field<<3), v)
}

func message(field uint64, parts ...[]byte) []byte {
	var body []byte
	for _, p := range parts {
		body = append(body, p...)
	}
	return append(binary.AppendUvarint(binary.AppendUvarint(nil, field<<3|2), uint64(len(body))), body...)
}

// Agy saves an Antigravity conversation in dir.
func (l Logs) Agy(dir, id string, calls ...Call) {
	l.T.Helper()
	base := filepath.Join(l.Home, ".gemini", "antigravity-cli")
	l.exec(filepath.Join(base, "conversation_summaries.db"), func(db *sql.DB) {
		_, err := db.Exec(`CREATE TABLE IF NOT EXISTS conversation_summaries (conversation_id TEXT PRIMARY KEY, workspace_uris TEXT)`)
		l.check(err)
		_, err = db.Exec(`INSERT INTO conversation_summaries VALUES (?, ?)`, id, fmt.Sprintf(`["file://%s"]`, dir))
		l.check(err)
	})
	l.exec(filepath.Join(base, "conversations", id+".db"), func(db *sql.DB) {
		_, err := db.Exec(`CREATE TABLE steps (idx INTEGER PRIMARY KEY, metadata BLOB);
CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB)`)
		l.check(err)
		for i, c := range calls {
			_, err := db.Exec(`INSERT INTO steps VALUES (?, ?)`, i, message(1, number(1, uint64(c.At.Unix()))))
			l.check(err)
			blob := message(1,
				message(4, number(1, 1318), number(2, uint64(c.Input)), number(5, uint64(c.CacheRead)), number(6, 24),
					number(9, uint64(c.Reasoning)), number(10, uint64(c.Output-c.Reasoning))),
				message(19, []byte(c.Model)))
			_, err = db.Exec(`INSERT INTO gen_metadata VALUES (?, ?)`, i, append(blob, message(2, binary.AppendUvarint(nil, uint64(i)))...))
			l.check(err)
		}
	})
}

// Codex writes the rollout of a conversation in dir, with one turn per call.
func (l Logs) Codex(dir, id string, calls ...Call) string {
	l.T.Helper()
	at := calls[0].At.UTC()
	path := filepath.Join(l.Home, ".codex", "sessions", at.Format("2006/01/02"), "rollout-"+at.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
	event := func(at time.Time, payload object) object {
		return object{"timestamp": at.UTC(), "type": "event_msg", "payload": payload}
	}
	l.append(path, object{"timestamp": at, "type": "session_meta", "payload": object{"id": id, "cwd": dir}})
	var total object
	var in, cached, out, reasoning int64
	for _, c := range calls {
		in, cached = in+c.Input+c.CacheRead, cached+c.CacheRead
		out, reasoning = out+c.Output, reasoning+c.Reasoning
		total = object{
			"input_tokens": in, "cached_input_tokens": cached, "output_tokens": out,
			"reasoning_output_tokens": reasoning, "total_tokens": in + out,
		}
		last := object{
			"input_tokens": c.Input + c.CacheRead, "cached_input_tokens": c.CacheRead, "output_tokens": c.Output,
			"reasoning_output_tokens": c.Reasoning, "total_tokens": c.Input + c.CacheRead + c.Output,
		}
		l.append(path,
			event(c.At, object{"type": "task_started", "turn_id": c.ID}),
			object{"timestamp": c.At.UTC(), "type": "turn_context", "payload": object{"turn_id": c.ID, "cwd": dir, "model": c.Model}},
			event(c.At.Add(time.Second), object{"type": "token_count", "info": object{"total_token_usage": total, "last_token_usage": last}}),
			event(c.At.Add(2*time.Second), object{"type": "task_complete", "turn_id": c.ID}))
	}
	return path
}
