package board

import (
	"regexp"
	"strings"
)

var (
	landedBulletRE = regexp.MustCompile(`(?m)^\s*-\s*([0-9a-fA-F]{7,40})\b`)
	landedParenRE  = regexp.MustCompile(`\(([0-9a-fA-F]{7,40})\)`)
	landedAnySHARe = regexp.MustCompile(`\b([0-9a-fA-F]{7,40})\b`)
)

// LandedCommits extracts the commit SHAs a landing note records: the
// bulleted commits when present, otherwise the parenthesized base-tip SHA.
func LandedCommits(text string) []string {
	var raw []string
	for _, m := range landedBulletRE.FindAllStringSubmatch(text, -1) {
		raw = append(raw, m[1])
	}
	if len(raw) == 0 {
		for _, m := range landedParenRE.FindAllStringSubmatch(text, -1) {
			raw = append(raw, m[1])
		}
	}
	if len(raw) == 0 {
		for _, m := range landedAnySHARe.FindAllStringSubmatch(text, -1) {
			raw = append(raw, m[1])
		}
		if len(raw) > 1 {
			// A branch name or repository path can look hex-ish; keep only
			// the first SHA when the note has no structured commit list.
			raw = raw[:1]
		}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		s = strings.ToLower(s)
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
