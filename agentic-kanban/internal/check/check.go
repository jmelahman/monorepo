// Package check builds the shell script for `kanban ticket check` and parses
// its log into per-command results, failed Go/pytest test names, and Go
// single-test rerun outcomes.
package check

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	markerCmdStart   = "=== KANBAN_CHECK_CMD_START "
	markerCmdEnd     = "=== KANBAN_CHECK_CMD_END "
	markerRerunStart = "=== KANBAN_CHECK_RERUN_START "
	markerRerunEnd   = "=== KANBAN_CHECK_RERUN_END "
	markerSuffix     = " ==="
)

// Test failure statuses.
const (
	TestFailed                = "failed"
	TestFailedThenPassedAlone = "failed, then passed alone"
)

// Command statuses.
const (
	CmdPass     = "pass"
	CmdFail     = "fail"
	CmdTimedOut = "timed_out"
	CmdCanceled = "canceled"
	CmdNotRun   = "not_run"
)

// TestResult is one failing test extracted from a check command's log.
type TestResult struct {
	Package string `json:"package,omitempty"`
	Name    string `json:"name"`
	Status  string `json:"status"`
}

// CommandResult is the outcome of one command from director.check.
type CommandResult struct {
	Command        string       `json:"command"`
	Status         string       `json:"status"`
	ExitCode       *int         `json:"exit_code,omitempty"`
	Tests          []TestResult `json:"tests,omitempty"`
	FailedPackages []string     `json:"failed_packages,omitempty"`
	// OutputLines / TotalLines report non-test failure output when no test
	// names were parsed. TruncatedLines is > 0 when output exceeded the preview
	// limit and points users at the full log.
	OutputLines    []string `json:"output_lines,omitempty"`
	TotalLines     int      `json:"total_lines,omitempty"`
	TruncatedLines int      `json:"truncated_lines,omitempty"`
}

// Summary is the structured output of `kanban ticket check`.
type Summary struct {
	Status       string          `json:"status"`
	ExitCode     int             `json:"exit_code"`
	Branch       string          `json:"branch"`
	With         []string        `json:"with,omitempty"`
	WithBranches []string        `json:"with_branches,omitempty"`
	BaseBranch   string          `json:"base_branch"`
	BaseSHA      string          `json:"base_sha"`
	CommitSHA    string          `json:"commit_sha"`
	SourceSHA    string          `json:"source_sha"`
	JobID        int64           `json:"job_id"`
	LogPath      string          `json:"log_path"`
	Error        string          `json:"error,omitempty"`
	Commands     []CommandResult `json:"commands"`
}

