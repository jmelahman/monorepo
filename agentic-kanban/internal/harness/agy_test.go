package harness

import (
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
