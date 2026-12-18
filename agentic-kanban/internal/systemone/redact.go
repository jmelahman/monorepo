package systemone

import "regexp"

var (
	// bearerRE masks an HTTP Bearer credential while keeping the scheme
	// readable so the model still sees that auth was involved.
	bearerRE = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
	// secretAssignRE masks values assigned to common credential keys, in
	// headers, query strings, env dumps and JSON-ish text.
	secretAssignRE = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_])(["']?)([A-Za-z0-9_-]*(?:api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|client[_-]?secret|auth[_-]?token|token|secret|password|passwd|credential))(["']?)(\s*[:=]\s*)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^\s&,;"']+)`)
	// secretSchemeRE masks well-known prefixed tokens even when unlabeled.
	secretSchemeRE = regexp.MustCompile(`\b(?:sk|pk|rk)-[A-Za-z0-9_-]{8,}|\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{8,}|\bAKIA[0-9A-Z]{12,}\b`)
)

const redactedMarker = "[REDACTED]"

// RedactState replaces token-like credentials in state text before it leaves
// the process for a decision model. It is a pure, best-effort scrubber: it
// keeps surrounding text and keys so the model can still judge the error.
func RedactState(s string) string {
	if s == "" {
		return s
	}
	s = bearerRE.ReplaceAllString(s, "Bearer "+redactedMarker)
	s = secretAssignRE.ReplaceAllString(s, "${1}${2}${3}${4}${5}"+redactedMarker)
	s = secretSchemeRE.ReplaceAllString(s, redactedMarker)
	return s
}
