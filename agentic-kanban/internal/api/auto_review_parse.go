package api

import (
	"slices"
	"strings"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/modeltext"
)

// cleanReviewerOutput removes terminal escapes and opencode's leading
// "> <agent> · <model>" header line so the verdict and details are clean text
// before parsing, notes, feeds, notices, or worker feedback.
func cleanReviewerOutput(output string) string {
	s := modeltext.Strip(output)
	lines := strings.Split(s, "\n")
	start := 0
	for start < len(lines) {
		trimmed := strings.TrimSpace(lines[start])
		if trimmed == "" || isOpencodeHeaderLine(trimmed) {
			start++
			continue
		}
		break
	}
	return strings.TrimSpace(strings.Join(lines[start:], "\n"))
}

func isOpencodeHeaderLine(line string) bool {
	if !strings.HasPrefix(line, ">") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(line, ">"))
	return strings.Contains(rest, "·")
}

// parseAutoReviewVerdict extracts LGTM or CHANGES NEEDED from the last
// verdict line, plus a compact detail text. The reviewer is asked to end with
// its verdict block, so a verdict mentioned earlier in its progress loses to
// the final one. Leading markdown and labels such as "Verdict:" are ignored;
// only exact verdict prefixes match, so "LGTM — no changes needed" is LGTM and
// "not LGTM" is not a verdict. Command transcript lines ("$ cmd") are dropped
// from the detail.
func parseAutoReviewVerdict(output string) (verdict, detail string, ok bool) {
	lines := dropTranscriptLines(strings.Split(output, "\n"))
	for i, line := range slices.Backward(lines) {
		line := cleanVerdictLine(line)
		if line == "" {
			continue
		}
		if _, matched := matchVerdictPrefix(line, "changes needed"); matched {
			return "changes", strings.TrimSpace(strings.Join(lines[i:], "\n")), true
		}
		if rest, matched := matchVerdictPrefix(line, "lgtm"); matched {
			rest = strings.TrimSpace(rest)
			parts := []string{}
			if rest != "" {
				parts = append(parts, rest)
			}
			for _, after := range lines[i+1:] {
				if s := strings.TrimSpace(after); s != "" {
					parts = append(parts, s)
					break
				}
			}
			return "lgtm", strings.Join(parts, " "), true
		}
	}
	return "", "", false
}

// autoReviewReason returns the reason a reviewer gave on a "Reason: bug" line of
// its findings, or "" when it gave none of the known ones.
func autoReviewReason(findings string) string {
	for line := range strings.Lines(findings) {
		if rest, ok := matchVerdictPrefix(cleanVerdictLine(line), "reason"); ok {
			return db.ParseVerdictReason(rest)
		}
	}
	return ""
}

// dropTranscriptLines removes the "$ cmd" lines a plain-text reviewer prints
// for the shell commands it ran. See REGRESSIONS.md: "Auto-review parses the
// reviewer's final verdict".
func dropTranscriptLines(lines []string) []string {
	kept := lines[:0:0]
	for _, l := range lines {
		if t := strings.TrimSpace(l); t == "$" || strings.HasPrefix(t, "$ ") {
			continue
		}
		kept = append(kept, l)
	}
	return kept
}

const verdictTrim = " \t\r\n*#`_>\"'“”‘’[]():;,.!-–—"

func cleanVerdictLine(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, verdictTrim)
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "verdict") {
		rest := s[len("verdict"):]
		rest = strings.TrimLeft(rest, verdictTrim)
		s = strings.Trim(rest, verdictTrim)
	}
	return strings.TrimSpace(s)
}

func matchVerdictPrefix(line, phrase string) (rest string, ok bool) {
	if len(line) < len(phrase) || !strings.EqualFold(line[:len(phrase)], phrase) {
		return "", false
	}
	if len(line) > len(phrase) {
		next := line[len(phrase)]
		if (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') || (next >= '0' && next <= '9') || next == '_' {
			return "", false
		}
	}
	return strings.TrimLeft(line[len(phrase):], verdictTrim), true
}

func compactOneLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	return truncateRunes(s, maxRunes)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return strings.TrimSpace(string(r[:maxRunes-1])) + "…"
}
