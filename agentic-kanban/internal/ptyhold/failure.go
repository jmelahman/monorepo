package ptyhold

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const failureOutputLimit = 2048

var (
	bearerPattern = regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]+`)
	tokenPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}\b`),
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{8,}\b`),
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{8,}\b`),
		regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{8,}\b`),
	}
)

// formatHolderFailure reports a child that exited before any server connected
// to its holder. The program and its path head the message so a missing or
// hidden CLI is identifiable even when the child's own diagnostics are terse;
// the tail of its PTY output is included with environment secrets redacted.
// See REGRESSIONS.md: "An early PTY exit must name the program and its last output".
func formatHolderFailure(program string, code int, output []byte, env []string) string {
	if strings.TrimSpace(program) == "" {
		program = "unknown"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "program %q exited with status %d before the pty holder accepted a connection", program, code)
	if tail := sanitizeFailureOutput(output, env); tail != "" {
		fmt.Fprintf(&b, "; last output:\n%s", tail)
	}
	return b.String()
}

func sanitizeFailureOutput(output []byte, env []string) string {
	// Redact before clipping so a secret straddling the tail boundary cannot
	// survive as a prefix that no longer matches its env value or token.
	var b strings.Builder
	for _, r := range string(output) {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\r':
			// Collapse CRLF and terminal carriage returns to newlines/spaces.
			if !strings.HasSuffix(b.String(), "\n") {
				b.WriteRune('\n')
			}
		case unicode.IsPrint(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	text := strings.TrimSpace(b.String())
	if text == "" {
		return ""
	}
	text = redactEnvValues(text, env)
	text = bearerPattern.ReplaceAllString(text, "${1}[redacted]")
	for _, re := range tokenPatterns {
		text = re.ReplaceAllString(text, "[redacted]")
	}
	if len(text) > failureOutputLimit {
		text = strings.TrimSpace(text[len(text)-failureOutputLimit:])
	}
	return text
}

func redactEnvValues(text string, env []string) string {
	type secret struct{ value, replacement string }
	var secrets []secret
	for _, kv := range env {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || value == "" {
			continue
		}
		trimmed := strings.TrimSpace(value)
		if len(trimmed) < 3 && !sensitiveEnvName(key) {
			continue
		}
		if safeEnvName(key) && !sensitiveEnvName(key) {
			continue
		}
		if len(trimmed) < 1 {
			continue
		}
		secrets = append(secrets, secret{value: value, replacement: "[redacted]"})
		if trimmed != value {
			secrets = append(secrets, secret{value: trimmed, replacement: "[redacted]"})
		}
	}
	slices.SortFunc(secrets, func(a, b secret) int {
		return len(b.value) - len(a.value)
	})
	for _, s := range secrets {
		text = strings.ReplaceAll(text, s.value, s.replacement)
	}
	return text
}

func safeEnvName(key string) bool {
	switch key {
	case "PATH", "HOME", "PWD", "OLDPWD", "USER", "LOGNAME", "SHELL",
		"TERM", "COLORTERM", "LANG", "TZ", "TMPDIR", "EDITOR", "VISUAL", "PAGER":
		return true
	}
	return strings.HasPrefix(key, "LC_") || strings.HasPrefix(key, "XDG_")
}

func sensitiveEnvName(key string) bool {
	upper := strings.ToUpper(key)
	for _, marker := range []string{
		"TOKEN", "SECRET", "PASSWORD", "PASSWD", "PWD_", "API_KEY", "APIKEY",
		"ACCESS_KEY", "PRIVATE_KEY", "CREDENTIAL", "AUTH", "COOKIE", "SESSION",
	} {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return strings.HasSuffix(upper, "_KEY") || strings.HasSuffix(upper, "_PAT")
}
