package harness

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func writeOpencodeSessionFixture(t *testing.T) (path, sessionID string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path = OpencodeDBPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`CREATE TABLE session_v2 (id text PRIMARY KEY)`,
		`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, data text NOT NULL)`,
		`CREATE TABLE session_part (message_id text NOT NULL, session_id text NOT NULL, ordinal integer NOT NULL, type text NOT NULL, data text NOT NULL)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	sessionID = "ses_test"
	if _, err := db.Exec(`INSERT INTO session_v2 (id) VALUES (?)`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO session_message VALUES
		('m1', ?, 'user', 1, '{"text":"hello"}'),
		('m2', ?, 'assistant', 2, '{}'),
		('m3', ?, 'assistant', 3, '{}'),
		('m4', ?, 'user', 4, '{"text":"again"}')`,
		sessionID, sessionID, sessionID, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO session_part VALUES
		('m2', ?, 0, 'reasoning', '{"text":"thinking"}'),
		('m2', ?, 1, 'text', '{"text":"hi there"}'),
		('m3', ?, 0, 'tool', '{"text":"tool output"}'),
		('m4', ?, 0, 'text', '{"text":"not this"}')`,
		sessionID, sessionID, sessionID, sessionID); err != nil {
		t.Fatal(err)
	}
	return path, sessionID
}

func TestOpencodeSessionAndTail(t *testing.T) {
	path, id := writeOpencodeSessionFixture(t)
	if got := OpencodeSession(id); got != path {
		t.Errorf("OpencodeSession(%q) = %q, want %q", id, got, path)
	}
	if got := OpencodeSession("ses_missing"); got != "" {
		t.Errorf("OpencodeSession(missing) = %q, want empty", got)
	}

	if tokens, err := OpencodeContextTokens(path, id); err != nil || tokens != 4 {
		t.Errorf("OpencodeContextTokens = (%d, %v), want (4, nil)", tokens, err)
	}

	turns, err := OpencodeTail(path, id, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 3 || turns[0].Text != "hello" || turns[1].Role != "assistant" ||
		turns[1].Text != "hi there" || turns[2].Text != "again" {
		t.Fatalf("OpencodeTail = %+v", turns)
	}
	turns, err = OpencodeTail(path, id, 1)
	if err != nil || len(turns) != 1 || turns[0].Text != "again" {
		t.Fatalf("OpencodeTail(n=1) = %+v, %v", turns, err)
	}

	// Tool-call-only messages can outnumber text turns many times over; the
	// tail must keep paging past them rather than stopping after a fixed
	// window.
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO session_message VALUES (?, ?, 'assistant', ?, '{}')`)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 300 {
		if _, err := stmt.Exec(fmt.Sprintf("tool-%d", i), id, 100+i); err != nil {
			t.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	turns, err = OpencodeTail(path, id, 1)
	if err != nil || len(turns) != 1 || turns[0].Text != "again" {
		t.Fatalf("OpencodeTail(n=1) after tool-only messages = %+v, %v", turns, err)
	}
	if tokens, err := OpencodeContextTokens(path, id); err != nil || tokens != 4 {
		t.Errorf("OpencodeContextTokens after tool-only messages = (%d, %v), want (4, nil)", tokens, err)
	}
}
