package friction

import (
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Thresholds for the signals. They are deliberately plain numbers so a
// signal reads the same in the design doc, the score and the tests.
const (
	// RepeatMin is how many runs of one command make it a repeat.
	RepeatMin = 3
	// BurstMin is how many consecutive failed tool calls make a burst.
	BurstMin = 3
	// LoopMin is how many edit→test→fail cycles on one file make a loop.
	LoopMin = 3
	// IdleGapMin is the shortest wait at an idle prompt that counts.
	IdleGapMin = 2 * time.Minute
	// FlagScore is the score at or above which a session is flagged.
	FlagScore = 40
	// maxRefs caps the evidence pointers kept per signal.
	maxRefs = 5
)

// Repeat is one command run RepeatMin or more times.
type Repeat struct {
	Command string   `json:"command"`
	Count   int      `json:"count"`
	Failed  int      `json:"failed"`
	Refs    []string `json:"refs"`
}

// Burst is a run of consecutive failed tool calls.
type Burst struct {
	Len  int      `json:"len"`
	Refs []string `json:"refs"`
}

// Loop is one file edited, tested and failed LoopMin or more times.
type Loop struct {
	File   string   `json:"file"`
	Cycles int      `json:"cycles"`
	Refs   []string `json:"refs"`
}

// Count is a counted signal with pointers to its evidence.
type Count struct {
	N    int      `json:"n"`
	Refs []string `json:"refs,omitempty"`
}

func (c *Count) add(ref string) {
	c.N++
	if len(c.Refs) < maxRefs && ref != "" {
		c.Refs = append(c.Refs, ref)
	}
}

// Wait is a summed wait with pointers to sample instances.
type Wait struct {
	Seconds int64    `json:"seconds"`
	Refs    []string `json:"refs,omitempty"`
}

func (w *Wait) add(d time.Duration, ref string) {
	w.Seconds += int64(d / time.Second)
	if len(w.Refs) < maxRefs && ref != "" {
		w.Refs = append(w.Refs, ref)
	}
}

// Signals are one session's friction signals. The log-derived ones come
// from Analyze; SendBacks, NoteConflicts, DiffLines and the wall-time
// comparison come from the session's ticket and its peers (see Context).
type Signals struct {
	ToolCalls   int      `json:"tool_calls"`
	FailureRefs []string `json:"failure_refs,omitempty"`
	Truncated   bool     `json:"truncated,omitempty"`
	SessionRef  string   `json:"session_ref,omitempty"`
	TokenRef    string   `json:"token_ref,omitempty"`
	DiffRef     string   `json:"diff_ref,omitempty"`
	FailedCalls int      `json:"failed_calls"`
	FailureRate float64  `json:"failure_rate"`

	Repeats       []Repeat `json:"repeats,omitempty"`
	Bursts        []Burst  `json:"bursts,omitempty"`
	TestLoops     []Loop   `json:"test_loops,omitempty"`
	FailFixCycles int      `json:"fail_fix_cycles"`

	Denials        Count `json:"denials"`
	Approvals      Count `json:"approvals"`
	PermissionWait Wait  `json:"permission_wait"`
	IdleWait       Wait  `json:"idle_wait"`
	Compactions    Count `json:"compactions"`
	Conflicts      Count `json:"conflicts"`
	Errors         Count `json:"errors"`

	SendBacks     Count `json:"send_backs"`
	NoteConflicts Count `json:"note_conflicts"`

	Tokens            int64   `json:"tokens,omitempty"`
	DiffLines         int     `json:"diff_lines,omitempty"`
	TokensPerDiffLine float64 `json:"tokens_per_diff_line,omitempty"`

	WallSeconds       int64   `json:"wall_seconds"`
	MedianWallSeconds int64   `json:"median_wall_seconds,omitempty"`
	WallVsMedian      float64 `json:"wall_vs_median,omitempty"`
}

// Context is what Analyze cannot see in the logs: the ticket's notes and
// landed diff, and how long similar sessions took.
type Context struct {
	DiffRef, SessionRef string
	SendBacks           Count
	NoteConflicts       Count
	DiffLines           int
	// MedianWall is the median run time of similar sessions (same task
	// category), or 0 when there are too few to compare.
	MedianWall time.Duration
	// Wall is this session's own run time, compared with MedianWall. Zero
	// uses the span of the trace.
	Wall time.Duration
}

// Result is a session's signals, score and what made up the score.
type Result struct {
	Signals
	// Score is 0–100; higher means more friction.
	Score   int  `json:"score"`
	Flagged bool `json:"flagged"`
	// Components break the score down by signal, so a reader can see why a
	// session scored as it did.
	Components map[string]int `json:"components"`
}

// testCmdRE matches a shell command that runs tests, a linter or a type
// check: the commands whose failure an agent then tries to fix.
var testCmdRE = regexp.MustCompile(`\b(go (test|vet)|golangci-lint|gotestsum|pytest|cargo (test|clippy|check)|bun (run )?(test|typecheck|lint)|npm (run )?(test|typecheck|lint)|pnpm (run )?(test|typecheck|lint)|yarn (test|typecheck|lint)|vitest|jest|playwright test|tsc\b|prek|pre-commit|make (test|check|lint)|ruff|mypy|ty check)`)

// testKey names which test tool a command runs, so a later pass of the same
// tool closes a fail→fix cycle.
func testKey(cmd string) string { return testCmdRE.FindString(cmd) }

// Analyze computes t's signals and score. It is deterministic: the same
// trace and context always give the same result.
func Analyze(t Trace, c Context) Result {
	var s Signals
	s.Tokens = t.Tokens
	s.TokenRef, s.DiffRef, s.SessionRef, s.Truncated = t.TokenRef, c.DiffRef, c.SessionRef, t.Truncated
	s.SendBacks, s.NoteConflicts, s.DiffLines = c.SendBacks, c.NoteConflicts, c.DiffLines

	s.collectTools(t.Events)
	var prev *Event
	for i := range t.Events {
		e := &t.Events[i]
		switch e.Kind {
		case KindTool, KindReply:
			// Used for prompt boundaries below.
		case KindPrompt:
			if prev != nil && prev.Kind == KindReply && !prev.At.IsZero() && e.At.Sub(prev.At) >= IdleGapMin {
				s.IdleWait.add(e.At.Sub(prev.At), e.Ref)
			}
		case KindApproval:
			s.Approvals.add(e.Ref)
			if i+1 < len(t.Events) && !e.At.IsZero() && t.Events[i+1].At.After(e.At) {
				s.PermissionWait.add(t.Events[i+1].At.Sub(e.At), e.Ref)
			}
		case KindCompaction:
			s.Compactions.add(e.Ref)
		case KindError:
			s.Errors.add(e.Ref)
		}
		prev = e
	}
	if first, last := span(t.Events); !first.IsZero() && last.After(first) {
		s.WallSeconds = int64(last.Sub(first) / time.Second)
	}
	if c.Wall > 0 {
		s.WallSeconds = int64(c.Wall / time.Second)
	}
	if c.MedianWall > 0 && s.WallSeconds > 0 {
		s.MedianWallSeconds = int64(c.MedianWall / time.Second)
		s.WallVsMedian = round2(float64(s.WallSeconds) / c.MedianWall.Seconds())
	}
	if s.DiffLines > 0 && s.Tokens > 0 {
		s.TokensPerDiffLine = math.Round(float64(s.Tokens) / float64(s.DiffLines))
	}
	return score(s)
}

// score weighs the signals into a 0–100 score. Each component is capped so
// no single signal flags a session alone except a severe one.
func score(s Signals) Result {
	comp := map[string]int{}
	add := func(name string, v, limit int) {
		if v = min(v, limit); v > 0 {
			comp[name] = v
		}
	}
	if s.ToolCalls >= 10 {
		add("failure_rate", int(math.Round(s.FailureRate*60)), 20)
	}
	failedRepeats, plainRepeats := 0, 0
	for _, r := range s.Repeats {
		switch {
		case r.Failed >= 2:
			failedRepeats++
		case r.Count >= 2*RepeatMin:
			plainRepeats++
		}
	}
	add("repeated_failing_commands", 5*failedRepeats, 15)
	add("repeated_commands", plainRepeats, 4)
	bursts := 0
	for _, b := range s.Bursts {
		bursts += 3 + (b.Len - BurstMin)
	}
	add("failure_bursts", bursts, 12)
	add("test_loops", 6*len(s.TestLoops), 18)
	add("permission_denials", 3*s.Denials.N, 9)
	add("permission_wait", int(s.PermissionWait.Seconds/120), 8)
	add("idle_wait", int(s.IdleWait.Seconds/600), 6)
	add("compactions", 4*s.Compactions.N, 12)
	add("conflicts", 3*max(s.Conflicts.N, s.NoteConflicts.N), 6)
	add("send_backs", 6*s.SendBacks.N, 18)
	add("errors", 2*s.Errors.N, 6)
	switch {
	case s.TokensPerDiffLine >= 100000:
		add("tokens_per_diff_line", 8, 8)
	case s.TokensPerDiffLine >= 40000:
		add("tokens_per_diff_line", 4, 8)
	}
	switch {
	case s.WallVsMedian >= 3:
		add("wall_vs_median", 8, 8)
	case s.WallVsMedian >= 2:
		add("wall_vs_median", 4, 8)
	}
	total := 0
	for _, v := range comp {
		total += v
	}
	total = min(total, 100)
	return Result{Signals: s, Score: total, Flagged: total >= FlagScore, Components: comp}
}

func span(evs []Event) (first, last time.Time) {
	for _, e := range evs {
		if e.At.IsZero() {
			continue
		}
		if first.IsZero() || e.At.Before(first) {
			first = e.At
		}
		end := e.At.Add(e.Duration)
		if end.After(last) {
			last = end
		}
	}
	return first, last
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// Only successful tool calls break a burst; intervening messages do not.
func (s *Signals) collectTools(events []Event) {
	type repeatAcc struct {
		Repeat
		first int
	}
	repeats := map[string]*repeatAcc{}
	var burst Burst
	flushBurst := func() {
		if burst.Len >= BurstMin {
			s.Bursts = append(s.Bursts, burst)
		}
		burst = Burst{}
	}
	for i := range events {
		e := &events[i]
		if e.Kind != KindTool {
			continue
		}
		s.ToolCalls++
		if e.Failed {
			s.FailedCalls++
			if len(s.FailureRefs) < maxRefs {
				s.FailureRefs = append(s.FailureRefs, e.Ref)
			}
			burst.Len++
			if len(burst.Refs) < maxRefs {
				burst.Refs = append(burst.Refs, e.Ref)
			}
		} else {
			flushBurst()
		}
		if e.Denied {
			s.Denials.add(e.Ref)
			s.PermissionWait.add(e.Duration, e.Ref)
		}
		if e.Conflict {
			s.Conflicts.add(e.Ref)
		}
		if e.Command != "" {
			r, ok := repeats[e.Command]
			if !ok {
				r = &repeatAcc{first: i}
				r.Command = e.Command
				repeats[e.Command] = r
			}
			r.Count++
			if e.Failed {
				r.Failed++
			}
			if len(r.Refs) < maxRefs {
				r.Refs = append(r.Refs, e.Ref)
			}
		}
	}
	flushBurst()

	if s.ToolCalls > 0 {
		s.FailureRate = round2(float64(s.FailedCalls) / float64(s.ToolCalls))
	}
	accs := make([]*repeatAcc, 0, len(repeats))
	for _, r := range repeats {
		if r.Count >= RepeatMin {
			accs = append(accs, r)
		}
	}
	slices.SortFunc(accs, func(a, b *repeatAcc) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return a.first - b.first
	})
	for _, r := range accs {
		r.Command = firstNonEmpty(testKey(r.Command), "shell")
		s.Repeats = append(s.Repeats, r.Repeat)
	}
	s.collectLoops(events)
}

// A test consumes all edits since the previous test. Rerunning a failed
// test without another edit is a repeat, not another edit cycle.
func (s *Signals) collectLoops(events []Event) {
	edited := map[string]bool{}
	cycles := map[string]*Loop{}
	failing := map[string]bool{}
	for i := range events {
		e := &events[i]
		if e.Kind != KindTool {
			continue
		}
		switch key := testKey(e.Command); {
		case len(e.Files) > 0 && !e.Failed:
			for _, f := range e.Files {
				edited[f] = true
			}
		case key != "":
			if e.Failed {
				for f := range edited {
					l, ok := cycles[f]
					if !ok {
						l = &Loop{File: f}
						cycles[f] = l
					}
					l.Cycles++
					if len(l.Refs) < maxRefs {
						l.Refs = append(l.Refs, e.Ref)
					}
				}
				failing[key] = true
			} else if failing[key] {
				s.FailFixCycles++
				failing[key] = false
			}
			clear(edited)
		}
	}
	for _, l := range cycles {
		if l.Cycles >= LoopMin {
			l.File = Redact(filepath.Base(l.File))
			s.TestLoops = append(s.TestLoops, *l)
		}
	}
	slices.SortFunc(s.TestLoops, func(a, b Loop) int {
		if a.Cycles != b.Cycles {
			return b.Cycles - a.Cycles
		}
		if a.File == b.File {
			return slices.Compare(a.Refs, b.Refs)
		}
		return strings.Compare(a.File, b.File)
	})
}
