package harness

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ClaudeTranscript returns the path of Claude Code's saved conversation with
// this id under ~/.claude/projects, or "" if there is none.
func ClaudeTranscript(id string) string { return ClaudeTranscriptFor("", nil, id) }

// ClaudeTranscriptFor is ClaudeTranscript against a sandbox's effective
// Claude config directory: stateHome and env select the restricted profile's
// dedicated state (honoring sandbox CLAUDE_CONFIG_DIR overrides), while an
// empty stateHome reads the host's ~/.claude.
func ClaudeTranscriptFor(stateHome string, env map[string]string, id string) string {
	dir := ClaudeStateDir(stateHome, env)
	if dir == "" || id == "" || strings.ContainsAny(id, `/\*?[`) {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
	if len(matches) == 0 {
		return ""
	}
	return matches[0]
}

// Turn is one message of a conversation, reduced to its text.
type Turn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// ClaudeTail returns the last n messages of a Claude Code transcript that
// carry text: the prompts the agent was given and what it said back. Tool
// calls and their results are left out. It reads only the end of a long
// transcript, going further back until it has n messages.
func ClaudeTail(path string, n int) ([]Turn, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	for window := int64(tailWindow); ; window *= 4 {
		start := max(fi.Size()-window, 0)
		if n <= 0 {
			start = 0
		}
		turns, err := readTurns(f, start)
		if err != nil {
			return nil, err
		}
		if start == 0 || len(turns) >= n {
			if n > 0 && len(turns) > n {
				turns = turns[len(turns)-n:]
			}
			return turns, nil
		}
	}
}

// tailWindow is how much of a transcript's end ClaudeTail reads first.
var tailWindow = 2 << 20

// readTurns reads the turns of a transcript from offset start, skipping the
// partial line it lands in.
func readTurns(f *os.File, start int64) ([]Turn, error) {
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	var turns []Turn
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	first := start > 0
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		var line struct {
			Type    string `json:"type"`
			Message struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil || (line.Type != "user" && line.Type != "assistant") {
			continue
		}
		if text := contentText(line.Message.Content); text != "" {
			turns = append(turns, Turn{Role: line.Type, Text: text})
		}
	}
	return turns, sc.Err()
}

// contentText joins the text blocks of a message's content, which is either a
// string or a list of blocks.
func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, strings.TrimSpace(b.Text))
		}
	}
	return strings.Join(parts, "\n\n")
}
