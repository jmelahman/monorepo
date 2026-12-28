package systemone

import "regexp"

var (
	// bearerRE masks an HTTP Bearer credential while keeping the scheme
	// readable so the model still sees that auth was involved.
	bearerRE = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
	// basicAuthRE masks HTTP Basic credentials.
	basicAuthRE = regexp.MustCompile(`(?i)\bBasic\s+[A-Za-z0-9+/=]{8,}`)
	// pemPrivateKeyRE masks PEM private key blocks (including truncated ones).
	pemPrivateKeyRE = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)
	// urlUserInfoRE masks user:password@ credentials embedded in URLs.
	urlUserInfoRE = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+):([^/\s@]+)@`)
	// secretAssignRE masks values assigned to common credential keys, in
	// headers, query strings, env dumps and JSON-ish text.
	secretAssignRE = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_])(["']?)([A-Za-z0-9_-]*(?:api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|client[_-]?secret|auth[_-]?token|token|secret|password|passwd|credential))(["']?)(\s*[:=]\s*)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^\s&,;"']+)`)
	// secretSchemeRE masks well-known prefixed tokens and JWTs even when unlabeled.
	secretSchemeRE = regexp.MustCompile(`\b(?:sk|pk|rk)-[A-Za-z0-9_-]{8,}|\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{8,}|\bgithub_pat_[A-Za-z0-9_]{8,}|\bAKIA[0-9A-Z]{12,}\b|\bxox[baprs]-[A-Za-z0-9-]{8,}|\bAIza[0-9A-Za-z_-]{20,}|\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)
)

const redactedMarker = "[REDACTED]"

// RedactState replaces token-like credentials in state text before it leaves
// the process for a decision model or is persisted in decision_calls. It is a
// pure, best-effort scrubber: it keeps surrounding text and keys so the model
// and reviewers can still judge the state.
func RedactState(s string) string {
	if s == "" {
		return s
	}
	s = pemPrivateKeyRE.ReplaceAllString(s, redactedMarker)
	s = urlUserInfoRE.ReplaceAllString(s, "${1}:"+redactedMarker+"@")
	s = bearerRE.ReplaceAllString(s, "Bearer "+redactedMarker)
	s = basicAuthRE.ReplaceAllString(s, "Basic "+redactedMarker)
	s = secretAssignRE.ReplaceAllString(s, "${1}${2}${3}${4}${5}"+redactedMarker)
	s = secretSchemeRE.ReplaceAllString(s, redactedMarker)
	return s
}

// PrepareState redacts credentials and truncates state text to MaxStateBytes.
// Call sites and storage both pass through PrepareState so unredacted or
// unbounded state is never sent or persisted.
func PrepareState(s string) string {
	return TruncateState(RedactState(s))
}
