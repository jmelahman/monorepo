// Package vtscreen renders raw terminal output through a small VT emulator,
// returning the text a terminal of the given size would actually show.
//
// Full-screen TUIs (OpenCode's opentui, Claude Code's Ink, agy) draw by
// positioning the cursor and redrawing regions, often on the alternate screen.
// Stripping escape sequences from their stream turns every cursor move into
// noise, so callers that want readable screen text must replay the stream
// against terminal state instead.
package vtscreen

import (
	"strings"

	"github.com/rivo/uniseg"
)

const (
	DefaultCols = 120
	DefaultRows = 40
)

type buffer struct {
	cells [][]string
}

func newBuffer(cols, rows int) *buffer {
	b := &buffer{cells: make([][]string, rows)}
	for r := range b.cells {
		b.cells[r] = blankRow(cols)
	}
	return b
}

func blankRow(cols int) []string {
	row := make([]string, cols)
	for i := range row {
		row[i] = " "
	}
	return row
}

func (b *buffer) clearCell(row, col, cols int) {
	if row < 0 || row >= len(b.cells) || col < 0 || col >= cols {
		return
	}
	if b.cells[row][col] == "" {
		// Continuation cell of a wide character: clear its leading cell too.
		if col > 0 {
			b.cells[row][col-1] = " "
		}
		b.cells[row][col] = " "
		return
	}
	if col+1 < cols && b.cells[row][col+1] == "" {
		b.cells[row][col+1] = " "
	}
	b.cells[row][col] = " "
}

type cursorState struct {
	row, col    int
	wrapPending bool

	faint, inverse bool
}

type emu struct {
	cols, rows int
	main, alt  *buffer
	cur        *buffer

	row, col    int
	wrapPending bool
	wrapEnabled bool

	scrollTop    int
	scrollBottom int

	saved cursorState

	// faint and inverse are the current SGR styles; mask is set by RenderStyles.
	faint, inverse bool
	mask           bool
}

// Render replays raw terminal output on a cols x rows emulator and returns the
// visible text as lines: trailing spaces and blank borders removed, runs of
// blank lines collapsed to one.
func Render(raw []byte, cols, rows int) string {
	return render(raw, cols, rows, false)
}

// Cells in a RenderStyles screen.
const (
	StylePlain   = 'x'
	StyleFaint   = 'f'
	StyleInverse = 'i'
)

// RenderStyles is Render with every visible character replaced by the style it
// is drawn in, so its lines pair up with Render's.
func RenderStyles(raw []byte, cols, rows int) string {
	return render(raw, cols, rows, true)
}

func render(raw []byte, cols, rows int, mask bool) string {
	if cols <= 0 {
		cols = DefaultCols
	}
	if rows <= 0 {
		rows = DefaultRows
	}
	// Keep a bogus resize from allocating absurd grids.
	cols = min(cols, 1000)
	rows = min(rows, 400)

	e := &emu{
		cols:         cols,
		rows:         rows,
		main:         newBuffer(cols, rows),
		alt:          newBuffer(cols, rows),
		wrapEnabled:  true,
		scrollBottom: rows - 1,
		mask:         mask,
	}
	e.cur = e.main

	e.parse(raw)
	return e.render()
}

func (e *emu) parse(raw []byte) {
	for i := 0; i < len(raw); {
		c := raw[i]
		switch {
		case c == 0x1b:
			i = e.escape(raw, i)
		case c == '\r':
			e.col = 0
			e.wrapPending = false
			i++
		case c == '\n' || c == 0x0b || c == 0x0c:
			e.lineFeed()
			e.wrapPending = false
			i++
		case c == '\b':
			if e.col > 0 {
				e.col--
			}
			e.wrapPending = false
			i++
		case c == '\t':
			next := (e.col/8 + 1) * 8
			if next >= e.cols {
				next = e.cols - 1
			}
			e.col = next
			e.wrapPending = false
			i++
		case c < 0x20 || c == 0x7f:
			i++
		default:
			// Collect a run of printable UTF-8 and write it grapheme by
			// grapheme so wide/combining clusters occupy the right cells.
			j := i + 1
			for j < len(raw) && raw[j] >= 0x20 && raw[j] != 0x7f {
				j++
			}
			g := uniseg.NewGraphemes(string(raw[i:j]))
			for g.Next() {
				e.writeGrapheme(g.Str(), g.Width())
			}
			i = j
		}
	}
}

