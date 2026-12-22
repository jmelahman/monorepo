package harness

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// UsageCall is what one model call used, as its harness logged it. The token
// counts don't overlap, except that Output includes Reasoning. Nothing of what
// was said is read.
type UsageCall struct {
	ID           string // unique within the harness
	Conversation string // the harness's id of the conversation, or of its parent
	At           time.Time
	Model        string // as the harness writes it, "" when it doesn't say
	Input        int64  // prompt tokens neither read from nor written to a cache
	CacheRead    int64
	CacheWrite   int64 // written to the cache, at the shorter lifetime if there are two
	// CacheWriteLong is what was written to it at the longer lifetime.
	CacheWriteLong int64
	Output         int64
	Reasoning      int64
	// Review marks a call by an automatic reviewer, which runs in the worker's
	// own worktree.
	Review bool
}

// Prompt is the size of the whole prompt, cached part included.
func (c UsageCall) Prompt() int64 {
	return c.Input + c.CacheRead + c.CacheWrite + c.CacheWriteLong
}

func closeRows(rows *sql.Rows) error {
	return errors.Join(rows.Err(), rows.Close())
}

// UniqueCalls sorts calls by time and drops repeats of an id. A resumed or
// forked conversation can start with a copy of the one before it.
func UniqueCalls(calls []UsageCall) []UsageCall {
	slices.SortStableFunc(calls, func(a, b UsageCall) int { return a.At.Compare(b.At) })
	seen := map[string]bool{}
	return slices.DeleteFunc(calls, func(c UsageCall) bool {
		if c.ID == "" {
			return false
		}
		again := seen[c.ID]
		seen[c.ID] = true
		return again
	})
}

var claudeProjectChars = regexp.MustCompile(`[^A-Za-z0-9]`)

// claudeProjectMax is where Claude Code cuts a project folder's name and adds a
// hash.
const claudeProjectMax = 200

// ClaudeConversationsIn lists the transcripts of Claude Code conversations
// started in dir or under it.
func ClaudeConversationsIn(stateHome string, env map[string]string, dir string) []string {
	state := ClaudeStateDir(stateHome, env)
	if state == "" || dir == "" {
		return nil
	}
	name := claudeProjectChars.ReplaceAllString(filepath.Clean(dir), "-")
	name = name[:min(len(name), claudeProjectMax)]
	files, _ := filepath.Glob(filepath.Join(state, "projects", name+"*", "*.jsonl"))
	// The name loses the difference between "/" and "-", so a sibling folder
	// can match too: the transcript says where it really ran.
	return slices.DeleteFunc(files, func(path string) bool { return !within(claudeCwd(path), dir) })
}

// claudeCwd is the folder a transcript's conversation started in.
func claudeCwd(path string) string {
	cwd := ""
	_ = eachLine(path, func(line []byte) bool {
		if bytes.Contains(line, []byte(`"cwd"`)) {
			var l struct {
				Cwd string `json:"cwd"`
			}
			_ = json.Unmarshal(line, &l)
			cwd = l.Cwd
		}
		return cwd == ""
	})
	return cwd
}

