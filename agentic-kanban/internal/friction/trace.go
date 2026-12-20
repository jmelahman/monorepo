// Package friction turns a worker session's agent logs into friction signals
// and a score. It reads Claude Code transcripts, Codex rollouts and OpenCode's
// database read-only and bounded, normalizes them into one event stream, and
// scores the stream deterministically. See docs/design/agent-friction.md.
package friction

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

// MaxLogBytes is how much of one log file the parsers read: the last 16 MiB,
// as internal/usage does with OpenCode's log. A longer log is read from that
// point on and its Trace is marked Truncated.
const MaxLogBytes = 16 << 20

// maxLine caps one JSONL record. Claude Code can inline a screenshot as
// base64 in a tool result; a longer record is skipped, not fatal.
const maxLine = 8 << 20

// Kind is what an Event records.
type Kind string

const (
	// KindTool is a tool call with its result: a shell command, an edit, a
	// read. Failed, ExitCode and Denied describe the result.
	KindTool Kind = "tool"
	// KindPrompt is a message sent to the agent: the ticket brief, a
	// director nudge, a user reply.
	KindPrompt Kind = "prompt"
	// KindReply is the agent's text back, which usually ends a turn.
	KindReply Kind = "reply"
	// KindCompaction is the harness compacting the context window.
	KindCompaction Kind = "compaction"
	// KindApproval is the harness asking for an approval or for user input;
	// the agent waits until the next event.
	KindApproval Kind = "approval"
	// KindError is a turn or provider error outside any tool call, such as an
	// aborted turn or a usage limit.
	KindError Kind = "error"
)

// Event is one step of a session, the same shape for every harness.
type Event struct {
	Kind Kind      `json:"kind"`
	At   time.Time `json:"at"`
	// Ref points at the evidence: "<file>:<line>" for JSONL logs (the line
	// counts from where the read started; see Trace.Truncated), or
	// "opencode:<part id>" for OpenCode.
	Ref string `json:"ref"`

	Tool string `json:"tool,omitempty"`
	// Command is a shell command, whitespace-collapsed.
	Command string `json:"command,omitempty"`
	// Files are the paths an edit or write changed.
	Files []string `json:"files,omitempty"`
	// Duration is the time from the call to its result, when known.
	Duration time.Duration `json:"duration,omitempty"`
	ExitCode *int          `json:"exit_code,omitempty"`
	Failed   bool          `json:"failed,omitempty"`
	Denied   bool          `json:"denied,omitempty"`
	// Conflict marks output that reports a merge or rebase conflict.
	Conflict bool `json:"conflict,omitempty"`
	// Excerpt is the start of a failing result, redacted.
	Excerpt string `json:"excerpt,omitempty"`
}

// Trace is one session's normalized events in time order.
type Trace struct {
	Harness string   `json:"harness"`
	Sources []string `json:"sources"`
	Events  []Event  `json:"events"`
	// Tokens is the session's total token count as the harness reports it
	// (input, cached input and output), or 0 when unknown.
	TokenRef string `json:"token_ref,omitempty"`
	Tokens   int64  `json:"tokens,omitempty"`
	// Truncated is set when a log was longer than MaxLogBytes and only its
	// end was read.
	Truncated bool `json:"truncated,omitempty"`
}

// Merge appends other's events, sources and tokens to t and re-sorts the
// events by time, for a session whose agent ran in several logs.
func (t *Trace) Merge(other Trace) {
	if t.Harness == "" {
		t.Harness = other.Harness
	}
	t.Sources = append(t.Sources, other.Sources...)
	t.Events = append(t.Events, other.Events...)
	t.Tokens += other.Tokens
	if other.TokenRef != "" {
		t.TokenRef = other.TokenRef
	}
	t.Truncated = t.Truncated || other.Truncated
	sortEvents(t.Events)
}