func (e *emu) escape(raw []byte, i int) int {
	if i+1 >= len(raw) {
		return len(raw)
	}
	c := raw[i+1]
	switch c {
	case '[':
		j := i + 2
		for j < len(raw) && (raw[j] < 0x40 || raw[j] > 0x7e) {
			j++
		}
		if j >= len(raw) {
			return len(raw)
		}
		e.csi(string(raw[i+2:j]), raw[j])
		return j + 1
	case ']':
		return e.stringSequence(raw, i+2, true)
	case 'P', '_', '^', 'X':
		return e.stringSequence(raw, i+2, false)
	case '(', ')', '*', '+', '-', '.', '/':
		if i+2 < len(raw) {
			return i + 3
		}
		return len(raw)
	case '7':
		e.saveCursor()
	case '8':
		e.restoreCursor()
	case 'D':
		e.lineFeed()
		e.wrapPending = false
	case 'E':
		e.col = 0
		e.lineFeed()
		e.wrapPending = false
	case 'M':
		e.reverseIndex()
		e.wrapPending = false
	case 'c':
		e.reset()
	}
	return i + 2
}

// stringSequence skips an OSC (BEL or ST terminated) or DCS/APC/PM/SOS
// (ST terminated) payload.
func (e *emu) stringSequence(raw []byte, start int, bel bool) int {
	for j := start; j < len(raw); j++ {
		if bel && raw[j] == 0x07 {
			return j + 1
		}
		if raw[j] == 0x1b && j+1 < len(raw) && raw[j+1] == '\\' {
			return j + 2
		}
	}
	return len(raw)
}

func parseParams(s string) (prefix byte, params []int, inter []byte, final byte) {
	// final is not in s; csi strips it before calling. s holds prefix,
	// parameters and intermediates.
	i := 0
	if i < len(s) && strings.ContainsRune("?><=", rune(s[i])) {
		prefix = s[i]
		i++
	}
	cur := 0
	inNum := false
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x3f {
		ch := s[i]
		switch {
		case ch >= '0' && ch <= '9':
			cur = cur*10 + int(ch-'0')
			inNum = true
		case ch == ';' || ch == ':':
			params = append(params, cur)
			cur = 0
			inNum = false
		default:
			// Intermediates (space, !, ", #, $, %, &, ', etc.) begin here.
			inter = []byte(s[i:])
			i = len(s)
			continue
		}
		i++
	}
	if inNum || len(params) > 0 {
		params = append(params, cur)
	}
	return prefix, params, inter, final
}

func param(params []int, i, def int) int {
	if i < len(params) && params[i] > 0 {
		return params[i]
	}
	return def
}

