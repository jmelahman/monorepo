package friction

import (
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ReadClaude parses a Claude Code transcript (~/.claude/projects/*/<id>.jsonl),
// reading at most its last MaxLogBytes.
func ReadClaude(path string) (Trace, error) {
	f, skip, err := openTail(path)
	if err != nil {
		return Trace{}, err
	}
	defer f.Close()
	t, err := ParseClaude(f, filepath.Base(path), skip)
	t.Truncated = skip
	return t, err
}

var (
	claudeExitRE   = regexp.MustCompile(`^Exit code (\d+)`)
	claudeDeniedRE = regexp.MustCompile(`(?i)permission for this action was denied|doesn't want to proceed with this tool use|user rejected|haven't granted it yet|permission to use \S+ has been denied`)
)

// claudeEditTools are the tools whose input names a file they change.
var claudeEditTools = map[string]bool{"Edit": true, "MultiEdit": true, "Write": true, "NotebookEdit": true}

// ParseClaude reads a Claude Code transcript from r. source names it in
// evidence refs. Tool calls are paired with their results by tool_use id;
// sidechain (subagent) records are left out.
func ParseClaude(r io.Reader, source string, skipFirst bool) (Trace, error) {
	t := Trace{Harness: "claude", Sources: []string{source}}
	pending := map[string]int{}
	usage := map[string]int64{}
	err := eachLine(r, skipFirst, func(n int, line []byte) {
		var rec struct {
			Type             string `json:"type"`
			Subtype          string `json:"subtype"`
			Timestamp        string `json:"timestamp"`
			IsSidechain      bool   `json:"isSidechain"`
			IsMeta           bool   `json:"isMeta"`
			IsCompactSummary bool   `json:"isCompactSummary"`
			Message          struct {
				ID      string          `json:"id"`
				Content json.RawMessage `json:"content"`
				Usage   *struct {
					Input       int64 `json:"input_tokens"`
					CacheCreate int64 `json:"cache_creation_input_tokens"`
					CacheRead   int64 `json:"cache_read_input_tokens"`
					Output      int64 `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.IsSidechain {
			return
		}
		at, _ := time.Parse(time.RFC3339Nano, rec.Timestamp)
		here := ref(source, n)
		switch rec.Type {
		case "system":
			if rec.Subtype == "compact_boundary" {
				t.Events = append(t.Events, Event{Kind: KindCompaction, At: at, Ref: here})
			}
		case "assistant":
			if u := rec.Message.Usage; u != nil && rec.Message.ID != "" {
				t.TokenRef = here
				usage[rec.Message.ID] = u.Input + u.CacheCreate + u.CacheRead + u.Output
			}
			var blocks []struct {
				Type  string          `json:"type"`
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Text  string          `json:"text"`
				Input json.RawMessage `json:"input"`
			}
			if json.Unmarshal(rec.Message.Content, &blocks) != nil {
				return
			}
			for _, b := range blocks {
				switch b.Type {
				case "text":
					if strings.TrimSpace(b.Text) != "" {
						t.Events = append(t.Events, Event{Kind: KindReply, At: at, Ref: here})
					}
				case "tool_use":
					ev := Event{Kind: KindTool, At: at, Ref: here, Tool: b.Name}
					var in struct {
						Command      string `json:"command"`
						FilePath     string `json:"file_path"`
						NotebookPath string `json:"notebook_path"`
					}
					_ = json.Unmarshal(b.Input, &in)
					ev.Command = normCommand(in.Command)
					if claudeEditTools[b.Name] {
						if p := firstNonEmpty(in.FilePath, in.NotebookPath); p != "" {
							ev.Files = []string{p}
						}
					}
					pending[b.ID] = len(t.Events)
					t.Events = append(t.Events, ev)
				}
			}
		case "user":
			if rec.IsMeta || rec.IsCompactSummary {
				return
			}
			var s string
			if json.Unmarshal(rec.Message.Content, &s) == nil {
				if strings.TrimSpace(s) != "" && !strings.HasPrefix(s, "<local-command") && !strings.HasPrefix(s, "<command-") {
					t.Events = append(t.Events, Event{Kind: KindPrompt, At: at, Ref: here})
				}
				return
			}
			var blocks []struct {
				Type      string          `json:"type"`
				Text      string          `json:"text"`
				ToolUseID string          `json:"tool_use_id"`
				Content   json.RawMessage `json:"content"`
				IsError   bool            `json:"is_error"`
			}
			if json.Unmarshal(rec.Message.Content, &blocks) != nil {
				return
			}
			prompt := false
			for _, b := range blocks {
				switch b.Type {
				case "text":
					if strings.TrimSpace(b.Text) != "" && !strings.HasPrefix(b.Text, "[Request interrupted") {
						prompt = true
					}
				case "tool_result":
					i, ok := pending[b.ToolUseID]
					if !ok {
						continue
					}
					delete(pending, b.ToolUseID)
					claudeResult(&t.Events[i], at, b.IsError, resultText(b.Content))
				}
			}
			if prompt {
				t.Events = append(t.Events, Event{Kind: KindPrompt, At: at, Ref: here})
			}
		}
	})
	for _, total := range usage {
		t.Tokens += total
	}
	sortEvents(t.Events)
	return t, err
}

// claudeResult fills a tool call's event from its tool_result.
func claudeResult(ev *Event, at time.Time, isError bool, text string) {
	if !ev.At.IsZero() && !at.IsZero() && at.After(ev.At) {
		ev.Duration = at.Sub(ev.At)
	}
	if m := claudeExitRE.FindStringSubmatch(text); m != nil {
		if code, err := strconv.Atoi(m[1]); err == nil {
			ev.ExitCode = &code
		}
	}
	ev.Denied = isError && claudeDeniedRE.MatchString(text)
	ev.Failed = isError || (ev.ExitCode != nil && *ev.ExitCode != 0)
	ev.Conflict = hasConflict(ev.Command, text)
	if ev.Failed || ev.Conflict {
		ev.Excerpt = excerpt(claudeExitRE.ReplaceAllString(text, ""))
	}
}

// resultText flattens a tool_result's content, a string or a list of blocks,
// to its text.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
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
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
