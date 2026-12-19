package harness

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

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
