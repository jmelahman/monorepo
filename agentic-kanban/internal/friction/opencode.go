package friction

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// maxOpencodeRows caps how many parts and messages ReadOpencode reads per
// session: the newest ones, the counterpart of MaxLogBytes for a database.
const maxOpencodeRows = 20000

var opencodeDeniedRE = regexp.MustCompile(`(?i)permission|rejected|denied by (the )?user`)

// openOpencodeDB opens OpenCode's database read-only.
func openOpencodeDB(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&_pragma=busy_timeout(2000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// OpencodeSessions returns the ids of the top-level OpenCode sessions whose
// directory is dir or under it, newest first.
func OpencodeSessions(ctx context.Context, dbPath, dir string) ([]string, error) {
	db, err := openOpencodeDB(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	dir = strings.TrimRight(dir, "/")
	rows, err := db.QueryContext(ctx, `SELECT id FROM session_v2
  WHERE parent_id IS NULL AND (directory = ? OR substr(directory, 1, ?) = ?)
  ORDER BY time_created DESC,id LIMIT 50`, dir, len(dir)+1, dir+"/")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ReadOpencode reads the given sessions from OpenCode's database at dbPath,
// read-only: tool parts become tool events, user and finished assistant
// messages prompts and replies, compaction messages compactions and failed
// idle messages errors.
func ReadOpencode(ctx context.Context, dbPath string, sessionIDs []string) (Trace, error) {
	t := Trace{Harness: "opencode"}
	db, err := openOpencodeDB(dbPath)
	if err != nil {
		return t, err
	}
	defer db.Close()
	budget := MaxLogBytes
	for _, id := range sessionIDs {
		if budget <= 0 {
			break
		}
		t.Sources = append(t.Sources, "opencode:"+id)
		if err := readOpencodeSession(ctx, db, id, &t, &budget); err != nil {
			return t, fmt.Errorf("opencode session %s: %w", id, err)
		}
	}
	sortEvents(t.Events)
	return t, nil
}

func readOpencodeSession(ctx context.Context, db *sql.DB, id string, t *Trace, budget *int) error {
	parts, err := db.QueryContext(ctx, `SELECT id, time_created, substr(CAST(data AS BLOB),1,?) FROM (
  SELECT message_id || ':' || ordinal AS id, time_created, data FROM session_part
  WHERE session_id = ? AND type = 'tool' ORDER BY time_created DESC,message_id DESC,ordinal DESC LIMIT ?)`, maxLine, id, maxOpencodeRows+1)
	if err != nil {
		return err
	}
	n := 0
	for parts.Next() {
		var pid string
		var created int64
		var data string
		if err := parts.Scan(&pid, &created, &data); err != nil {
			parts.Close()
			return err
		}
		*budget -= len(data)
		if n++; n > maxOpencodeRows || *budget < 0 {
			t.Truncated = true
			break
		}
		if ev, ok := opencodeTool(pid, created, data); ok {
			t.Events = append(t.Events, ev)
		}
	}
	parts.Close()
	if err := parts.Err(); err != nil {
		return err
	}

	msgs, err := db.QueryContext(ctx, `SELECT id, type, time_created, substr(CAST(data AS BLOB),1,?) FROM session_message
  WHERE session_id = ? AND type IN ('user', 'assistant', 'compaction', 'idle')
  ORDER BY time_created DESC,id DESC LIMIT ?`, maxLine, id, maxOpencodeRows)
	if err != nil {
		return err
	}
	defer msgs.Close()
	for msgs.Next() {
		var mid, typ, data string
		var created int64
		if err := msgs.Scan(&mid, &typ, &created, &data); err != nil {
			return err
		}
		*budget -= len(data)
		if *budget < 0 {
			t.Truncated = true
			break
		}
		at := time.UnixMilli(created).UTC()
		here := "opencode:" + mid
		switch typ {
		case "user":
			t.Events = append(t.Events, Event{Kind: KindPrompt, At: at, Ref: here})
		case "compaction":
			t.Events = append(t.Events, Event{Kind: KindCompaction, At: at, Ref: here})
		case "assistant", "idle":
			var m struct {
				Finish  string `json:"finish"`
				Outcome string `json:"outcome"`
				Error   *struct {
					Message string `json:"message"`
				} `json:"error"`
				Tokens *struct {
					Input, Output, Reasoning int64
					Cache                    struct{ Read, Write int64 }
				} `json:"tokens"`
			}
			if json.Unmarshal([]byte(data), &m) != nil {
				continue
			}
			if m.Tokens != nil {
				t.TokenRef = here
				t.Tokens += m.Tokens.Input + m.Tokens.Output + m.Tokens.Reasoning + m.Tokens.Cache.Read + m.Tokens.Cache.Write
			}
			switch {
			case typ == "idle" && m.Outcome == "failed":
				msg := ""
				if m.Error != nil {
					msg = m.Error.Message
				}
				t.Events = append(t.Events, Event{Kind: KindError, At: at, Ref: here, Excerpt: excerpt(firstNonEmpty(msg, "failed"))})
			case typ == "assistant" && m.Finish == "stop":
				t.Events = append(t.Events, Event{Kind: KindReply, At: at, Ref: here})
			}
		}
	}
	return msgs.Err()
}

// opencodeTool turns one tool part into an event.
func opencodeTool(pid string, created int64, data string) (Event, bool) {
	var p struct {
		Name  string         `json:"name"`
		Tool  string         `json:"tool"`
		Time  *opencodeTimes `json:"time"`
		State struct {
			Status string `json:"status"`
			Input  struct {
				Command  string `json:"command"`
				FilePath string `json:"filePath"`
				Path     string `json:"path"`
			} `json:"input"`
			Metadata struct {
				Exit   *int   `json:"exit"`
				Output string `json:"output"`
				Files  []struct {
					File string `json:"file"`
				} `json:"files"`
			} `json:"metadata"`
			Error   json.RawMessage `json:"error"`
			Time    *opencodeTimes  `json:"time"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Output string `json:"output"`
		} `json:"state"`
	}
	if json.Unmarshal([]byte(data), &p) != nil {
		return Event{}, false
	}
	st := p.State
	if st.Status == "running" || st.Status == "pending" || st.Status == "streaming" {
		return Event{}, false
	}
	ev := Event{Kind: KindTool, At: time.UnixMilli(created).UTC(), Ref: "opencode:" + pid, Tool: firstNonEmpty(p.Name, p.Tool)}
	times := p.Time
	if times == nil {
		times = st.Time
	}
	if times != nil {
		if times.Created > 0 {
			ev.At = time.UnixMilli(times.Created).UTC()
		}
		start := max(times.Ran, times.Start, times.Created)
		if end := max(times.Completed, times.End); end > start && start > 0 {
			ev.Duration = time.Duration(end-start) * time.Millisecond
		}
	}
	ev.Command = normCommand(st.Input.Command)
	switch ev.Tool {
	case "edit", "write", "patch", "multiedit":
		for _, f := range st.Metadata.Files {
			if f.File != "" {
				ev.Files = append(ev.Files, f.File)
			}
		}
		if len(ev.Files) == 0 {
			if f := firstNonEmpty(st.Input.FilePath, st.Input.Path); f != "" {
				ev.Files = []string{f}
			}
		}
	}
	ev.ExitCode = st.Metadata.Exit
	var out []string
	for _, c := range st.Content {
		if c.Type == "text" {
			out = append(out, c.Text)
		}
	}
	output := firstNonEmpty(strings.Join(out, "\n"), st.Output, st.Metadata.Output)
	errText := opencodeErrorText(st.Error)
	ev.Failed = st.Status == "error" || (ev.ExitCode != nil && *ev.ExitCode != 0)
	ev.Denied = st.Status == "error" && opencodeDeniedRE.MatchString(errText)
	ev.Conflict = hasConflict(ev.Command, output)
	if ev.Failed || ev.Conflict {
		ev.Excerpt = excerpt(firstNonEmpty(errText, output))
	}
	return ev, true
}

type opencodeTimes struct {
	Created, Ran, Completed, Start, End int64
}

func opencodeErrorText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var e struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &e)
	return e.Message
}

// sortEvents orders events by time, keeping log order for equal times.
func sortEvents(evs []Event) {
	slices.SortStableFunc(evs, func(a, b Event) int { return a.At.Compare(b.At) })
}
