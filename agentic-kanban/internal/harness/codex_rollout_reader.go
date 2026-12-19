package harness

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// NewCodexRolloutReader returns a reader for the rollout at path. It does not
// open the file until Read is called, so a missing or not-yet-created rollout
// is reported by Read.
func NewCodexRolloutReader(path string) *CodexRolloutReader {
	r := &CodexRolloutReader{path: path}
	r.reset()
	return r
}

// ReadCodexRollout reads all complete records currently in path and returns
// its turns in first-seen order. A missing rollout returns the open error;
// callers watching an optional rollout can treat that as no evidence.
func ReadCodexRollout(path string) ([]CodexTurn, error) {
	r := NewCodexRolloutReader(path)
	return r.Read()
}

// Offset returns the byte offset after the last complete record ingested.
func (r *CodexRolloutReader) Offset() int64 { return r.offset }

// Turns returns a fresh snapshot of the turns seen so far without reading more
// of the file.
func (r *CodexRolloutReader) Turns() []CodexTurn { return r.snapshot() }

// Read ingests complete records appended to the rollout since the last Read
// and returns a snapshot of all turns seen so far.
func (r *CodexRolloutReader) Read() ([]CodexTurn, error) {
	f, err := os.Open(r.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() < r.offset {
		r.reset()
	}
	if r.offset > 0 {
		if _, err := f.Seek(r.offset, io.SeekStart); err != nil {
			return nil, err
		}
	}

	br := bufio.NewReaderSize(f, 64*1024)
	var consumed int64
	for {
		line, readErr := br.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			r.consumeLine(bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r")))
			consumed += int64(len(line))
			if readErr != nil && readErr != io.EOF {
				r.offset += consumed
				return r.snapshot(), readErr
			}
			continue
		}
		// No newline: a partial trailing record (or EOF). Leave it unconsumed
		// so a later Read sees it once the line is complete.
		if readErr != nil && readErr != io.EOF {
			r.offset += consumed
			return r.snapshot(), readErr
		}
		break
	}
	r.offset += consumed
	return r.snapshot(), nil
}

func (r *CodexRolloutReader) reset() {
	r.offset = 0
	r.sessionID = ""
	r.currentModel = ""
	r.currentTurnID = ""
	r.lastTurnID = ""
	r.nextTurnIndex = 1
	r.lastTotal = CodexTokenUsage{}
	r.tokenCountSeen = map[string]bool{}
	r.turns = map[string]*codexTurnAccumulator{}
	r.order = nil
}

func (r *CodexRolloutReader) consumeLine(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	var env struct {
		Timestamp string          `json:"timestamp"`
		Type      string          `json:"type"`
		Payload   json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(line, &env) != nil {
		return
	}
	at := parseCodexTimestamp(env.Timestamp)
	switch env.Type {
	case "session_meta":
		r.consumeSessionMeta(env.Payload)
	case "turn_context":
		r.consumeTurnContext(env.Payload)
	case "token_usage_record":
		r.consumeTokenUsageRecord(env.Payload, env.Timestamp)
	case "event_msg":
		r.consumeEventMsg(env.Payload, env.Timestamp, at)
	}
}

func (r *CodexRolloutReader) snapshot() []CodexTurn {
	rolloutID := ""
	if r.path != "" {
		rolloutID = strings.TrimSuffix(filepath.Base(r.path), filepath.Ext(r.path))
	}
	out := make([]CodexTurn, 0, len(r.order))
	for _, id := range r.order {
		acc := r.turns[id]
		if acc == nil {
			continue
		}
		models := append([]string(nil), acc.models...)
		if len(models) == 0 && acc.model != "" {
			models = []string{acc.model}
		}
		status := acc.status
		if status == "" {
			status = CodexTurnUnknown
		}
		out = append(out, CodexTurn{
			SessionID:        r.sessionID,
			TurnID:           acc.turnID,
			Model:            acc.model,
			Models:           models,
			Status:           status,
			StartedAt:        cloneTimePtr(acc.startedAt),
			EndedAt:          cloneTimePtr(acc.endedAt),
			Usage:            acc.finalUsage(),
			TurnIDIsFallback: acc.fallback,
			RolloutID:        rolloutID,
		})
	}
	return out
}
