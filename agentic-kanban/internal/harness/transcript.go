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
func ClaudeTranscript(id string) string {
	home, err := os.UserHomeDir()
	if err != nil || id == "" || strings.ContainsAny(id, `/\*?[`) {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", id+".jsonl"))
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

// ClaudeContextTokens returns the context size in tokens of the last
// assistant entry with usage in a Claude Code transcript: its input tokens
// plus tokens read from or written to the prompt cache. It returns 0 when no
// entry has usage.
func ClaudeContextTokens(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, err
	}
	for window := int64(tailWindow); ; window *= 4 {
		start := max(fi.Size()-window, 0)
		tokens, found, err := lastAssistantTokens(f, start)
		if err != nil {
			return 0, err
		}
		if found {
			return tokens, nil
		}
		if start == 0 {
			return 0, nil
		}
	}
}

type claudeUsage struct {
	InputTokens              int `json:"input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

// lastAssistantTokens reads a transcript from offset start and returns the
// usage sum of its last assistant entry, skipping the partial first line it
// lands in.
func lastAssistantTokens(f *os.File, start int64) (int, bool, error) {
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return 0, false, err
	}
	var tokens int
	found := false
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
			Message *struct {
				Usage *claudeUsage `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil || line.Type != "assistant" || line.Message == nil || line.Message.Usage == nil {
			continue
		}
		u := line.Message.Usage
		tokens = u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
		found = true
	}
	return tokens, found, sc.Err()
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
