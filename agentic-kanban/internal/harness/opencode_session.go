package harness

import (
	"database/sql"
	"encoding/json"
	"fmt"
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

// OpencodeDBPathFor maps OpenCode's host database path into a restricted
// sandbox's dedicated state home.
func OpencodeDBPathFor(stateHome string) string {
	path := OpencodeDBPath()
	if stateHome == "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	home = filepath.Clean(home)
	clean := filepath.Clean(path)
	if rel, ok := strings.CutPrefix(clean, home+string(filepath.Separator)); ok {
		return filepath.Join(stateHome, rel)
	}
	return path
}

// OpencodeSession returns the path of OpenCode's local database when it holds
// this session, or "" when there's none.
func OpencodeSession(id string) string { return OpencodeSessionFor("", id) }

// OpencodeSessionFor is OpencodeSession against a restricted state home.
func OpencodeSessionFor(stateHome, id string) string {
	if id == "" {
		return ""
	}
	path := OpencodeDBPathFor(stateHome)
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

// OpencodeContextTokens estimates the context size in tokens of an OpenCode
// session: the total text length of its user and assistant messages divided by
// four, as a floor. Tool calls and reasoning parts are left out, matching
// OpencodeTail.
func OpencodeContextTokens(path, sessionID string) (int, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	rows, err := db.Query(`
		SELECT id, type, data
		FROM session_message
		WHERE session_id = ? AND type IN ('user', 'assistant')`, sessionID)
	if err != nil {
		return 0, err
	}
	assistantFallback := map[string]int{}
	var assistantIDs []string
	chars := 0
	for rows.Next() {
		var id, typ, data string
		if err := rows.Scan(&id, &typ, &data); err != nil {
			rows.Close()
			return 0, err
		}
		switch typ {
		case "user":
			chars += len(messageText(data))
		case "assistant":
			assistantFallback[id] = len(messageText(data))
			assistantIDs = append(assistantIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	partChars := map[string]int{}
	partCount := map[string]int{}
	rows, err = db.Query(`
		SELECT p.message_id, p.data
		FROM session_part p
		JOIN session_message m ON m.id = p.message_id AND m.session_id = p.session_id
		WHERE p.session_id = ? AND m.type = 'assistant' AND p.type = 'text'
		ORDER BY p.message_id, p.ordinal`, sessionID)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			rows.Close()
			return 0, err
		}
		text := messageText(data)
		if text == "" {
			continue
		}
		if partCount[id] > 0 {
			partChars[id] += 2 // OpencodeTail joins parts with a blank line.
		}
		partChars[id] += len(text)
		partCount[id]++
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	for _, id := range assistantIDs {
		if partCount[id] > 0 {
			chars += partChars[id]
		} else {
			chars += assistantFallback[id]
		}
	}
	return chars / 4, nil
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

	type message struct {
		id, typ, data string
		seq           int64
	}
	const batchSize = 256
	var (
		turns       []Turn // newest first while collecting
		haveLastSeq bool
		lastSeq     int64
	)
	for {
		query := `
			SELECT id, type, data, seq
			FROM session_message
			WHERE session_id = ?`
		args := []any{sessionID}
		if haveLastSeq {
			query += ` AND seq < ?`
			args = append(args, lastSeq)
		}
		query += ` ORDER BY seq DESC LIMIT ?`
		args = append(args, batchSize)

		rows, err := db.Query(query, args...)
		if err != nil {
			return nil, err
		}
		var msgs []message
		for rows.Next() {
			var m message
			if err := rows.Scan(&m.id, &m.typ, &m.data, &m.seq); err != nil {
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
		if len(msgs) == 0 {
			break
		}
		lastSeq, haveLastSeq = msgs[len(msgs)-1].seq, true

		// Assistant text lives in session_part rows, one or more per message.
		parts := map[string][]string{}
		var ids []string
		for _, m := range msgs {
			if m.typ == "assistant" {
				ids = append(ids, m.id)
			}
		}
		if len(ids) > 0 {
			placeholders := make([]string, len(ids))
			partArgs := []any{sessionID}
			for i, id := range ids {
				placeholders[i] = "?"
				partArgs = append(partArgs, id)
			}
			rows, err = db.Query(fmt.Sprintf(`
				SELECT p.message_id, p.data
				FROM session_part p
				WHERE p.session_id = ? AND p.type = 'text'
				  AND p.message_id IN (%s)
				ORDER BY p.ordinal`, strings.Join(placeholders, ",")), partArgs...)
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
		}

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
			if n > 0 && len(turns) >= n {
				break
			}
		}
		if n > 0 && len(turns) >= n {
			break
		}
		if len(msgs) < batchSize {
			break
		}
	}

	if n > 0 && len(turns) > n {
		turns = turns[:n]
	}
	for i, j := 0, len(turns)-1; i < j; i, j = i+1, j-1 {
		turns[i], turns[j] = turns[j], turns[i]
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