func (e *emu) csi(s string, final byte) {
	prefix, params, inter, _ := parseParams(s)
	// Sequences with intermediates are queries or options we don't render
	// (DECRQM $p, DECSCUSR SP q, etc.).
	if len(inter) > 0 {
		switch final {
		case 'q', 'p':
			return
		}
	}

	if prefix == '?' {
		if final == 'h' || final == 'l' {
			e.privateMode(params, final == 'h')
		}
		return
	}
	if prefix != 0 {
		return
	}

	if e.moveCursor(final, params) {
		return
	}
	switch final {
	case 'm':
		e.sgr(params)
	case 'J':
		e.eraseDisplay(param(params, 0, 0))
	case 'K':
		e.eraseLine(param(params, 0, 0))
	case 'X': // ECH
		n := param(params, 0, 1)
		for c := e.col; c < min(e.col+n, e.cols); c++ {
			e.cur.clearCell(e.row, c, e.cols)
		}
	case 'L': // IL
		e.insertLines(param(params, 0, 1))
	case 'M': // DL
		e.deleteLines(param(params, 0, 1))
	case '@': // ICH
		e.insertChars(param(params, 0, 1))
	case 'P': // DCH
		e.deleteChars(param(params, 0, 1))
	case 'S': // SU
		e.scrollUp(param(params, 0, 1))
	case 'T': // SD
		e.scrollDown(param(params, 0, 1))
	case 'r': // DECSTBM
		top := param(params, 0, 1) - 1
		bottom := param(params, 1, e.rows) - 1
		if top < 0 {
			top = 0
		}
		if bottom >= e.rows {
			bottom = e.rows - 1
		}
		if top < bottom {
			e.scrollTop, e.scrollBottom = top, bottom
			e.row, e.col = 0, 0
			e.wrapPending = false
		} else {
			e.scrollTop, e.scrollBottom = 0, e.rows-1
		}
	case 's':
		if len(params) == 0 {
			e.saveCursor()
		}
	case 'u':
		e.restoreCursor()
	case 'h':
		// LNM etc. ignored.
	case 'l':
	}
}

// sgr tracks the two styles RenderStyles reports.
func (e *emu) sgr(params []int) {
	if len(params) == 0 {
		params = []int{0}
	}
	for i := 0; i < len(params); i++ {
		switch params[i] {
		case 0:
			e.faint, e.inverse = false, false
		case 2:
			e.faint = true
		case 22:
			e.faint = false
		case 7:
			e.inverse = true
		case 27:
			e.inverse = false
		case 38, 48, 58:
			// Skip an extended color's arguments: "38;2;r;g;b" is not faint.
			if i+1 < len(params) && params[i+1] == 5 {
				i += 2
			} else if i+1 < len(params) && params[i+1] == 2 {
				i += 4
			}
		}
	}
}

func (e *emu) moveCursor(final byte, params []int) bool {
	switch final {
	case 'A': // CUU
		e.moveRow(-param(params, 0, 1))
	case 'B', 'e': // CUD, VPR
		e.moveRow(param(params, 0, 1))
	case 'C', 'a': // CUF, HPR
		e.col = clamp(e.col+param(params, 0, 1), 0, e.cols-1)
		e.wrapPending = false
	case 'D': // CUB
		e.col = clamp(e.col-param(params, 0, 1), 0, e.cols-1)
		e.wrapPending = false
	case 'E': // CNL
		e.moveRow(param(params, 0, 1))
		e.col = 0
		e.wrapPending = false
	case 'F': // CPL
		e.moveRow(-param(params, 0, 1))
		e.col = 0
		e.wrapPending = false
	case 'G', '`': // CHA, HPA
		e.col = clamp(param(params, 0, 1)-1, 0, e.cols-1)
		e.wrapPending = false
	case 'H', 'f': // CUP, HVP
		e.row = clamp(param(params, 0, 1)-1, 0, e.rows-1)
		e.col = clamp(param(params, 1, 1)-1, 0, e.cols-1)
		e.wrapPending = false
	case 'd': // VPA
		e.row = clamp(param(params, 0, 1)-1, 0, e.rows-1)
		e.wrapPending = false
	default:
		return false
	}
	return true
}

func (e *emu) privateMode(params []int, on bool) {
	for _, p := range params {
		switch p {
		case 7:
			e.wrapEnabled = on
		case 47, 1047:
			if on {
				e.enterAlt(false)
			} else {
				e.leaveAlt()
			}
		case 1048:
			if on {
				e.saveCursor()
			} else {
				e.restoreCursor()
			}
		case 1049:
			if on {
				e.enterAlt(true)
			} else {
				e.leaveAlt()
			}
		}
	}
}

func (e *emu) reset() {
	e.main = newBuffer(e.cols, e.rows)
	e.alt = newBuffer(e.cols, e.rows)
	e.cur = e.main
	e.row, e.col = 0, 0
	e.wrapPending = false
	e.wrapEnabled = true
	e.scrollTop, e.scrollBottom = 0, e.rows-1
	e.saved = cursorState{}
	e.faint, e.inverse = false, false
}

