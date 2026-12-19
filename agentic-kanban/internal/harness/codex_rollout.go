package harness

import (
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
