package friction

import (
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ReadCodex parses a Codex rollout (~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl),
// reading at most its last MaxLogBytes.
func ReadCodex(path string) (Trace, error) {
	f, skip, err := openTail(path)
	if err != nil {
		return Trace{}, err
	}
	defer f.Close()
	t, err := ParseCodex(f, filepath.Base(path), skip)
	t.Truncated = skip
	return t, err
}

// ParseCodex reads a Codex rollout from r. source names it in evidence refs.
//
// Current Codex releases record each finished step as an item_completed
// event (CommandExecution, FileChange, UserMessage, AgentMessage,
// ContextCompaction); older ones wrote exec_command_end, patch_apply_end,
// user_message and agent_message events instead. Prefer completed items per event kind to avoid
// double counting without losing legacy events during schema transitions. See REGRESSIONS.md: "Codex's rollout
// JSONL schema varies across releases".
func ParseCodex(r io.Reader, source string, skipFirst bool) (Trace, error) {
	var items, legacy, common []Event
	seen := map[Kind]bool{}
	var maxTotal int64
	var tokenRef string
	err := eachLine(r, skipFirst, func(n int, line []byte) {
		var env struct {
			Timestamp string          `json:"timestamp"`
			Type      string          `json:"type"`
			Payload   json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(line, &env) != nil {
			return
		}
		at, _ := time.Parse(time.RFC3339Nano, env.Timestamp)
		here := ref(source, n)
		switch env.Type {
		case "compacted":
			legacy = append(legacy, Event{Kind: KindCompaction, At: at, Ref: here})
		case "response_item":
			var p struct {
				Type string `json:"type"`
				Name string `json:"name"`
			}
			if json.Unmarshal(env.Payload, &p) == nil && p.Type == "function_call" && strings.HasPrefix(p.Name, "request_user_input") {
				common = append(common, Event{Kind: KindApproval, At: at, Ref: here, Tool: p.Name})
			}
		case "event_msg":
			var p struct {
				Type string          `json:"type"`
				Item json.RawMessage `json:"item"`
				Info *struct {
					Total *struct {
						Total int64 `json:"total_tokens"`
					} `json:"total_token_usage"`
				} `json:"info"`
				Reason string `json:"reason"`
			}
			if json.Unmarshal(env.Payload, &p) != nil {
				return
			}
			switch p.Type {
			case "item_completed":
				if ev, ok := codexItem(p.Item, at, here); ok {
					seen[ev.Kind] = true
					items = append(items, ev)
				}
			case "exec_command_end":
				if ev, ok := codexExecEnd(env.Payload, at, here); ok {
					legacy = append(legacy, ev)
				}
			case "patch_apply_end":
				legacy = append(legacy, codexPatchEnd(env.Payload, at, here))
			case "user_message":
				legacy = append(legacy, Event{Kind: KindPrompt, At: at, Ref: here})
			case "agent_message":
				legacy = append(legacy, Event{Kind: KindReply, At: at, Ref: here})
			case "context_compacted":
				legacy = append(legacy, Event{Kind: KindCompaction, At: at, Ref: here})
			case "exec_approval_request", "apply_patch_approval_request", "request_user_input", "elicitation_request":
				common = append(common, Event{Kind: KindApproval, At: at, Ref: here, Tool: p.Type})
			case "turn_aborted", "error", "stream_error":
				common = append(common, Event{Kind: KindError, At: at, Ref: here, Excerpt: excerpt(firstNonEmpty(p.Reason, p.Type))})
			case "token_count":
				if p.Info != nil && p.Info.Total != nil && p.Info.Total.Total > maxTotal {
					maxTotal = p.Info.Total.Total
					tokenRef = here
				}
			}
		}
	})
	t := Trace{Harness: "codex", Sources: []string{source}, Tokens: maxTotal, TokenRef: tokenRef}
	t.Events = append(items, common...)
	for _, ev := range legacy {
		if !seen[ev.Kind] {
			t.Events = append(t.Events, ev)
		}
	}
	sortEvents(t.Events)
	return t, err
}

type codexDuration struct {
	Secs  int64 `json:"secs"`
	Nanos int64 `json:"nanos"`
}

func (d *codexDuration) value() time.Duration {
	if d == nil {
		return 0
	}
	return time.Duration(d.Secs)*time.Second + time.Duration(d.Nanos)
}

// codexCommand turns Codex's argv (usually [shell, "-lc", script]) into the
// script it ran.
func codexCommand(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return normCommand(s)
	}
	var argv []string
	if json.Unmarshal(raw, &argv) != nil || len(argv) == 0 {
		return ""
	}
	if i := slices.IndexFunc(argv, func(a string) bool { return a == "-lc" || a == "-c" }); i >= 0 && i+1 < len(argv) {
		return normCommand(strings.Join(argv[i+1:], " "))
	}
	return normCommand(strings.Join(argv, " "))
}

func codexItem(raw json.RawMessage, at time.Time, here string) (Event, bool) {
	var it struct {
		Type             string                     `json:"type"`
		Command          json.RawMessage            `json:"command"`
		Status           string                     `json:"status"`
		ExitCode         *int                       `json:"exit_code"`
		AggregatedOutput string                     `json:"aggregated_output"`
		Duration         *codexDuration             `json:"duration"`
		Changes          map[string]json.RawMessage `json:"changes"`
	}
	if json.Unmarshal(raw, &it) != nil {
		return Event{}, false
	}
	switch it.Type {
	case "CommandExecution":
		d := it.Duration.value()
		ev := Event{Kind: KindTool, At: at.Add(-d), Ref: here, Tool: "shell", Command: codexCommand(it.Command), Duration: d, ExitCode: it.ExitCode}
		ev.Failed = it.Status == "failed" || it.Status == "declined" || (it.ExitCode != nil && *it.ExitCode != 0)
		ev.Denied = it.Status == "declined"
		ev.Conflict = hasConflict(ev.Command, it.AggregatedOutput)
		if ev.Failed || ev.Conflict {
			ev.Excerpt = excerpt(it.AggregatedOutput)
		}
		return ev, true
	case "FileChange":
		ev := Event{Kind: KindTool, At: at, Ref: here, Tool: "apply_patch", Files: sortedKeys(it.Changes)}
		ev.Failed = it.Status == "failed" || it.Status == "declined"
		ev.Denied = it.Status == "declined"
		return ev, true
	case "UserMessage":
		return Event{Kind: KindPrompt, At: at, Ref: here}, true
	case "AgentMessage":
		return Event{Kind: KindReply, At: at, Ref: here}, true
	case "ContextCompaction":
		return Event{Kind: KindCompaction, At: at, Ref: here}, true
	}
	return Event{}, false
}

func codexExecEnd(raw json.RawMessage, at time.Time, here string) (Event, bool) {
	var p struct {
		Command          json.RawMessage `json:"command"`
		ExitCode         *int            `json:"exit_code"`
		AggregatedOutput string          `json:"aggregated_output"`
		Stderr           string          `json:"stderr"`
		Duration         json.RawMessage `json:"duration"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return Event{}, false
	}
	var d time.Duration
	var cd codexDuration
	if json.Unmarshal(p.Duration, &cd) == nil {
		d = cd.value()
	}
	ev := Event{Kind: KindTool, At: at.Add(-d), Ref: here, Tool: "shell", Command: codexCommand(p.Command), Duration: d, ExitCode: p.ExitCode}
	ev.Failed = p.ExitCode != nil && *p.ExitCode != 0
	out := firstNonEmpty(p.AggregatedOutput, p.Stderr)
	ev.Conflict = hasConflict(ev.Command, out)
	if ev.Failed || ev.Conflict {
		ev.Excerpt = excerpt(out)
	}
	return ev, true
}

func codexPatchEnd(raw json.RawMessage, at time.Time, here string) Event {
	var p struct {
		Success *bool                      `json:"success"`
		Stderr  string                     `json:"stderr"`
		Changes map[string]json.RawMessage `json:"changes"`
	}
	_ = json.Unmarshal(raw, &p)
	ev := Event{Kind: KindTool, At: at, Ref: here, Tool: "apply_patch", Files: sortedKeys(p.Changes)}
	if p.Success != nil && !*p.Success {
		ev.Failed = true
		ev.Excerpt = excerpt(p.Stderr)
	}
	return ev
}

func sortedKeys(m map[string]json.RawMessage) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