func (e *emu) saveCursor() {
	e.saved = cursorState{row: e.row, col: e.col, wrapPending: e.wrapPending, faint: e.faint, inverse: e.inverse}
}

func (e *emu) restoreCursor() {
	e.row = clamp(e.saved.row, 0, e.rows-1)
	e.col = clamp(e.saved.col, 0, e.cols-1)
	e.wrapPending = e.saved.wrapPending
	e.faint, e.inverse = e.saved.faint, e.saved.inverse
}

func (e *emu) enterAlt(fresh bool) {
	if e.cur == e.alt {
		return
	}
	if fresh {
		e.saveCursor()
	}
	e.alt = newBuffer(e.cols, e.rows)
	e.cur = e.alt
	e.row, e.col = 0, 0
	e.wrapPending = false
	e.scrollTop, e.scrollBottom = 0, e.rows-1
}

func (e *emu) leaveAlt() {
	if e.cur != e.alt {
		return
	}
	e.cur = e.main
	e.restoreCursor()
	e.scrollTop, e.scrollBottom = 0, e.rows-1
}

func (e *emu) moveRow(delta int) {
	r := e.row + delta
	if e.row >= e.scrollTop && e.row <= e.scrollBottom {
		r = clamp(r, e.scrollTop, e.scrollBottom)
	} else {
		r = clamp(r, 0, e.rows-1)
	}
	e.row = r
	e.wrapPending = false
}

func (e *emu) lineFeed() {
	if e.row == e.scrollBottom {
		e.scrollUp(1)
	} else if e.row < e.rows-1 {
		e.row++
	}
}

func (e *emu) reverseIndex() {
	if e.row == e.scrollTop {
		e.scrollDown(1)
	} else if e.row > 0 {
		e.row--
	}
}

func (e *emu) writeGrapheme(g string, w int) {
	if w <= 0 {
		if e.mask {
			return
		}
		// Combining mark with no base in this run: attach to the previous cell.
		col := e.col - 1
		if e.wrapPending {
			col = e.col
		}
		if col >= 0 && col < e.cols {
			if e.cur.cells[e.row][col] == "" && col > 0 {
				col--
			}
			if e.cur.cells[e.row][col] != "" {
				e.cur.cells[e.row][col] += g
			}
		}
		return
	}
	if w > e.cols {
		w = e.cols
	}
	if e.mask && g != " " && g != "\u00a0" {
		style := StylePlain
		switch {
		case e.inverse:
			style = StyleInverse
		case e.faint:
			style = StyleFaint
		}
		g = strings.Repeat(string(style), w)
		for _, r := range g {
			e.writeCell(string(r), 1)
		}
		return
	}
	e.writeCell(g, w)
}

// writeCell puts a grapheme w cells wide at the cursor.
func (e *emu) writeCell(g string, w int) {
	if e.wrapPending || e.col+w > e.cols {
		if e.wrapEnabled {
			e.col = 0
			e.lineFeed()
			e.wrapPending = false
		} else if e.col+w > e.cols {
			e.col = max(e.cols-w, 0)
			e.wrapPending = false
		}
	}
	for i := range w {
		e.cur.clearCell(e.row, e.col+i, e.cols)
	}
	e.cur.cells[e.row][e.col] = g
	for i := 1; i < w; i++ {
		e.cur.cells[e.row][e.col+i] = ""
	}
	e.col += w
	if e.col >= e.cols {
		e.col = e.cols - 1
		e.wrapPending = true
	}
}

func (e *emu) eraseDisplay(mode int) {
	switch mode {
	case 0:
		for c := e.col; c < e.cols; c++ {
			e.cur.clearCell(e.row, c, e.cols)
		}
		for r := e.row + 1; r < e.rows; r++ {
			e.cur.cells[r] = blankRow(e.cols)
		}
	case 1:
		for r := range e.row {
			e.cur.cells[r] = blankRow(e.cols)
		}
		for c := 0; c <= e.col; c++ {
			e.cur.clearCell(e.row, c, e.cols)
		}
	default:
		for r := range e.rows {
			e.cur.cells[r] = blankRow(e.cols)
		}
	}
}

