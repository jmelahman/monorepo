package harness

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CodexTurnStatus is the last lifecycle state observed for a turn in a Codex
// rollout. A rollout that is still being written can end with a running turn;
// an older rollout that stopped mid-turn also looks running until a later
// record closes it. A turn seen only in usage records has status unknown.
type CodexTurnStatus string

const (
	CodexTurnRunning   CodexTurnStatus = "running"
	CodexTurnCompleted CodexTurnStatus = "completed"
	CodexTurnAborted   CodexTurnStatus = "aborted"
	CodexTurnUnknown   CodexTurnStatus = "unknown"
)

// CodexTokenUsage is one turn's token counts as reported by Codex. Every field
// is a pointer so an unavailable count (nil) is distinct from a reported zero.
// CachedInput is a subset of Input, and in current Codex releases Reasoning is
// a subset of Output (Total is Input + Output), so callers must not add those
// subsets to the total again. The fields are copied as reported rather than
// recomputed, so a release that changes the accounting cannot silently alter
// the observed numbers.
type CodexTokenUsage struct {
	Input           *int64 `json:"input_tokens,omitempty"`
	CachedInput     *int64 `json:"cached_input_tokens,omitempty"`
	CacheWriteInput *int64 `json:"cache_write_input_tokens,omitempty"`
	Output          *int64 `json:"output_tokens,omitempty"`
	Reasoning       *int64 `json:"reasoning_output_tokens,omitempty"`
	Total           *int64 `json:"total_tokens,omitempty"`
}

// Known reports whether Codex reported any token count for this usage. It is
// false for an all-nil usage, which means unavailable rather than zero.
func (u CodexTokenUsage) Known() bool {
	return u.Input != nil || u.CachedInput != nil || u.CacheWriteInput != nil ||
		u.Output != nil || u.Reasoning != nil || u.Total != nil
}

// CodexTurn is one turn of a Codex rollout, reduced to identity, observed
// model, timestamps, status and token usage. It deliberately contains no
// prompts, assistant responses, reasoning text or tool arguments: the reader
// only decodes the metadata fields named here and discards every other record
// shape. See REGRESSIONS.md: "Codex's rollout JSONL schema varies across
// releases".
//
// SessionID comes from the rollout's first session_meta record. TurnID is the
// rollout's explicit turn_id when present; older rollouts without turn IDs get
// a deterministic rollout-local fallback ("turn-1", "turn-2", ...).
// TurnIDIsFallback marks those synthetic IDs, and RolloutID identifies the
// rollout file (base name without .jsonl) so consumers persisting turns across
// multiple rollout files for one session can namespace fallback IDs while
// keeping explicit IDs deduplicated across files.
//
// Model is the last observed model for the turn (from turn_context,
// token_usage_record, thread settings, or inherited from the preceding
// observed model when the turn itself has no model record). Models lists the
// distinct models explicitly observed for this turn in order, so a turn that
// switched models mid-way can be spotted. Model is empty when no model was
// observed. This is observed evidence, not the requested model.
type CodexTurn struct {
	SessionID        string          `json:"session_id,omitempty"`
	TurnID           string          `json:"turn_id"`
	Model            string          `json:"model,omitempty"`
	Models           []string        `json:"models,omitempty"`
	Status           CodexTurnStatus `json:"status"`
	StartedAt        *time.Time      `json:"started_at,omitempty"`
	EndedAt          *time.Time      `json:"ended_at,omitempty"`
	Usage            CodexTokenUsage `json:"usage"`
	TurnIDIsFallback bool            `json:"-"`
	RolloutID        string          `json:"-"`
}

// CodexRolloutReader incrementally reads one Codex rollout JSONL file. Call
// Read to ingest complete records appended since the previous call; it returns
// a fresh snapshot of every turn seen so far in first-seen order. The reader
// keeps only per-turn metadata and token counters, never transcript content,
// and advances its offset only past complete newline-terminated records so a
// partial trailing record is left for the next Read. If the file shrinks
// (truncated or rotated), the reader starts over from the beginning.
//
// Usage is aggregated per turn rather than summed blindly across events:
// duplicate/replayed turns and response IDs update one turn, cumulative
// token_count snapshots do not add the same total twice, and mirrored
// token_usage_record/token_count events are not counted twice (the richer
// token_usage_record wins, with missing fields filled from token_count).
// Across multiple rollout files from a resumed session, callers should combine
// turns by explicit TurnID; the synthetic fallback IDs are rollout-local.
type CodexRolloutReader struct {
	path   string
	offset int64

	sessionID      string
	currentModel   string
	currentTurnID  string
	lastTurnID     string
	nextTurnIndex  int
	lastTotal      CodexTokenUsage
	tokenCountSeen map[string]bool

	turns map[string]*codexTurnAccumulator
	order []string
}

