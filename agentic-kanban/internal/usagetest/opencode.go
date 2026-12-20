package usagetest

import (
	"database/sql"
	"os"
	"path/filepath"

	"github.com/jmelahman/kanban/internal/usage"
)

// EmptyOpencodeDB prevents unrelated Insights requests from falling back to
// running opencode stats against a developer's CLI or a test's reviewer script.
func EmptyOpencodeDB(home string) error {
	path := usage.OpencodeDBPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE session_v2 (
 cost REAL, tokens_input INTEGER, tokens_output INTEGER, tokens_reasoning INTEGER,
 tokens_cache_read INTEGER, tokens_cache_write INTEGER, time_updated INTEGER)`)
	return err
}
