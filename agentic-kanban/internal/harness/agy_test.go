package harness

import (
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAgyNewFindsTheConversationStartedAfterTheSnapshot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(id string) {
		if err := os.WriteFile(filepath.Join(dir, id+".db"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("old")
	before, since := AgyIDs(), time.Now().Add(-time.Second)
	if got := AgyNew(before, since); got != "" {
		t.Fatalf("before agy starts: got %q, want none", got)
	}
	write("new")
	if got := AgyNew(before, since); got != "new" {
		t.Fatalf("got %q, want new", got)
	}
	if AgyConversation("new") == "" || AgyConversation("missing") != "" || AgyConversation("../x") != "" {
		t.Fatal("AgyConversation should find only saved conversations by plain id")
	}
}

func agyTestField(num int, payload []byte) []byte {
	out := binary.AppendUvarint(nil, uint64(num<<3|2))
	out = binary.AppendUvarint(out, uint64(len(payload)))
	return append(out, payload...)
}

func TestAgyContextTokensAndTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conv.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`CREATE TABLE steps (idx integer PRIMARY KEY, step_type integer NOT NULL, step_payload blob NOT NULL)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	user := agyTestField(19, agyTestField(2, []byte("hello agy")))
	assistant := agyTestField(20, agyTestField(1, []byte("hi back to you")))
	thoughtOnly := agyTestField(20, agyTestField(3, []byte("thinking only")))
	if _, err := db.Exec(`INSERT INTO steps VALUES
		(0, 14, ?),
		(1, 15, ?),
		(2, 15, ?)`, user, assistant, thoughtOnly); err != nil {
		t.Fatal(err)
	}

	if tokens, err := AgyContextTokens(path); err != nil || tokens != 5 {
		t.Errorf("AgyContextTokens = (%d, %v), want (5, nil)", tokens, err)
	}
	turns, err := AgyTail(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || turns[0].Role != "user" || turns[0].Text != "hello agy" ||
		turns[1].Role != "assistant" || turns[1].Text != "hi back to you" {
		t.Fatalf("AgyTail = %+v", turns)
	}
	turns, err = AgyTail(path, 1)
	if err != nil || len(turns) != 1 || turns[0].Text != "hi back to you" {
		t.Fatalf("AgyTail(n=1) = %+v, %v", turns, err)
	}
}
