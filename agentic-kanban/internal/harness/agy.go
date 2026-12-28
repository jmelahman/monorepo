package harness

import (
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// agyConversationsFor is where the Antigravity CLI keeps each conversation,
// as <id>.db, under stateHome or the host's home.
func agyConversationsFor(stateHome string) string {
	home := stateHomeDir(stateHome)
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
}

// AgyConversation returns the path of an Antigravity conversation's file, or
// "" when there's none.
func AgyConversation(id string) string { return AgyConversationFor("", id) }

// AgyConversationFor is AgyConversation against a restricted state home.
func AgyConversationFor(stateHome, id string) string {
	dir := agyConversationsFor(stateHome)
	if dir == "" || id == "" || strings.ContainsAny(id, `/\*?[`) {
		return ""
	}
	path := filepath.Join(dir, id+".db")
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// AgyIDs lists the Antigravity conversations saved so far.
func AgyIDs() map[string]bool { return AgyIDsFor("") }

// AgyIDsFor lists the Antigravity conversations saved in stateHome.
func AgyIDsFor(stateHome string) map[string]bool {
	ids := map[string]bool{}
	entries, _ := os.ReadDir(agyConversationsFor(stateHome))
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".db" {
			ids[strings.TrimSuffix(e.Name(), ".db")] = true
		}
	}
	return ids
}

// AgyNew returns the id of a conversation that isn't in before and was
// written at or after since, or "" when there's none yet. The CLI has no
// flag to name a new conversation, so a caller that starts one lists the
// ids first and finds the new one here afterwards. If several appeared, it
// picks the one written last: an agy the user started at the same moment
// could be taken for it.
func AgyNew(before map[string]bool, since time.Time) string {
	return AgyNewFor("", before, since)
}

// AgyNewFor is AgyNew against a restricted state home.
func AgyNewFor(stateHome string, before map[string]bool, since time.Time) string {
	entries, err := os.ReadDir(agyConversationsFor(stateHome))
	if err != nil {
		return ""
	}
	var id string
	var last time.Time
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".db")
		if e.IsDir() || filepath.Ext(e.Name()) != ".db" || before[name] {
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.ModTime().Before(since) {
			continue
		}
		if id == "" || fi.ModTime().After(last) {
			id, last = name, fi.ModTime()
		}
	}
	return id
}

// AgyContextTokens estimates the context size in tokens of an Antigravity
// conversation: the total text length of its user and assistant steps divided
// by four, as a floor.
func AgyContextTokens(path string) (int, error) {
	db, err := openAgyDB(path)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	rows, err := db.Query(`
		SELECT step_type, step_payload
		FROM steps
		WHERE step_type IN (14, 15)
		ORDER BY idx`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	chars := 0
	for rows.Next() {
		var stepType int
		var payload []byte
		if err := rows.Scan(&stepType, &payload); err != nil {
			return 0, err
		}
		if turn, ok := agyStepTurn(stepType, payload); ok {
			chars += len(turn.Text)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return chars / 4, nil
}

// AgyTail returns the last n user and assistant text messages of an
// Antigravity conversation. Antigravity's database stores each step as a
// protobuf payload in the steps table; user prompts live in step type 14
// (field 19, then field 2) and assistant replies in step type 15 (field 20,
// then field 1 or 8). Tool steps are left out.
func AgyTail(path string, n int) ([]Turn, error) {
	db, err := openAgyDB(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`
		SELECT step_type, step_payload
		FROM steps
		WHERE step_type IN (14, 15)
		ORDER BY idx DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var turns []Turn // newest first while collecting
	for rows.Next() {
		var stepType int
		var payload []byte
		if err := rows.Scan(&stepType, &payload); err != nil {
			return nil, err
		}
		turn, ok := agyStepTurn(stepType, payload)
		if !ok {
			continue
		}
		turns = append(turns, turn)
		if n > 0 && len(turns) >= n {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(turns)-1; i < j; i, j = i+1, j-1 {
		turns[i], turns[j] = turns[j], turns[i]
	}
	return turns, nil
}

func openAgyDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

type agyProtoField struct {
	num  int
	wire int
	data []byte
}

// agyProtoFields reads the length-delimited fields of a protobuf message,
// skipping scalar fields. A malformed message returns nil.
func agyProtoFields(b []byte) []agyProtoField {
	var fields []agyProtoField
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return nil
		}
		b = b[n:]
		num, wire := int(key>>3), int(key&7)
		if num == 0 {
			return nil
		}
		switch wire {
		case 0:
			_, m := binary.Uvarint(b)
			if m <= 0 {
				return nil
			}
			b = b[m:]
		case 1:
			if len(b) < 8 {
				return nil
			}
			b = b[8:]
		case 2:
			size, m := binary.Uvarint(b)
			if m <= 0 || size > uint64(len(b)-m) {
				return nil
			}
			b = b[m:]
			fields = append(fields, agyProtoField{num: num, wire: wire, data: b[:int(size)]})
			b = b[int(size):]
		case 5:
			if len(b) < 4 {
				return nil
			}
			b = b[4:]
		default:
			return nil
		}
	}
	return fields
}

func agyProtoBytes(b []byte, num int) []byte {
	for _, f := range agyProtoFields(b) {
		if f.num == num && f.wire == 2 {
			return f.data
		}
	}
	return nil
}

func agyStepTurn(stepType int, payload []byte) (Turn, bool) {
	switch stepType {
	case 14:
		msg := agyProtoBytes(payload, 19)
		text := strings.TrimSpace(string(agyProtoBytes(msg, 2)))
		if text == "" {
			return Turn{}, false
		}
		return Turn{Role: "user", Text: text}, true
	case 15:
		msg := agyProtoBytes(payload, 20)
		text := strings.TrimSpace(string(agyProtoBytes(msg, 1)))
		if text == "" {
			text = strings.TrimSpace(string(agyProtoBytes(msg, 8)))
		}
		if text == "" {
			return Turn{}, false
		}
		return Turn{Role: "assistant", Text: text}, true
	}
	return Turn{}, false
}

// AgyCommandModel reads the model selected by CommandWithModel. A prompt's
// value is data, never another flag.
func AgyCommandModel(cmd []string) string {
	if len(cmd) == 0 {
		return ""
	}
	agy := Get("agy")
	args := cmd[1:]
	if i := slices.Index(args, agy.PromptFlag); i >= 0 {
		args = args[:i]
	}
	if i := slices.Index(args, agy.ModelFlag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}