type codexTurnAccumulator struct {
	turnID    string
	fallback  bool
	model     string
	models    []string
	status    CodexTurnStatus
	startedAt *time.Time
	endedAt   *time.Time

	// token_usage_record data.
	recordCumulative *CodexTokenUsage
	recordResponses  map[string]CodexTokenUsage

	// event_msg token_count data. tokenCountByKey is keyed by the cumulative
	// total when present (or the record fingerprint when absent), so duplicate
	// snapshots replace rather than add. tokenCountCumulative holds deltas from
	// total-only snapshots that lack last_token_usage.
	tokenCountByKey      map[string]CodexTokenUsage
	tokenCountCumulative CodexTokenUsage
	hasTokenCount        bool
}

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

func (r *CodexRolloutReader) consumeSessionMeta(raw json.RawMessage) {
	if r.sessionID != "" {
		// A resumed/forked rollout can embed the parent's session_meta after
		// its own. Keep the rollout's first session identity.
		return
	}
	var p struct {
		ID        string `json:"id"`
		SessionID string `json:"session_id"`
		Model     string `json:"model"`
		Base      struct {
			Provenance struct {
				Model string `json:"model"`
			} `json:"provenance"`
		} `json:"base_instructions"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	r.sessionID = firstNonEmpty(p.ID, p.SessionID)
	model := firstNonEmpty(p.Model, p.Base.Provenance.Model)
	if model != "" {
		r.currentModel = model
	}
}

func (r *CodexRolloutReader) consumeTurnContext(raw json.RawMessage) {
	var p struct {
		TurnID     string `json:"turn_id"`
		RootTurnID string `json:"root_turn_id"`
		Model      string `json:"model"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	id := firstNonEmpty(p.TurnID, p.RootTurnID)
	acc := r.turnForEvent(id)
	if acc != nil {
		r.observeModel(acc, p.Model)
	} else if p.Model != "" {
		r.currentModel = strings.TrimSpace(p.Model)
	}
}

func (r *CodexRolloutReader) consumeTokenUsageRecord(raw json.RawMessage, ts string) {
	var p struct {
		TurnID           string          `json:"turn_id"`
		RootTurnID       string          `json:"root_turn_id"`
		ResponseID       string          `json:"response_id"`
		Model            string          `json:"model"`
		Usage            json.RawMessage `json:"usage"`
		TurnTokenUsage   json.RawMessage `json:"turn_token_usage"`
		ThreadTokenUsage json.RawMessage `json:"thread_token_usage"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	acc := r.turnForEvent(firstNonEmpty(p.TurnID, p.RootTurnID))
	if acc == nil {
		return
	}
	r.observeModel(acc, p.Model)

	usage := decodeCodexTokenUsage(p.Usage)
	turnUsage := decodeCodexTokenUsage(p.TurnTokenUsage)
	if turnUsage != nil {
		acc.recordCumulative = turnUsage
	}
	if usage != nil {
		key := strings.TrimSpace(p.ResponseID)
		if key == "" {
			key = "event:" + ts + "|" + canonicalCodexUsage(*usage)
		}
		if acc.recordResponses == nil {
			acc.recordResponses = map[string]CodexTokenUsage{}
		}
		acc.recordResponses[key] = *usage
	}
	// ThreadTokenUsage is session-cumulative, not a turn total; do not attribute
	// it to the turn. It remains available through event_msg token_count totals
	// if a release omits per-turn/response usage entirely.
}

func (r *CodexRolloutReader) consumeEventMsg(raw json.RawMessage, ts string, at *time.Time) {
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(head.Type)) {
	case "task_started":
		r.consumeTaskStarted(raw, at)
	case "task_complete":
		r.consumeTaskComplete(raw, at)
	case "turn_aborted":
		r.consumeTurnAborted(raw, at)
	case "token_count":
		r.consumeTokenCount(raw, ts)
	case "thread_settings_applied":
		r.consumeThreadSettings(raw)
	}
}

func (r *CodexRolloutReader) consumeTaskStarted(raw json.RawMessage, at *time.Time) {
	var p struct {
		TurnID          string `json:"turn_id"`
		RootTurnID      string `json:"root_turn_id"`
		StartedAt       *int64 `json:"started_at"`
		Model           string `json:"model"`
		TurnAttribution struct {
			TurnID string `json:"turn_id"`
		} `json:"turn_attribution"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	id := firstNonEmpty(p.TurnID, p.TurnAttribution.TurnID, p.RootTurnID)
	var acc *codexTurnAccumulator
	if id != "" {
		acc = r.getOrCreateTurn(id)
	} else if r.currentTurnID != "" {
		if cur := r.turns[r.currentTurnID]; cur != nil && cur.status == CodexTurnUnknown && cur.startedAt == nil {
			acc = cur
		}
	}
	if acc == nil {
		acc = r.newSyntheticTurn()
	}
	if acc.status != CodexTurnCompleted {
		wasAborted := acc.status == CodexTurnAborted
		acc.status = CodexTurnRunning
		if wasAborted {
			acc.endedAt = nil
		}
	}
	if acc.startedAt == nil {
		if t := firstTime(unixTime(p.StartedAt), at); t != nil {
			acc.startedAt = t
		}
	}
	r.observeModel(acc, p.Model)
	r.currentTurnID = acc.turnID
	r.lastTurnID = acc.turnID
}

func (r *CodexRolloutReader) consumeTaskComplete(raw json.RawMessage, at *time.Time) {
	var p struct {
		TurnID      string `json:"turn_id"`
		RootTurnID  string `json:"root_turn_id"`
		StartedAt   *int64 `json:"started_at"`
		CompletedAt *int64 `json:"completed_at"`
		Model       string `json:"model"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	acc := r.turnForEvent(firstNonEmpty(p.TurnID, p.RootTurnID))
	if acc == nil {
		return
	}
	if acc.startedAt == nil {
		if t := unixTime(p.StartedAt); t != nil {
			acc.startedAt = t
		}
	}
	if end := firstTime(unixTime(p.CompletedAt), at); end != nil {
		acc.endedAt = end
	}
	acc.status = CodexTurnCompleted
	r.observeModel(acc, p.Model)
	r.finishCurrent(acc.turnID)
}

func (r *CodexRolloutReader) consumeTurnAborted(raw json.RawMessage, at *time.Time) {
	var p struct {
		TurnID      string `json:"turn_id"`
		RootTurnID  string `json:"root_turn_id"`
		StartedAt   *int64 `json:"started_at"`
		CompletedAt *int64 `json:"completed_at"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	acc := r.turnForEvent(firstNonEmpty(p.TurnID, p.RootTurnID))
	if acc == nil {
		return
	}
	if acc.startedAt == nil {
		if t := unixTime(p.StartedAt); t != nil {
			acc.startedAt = t
		}
	}
	if end := firstTime(unixTime(p.CompletedAt), at); end != nil {
		acc.endedAt = end
	}
	acc.status = CodexTurnAborted
	r.finishCurrent(acc.turnID)
}

func (r *CodexRolloutReader) consumeTokenCount(raw json.RawMessage, ts string) {
	var p struct {
		TurnID     string `json:"turn_id"`
		RootTurnID string `json:"root_turn_id"`
		Model      string `json:"model"`
		Info       *struct {
			Last  json.RawMessage `json:"last_token_usage"`
			Total json.RawMessage `json:"total_token_usage"`
		} `json:"info"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Info == nil {
		return
	}
	last := decodeCodexTokenUsage(p.Info.Last)
	total := decodeCodexTokenUsage(p.Info.Total)
	if last == nil && total == nil {
		return
	}
	acc := r.turnForEvent(firstNonEmpty(p.TurnID, p.RootTurnID))
	if acc == nil {
		return
	}
	r.observeModel(acc, p.Model)
	r.addTokenCount(acc, ts, last, total)
}

func (r *CodexRolloutReader) consumeThreadSettings(raw json.RawMessage) {
	var p struct {
		ThreadSettings struct {
			Model             string `json:"model"`
			CollaborationMode struct {
				Settings struct {
					Model string `json:"model"`
				} `json:"settings"`
			} `json:"collaboration_mode"`
		} `json:"thread_settings"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	model := firstNonEmpty(p.ThreadSettings.Model, p.ThreadSettings.CollaborationMode.Settings.Model)
	if model == "" {
		return
	}
	if r.currentTurnID != "" {
		if acc := r.turns[r.currentTurnID]; acc != nil {
			r.observeModel(acc, model)
			return
		}
	}
	r.currentModel = strings.TrimSpace(model)
}

func (r *CodexRolloutReader) addTokenCount(acc *codexTurnAccumulator, ts string, last, total *CodexTokenUsage) {
	if total == nil {
		if last == nil {
			return
		}
		acc.hasTokenCount = true
		key := "event:" + ts + "|" + canonicalCodexUsage(*last)
		if acc.tokenCountByKey == nil {
			acc.tokenCountByKey = map[string]CodexTokenUsage{}
		}
		acc.tokenCountByKey[key] = cloneCodexUsage(*last)
		return
	}
	key := canonicalCodexUsage(*total)
	if r.tokenCountSeen[key] {
		// Same session-cumulative snapshot seen before. This also drops the
		// unchanged snapshot Codex emits on a queued turn with no model call,
		// whose last_token_usage still describes the previous response.
		return
	}
	if r.lastTotal.Known() && codexUsageDecreased(*total, r.lastTotal) {
		// An unseen cumulative total moved backwards: treat it as a genuine
		// counter reset and start a new dedupe epoch from zero.
		clear(r.tokenCountSeen)
		r.lastTotal = CodexTokenUsage{}
	}
	r.tokenCountSeen[key] = true
	acc.hasTokenCount = true
	if last != nil {
		if acc.tokenCountByKey == nil {
			acc.tokenCountByKey = map[string]CodexTokenUsage{}
		}
		acc.tokenCountByKey["total:"+key] = cloneCodexUsage(*last)
	} else {
		delta := codexUsageDelta(*total, r.lastTotal)
		addCodexUsage(&acc.tokenCountCumulative, delta)
	}
	r.lastTotal = cloneCodexUsage(*total)
}

func (acc *codexTurnAccumulator) recordUsage() CodexTokenUsage {
	var out CodexTokenUsage
	if acc.recordCumulative != nil {
		out = cloneCodexUsage(*acc.recordCumulative)
	}
	var responses CodexTokenUsage
	for _, u := range acc.recordResponses {
		addCodexUsage(&responses, u)
	}
	if acc.recordCumulative != nil {
		fillMissingCodexUsage(&out, responses)
	} else {
		out = responses
	}
	return out
}

func (acc *codexTurnAccumulator) tokenCountUsage() CodexTokenUsage {
	var out CodexTokenUsage
	for _, u := range acc.tokenCountByKey {
		addCodexUsage(&out, u)
	}
	addCodexUsage(&out, acc.tokenCountCumulative)
	return out
}

func (acc *codexTurnAccumulator) finalUsage() CodexTokenUsage {
	recordKnown := acc.recordCumulative != nil || len(acc.recordResponses) > 0
	tokenCount := acc.tokenCountUsage()
	if recordKnown {
		out := acc.recordUsage()
		fillMissingCodexUsage(&out, tokenCount)
		return out
	}
	if acc.hasTokenCount {
		return tokenCount
	}
	return CodexTokenUsage{}
}

func (r *CodexRolloutReader) turnForEvent(explicitID string) *codexTurnAccumulator {
	id := strings.TrimSpace(explicitID)
	if id != "" {
		return r.getOrCreateTurn(id)
	}
	if r.currentTurnID != "" {
		if acc := r.turns[r.currentTurnID]; acc != nil {
			return acc
		}
	}
	if r.lastTurnID != "" {
		if acc := r.turns[r.lastTurnID]; acc != nil {
			return acc
		}
	}
	return r.newSyntheticTurn()
}

func (r *CodexRolloutReader) getOrCreateTurn(id string) *codexTurnAccumulator {
	if acc, ok := r.turns[id]; ok {
		return acc
	}
	acc := &codexTurnAccumulator{
		turnID: id,
		model:  r.currentModel,
		status: CodexTurnUnknown,
	}
	r.turns[id] = acc
	r.order = append(r.order, id)
	return acc
}

func (r *CodexRolloutReader) newSyntheticTurn() *codexTurnAccumulator {
	var id string
	for {
		id = fmt.Sprintf("turn-%d", r.nextTurnIndex)
		r.nextTurnIndex++
		if _, ok := r.turns[id]; !ok {
			break
		}
	}
	acc := r.getOrCreateTurn(id)
	acc.fallback = true
	return acc
}

func (r *CodexRolloutReader) observeModel(acc *codexTurnAccumulator, model string) {
	model = strings.TrimSpace(model)
	if model == "" || acc == nil {
		return
	}
	r.currentModel = model
	acc.model = model
	if slices.Contains(acc.models, model) {
		return
	}
	acc.models = append(acc.models, model)
}

func (r *CodexRolloutReader) finishCurrent(id string) {
	if r.currentTurnID == id {
		r.currentTurnID = ""
	}
	r.lastTurnID = id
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

func decodeCodexTokenUsage(raw json.RawMessage) *CodexTokenUsage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var u CodexTokenUsage
	if json.Unmarshal(trimmed, &u) != nil || !u.Known() {
		return nil
	}
	return &u
}

func canonicalCodexUsage(u CodexTokenUsage) string {
	format := func(p *int64) string {
		if p == nil {
			return "-"
		}
		return strconv.FormatInt(*p, 10)
	}
	return strings.Join([]string{
		format(u.Input), format(u.CachedInput), format(u.CacheWriteInput),
		format(u.Output), format(u.Reasoning), format(u.Total),
	}, "/")
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneCodexUsage(u CodexTokenUsage) CodexTokenUsage {
	return CodexTokenUsage{
		Input:           cloneInt64Ptr(u.Input),
		CachedInput:     cloneInt64Ptr(u.CachedInput),
		CacheWriteInput: cloneInt64Ptr(u.CacheWriteInput),
		Output:          cloneInt64Ptr(u.Output),
		Reasoning:       cloneInt64Ptr(u.Reasoning),
		Total:           cloneInt64Ptr(u.Total),
	}
}

func addInt64Ptr(dst **int64, src *int64) {
	if src == nil {
		return
	}
	if *dst == nil {
		v := *src
		*dst = &v
		return
	}
	**dst += *src
}

func addCodexUsage(dst *CodexTokenUsage, src CodexTokenUsage) {
	addInt64Ptr(&dst.Input, src.Input)
	addInt64Ptr(&dst.CachedInput, src.CachedInput)
	addInt64Ptr(&dst.CacheWriteInput, src.CacheWriteInput)
	addInt64Ptr(&dst.Output, src.Output)
	addInt64Ptr(&dst.Reasoning, src.Reasoning)
	addInt64Ptr(&dst.Total, src.Total)
}

func fillInt64Ptr(dst **int64, src *int64) {
	if *dst == nil && src != nil {
		v := *src
		*dst = &v
	}
}

func fillMissingCodexUsage(dst *CodexTokenUsage, src CodexTokenUsage) {
	fillInt64Ptr(&dst.Input, src.Input)
	fillInt64Ptr(&dst.CachedInput, src.CachedInput)
	fillInt64Ptr(&dst.CacheWriteInput, src.CacheWriteInput)
	fillInt64Ptr(&dst.Output, src.Output)
	fillInt64Ptr(&dst.Reasoning, src.Reasoning)
	fillInt64Ptr(&dst.Total, src.Total)
}

func codexUsageDecreased(latest, prev CodexTokenUsage) bool {
	// Compare the primary counters when both snapshots report them; cached
	// and reasoning subsets can vary independently of a reset.
	if latest.Total != nil && prev.Total != nil {
		return *latest.Total < *prev.Total
	}
	if latest.Input != nil && prev.Input != nil {
		return *latest.Input < *prev.Input
	}
	for _, pair := range [][2]*int64{
		{latest.Input, prev.Input},
		{latest.CachedInput, prev.CachedInput},
		{latest.CacheWriteInput, prev.CacheWriteInput},
		{latest.Output, prev.Output},
		{latest.Reasoning, prev.Reasoning},
		{latest.Total, prev.Total},
	} {
		if pair[0] != nil && pair[1] != nil && *pair[0] < *pair[1] {
			return true
		}
	}
	return false
}

func codexUsageDelta(latest, prev CodexTokenUsage) CodexTokenUsage {
	delta := func(a, b *int64) *int64 {
		if a == nil {
			return nil
		}
		if b == nil {
			v := *a
			return &v
		}
		v := max(*a-*b,
			// A subset counter moving backwards is not new usage; genuine
			// whole-counter resets are handled at the reader level by
			// starting a new dedupe epoch from zero.
			0)
		return &v
	}
	return CodexTokenUsage{
		Input:           delta(latest.Input, prev.Input),
		CachedInput:     delta(latest.CachedInput, prev.CachedInput),
		CacheWriteInput: delta(latest.CacheWriteInput, prev.CacheWriteInput),
		Output:          delta(latest.Output, prev.Output),
		Reasoning:       delta(latest.Reasoning, prev.Reasoning),
		Total:           delta(latest.Total, prev.Total),
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func parseCodexTimestamp(s string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &t
}

func unixTime(sec *int64) *time.Time {
	if sec == nil || *sec <= 0 {
		return nil
	}
	t := time.Unix(*sec, 0).UTC()
	return &t
}

func firstTime(values ...*time.Time) *time.Time {
	for _, t := range values {
		if t != nil {
			return t
		}
	}
	return nil
}