// openTail opens path and positions it at most MaxLogBytes before its end.
// skipFirst reports that the read starts mid-file, so the first line is
// partial and must be dropped.
func openTail(path string) (f *os.File, skipFirst bool, err error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, false, err
	}
	if !fi.Mode().IsRegular() {
		return nil, false, errors.New("not a regular log file")
	}
	f, err = os.Open(path)
	if err != nil {
		return nil, false, err
	}
	if fi.Size() > MaxLogBytes {
		if _, err := f.Seek(fi.Size()-MaxLogBytes, io.SeekStart); err != nil {
			f.Close()
			return nil, false, err
		}
		return f, true, nil
	}
	return f, false, nil
}

// eachLine calls fn with every complete line of r and its 1-based number.
// Lines over maxLine are skipped. skipFirst drops the first (partial) line.
func eachLine(r io.Reader, skipFirst bool, fn func(n int, line []byte)) error {
	br := bufio.NewReaderSize(io.LimitReader(r, MaxLogBytes), 64*1024)
	n := 0
	var buf []byte
	tooLong := false
	for {
		chunk, isPrefix, err := br.ReadLine()
		if len(chunk) > 0 || (err == nil && !isPrefix) {
			if !tooLong {
				if len(buf)+len(chunk) > maxLine {
					tooLong, buf = true, buf[:0]
				} else {
					buf = append(buf, chunk...)
				}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if isPrefix {
			continue
		}
		n++
		if !tooLong && (!skipFirst || n != 1) {
			fn(n, bytes.TrimSpace(buf))
		}
		buf, tooLong = buf[:0], false
	}
}

func ref(source string, line int) string { return fmt.Sprintf("%s:%d", source, line) }

var spaceRE = regexp.MustCompile(`\s+`)

// normCommand collapses whitespace so reruns of one command compare equal.
func normCommand(s string) string { return strings.TrimSpace(spaceRE.ReplaceAllString(s, " ")) }

// maxExcerpt caps an Event's excerpt.
const maxExcerpt = 200

var (
	secretAssignRE = regexp.MustCompile(`(?i)\b(api[_-]?key|token|secret|password|passwd|authorization|bearer)(\s*[:=]\s*|\s+)("?)[^\s"']{6,}`)
	secretTokenRE  = regexp.MustCompile(`\b(sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|xox[abp]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|[A-Za-z0-9+/_-]{40,}={0,2})`)
	homeRE         = regexp.MustCompile(`/home/[^/\s]+|/Users/[^/\s]+`)
)

// Redact masks what looks like a credential and the user's home directory in
// s. It is a best effort for excerpts that leave the log.
func Redact(s string) string {
	s = secretAssignRE.ReplaceAllString(s, "$1$2$3[redacted]")
	s = secretTokenRE.ReplaceAllString(s, "[redacted]")
	return homeRE.ReplaceAllString(s, "~")
}

// excerpt returns the redacted, whitespace-collapsed start of s.
func excerpt(s string) string {
	s = normCommand(s)
	if len(s) > maxExcerpt*2 {
		s = s[:maxExcerpt*2]
	}
	s = Redact(s)
	if len(s) > maxExcerpt {
		cut := maxExcerpt
		for cut > 0 && !utf8Start(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

var conflictRE = regexp.MustCompile(`(?m)^CONFLICT \(|could not apply [0-9a-f]{7,}|Merge conflict in `)

// gitIntegrateRE matches a git command that can stop on a conflict.
var gitIntegrateRE = regexp.MustCompile(`\bgit((\s+-[cC])?\s+\S+=\S+|\s+-C\s+\S+)*\s+(rebase|merge|cherry-pick|pull|am|revert|stash\s+(pop|apply))(\s|$)`)

// hasConflict reports a git rebase, merge or similar whose output announces
// a conflict. Output alone is not enough: reading a file or log that quotes
// "CONFLICT (" is not the agent hitting one.
func hasConflict(cmd, out string) bool {
	return gitIntegrateRE.MatchString(cmd) && conflictRE.MatchString(out)
}