// ClaudeCalls reads the model calls of a transcript and of the subagents it
// started, whose own transcripts lie in a folder beside it. Claude Code writes
// one line per part of an answer, each repeating the answer's id and usage.
func ClaudeCalls(path string) ([]UsageCall, error) {
	id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	files := []string{path}
	_ = filepath.WalkDir(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents"), func(p string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() && filepath.Ext(p) == ".jsonl" {
			files = append(files, p)
		}
		return nil
	})
	var calls []UsageCall
	review := false
	for _, file := range files {
		at := map[string]int{}
		err := eachLine(file, func(raw []byte) bool {
			if !bytes.Contains(raw, []byte(`"usage"`)) {
				return true
			}
			var l struct {
				Type       string    `json:"type"`
				UUID       string    `json:"uuid"`
				Timestamp  time.Time `json:"timestamp"`
				Entrypoint string    `json:"entrypoint"`
				Message    struct {
					ID    string `json:"id"`
					Model string `json:"model"`
					Usage *struct {
						Input      int64 `json:"input_tokens"`
						CacheRead  int64 `json:"cache_read_input_tokens"`
						CacheWrite int64 `json:"cache_creation_input_tokens"`
						Output     int64 `json:"output_tokens"`
						Written    struct {
							Long int64 `json:"ephemeral_1h_input_tokens"`
						} `json:"cache_creation"`
					} `json:"usage"`
				} `json:"message"`
			}
			// "<synthetic>" is Claude Code's own text, not a model's.
			if json.Unmarshal(raw, &l) != nil || l.Type != "assistant" || l.Message.Usage == nil ||
				strings.HasPrefix(l.Message.Model, "<") {
				return true
			}
			// The automatic reviewer is `claude -p`; workers run in a terminal.
			review = review || l.Entrypoint == "sdk-cli"
			u := l.Message.Usage
			c := UsageCall{
				ID: l.Message.ID, Conversation: id, At: l.Timestamp, Model: l.Message.Model,
				Input: u.Input, CacheRead: u.CacheRead, Output: u.Output,
				CacheWrite: max(0, u.CacheWrite-u.Written.Long), CacheWriteLong: u.Written.Long,
			}
			if c.ID == "" {
				c.ID = l.UUID
			}
			if i, seen := at[c.ID]; seen && c.ID != "" {
				c.At = calls[i].At
				calls[i] = c
				return true
			}
			at[c.ID] = len(calls)
			calls = append(calls, c)
			return true
		})
		if err != nil {
			return nil, err
		}
	}
	for i := range calls {
		calls[i].Review = review
	}
	return UniqueCalls(calls), nil
}

// eachLine calls visit with each complete line of a file, however long, until
// it returns false.
func eachLine(path string, visit func([]byte) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256*1024)
	var long []byte
	for {
		part, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			long = append(long, part...)
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil // a last line still being written is left out
			}
			return err
		}
		line := part
		if len(long) > 0 {
			long = append(long, part...)
			line = long
		}
		if !visit(line) {
			return nil
		}
		long = long[:0]
	}
}

// OpencodeUsageScope picks the OpenCode sessions to read: those in Dir or under
// it, or one by its id. Sessions a chosen one started are included.
type OpencodeUsageScope struct{ Dir, SessionID string }

// OpencodeCalls reads the model calls of OpenCode sessions. Like OpencodeModels
// it opens the database read-only and reads only the session and message tables.
func OpencodeCalls(ctx context.Context, dbPath string, scope OpencodeUsageScope) ([]UsageCall, error) {
	dir := strings.TrimRight(scope.Dir, "/")
	if dbPath == "" || (dir == "" && scope.SessionID == "") {
		return nil, nil
	}
	if _, err := os.Stat(dbPath); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(dbPath), RawQuery: "mode=ro&_pragma=busy_timeout(2000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	// An answer that failed has no tokens, and wasn't billed.
	rows, err := db.QueryContext(ctx, `
WITH RECURSIVE picked(id, root) AS (
  SELECT id, id FROM session_v2
  WHERE CASE WHEN ?1 <> '' THEN id = ?1
    ELSE parent_id IS NULL AND (directory = ?2 OR substr(directory, 1, ?3) = ?4) END
  UNION
  SELECT s.id, p.root FROM session_v2 s JOIN picked p ON s.parent_id = p.id
)
SELECT m.id, p.root, m.time_created,
  COALESCE(json_extract(m.data,'$.model.providerID'),''), COALESCE(json_extract(m.data,'$.model.id'),''),
  COALESCE(json_extract(m.data,'$.agent'),'') = ?5,
  COALESCE(json_extract(m.data,'$.tokens.input'),0), COALESCE(json_extract(m.data,'$.tokens.cache.read'),0),
  COALESCE(json_extract(m.data,'$.tokens.cache.write'),0), COALESCE(json_extract(m.data,'$.tokens.output'),0),
  COALESCE(json_extract(m.data,'$.tokens.reasoning'),0)
FROM picked p JOIN session_message m ON m.session_id = p.id
WHERE m.type = 'assistant' AND json_type(m.data,'$.tokens') = 'object'
ORDER BY m.time_created, m.id`, scope.SessionID, dir, len(dir)+1, dir+"/", OpencodeReviewerAgent)
	if err != nil {
		return nil, err
	}
	var calls []UsageCall
	reviews := map[string]bool{}
	for rows.Next() {
		var c UsageCall
		var ms int64
		var provider string
		if err := rows.Scan(&c.ID, &c.Conversation, &ms, &provider, &c.Model, &c.Review,
			&c.Input, &c.CacheRead, &c.CacheWrite, &c.Output, &c.Reasoning); err != nil {
			rows.Close()
			return nil, err
		}
		c.At = time.UnixMilli(ms)
		if provider != "" && c.Model != "" {
			c.Model = provider + "/" + c.Model
		}
		// OpenCode counts reasoning beside the output, not in it.
		c.Output += c.Reasoning
		reviews[c.Conversation] = reviews[c.Conversation] || c.Review
		calls = append(calls, c)
	}
	// A reviewer's helper has an agent name of its own.
	for i := range calls {
		calls[i].Review = reviews[calls[i].Conversation]
	}
	return calls, closeRows(rows)
}

