package harness

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// agyConversations is where the Antigravity CLI keeps each conversation, as
// <id>.db.
func agyConversations() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
}

// AgyConversation returns the path of an Antigravity conversation's file, or
// "" when there's none.
func AgyConversation(id string) string {
	dir := agyConversations()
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
func AgyIDs() map[string]bool {
	ids := map[string]bool{}
	entries, _ := os.ReadDir(agyConversations())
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
	entries, err := os.ReadDir(agyConversations())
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
