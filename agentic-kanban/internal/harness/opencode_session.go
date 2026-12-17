package harness

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// OpencodeDBPath returns OpenCode's local SQLite database path, honoring
// XDG_DATA_HOME.
func OpencodeDBPath() string {
	home, _ := os.UserHomeDir()
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataHome, "opencode", "opencode.db")
}

// OpencodeSession returns the path of OpenCode's local database when it holds
// this session, or "" when there's none.
func OpencodeSession(id string) string {
	if id == "" {
		return ""
	}
	path := OpencodeDBPath()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return ""
	}
	defer db.Close()
	var one int
	if err := db.QueryRow(`SELECT 1 FROM session_v2 WHERE id = ? LIMIT 1`, id).Scan(&one); err != nil {
		return ""
	}
	return path
}

// OpencodeTail returns the last n user and assistant text messages of an
// OpenCode session stored in path. Tool calls and reasoning parts are left
// out.
func OpencodeTail(path, sessionID string, n int) ([]Turn, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	limit := n * 20
	if n <= 0 {
		limit = 10000
	} else if limit < 100 {
		limit = 100
	}
	rows, err := db.Query(`
		SELECT id, type, data
		FROM session_message
		WHERE session_id = ?
		ORDER BY seq DESC
		LIMIT ?`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	type message struct {
		id, typ, data string
	}
	var msgs []message
	for rows.Next() {
		var m message
		if err := rows.Scan(&m.id, &m.typ, &m.data); err != nil {
			rows.Close()
			return nil, err
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}

	// Assistant text lives in session_part rows, one or more per message.
	parts := map[string][]string{}
	rows, err = db.Query(`
		SELECT p.message_id, p.data
		FROM session_part p
		JOIN session_message m ON m.id = p.message_id AND m.session_id = p.session_id
		WHERE p.session_id = ? AND p.type = 'text'
		ORDER BY m.seq, p.ordinal`, sessionID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			rows.Close()
			return nil, err
		}
		if text := messageText(data); text != "" {
			parts[id] = append(parts[id], text)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	var turns []Turn
	for _, m := range msgs {
		if m.typ != "user" && m.typ != "assistant" {
			continue
		}
		text := messageText(m.data)
		if m.typ == "assistant" && len(parts[m.id]) > 0 {
			text = strings.Join(parts[m.id], "\n\n")
		}
		if text != "" {
			turns = append(turns, Turn{Role: m.typ, Text: text})
		}
	}
	if n > 0 && len(turns) > n {
		turns = turns[len(turns)-n:]
	}
	return turns, nil
}

// messageText extracts text from an OpenCode message or part's JSON data.
func messageText(data string) string {
	var doc struct {
		Text    string `json:"text"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal([]byte(data), &doc) != nil {
		return ""
	}
	if strings.TrimSpace(doc.Text) != "" {
		return strings.TrimSpace(doc.Text)
	}
	var texts []string
	for _, c := range doc.Content {
		if c.Type == "" || c.Type == "text" {
			if t := strings.TrimSpace(c.Text); t != "" {
				texts = append(texts, t)
			}
		}
	}
	return strings.Join(texts, "\n\n")
}