// CodexRolloutsIn lists the Codex rollouts started in dir or under it.
func CodexRolloutsIn(codexHome, dir string) []string {
	var out []string
	if codexHome == "" || dir == "" {
		return nil
	}
	_ = filepath.WalkDir(filepath.Join(codexHome, "sessions"), func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() && filepath.Ext(path) == ".jsonl" {
			if _, cwd := CodexRolloutHeader(path); cwd != "" && within(cwd, dir) {
				out = append(out, path)
			}
		}
		return nil
	})
	return out
}

// CodexRolloutFor finds the rollout of a Codex conversation, or "".
func CodexRolloutFor(codexHome, id string) string {
	if codexHome == "" || id == "" || strings.ContainsAny(id, `/\*?[`) {
		return ""
	}
	files, _ := filepath.Glob(filepath.Join(codexHome, "sessions", "*", "*", "*", "rollout-*-"+id+".jsonl"))
	if len(files) == 0 {
		return ""
	}
	return files[0]
}

// CodexCalls reads the turns of a Codex rollout. Codex is counted by the turn,
// not the call, so a turn is one UsageCall.
func CodexCalls(path string) ([]UsageCall, error) {
	turns, err := ReadCodexRollout(path)
	if err != nil {
		return nil, err
	}
	var calls []UsageCall
	for _, t := range turns {
		if !t.Usage.Known() {
			continue
		}
		id := t.TurnID
		if t.TurnIDIsFallback {
			id = t.RolloutID + ":" + id // as worker_turns has it
		}
		c := CodexCall(t.SessionID, id, t.Model, t.Usage)
		if t.StartedAt != nil {
			c.At = *t.StartedAt
		} else if t.EndedAt != nil {
			c.At = *t.EndedAt
		}
		calls = append(calls, c)
	}
	return calls, nil
}

// CodexCall turns one turn's Codex counts, where the cached parts are inside
// the input, into a UsageCall without a time.
func CodexCall(conversation, id, model string, u CodexTokenUsage) UsageCall {
	n := func(v *int64) int64 {
		if v == nil {
			return 0
		}
		return *v
	}
	return UsageCall{
		ID: id, Conversation: conversation, Model: model,
		Input:     max(0, n(u.Input)-n(u.CachedInput)-n(u.CacheWriteInput)),
		CacheRead: n(u.CachedInput), CacheWrite: n(u.CacheWriteInput),
		Output: n(u.Output), Reasoning: n(u.Reasoning),
	}
}
