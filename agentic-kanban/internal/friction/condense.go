package friction

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Bounds on what a meta-review sends to a model. The trace analyzer already
// caps excerpts and never stores full tool output; these caps bound how much
// of one trace leaves the server.
const (
	maxCondensedEvents  = 80
	maxCondensedExcerpt = 240
	maxCondensedCommand = 240
	maxCondensedFile    = 200
)

// CondensedEvent is one event in a trace reduced for a model prompt. It is
// the same shape as Event, with every free-text field bounded and redacted.
type CondensedEvent struct {
	Ref      string   `json:"ref"`
	At       string   `json:"at,omitempty"`
	Kind     Kind     `json:"kind"`
	Tool     string   `json:"tool,omitempty"`
	Command  string   `json:"command,omitempty"`
	Files    []string `json:"files,omitempty"`
	ExitCode *int     `json:"exit_code,omitempty"`
	Failed   bool     `json:"failed,omitempty"`
	Denied   bool     `json:"denied,omitempty"`
	Conflict bool     `json:"conflict,omitempty"`
	Excerpt  string   `json:"excerpt,omitempty"`
}

// CondensedTrace is the structured, untrusted input handed to the
// meta-review model: deterministic signals and score plus bounded, redacted
// excerpts of the events that explain them.
type CondensedTrace struct {
	SessionID     int64            `json:"session_id"`
	Harness       string           `json:"harness,omitempty"`
	Ticket        string           `json:"ticket,omitempty"`
	TaskCategory  string           `json:"task_category,omitempty"`
	Score         int              `json:"score"`
	Flagged       bool             `json:"flagged"`
	Signal        Result           `json:"signals"`
	Sources       []string         `json:"sources,omitempty"`
	Truncated     bool             `json:"truncated,omitempty"`
	OmittedEvents int              `json:"omitted_events,omitempty"`
	Events        []CondensedEvent `json:"events"`
}

// Condense builds the bounded, redacted prompt input from a trace and its
// deterministic analysis. It selects the events named by signals first, then
// the most telling failures and boundaries, capped at maxCondensedEvents in
// original time order.
func Condense(tr Trace, res Result) CondensedTrace {
	result := redactResult(res)
	refs := signalRefs(res)
	selected := selectEventIndexes(tr.Events, refs, maxCondensedEvents)
	events := make([]CondensedEvent, 0, len(selected))
	for _, i := range selected {
		events = append(events, condenseEvent(tr.Events[i]))
	}
	omitted := max(0, len(tr.Events)-len(selected))
	return CondensedTrace{
		Harness:       tr.Harness,
		Score:         res.Score,
		Flagged:       res.Flagged,
		Signal:        result,
		Sources:       redactAll(tr.Sources),
		Truncated:     tr.Truncated || omitted > 0,
		OmittedEvents: omitted,
		Events:        events,
	}
}

// CondensedTrace for a loaded session fills the identity fields.
func condenseSession(in sessionInput, res Result) CondensedTrace {
	ct := Condense(in.tr, res)
	ct.SessionID = in.sess.ID
	ct.Harness = in.hid
	ct.Ticket = in.tk.Slug
	ct.TaskCategory = in.sess.TaskCategory
	return ct
}

func redactResult(r Result) Result {
	repeats := make([]Repeat, len(r.Repeats))
	copy(repeats, r.Repeats)
	for i := range repeats {
		repeats[i].Command = bounded(repeats[i].Command, maxCondensedCommand)
	}
	loops := make([]Loop, len(r.TestLoops))
	copy(loops, r.TestLoops)
	for i := range loops {
		loops[i].File = bounded(loops[i].File, maxCondensedFile)
	}
	r.Repeats = repeats
	r.TestLoops = loops
	return r
}

func redactAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = Redact(s)
	}
	return out
}

