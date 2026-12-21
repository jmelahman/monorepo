// Package modeltext strips terminal escape sequences and control characters
// from text produced by a model before it is stored, shown or typed into a
// terminal.
package modeltext

import (
	"strings"
	"unicode"
)

// Strip removes ANSI escape sequences and C0/C1 control characters from s.
// Newlines are kept (CR and CRLF become LF) so multi-line findings stay
// readable; tabs become spaces. Other control characters are dropped.
func Strip(s string) string {
	return strip(s, true)
}

// Inline removes ANSI escape sequences and C0/C1 control characters from s
// and collapses whitespace onto a single line.
func Inline(s string) string {
	return strings.Join(strings.Fields(strip(s, false)), " ")
}

func strip(s string, keepNewlines bool) string {
	runes := []rune(strings.ToValidUTF8(s, "\uFFFD"))
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == 0x1b:
			i = skipEscape(runes, i)
		case r == 0x9b: // C1 CSI
			i = skipCSI(runes, i+1)
		case r == 0x9d || r == 0x90 || r == 0x98 || r == 0x9e || r == 0x9f: // OSC, DCS, SOS, PM, APC
			i = skipString(runes, i+1)
		case r == '\r':
			if keepNewlines {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
			if i+1 < len(runes) && runes[i+1] == '\n' {
				i++
			}
		case r == '\n':
			if keepNewlines {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
		case r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || unicode.IsControl(r):
			// Drop C0/C1 controls.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// skipEscape consumes an ESC sequence starting at rs[i] and returns the index
// of its last rune.
func skipEscape(rs []rune, i int) int {
	if i+1 >= len(rs) {
		return i
	}
	switch rs[i+1] {
	case '[':
		return skipCSI(rs, i+2)
	case ']', 'P', 'X', '^', '_':
		return skipString(rs, i+2)
	}
	j := i + 1
	for j < len(rs) && rs[j] >= 0x20 && rs[j] <= 0x2f {
		j++
	}
	if j < len(rs) && rs[j] >= 0x30 && rs[j] <= 0x7e {
		return j
	}
	return j - 1
}

func skipCSI(rs []rune, j int) int {
	for j < len(rs) {
		if rs[j] >= 0x40 && rs[j] <= 0x7e {
			return j
		}
		j++
	}
	return len(rs) - 1
}

func skipString(rs []rune, j int) int {
	for j < len(rs) {
		switch rs[j] {
		case 0x07, 0x9c: // BEL or C1 ST
			return j
		case 0x1b:
			if j+1 < len(rs) && rs[j+1] == '\\' {
				return j + 1
			}
		}
		j++
	}
	return len(rs) - 1
}
