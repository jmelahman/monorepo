package harness

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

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