func (e *emu) eraseLine(mode int) {
	switch mode {
	case 0:
		for c := e.col; c < e.cols; c++ {
			e.cur.clearCell(e.row, c, e.cols)
		}
	case 1:
		for c := 0; c <= e.col; c++ {
			e.cur.clearCell(e.row, c, e.cols)
		}
	default:
		e.cur.cells[e.row] = blankRow(e.cols)
	}
}

func (e *emu) scrollUp(n int) {
	top, bottom := e.scrollTop, e.scrollBottom
	if top < 0 {
		top = 0
	}
	if bottom >= e.rows {
		bottom = e.rows - 1
	}
	if top >= bottom || n <= 0 {
		return
	}
	n = min(n, bottom-top+1)
	for r := top; r <= bottom-n; r++ {
		e.cur.cells[r] = e.cur.cells[r+n]
	}
	for r := bottom - n + 1; r <= bottom; r++ {
		e.cur.cells[r] = blankRow(e.cols)
	}
}

func (e *emu) scrollDown(n int) {
	top, bottom := e.scrollTop, e.scrollBottom
	if top < 0 {
		top = 0
	}
	if bottom >= e.rows {
		bottom = e.rows - 1
	}
	if top >= bottom || n <= 0 {
		return
	}
	n = min(n, bottom-top+1)
	for r := bottom; r >= top+n; r-- {
		e.cur.cells[r] = e.cur.cells[r-n]
	}
	for r := top; r < top+n; r++ {
		e.cur.cells[r] = blankRow(e.cols)
	}
}

func (e *emu) insertLines(n int) {
	if e.row < e.scrollTop || e.row > e.scrollBottom {
		return
	}
	n = min(n, e.scrollBottom-e.row+1)
	for r := e.scrollBottom; r >= e.row+n; r-- {
		e.cur.cells[r] = e.cur.cells[r-n]
	}
	for r := e.row; r < e.row+n; r++ {
		e.cur.cells[r] = blankRow(e.cols)
	}
}

func (e *emu) deleteLines(n int) {
	if e.row < e.scrollTop || e.row > e.scrollBottom {
		return
	}
	n = min(n, e.scrollBottom-e.row+1)
	for r := e.row; r <= e.scrollBottom-n; r++ {
		e.cur.cells[r] = e.cur.cells[r+n]
	}
	for r := e.scrollBottom - n + 1; r <= e.scrollBottom; r++ {
		e.cur.cells[r] = blankRow(e.cols)
	}
}

func (e *emu) insertChars(n int) {
	if e.col >= e.cols || n <= 0 {
		return
	}
	n = min(n, e.cols-e.col)
	row := e.cur.cells[e.row]
	for c := e.cols - 1; c >= e.col+n; c-- {
		row[c] = row[c-n]
	}
	for c := e.col; c < e.col+n; c++ {
		row[c] = " "
	}
	e.cur.cells[e.row] = row
}

func (e *emu) deleteChars(n int) {
	if e.col >= e.cols || n <= 0 {
		return
	}
	n = min(n, e.cols-e.col)
	row := e.cur.cells[e.row]
	copy(row[e.col:], row[e.col+n:])
	for c := e.cols - n; c < e.cols; c++ {
		row[c] = " "
	}
	e.cur.cells[e.row] = row
}

func (e *emu) render() string {
	rows := e.cur.cells
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		var b strings.Builder
		for _, cell := range row {
			b.WriteString(cell)
		}
		lines = append(lines, strings.TrimRight(b.String(), " "))
	}
	// Drop blank borders.
	start, end := 0, len(lines)
	for start < end && lines[start] == "" {
		start++
	}
	for end > start && lines[end-1] == "" {
		end--
	}
	lines = lines[start:end]
	// Collapse runs of blank lines, matching the readable screen output
	// existing callers and the CLI expect.
	out := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		if line == "" {
			if blank {
				continue
			}
			blank = true
		} else {
			blank = false
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