// bounded redacts s, collapses whitespace and caps it at max bytes without
// splitting a UTF-8 rune.
func bounded(s string, limit int) string {
	s = normCommand(s)
	if s == "" {
		return ""
	}
	s = Redact(s)
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func condenseEvent(e Event) CondensedEvent {
	ce := CondensedEvent{
		Ref:      e.Ref,
		Kind:     e.Kind,
		Tool:     bounded(e.Tool, 80),
		Command:  bounded(e.Command, maxCondensedCommand),
		Failed:   e.Failed,
		Denied:   e.Denied,
		Conflict: e.Conflict,
		Excerpt:  bounded(e.Excerpt, maxCondensedExcerpt),
	}
	if !e.At.IsZero() {
		ce.At = e.At.UTC().Format(time.RFC3339Nano)
	}
	if e.ExitCode != nil {
		code := *e.ExitCode
		ce.ExitCode = &code
	}
	if len(e.Files) > 0 {
		ce.Files = make([]string, 0, min(len(e.Files), 8))
		for i, f := range e.Files {
			if i == 8 {
				break
			}
			ce.Files = append(ce.Files, bounded(f, maxCondensedFile))
		}
	}
	return ce
}

func signalRefs(res Result) map[string]bool {
	refs := map[string]bool{}
	add := func(r string) {
		if r != "" {
			refs[r] = true
		}
	}
	for _, r := range res.FailureRefs {
		add(r)
	}
	for _, r := range res.Repeats {
		for _, ref := range r.Refs {
			add(ref)
		}
	}
	for _, b := range res.Bursts {
		for _, ref := range b.Refs {
			add(ref)
		}
	}
	for _, l := range res.TestLoops {
		for _, ref := range l.Refs {
			add(ref)
		}
	}
	lists := [][]string{
		res.Denials.Refs, res.Approvals.Refs, res.PermissionWait.Refs,
		res.IdleWait.Refs, res.Compactions.Refs, res.Conflicts.Refs,
		res.Errors.Refs, res.SendBacks.Refs, res.NoteConflicts.Refs,
	}
	for _, list := range lists {
		for _, ref := range list {
			add(ref)
		}
	}
	add(res.TokenRef)
	add(res.DiffRef)
	add(res.SessionRef)
	return refs
}

// selectEventIndexes keeps at most max events: events cited by signals first,
// then events that explain friction (failures, denials, conflicts, errors,
// compactions, approvals), then the start and end of the trace.
func selectEventIndexes(events []Event, signal map[string]bool, limit int) []int {
	if limit <= 0 || len(events) == 0 {
		return nil
	}
	if len(events) <= limit {
		out := make([]int, len(events))
		for i := range events {
			out[i] = i
		}
		return out
	}
	picked := make([]bool, len(events))
	count := 0
	take := func(i int) {
		if i < 0 || i >= len(events) || picked[i] || count >= limit {
			return
		}
		picked[i] = true
		count++
	}
	for i, e := range events {
		if signal[e.Ref] {
			take(i)
		}
	}
	interesting := func(e Event) bool {
		switch e.Kind {
		case KindError, KindCompaction, KindApproval:
			return true
		case KindTool:
			return e.Failed || e.Denied || e.Conflict || e.ExitCode != nil && *e.ExitCode != 0
		case KindPrompt, KindReply:
			return false
		}
		return false
	}
	// Prefer failures near the end where loops usually end, but keep
	// chronological order in the output.
	for i, event := range slices.Backward(events) {
		if interesting(event) {
			take(i)
		}
	}
	take(0)
	take(len(events) - 1)
	for i := 0; i < len(events) && count < limit; i++ {
		take(i)
	}
	selected := make([]int, 0, count)
	for i, ok := range picked {
		if ok {
			selected = append(selected, i)
		}
	}
	return selected
}

// condensedRefs is every evidence pointer a verdict may cite: the refs of the
// events actually sent plus the signal refs (session, note, diff, token).
func condensedRefs(ct *CondensedTrace) map[string]bool {
	refs := signalRefs(ct.Signal)
	for _, e := range ct.Events {
		if e.Ref != "" {
			refs[e.Ref] = true
		}
	}
	return refs
}

func normalizeKeyPart(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), " ")
	return s
}
