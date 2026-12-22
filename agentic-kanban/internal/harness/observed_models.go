package harness

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FormatOpencodeModel joins an OpenCode model and variant as "model#variant",
// leaving out the default variant.
func FormatOpencodeModel(model, variant string) string {
	model, variant = strings.TrimSpace(model), strings.TrimSpace(variant)
	if model == "" || variant == "" || variant == "default" || strings.ContainsRune(model, '#') {
		return model
	}
	return model + "#" + variant
}

// OpencodeModels returns the models that answered in OpenCode's top-level
// sessions at dir or under it between since and until, in the order they last
// answered. Auto-review's own sessions run in the worker's worktree, so they are
// left out by their agent. It opens the database read-only and reads only the session and
// message tables: never the account, credential or control ones.
func OpencodeModels(ctx context.Context, dbPath, dir string, since, until time.Time) ([]string, error) {
	if dir = strings.TrimRight(dir, "/"); dbPath == "" || dir == "" {
		return nil, nil
	}
	if _, err := os.Stat(dbPath); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(dbPath), RawQuery: "mode=ro&_pragma=busy_timeout(2000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `
SELECT COALESCE(json_extract(m.data,'$.model.providerID'),''), COALESCE(json_extract(m.data,'$.model.id'),''),
  COALESCE(json_extract(m.data,'$.model.variant'),'')
FROM session_message m JOIN session_v2 s ON s.id=m.session_id
WHERE s.parent_id IS NULL AND (s.directory = ?1 OR substr(s.directory, 1, ?2) = ?3)
  AND m.type='assistant' AND m.time_created BETWEEN ?4 AND ?5
  AND COALESCE(json_extract(m.data,'$.agent'),'') <> ?6
GROUP BY 1, 2, 3 ORDER BY MAX(m.time_created)`, dir, len(dir)+1, dir+"/", since.UnixMilli(), until.UnixMilli(), OpencodeReviewerAgent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var provider, model, variant string
		if err := rows.Scan(&provider, &model, &variant); err != nil {
			return nil, err
		}
		if model == "" {
			continue
		}
		if provider != "" {
			model = provider + "/" + model
		}
		out = append(out, FormatOpencodeModel(model, variant))
	}
	return out, rows.Err()
}

// ClaudeModels returns the models that answered in a Claude Code transcript
// between since and until, in the order they last answered. Subagents, which
// may run on another model, are left out.
func ClaudeModels(path string, since, until time.Time) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		if !bytes.Contains(sc.Bytes(), []byte(`"model"`)) {
			continue
		}
		var line struct {
			Type        string    `json:"type"`
			Timestamp   time.Time `json:"timestamp"`
			IsSidechain bool      `json:"isSidechain"`
			Message     struct {
				Model string `json:"model"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil || line.Type != "assistant" || line.IsSidechain ||
			line.Message.Model == "" || strings.HasPrefix(line.Message.Model, "<") ||
			line.Timestamp.Before(since) || line.Timestamp.After(until) {
			continue
		}
		out = moveToEnd(out, line.Message.Model)
	}
	return out, sc.Err()
}

// moveToEnd puts s last in list, adding it if it isn't there.
func moveToEnd(list []string, s string) []string {
	if n := len(list); n > 0 && list[n-1] == s {
		return list
	}
	kept := list[:0:0]
	for _, v := range list {
		if v != s {
			kept = append(kept, v)
		}
	}
	return append(kept, s)
}
