package api

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/vtscreen"
)

func (h *handlers) writeScreen(w http.ResponseWriter, r *http.Request, raw []byte, cols, rows uint, err error) {
	if err != nil {
		h.httpError(w, err, 409)
		return
	}
	text := vtscreen.Render(raw, int(cols), int(rows))
	if n := queryInt(r, "lines", 60); n > 0 {
		lines := strings.Split(text, "\n")
		if len(lines) > n {
			text = strings.Join(lines[len(lines)-n:], "\n")
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(text))
}

var (
	ansiSeq = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)
	// cursorMove matches the sequences that move the cursor to another
	// row; each one starts a new line of plain text.
	cursorMove  = regexp.MustCompile(`^\x1b\[[0-9;]*[ABEFHJdf]$`)
	cursorRight = regexp.MustCompile(`^\x1b\[([0-9]*)C$`)
	blankLines  = regexp.MustCompile(`\n[ \t]*(\n[ \t]*)+\n`)
)

// plainText strips terminal control sequences from output, roughly: a TUI's
// cursor moves are lost, so lines can run together, but the words survive.
func plainText(raw []byte) string {
	s := ansiSeq.ReplaceAllStringFunc(string(raw), func(seq string) string {
		if cursorMove.MatchString(seq) {
			return "\n"
		}
		// Terminal UIs draw runs of spaces as cursor-forward moves.
		if m := cursorRight.FindStringSubmatch(seq); m != nil {
			n, _ := strconv.Atoi(m[1])
			return strings.Repeat(" ", max(n, 1))
		}
		return ""
	})
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= ' ' {
			return r
		}
		if r == '\r' {
			return '\n'
		}
		return -1
	}, s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.TrimSpace(blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

func queryInt(r *http.Request, key string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(key)); err == nil {
		return v
	}
	return def
}