// BuildScript returns a POSIX shell script that runs cmds in order, streaming
// output live with start/end markers so ParseLog can report per-command
// status and test failures. When a `go test` command fails with named tests,
// the script reruns only those failing tests once with -v -count=1.
func BuildScript(cmds []string) string {
	var b strings.Builder
	b.WriteString("overall_rc=0\n")
	b.WriteString("cmd_out=$(mktemp \"${TMPDIR:-/tmp}/kanban-check-out.XXXXXX\")\n")
	b.WriteString("rcfile=$(mktemp \"${TMPDIR:-/tmp}/kanban-check-rc.XXXXXX\")\n")
	b.WriteString("rerun_list=$(mktemp \"${TMPDIR:-/tmp}/kanban-check-rerun.XXXXXX\")\n")
	b.WriteString("rerun_rcfile=$(mktemp \"${TMPDIR:-/tmp}/kanban-check-rerun-rc.XXXXXX\")\n")
	b.WriteString("trap 'rm -f \"$cmd_out\" \"$rcfile\" \"$rerun_list\" \"$rerun_rcfile\"' EXIT INT TERM\n")

	for i, cmd := range cmds {
		idx := i + 1
		fmt.Fprintf(&b, "\nprintf '\\n%s%d%s\\n'\n", markerCmdStart, idx, markerSuffix)
		b.WriteString(": >\"$cmd_out\"\n")
		b.WriteString(": >\"$rcfile\"\n")
		// Nested subshell isolates `cd`/`exit`/`set -e` inside cmd while tee
		// streams live output to the job log and preserves the exit status.
		b.WriteString("(\n  (\n")
		b.WriteString(cmd)
		if !strings.HasSuffix(cmd, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("  )\n  printf '%s\\n' \"$?\" >\"$rcfile\"\n) 2>&1 | tee \"$cmd_out\"\n")
		b.WriteString("if [ -s \"$rcfile\" ]; then\n  rc=$(cat \"$rcfile\")\nelse\n  rc=1\nfi\n")
		fmt.Fprintf(&b, "printf '\\n%s%d %%s%s\\n' \"$rc\"\n", markerCmdEnd, idx, markerSuffix)
		b.WriteString("if [ \"$rc\" -ne 0 ] && [ \"$overall_rc\" -eq 0 ]; then\n  overall_rc=\"$rc\"\nfi\n")

		if prefixEnv, flags, ok := extractGoTestRerun(cmd); ok {
			writeGoTestRerunBlock(&b, idx, prefixEnv, flags)
		}
	}

	b.WriteString("\nexit \"$overall_rc\"\n")
	return b.String()
}

func writeGoTestRerunBlock(b *strings.Builder, idx int, prefixEnv, flags []string) {
	b.WriteString("if [ \"$rc\" -ne 0 ]; then\n")
	b.WriteString("  : >\"$rerun_list\"\n")
	b.WriteString(`  awk '
    /^--- FAIL: / {
      name = $3
      if (name != "" && !(name in seen)) {
        seen[name] = 1
        pending = (pending == "" ? name : pending "|" name)
      }
      next
    }
    /^FAIL[ \t]+/ {
      pkg = $2
      if (pkg != "" && pending != "") {
        print pkg "\t" pending
      }
      split("", seen)
      pending = ""
      next
    }
    /^ok[ \t]+/ {
      split("", seen)
      pending = ""
      next
    }
  ' "$cmd_out" >"$rerun_list"` + "\n")
	b.WriteString("  while IFS='\t' read -r rerun_pkg rerun_tests; do\n")
	b.WriteString("    [ -n \"$rerun_pkg\" ] && [ -n \"$rerun_tests\" ] || continue\n")
	b.WriteString("    tests_comma=$(printf '%s' \"$rerun_tests\" | tr '|' ',')\n")
	fmt.Fprintf(b, "    printf '\\n%s%d %%s %%s%s\\n' \"$rerun_pkg\" \"$tests_comma\"\n", markerRerunStart, idx, markerSuffix)
	b.WriteString("    : >\"$rerun_rcfile\"\n")
	b.WriteString("    (\n      ")
	if len(prefixEnv) > 0 {
		b.WriteString("env ")
		for _, kv := range prefixEnv {
			b.WriteString(shQuote(kv))
			b.WriteByte(' ')
		}
	}
	b.WriteString("go test")
	for _, fl := range flags {
		b.WriteByte(' ')
		b.WriteString(shQuote(fl))
	}
	b.WriteString(" -v -count=1 -run \"^(${rerun_tests})$\" \"$rerun_pkg\"\n")
	b.WriteString("      printf '%s\\n' \"$?\" >\"$rerun_rcfile\"\n    ) 2>&1\n")
	b.WriteString("    if [ -s \"$rerun_rcfile\" ]; then\n      rerun_rc=$(cat \"$rerun_rcfile\")\n    else\n      rerun_rc=1\n    fi\n")
	fmt.Fprintf(b, "    printf '\\n%s%d %%s %%s%s\\n' \"$rerun_pkg\" \"$rerun_rc\"\n", markerRerunEnd, idx, markerSuffix)
	b.WriteString("  done <\"$rerun_list\"\n")
	b.WriteString("fi\n")
}

// extractGoTestRerun detects simple `go test` invocations (with optional
// leading KEY=VAL env assignments) and extracts flags worth preserving on a
// single-test rerun. It returns ok=false for compound shell commands or -json.
func extractGoTestRerun(cmd string) (prefixEnv, flags []string, ok bool) {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" || strings.ContainsAny(trimmed, ";&|\n<>`$") {
		return nil, nil, false
	}
	toks := strings.Fields(trimmed)
	i := 0
	for i < len(toks) && isEnvAssign(toks[i]) {
		prefixEnv = append(prefixEnv, toks[i])
		i++
	}
	if i+1 >= len(toks) || toks[i] != "go" || toks[i+1] != "test" {
		return nil, nil, false
	}
	i += 2
	for i < len(toks) {
		tok := toks[i]
		if tok == "--" || !strings.HasPrefix(tok, "-") {
			break
		}
		if tok == "-json" || strings.HasPrefix(tok, "-json=") {
			return nil, nil, false
		}
		switch {
		case tok == "-race", tok == "-short", tok == "-v", tok == "-failfast":
			flags = append(flags, tok)
		case strings.HasPrefix(tok, "-tags="), strings.HasPrefix(tok, "-timeout="), strings.HasPrefix(tok, "-ldflags="), strings.HasPrefix(tok, "-gcflags="), strings.HasPrefix(tok, "-mod="):
			flags = append(flags, tok)
		case tok == "-tags", tok == "-timeout", tok == "-ldflags", tok == "-gcflags", tok == "-mod":
			if i+1 < len(toks) {
				flags = append(flags, tok, toks[i+1])
				i++
			}
		case tok == "-p", tok == "-count", tok == "-run", tok == "-skip", tok == "-parallel", tok == "-cpu", tok == "-bench", tok == "-benchtime":
			// Skip flags that rerun controls or that don't apply to a single-test rerun.
			if i+1 < len(toks) {
				i++
			}
		}
		i++
	}
	return prefixEnv, flags, true
}

func isEnvAssign(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	for i := range eq {
		c := tok[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ParseLog parses the full job log written by BuildScript into per-command
// results. jobState is the final job state ("succeeded", "failed", "timed_out",
// "canceled"). It reads arbitrary line lengths without silently truncating.
func ParseLog(cmds []string, r io.Reader, jobState string) []CommandResult {
	p := newLogParser(cmds)
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			p.feed(line)
		}
		if err != nil {
			break
		}
	}
	p.finalizeIncomplete(jobState)
	p.applyReruns()
	return p.results
}

type logParser struct {
	results     []CommandResult
	curCmd      int
	inRerun     bool
	rerunTests  []string
	cmdBuf      strings.Builder
	rerunBuf    strings.Builder
	rerunStatus map[int]map[string]map[string]string
}

func newLogParser(cmds []string) *logParser {
	results := make([]CommandResult, len(cmds))
	for i, cmd := range cmds {
		results[i] = CommandResult{Command: cmd, Status: CmdNotRun}
	}
	return &logParser{
		results:     results,
		rerunStatus: map[int]map[string]map[string]string{},
	}
}

func (p *logParser) feed(line string) {
	clean := strings.TrimRight(line, "\r\n")
	if p.handleMarker(clean) {
		return
	}
	if p.inRerun {
		p.rerunBuf.WriteString(line)
	} else if p.curCmd > 0 {
		p.cmdBuf.WriteString(line)
	}
}

func (p *logParser) handleMarker(clean string) bool {
	if !strings.HasSuffix(clean, markerSuffix) {
		return false
	}
	switch {
	case strings.HasPrefix(clean, markerCmdStart):
		raw := strings.TrimSuffix(strings.TrimPrefix(clean, markerCmdStart), markerSuffix)
		if idx, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
			p.curCmd = idx
			p.inRerun = false
			p.cmdBuf.Reset()
			if idx >= 1 && idx <= len(p.results) {
				p.results[idx-1].Status = "running"
			}
		}
		return true
	case strings.HasPrefix(clean, markerCmdEnd):
		parts := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(clean, markerCmdEnd), markerSuffix))
		if len(parts) == 2 {
			idx, err1 := strconv.Atoi(parts[0])
			rc, err2 := strconv.Atoi(parts[1])
			if err1 == nil && err2 == nil {
				p.finalizeCmd(idx, rc)
				p.curCmd = 0
			}
		}
		return true
	case strings.HasPrefix(clean, markerRerunStart):
		parts := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(clean, markerRerunStart), markerSuffix))
		if len(parts) == 3 {
			if idx, err := strconv.Atoi(parts[0]); err == nil {
				p.curCmd = idx
				p.inRerun = true
				p.rerunTests = strings.Split(parts[2], ",")
				p.rerunBuf.Reset()
			}
		}
		return true
	case strings.HasPrefix(clean, markerRerunEnd):
		parts := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(clean, markerRerunEnd), markerSuffix))
		if len(parts) == 3 {
			idx, err1 := strconv.Atoi(parts[0])
			rc, err2 := strconv.Atoi(parts[2])
			if err1 == nil && err2 == nil {
				p.finalizeRerun(idx, parts[1], p.rerunTests, rc)
			}
		}
		p.inRerun = false
		p.rerunTests = nil
		p.curCmd = 0
		return true
	}
	return false
}

func (p *logParser) finalizeCmd(idx, exitCode int) {
	if idx < 1 || idx > len(p.results) {
		return
	}
	res := &p.results[idx-1]
	code := exitCode
	res.ExitCode = &code
	out := p.cmdBuf.String()
	p.cmdBuf.Reset()
	if exitCode == 0 {
		res.Status = CmdPass
		return
	}
	res.Status = CmdFail
	recordFailures(res, out)
	if len(res.Tests) == 0 && len(res.FailedPackages) == 0 {
		res.OutputLines, res.TotalLines, res.TruncatedLines = failurePreview(out, 30)
	}
}

func (p *logParser) finalizeRerun(idx int, pkg string, tests []string, exitCode int) {
	out := p.rerunBuf.String()
	p.rerunBuf.Reset()
	if idx < 1 || idx > len(p.results) {
		return
	}
	if p.rerunStatus[idx] == nil {
		p.rerunStatus[idx] = map[string]map[string]string{}
	}
	if p.rerunStatus[idx][pkg] == nil {
		p.rerunStatus[idx][pkg] = map[string]string{}
	}
	maps.Copy(p.rerunStatus[idx][pkg], parseGoRerunOutput(out, tests, exitCode))
}

func (p *logParser) finalizeIncomplete(jobState string) {
	for i := range p.results {
		if p.results[i].Status != "running" {
			continue
		}
		switch jobState {
		case "timed_out":
			p.results[i].Status = CmdTimedOut
		case "canceled":
			p.results[i].Status = CmdCanceled
		default:
			p.results[i].Status = CmdFail
		}
		if p.cmdBuf.Len() > 0 && p.curCmd == i+1 && !p.inRerun {
			recordFailures(&p.results[i], p.cmdBuf.String())
		}
	}
}

func (p *logParser) applyReruns() {
	for idx, pkgs := range p.rerunStatus {
		if idx < 1 || idx > len(p.results) {
			continue
		}
		res := &p.results[idx-1]
		for i := range res.Tests {
			t := &res.Tests[i]
			if t.Package == "" {
				continue
			}
			byTest := pkgs[t.Package]
			if byTest == nil {
				continue
			}
			if st, ok := byTest[topLevelGoTest(t.Name)]; ok {
				t.Status = st
			}
		}
	}
}

func recordFailures(res *CommandResult, out string) {
	goFails, failPkgs := parseGoTestOutput(out)
	res.Tests = append(res.Tests, goFails...)
	res.FailedPackages = failPkgs
	for _, nodeID := range ParsePytestFailures(out) {
		res.Tests = append(res.Tests, TestResult{Name: nodeID, Status: TestFailed})
	}
}

func topLevelGoTest(name string) string {
	before, _, _ := strings.Cut(name, "/")
	return before
}

var (
	goFailLineRE = regexp.MustCompile(`^\s*--- FAIL:\s+(\S+)`)
	goPassLineRE = regexp.MustCompile(`^\s*--- PASS:\s+(\S+)`)
	goFailPkgRE  = regexp.MustCompile(`^FAIL\s+(\S+)`)
	goOkPkgRE    = regexp.MustCompile(`^ok\s+(\S+)`)
	pytestFailRE = regexp.MustCompile(`^(?:FAILED|ERROR)\s+(\S+?)(?:\s+-\s+.*)?$`)
	pytestVerbRE = regexp.MustCompile(`^(\S+::\S+)\s+(?:FAILED|ERROR)(?:\s+\[.*\])?$`)
)

// ParseGoTestFailures returns failed Go test results from go test output.
func ParseGoTestFailures(out string) []TestResult {
	tests, _ := parseGoTestOutput(out)
	return tests
}

func parseGoTestOutput(out string) ([]TestResult, []string) {
	var all []TestResult
	var failPkgs []string
	var pending []string
	seen := map[string]bool{}
	seenPkg := map[string]bool{}

	for raw := range strings.SplitSeq(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		if m := goFailLineRE.FindStringSubmatch(line); m != nil {
			name := m[1]
			if !seen[name] {
				seen[name] = true
				pending = append(pending, name)
			}
			continue
		}
		if m := goFailPkgRE.FindStringSubmatch(line); m != nil {
			pkg := m[1]
			if len(pending) > 0 {
				for _, name := range pending {
					all = append(all, TestResult{Package: pkg, Name: name, Status: TestFailed})
				}
			} else if !seenPkg[pkg] {
				seenPkg[pkg] = true
				failPkgs = append(failPkgs, pkg)
			}
			pending = nil
			clear(seen)
			continue
		}
		if goOkPkgRE.MatchString(line) {
			pending = nil
			clear(seen)
		}
	}
	// If output ended mid-package (e.g. timeout), keep any test names seen.
	for _, name := range pending {
		all = append(all, TestResult{Name: name, Status: TestFailed})
	}
	return all, failPkgs
}

func parseGoRerunOutput(out string, tests []string, exitCode int) map[string]string {
	passed := map[string]bool{}
	failed := map[string]bool{}
	for raw := range strings.SplitSeq(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		if m := goPassLineRE.FindStringSubmatch(line); m != nil {
			passed[m[1]] = true
		} else if m := goFailLineRE.FindStringSubmatch(line); m != nil {
			failed[m[1]] = true
		}
	}
	res := make(map[string]string, len(tests))
	for _, name := range tests {
		switch {
		case failed[name]:
			res[name] = TestFailed
		case passed[name]:
			res[name] = TestFailedThenPassedAlone
		case exitCode == 0:
			res[name] = TestFailedThenPassedAlone
		default:
			res[name] = TestFailed
		}
	}
	return res
}

// ParsePytestFailures extracts unique failed/error nodeids from pytest output.
func ParsePytestFailures(out string) []string {
	var tests []string
	seen := map[string]bool{}
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		tests = append(tests, id)
	}
	for raw := range strings.SplitSeq(out, "\n") {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if m := pytestFailRE.FindStringSubmatch(line); m != nil {
			id := m[1]
			// Filter summary headers like "FAILED" without a path/test nodeid.
			if strings.Contains(id, "::") || strings.Contains(id, ".py") {
				add(id)
			}
			continue
		}
		if m := pytestVerbRE.FindStringSubmatch(line); m != nil {
			add(m[1])
		}
	}
	return tests
}

func failurePreview(out string, maxLines int) (lines []string, total, truncated int) {
	trimmed := strings.TrimRight(out, "\r\n")
	if trimmed == "" {
		return nil, 0, 0
	}
	for raw := range strings.SplitSeq(trimmed, "\n") {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" && len(lines) == 0 {
			continue
		}
		total++
		if len(lines) < maxLines {
			lines = append(lines, line)
		}
	}
	if total > len(lines) {
		truncated = total - len(lines)
	}
	return lines, total, truncated
}

// FormatSummary renders a concise, explicit check result. It never trims test
// names and always labels truncated failure output with the full log path.
func FormatSummary(s Summary) string {
	var b strings.Builder
	status := strings.ToUpper(s.Status)
	if status == "" {
		if s.ExitCode == 0 {
			status = "PASS"
		} else {
			status = "FAIL"
		}
	}
	fmt.Fprintf(&b, "check %s (%d)\n", status, s.ExitCode)
	fmt.Fprintf(&b, "branch: %s\n", s.Branch)
	if len(s.With) > 0 {
		parts := make([]string, len(s.With))
		for i, slug := range s.With {
			if i < len(s.WithBranches) && s.WithBranches[i] != "" && s.WithBranches[i] != slug {
				parts[i] = fmt.Sprintf("%s (%s)", slug, s.WithBranches[i])
			} else {
				parts[i] = slug
			}
		}
		fmt.Fprintf(&b, "with: %s\n", strings.Join(parts, ", "))
	}
	fmt.Fprintf(&b, "base: %s (%s)\n", s.BaseBranch, shortSHA(s.BaseSHA))
	fmt.Fprintf(&b, "commit: %s (rebased)\n", shortSHA(s.CommitSHA))
	if s.JobID != 0 {
		fmt.Fprintf(&b, "job: %d\n", s.JobID)
	}
	b.WriteString("commands:\n")
	for _, c := range s.Commands {
		label := c.Status
		if c.Status == CmdFail && c.ExitCode != nil {
			label = fmt.Sprintf("fail (exit %d)", *c.ExitCode)
		} else if c.Status == CmdNotRun {
			label = "not run"
		} else if c.Status == CmdTimedOut {
			label = "timed out"
		}
		fmt.Fprintf(&b, "  [%s] %s\n", label, c.Command)
		for _, pkg := range c.FailedPackages {
			fmt.Fprintf(&b, "    - %s: failed (no individual test names)\n", pkg)
		}
		// Keep output deterministic without losing any test name.
		for _, t := range c.Tests {
			name := t.Name
			if t.Package != "" {
				name = t.Package + " " + t.Name
			}
			fmt.Fprintf(&b, "    - %s: %s\n", name, t.Status)
		}
		if len(c.Tests) == 0 && len(c.FailedPackages) == 0 && len(c.OutputLines) > 0 {
			for _, line := range c.OutputLines {
				fmt.Fprintf(&b, "    | %s\n", line)
			}
			if c.TruncatedLines > 0 {
				fmt.Fprintf(&b, "    | ... (%d more line(s) in full log)\n", c.TruncatedLines)
			}
		}
	}
	if s.Error != "" {
		fmt.Fprintf(&b, "error: %s\n", s.Error)
	}
	if s.LogPath != "" {
		fmt.Fprintf(&b, "log: %s\n", s.LogPath)
	}
	return b.String()
}

// HasFlakyPass reports whether any command had a Go test fail and then pass
// alone on rerun.
func (s Summary) HasFlakyPass() bool {
	return slices.ContainsFunc(s.Commands, func(c CommandResult) bool {
		return slices.ContainsFunc(c.Tests, func(t TestResult) bool {
			return t.Status == TestFailedThenPassedAlone
		})
	})
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
