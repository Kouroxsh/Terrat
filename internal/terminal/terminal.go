package terminal

import (
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

type parserState int

const (
	stateNormal parserState = iota
	stateEscape
	stateCSI
	stateOSC
	stateOSCEscape
	stateOSCDiscard
	stateOSCDiscardEscape
	stateCharset
)

type Terminal struct {
	output      outputHistory
	trackOutput bool
	eraseEpoch  uint64
	mu          sync.RWMutex

	cols int
	rows int

	lines        [][]Cell
	scrollback   [][]Cell
	historyStore [][]Cell
	maxHistory   int
	scrollOff    int

	linesWrapped        []bool
	altWrapped          []bool
	scrollbackWrapped   []bool
	historyStoreWrapped []bool

	altLines [][]Cell
	isAlt    bool
	altVia   int // DEC mode that entered the alternate screen: 47, 1047 or 1049

	bracketedPaste bool

	autoWrap      bool
	wrapNext      bool
	savedWrapNext bool

	cursorX       int
	cursorY       int
	cursorVisible bool
	cursorStyle   CursorStyle
	saved         savedCursor

	currFG             Color
	currBG             Color
	currFGKind         ColorKind
	currBGKind         ColorKind
	currFGIdx          int
	currBGIdx          int
	currBold           bool
	currDim            bool
	currItalic         bool
	currBlink          bool
	currInverse        bool
	currStrikethrough  bool
	currUnderlineStyle UnderlineStyle
	currULColor        Color
	currULKind         ColorKind
	currULIdx          int
	currLink           *Hyperlink

	originMode   bool
	insertMode   bool
	lineFeedMode bool

	g             [4]rune // G0..G3 charset designations
	gl            int     // charset mapped into GL (SI/SO, LS2/LS3)
	singleShift   int     // pending SS2/SS3 set + 1, 0 for none
	charsetTarget int     // set being designated by ESC ( ) * +

	scrollTop    int
	scrollBottom int

	appCursor      bool
	mouse1000      bool
	mouse1002      bool
	mouse1003      bool
	mouseSGR       bool
	mouseURXVT     bool
	mouseUTF8      bool
	focusReporting bool
	syncOutput     bool
	syncStart      time.Time
	kittyStack     []int

	state       parserState
	pendingUTF8 []byte
	csiRaw      string
	csiPrivate  bool
	csiLeader   rune

	csiIntermediates string
	oscBuffer        []rune

	title        string
	iconTitle    string
	titleStack   []string
	iconStack    []string
	TitleChan    chan string
	ResponseChan chan []byte
	// ClipboardChan queues OSC 52 requests for the app; see
	// DrainClipboardRequests. Queries are queued, never auto-answered.
	ClipboardChan chan ClipboardRequest

	sel Selection

	theme *Theme
}

func New(cols, rows int) *Terminal {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	th := ThemeTerrat
	t := &Terminal{
		cols:          cols,
		rows:          rows,
		maxHistory:    5000,
		cursorVisible: true,
		autoWrap:      true,
		theme:         th,
		currFG:        ColorDefaultFG,
		currBG:        ColorDefaultBG,
		saved:         savedCursor{fg: ColorDefaultFG, bg: ColorDefaultBG, g: [4]rune{'B', 'B', 'B', 'B'}},
		g:             [4]rune{'B', 'B', 'B', 'B'},
		scrollTop:     0,
		scrollBottom:  rows - 1,
		TitleChan:     make(chan string, 16),
		ResponseChan:  make(chan []byte, 16),
		ClipboardChan: make(chan ClipboardRequest, 16),
	}

	t.lines = make([][]Cell, rows)
	t.altLines = make([][]Cell, rows)
	t.linesWrapped = make([]bool, rows)
	t.altWrapped = make([]bool, rows)
	for i := 0; i < rows; i++ {
		t.lines[i] = t.makeRow()
		t.altLines[i] = t.makeRow()
	}

	return t
}

func (t *Terminal) emptyCell() Cell {
	return Cell{
		Char: ' ',
		FG:   t.currFG,
		BG:   t.currBG,
	}
}

func (t *Terminal) emptyRow() []Cell {
	row := make([]Cell, t.cols)
	cell := t.emptyCell()
	for i := range row {
		row[i] = cell
	}
	return row
}

func (t *Terminal) makeRow() []Cell {
	row := make([]Cell, t.cols)
	for i := range row {
		row[i] = EmptyCell()
	}
	return row
}

func (t *Terminal) RLock()   { t.mu.RLock() }
func (t *Terminal) RUnlock() { t.mu.RUnlock() }

func (t *Terminal) Cursor() (int, int, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.CursorLocked()
}

func (t *Terminal) CursorLocked() (int, int, bool) {
	return t.cursorX, t.cursorY, t.cursorVisible
}

func (t *Terminal) GetCell(x, y int) Cell {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.GetCellLocked(x, y)
}

func (t *Terminal) GetCellLocked(x, y int) Cell {
	if x < 0 || x >= t.cols || y >= t.rows {
		return EmptyCell()
	}

	if t.scrollOff > 0 && !t.isAlt {
		targetIdx := (len(t.scrollback) - t.scrollOff) + y
		if targetIdx < 0 {
			return EmptyCell()
		}
		if targetIdx < len(t.scrollback) {
			if x >= 0 && x < len(t.scrollback[targetIdx]) {
				return t.scrollback[targetIdx][x]
			}
			return EmptyCell()
		}
		gridRow := targetIdx - len(t.scrollback)
		grid := t.activeGrid()
		if gridRow >= 0 && gridRow < len(grid) && x >= 0 && x < len(grid[gridRow]) {
			return grid[gridRow][x]
		}
		return EmptyCell()
	}

	if y < 0 && !t.isAlt {
		targetIdx := len(t.scrollback) + y
		if targetIdx >= 0 && targetIdx < len(t.scrollback) {
			if x >= 0 && x < len(t.scrollback[targetIdx]) {
				return t.scrollback[targetIdx][x]
			}
		}
		return EmptyCell()
	}

	grid := t.activeGrid()
	if y >= 0 && y < len(grid) && x >= 0 && x < len(grid[y]) {
		return grid[y][x]
	}
	return EmptyCell()
}

func (t *Terminal) IsAlt() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.isAlt
}

func (t *Terminal) IsAltLocked() bool {
	return t.isAlt
}

func (t *Terminal) BracketedPaste() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.bracketedPaste
}

func (t *Terminal) AppCursor() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.appCursor
}

func (t *Terminal) MouseTracking() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.mouseModeLocked() != MouseModeNone
}

func (t *Terminal) MouseSGR() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.mouseSGR
}

func (t *Terminal) ScrollOff() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.scrollOff
}

func (t *Terminal) ScrollOffLocked() int {
	return t.scrollOff
}

func (t *Terminal) ScrollbackLen() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.scrollback)
}

func (t *Terminal) ScrollbackLenLocked() int {
	return len(t.scrollback)
}

func (t *Terminal) Rows() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.rows
}

func (t *Terminal) GetRowString(y int) string {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if y < 0 || y >= t.rows {
		return ""
	}

	runes := make([]rune, t.cols)
	for x := 0; x < t.cols; x++ {
		cell := t.lines[y][x]
		r := cell.Char
		if r == 0 {
			r = ' '
		}
		runes[x] = r
	}
	return string(runes)
}

func (t *Terminal) GetViewportRowString(y int) string {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if y < 0 || y >= t.rows {
		return ""
	}

	runes := make([]rune, t.cols)
	for x := 0; x < t.cols; x++ {
		cell := t.GetCellLocked(x, y)
		r := cell.Char
		if r == 0 {
			r = ' '
		}
		runes[x] = r
	}
	return string(runes)
}

func lowerRunes(r []rune) []rune {
	out := make([]rune, len(r))
	for i, c := range r {
		out[i] = unicode.ToLower(c)
	}
	return out
}

func matchAt(text, query []rune, x int) bool {
	if x+len(query) > len(text) {
		return false
	}
	for j, qr := range query {
		if text[x+j] != qr {
			return false
		}
	}
	return true
}

type SearchMatchInfo struct {
	Row      int
	StartCol int
	EndCol   int
}

func FindRowMatches(rowStr, query string) []SearchMatchInfo {
	if query == "" {
		return nil
	}
	q := lowerRunes([]rune(query))
	r := lowerRunes([]rune(rowStr))
	var matches []SearchMatchInfo
	for x := 0; x+len(q) <= len(r); {
		if matchAt(r, q, x) {
			matches = append(matches, SearchMatchInfo{StartCol: x, EndCol: x + len(q) - 1})
			x += len(q)
		} else {
			x++
		}
	}
	return matches
}

func (t *Terminal) RowText(y int) (string, []int) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.rowTextLocked(y)
}

func (t *Terminal) rowTextLocked(y int) (string, []int) {
	if y < 0 || y >= t.rows {
		return "", nil
	}
	var runes []rune
	var colMap []int
	for x := 0; x < t.cols; x++ {
		cell := t.GetCellLocked(x, y)
		if cell.Continuation {
			continue
		}
		r := cell.Char
		if r == 0 {
			r = ' '
		}
		runes = append(runes, r)
		colMap = append(colMap, x)
		for _, extra := range cell.ExtraRunes() {
			runes = append(runes, extra)
			colMap = append(colMap, x)
		}
	}

	end := len(runes)
	for end > 0 && runes[end-1] == ' ' {
		end--
	}
	return string(runes[:end]), colMap[:end]
}

func FindRowMatchesCols(text string, colMap []int, query string) []SearchMatchInfo {
	if query == "" {
		return nil
	}
	q := lowerRunes([]rune(query))
	r := lowerRunes([]rune(text))
	var matches []SearchMatchInfo
	for x := 0; x+len(q) <= len(r); {
		if matchAt(r, q, x) {
			start := colMap[x]
			end := colMap[x+len(q)-1]
			if w := RuneWidth(r[x+len(q)-1]); w == 2 {
				end++
			}
			matches = append(matches, SearchMatchInfo{StartCol: start, EndCol: end})
			x += len(q)
		} else {
			x++
		}
	}
	return matches
}

func rowTextOf(row []Cell) (string, []int) {
	var runes []rune
	var colMap []int
	for x := 0; x < len(row); x++ {
		cell := row[x]
		if cell.Continuation {
			continue
		}
		r := cell.Char
		if r == 0 {
			r = ' '
		}
		runes = append(runes, r)
		colMap = append(colMap, x)
		for _, extra := range cell.ExtraRunes() {
			runes = append(runes, extra)
			colMap = append(colMap, x)
		}
	}
	return string(runes), colMap
}

type AbsoluteSearchMatch struct {
	AbsRow   int
	StartCol int
	EndCol   int
}

func (t *Terminal) FindMatches(query string) []AbsoluteSearchMatch {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if query == "" {
		return nil
	}
	q := lowerRunes([]rune(query))

	total := t.rows
	if !t.isAlt {
		total = len(t.scrollback) + t.rows
	}
	rowAt := func(abs int) ([]Cell, bool) {
		if !t.isAlt && abs < len(t.scrollback) {
			w := false
			if abs < len(t.scrollbackWrapped) {
				w = t.scrollbackWrapped[abs]
			}
			return t.scrollback[abs], w
		}
		g := abs
		if !t.isAlt {
			g = abs - len(t.scrollback)
		}
		grid := t.activeGrid()
		wrapped := t.activeWrapped()
		if g < 0 || g >= len(grid) {
			return nil, false
		}
		w := false
		if g < len(wrapped) {
			w = wrapped[g]
		}
		return grid[g], w
	}

	var matches []AbsoluteSearchMatch

	var lineRunes []rune
	var lineCols []int
	var lineRows []int
	flush := func() {
		end := len(lineRunes)
		for end > 0 && lineRunes[end-1] == ' ' {
			end--
		}
		lineRunes = lineRunes[:end]
		lineCols = lineCols[:end]
		lineRows = lineRows[:end]
		if len(lineRunes) == 0 {
			lineRunes = lineRunes[:0]
			lineCols = lineCols[:0]
			lineRows = lineRows[:0]
			return
		}
		lower := lowerRunes(lineRunes)
		for x := 0; x+len(q) <= len(lower); {
			if !matchAt(lower, q, x) {
				x++
				continue
			}

			for s := x; s < x+len(q); {
				row := lineRows[s]
				e := s
				for e+1 < x+len(q) && lineRows[e+1] == row {
					e++
				}
				endCol := lineCols[e]
				if w := RuneWidth(lineRunes[e]); w == 2 {
					endCol++
				}
				matches = append(matches, AbsoluteSearchMatch{AbsRow: row, StartCol: lineCols[s], EndCol: endCol})
				if len(matches) >= 1000 {
					return
				}
				s = e + 1
			}
			x += len(q)
		}
		lineRunes = lineRunes[:0]
		lineCols = lineCols[:0]
		lineRows = lineRows[:0]
	}

	for abs := 0; abs < total; abs++ {
		row, wrapped := rowAt(abs)
		if row == nil {
			continue
		}
		if abs > 0 && !wrapped {
			flush()
			if len(matches) >= 1000 {
				return matches
			}
		}
		text, colMap := rowTextOf(row)
		for i, r := range []rune(text) {
			lineRunes = append(lineRunes, r)
			lineCols = append(lineCols, colMap[i])
			lineRows = append(lineRows, abs)
		}
	}
	flush()
	return matches
}

func (t *Terminal) Theme() *Theme {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.ThemeLocked()
}

func (t *Terminal) ThemeLocked() *Theme {
	if t.theme == nil {
		return ThemeTerrat
	}
	return t.theme
}

func (t *Terminal) SetTheme(theme *Theme) {
	if theme == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	t.theme = theme

	t.currFG = ColorDefaultFG
	t.currBG = ColorDefaultBG
	t.currFGKind = ColorKindDefault
	t.currBGKind = ColorKindDefault

	remap := func(c Color, kind ColorKind, idx int) Color {
		switch kind {
		case ColorKindANSI16:
			if idx >= 0 && idx < 16 {
				return theme.ANSI[idx]
			}
		case ColorKindANSI256:
			return t.ansi256(idx)
		}
		return c
	}
	remapCell := func(cell *Cell) {
		cell.FG = remap(cell.FG, cell.FGKind, int(cell.FGIdx))
		cell.BG = remap(cell.BG, cell.BGKind, int(cell.BGIdx))
		cell.UnderlineColor = remap(cell.UnderlineColor, cell.UnderlineColorKind, int(cell.UnderlineColorIdx))
	}

	for r := range t.lines {
		for c := range t.lines[r] {
			remapCell(&t.lines[r][c])
		}
	}
	for r := range t.altLines {
		for c := range t.altLines[r] {
			remapCell(&t.altLines[r][c])
		}
	}
	for r := range t.scrollback {
		for c := range t.scrollback[r] {
			remapCell(&t.scrollback[r][c])
		}
	}

	t.saved.fg = remap(t.saved.fg, t.saved.fgKind, t.saved.fgIdx)
	t.saved.bg = remap(t.saved.bg, t.saved.bgKind, t.saved.bgIdx)
	t.saved.ulColor = remap(t.saved.ulColor, t.saved.ulKind, t.saved.ulIdx)
	t.currULColor = remap(t.currULColor, t.currULKind, t.currULIdx)
}

func (t *Terminal) ansi256(index int) Color {
	if index < 0 {
		index = 0
	}
	if index > 255 {
		index = 255
	}
	if index < 16 {
		return t.themeANSI(index)
	}
	if index < 232 {
		idx := index - 16
		r := byte((idx / 36) * 51)
		g := byte(((idx % 36) / 6) * 51)
		b := byte((idx % 6) * 51)
		return RGB(r, g, b)
	}
	gray := byte(8 + (index-232)*10)
	return RGB(gray, gray, gray)
}

func (t *Terminal) themeANSI(idx int) Color {
	if t.theme != nil && idx >= 0 && idx < 16 {
		return t.theme.ANSI[idx]
	}
	if idx >= 0 && idx < 16 {
		return ansi16[idx]
	}
	return ColorDefaultFG
}

func (t *Terminal) activeGrid() [][]Cell {
	if t.isAlt {
		return t.altLines
	}
	return t.lines
}

func (t *Terminal) activeWrapped() []bool {
	if t.isAlt {
		return t.altWrapped
	}
	return t.linesWrapped
}

func (t *Terminal) Scroll(delta int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isAlt {
		return
	}

	t.scrollOff += delta
	if t.scrollOff > len(t.scrollback) {
		t.scrollOff = len(t.scrollback)
	}
	if t.scrollOff < 0 {
		t.scrollOff = 0
	}
	if t.sel.Mode != SelectionModeAll {
		t.sel.Active = false
	}
}

func (t *Terminal) ScrollKeepSelection(delta int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isAlt {
		return
	}

	if t.sel.Mode == SelectionModeAll {
		return
	}

	oldOff := t.scrollOff
	t.scrollOff += delta
	if t.scrollOff > len(t.scrollback) {
		t.scrollOff = len(t.scrollback)
	}
	if t.scrollOff < 0 {
		t.scrollOff = 0
	}

	actualDelta := t.scrollOff - oldOff
	if actualDelta != 0 && t.sel.Active {
		t.sel.StartY += actualDelta
		t.sel.OrigStartY += actualDelta
		t.sel.EndY += actualDelta

		_, sY, _, eY := t.sel.Normalized()
		if eY < 0 || sY >= t.rows {
			t.sel.Active = false
		}
	}
}

func (t *Terminal) SetScrollOff(off int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isAlt {
		return
	}

	t.scrollOff = off
	if t.scrollOff > len(t.scrollback) {
		t.scrollOff = len(t.scrollback)
	}
	if t.scrollOff < 0 {
		t.scrollOff = 0
	}
}

func (t *Terminal) ScrollToTop() {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isAlt {
		return
	}

	t.scrollOff = len(t.scrollback)
	if t.sel.Mode != SelectionModeAll {
		t.sel.Active = false
	}
}

func (t *Terminal) ResetScroll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.scrollOff != 0 {
		t.scrollOff = 0
		if t.sel.Mode != SelectionModeAll {
			t.sel.Active = false
		}
	}
}

func logicalLines(rows [][]Cell, wrapped []bool) [][]Cell {
	var lines [][]Cell
	for i, row := range rows {
		if i > 0 && i < len(wrapped) && wrapped[i] && len(lines) > 0 {
			lines[len(lines)-1] = append(lines[len(lines)-1], row...)
		} else {
			line := make([]Cell, len(row))
			copy(line, row)
			lines = append(lines, line)
		}
	}
	return lines
}

func reflowLines(lines [][]Cell, cols int) ([][]Cell, []bool) {
	var rows [][]Cell
	var wrapped []bool
	for _, line := range lines {
		end := len(line)
		for end > 0 && line[end-1].Equal(EmptyCell()) {
			end--
		}
		line = line[:end]
		if len(line) == 0 {
			rows = append(rows, make([]Cell, cols))
			for i := range rows[len(rows)-1] {
				rows[len(rows)-1][i] = EmptyCell()
			}
			wrapped = append(wrapped, false)
			continue
		}
		first := true
		for len(line) > 0 {
			take := cols
			if take > len(line) {
				take = len(line)
			}

			if take < len(line) && take > 0 && line[take-1].Wide {
				take--
			}
			if take == 0 {
				take = 1
			}
			row := make([]Cell, cols)
			for i := range row {
				row[i] = EmptyCell()
			}
			copy(row, line[:take])
			rows = append(rows, row)
			wrapped = append(wrapped, !first)
			first = false
			line = line[take:]
		}
	}
	return rows, wrapped
}

func (t *Terminal) Resize(newCols, newRows int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if newCols == t.cols && newRows == t.rows {
		return
	}
	if newCols <= 0 || newRows <= 0 {
		return
	}

	if t.output.pending && !t.isAlt {
		t.finishOutput(t.cursorY)
	}
	// The main screen's cursor is the live one, or the one saved when an
	// alt-screen program started.
	mainX, mainY := t.cursorX, t.cursorY
	if t.isAlt {
		mainX, mainY = t.saved.x, t.saved.y
	}
	newScrollback, newScrollbackWrapped, newLines, newLinesWrapped, newMainX, newMainY := reflowMain(
		t.scrollback, t.scrollbackWrapped, t.lines, t.linesWrapped,
		mainX, mainY, newCols, newRows, t.maxHistory,
	)
	if t.isAlt {
		t.saved.x, t.saved.y = newMainX, newMainY
	}

	altLines := logicalLines(t.altLines, t.altWrapped)
	altReflowed, altReflowedWrapped := reflowLines(altLines, newCols)
	if len(altReflowed) > newRows {
		altReflowed = altReflowed[len(altReflowed)-newRows:]
		altReflowedWrapped = altReflowedWrapped[len(altReflowedWrapped)-newRows:]
	}
	newAlt := make([][]Cell, newRows)
	newAltWrapped := make([]bool, newRows)
	for r := 0; r < newRows; r++ {
		if r < len(altReflowed) {
			newAlt[r] = altReflowed[r]
			newAltWrapped[r] = altReflowedWrapped[r]
		} else {
			newAlt[r] = make([]Cell, newCols)
			for c := range newAlt[r] {
				newAlt[r][c] = EmptyCell()
			}
		}
	}

	t.cols = newCols
	t.rows = newRows
	t.lines = newLines
	t.altLines = newAlt
	t.linesWrapped = newLinesWrapped
	t.altWrapped = newAltWrapped
	t.scrollback = newScrollback
	t.scrollbackWrapped = newScrollbackWrapped

	t.historyStore = nil
	t.historyStoreWrapped = nil
	if t.scrollOff > len(t.scrollback) {
		t.scrollOff = len(t.scrollback)
	}

	for _, row := range t.lines {
		t.fixRowWide(row)
	}
	for _, row := range t.altLines {
		t.fixRowWide(row)
	}

	t.scrollTop = 0
	t.scrollBottom = newRows - 1

	if !t.isAlt {
		t.cursorX, t.cursorY = newMainX, newMainY
	}
	if t.cursorY >= newRows {
		t.cursorY = newRows - 1
	}
	if t.cursorX >= newCols {
		t.cursorX = newCols - 1
	}
	t.wrapNext = false
	t.sel.Active = false
}

func blankRow(row []Cell) bool {
	empty := EmptyCell()
	for _, c := range row {
		if !c.Equal(empty) {
			return false
		}
	}
	return true
}

// reflowMain rewraps the main screen (scrollback plus grid) to newCols and
// keeps the cursor on the same character it was on. Blank rows below the
// cursor are dropped, and the result is bottom-anchored with the cursor
// always visible: shrinking pushes the oldest lines into scrollback, growing
// pulls them back, and the shell's prompt stays where the cursor is.
func reflowMain(sb [][]Cell, sbWrapped []bool, grid [][]Cell, gridWrapped []bool,
	curX, curY, newCols, newRows, maxHistory int,
) (newSB [][]Cell, newSBWrapped []bool, lines [][]Cell, linesWrapped []bool, newX, newY int) {
	if curY >= len(grid) {
		curY = len(grid) - 1
	}
	if curY < 0 {
		curY = 0
	}
	keep := min(curY+1, len(grid))
	for r := len(grid) - 1; r > curY; r-- {
		if !blankRow(grid[r]) {
			keep = r + 1
			break
		}
	}

	rows := make([][]Cell, 0, len(sb)+keep)
	rows = append(rows, sb...)
	rows = append(rows, grid[:keep]...)
	wrappedAt := func(i int) bool {
		if i < len(sb) {
			return i < len(sbWrapped) && sbWrapped[i]
		}
		g := i - len(sb)
		return g < len(gridWrapped) && gridWrapped[g]
	}

	// Join physical rows into logical lines, noting where the cursor is.
	cursorRow := len(sb) + curY
	var logical [][]Cell
	cursorLine, cursorOff := -1, 0
	for i, row := range rows {
		joined := i > 0 && wrappedAt(i) && len(logical) > 0
		if !joined {
			logical = append(logical, nil)
		}
		last := len(logical) - 1
		if i == cursorRow {
			cursorLine, cursorOff = last, len(logical[last])+max(curX, 0)
		}
		logical[last] = append(logical[last], row...)
	}

	var out [][]Cell
	var outWrapped []bool
	absCursor := 0
	for li, line := range logical {
		r, w := reflowLines([][]Cell{line}, newCols)
		if li == cursorLine {
			need := cursorOff/newCols + 1
			for len(r) < need {
				row := make([]Cell, newCols)
				for c := range row {
					row[c] = EmptyCell()
				}
				r = append(r, row)
				w = append(w, false)
			}
			absCursor = len(out) + cursorOff/newCols
			newX = cursorOff % newCols
		}
		out = append(out, r...)
		outWrapped = append(outWrapped, w...)
	}

	end := len(out)
	start := max(0, end-newRows)
	if absCursor < start {
		start = absCursor
		end = min(len(out), start+newRows)
	}

	lines = make([][]Cell, newRows)
	linesWrapped = make([]bool, newRows)
	for r := 0; r < newRows; r++ {
		if start+r < end {
			lines[r] = out[start+r]
			linesWrapped[r] = outWrapped[start+r]
		} else {
			lines[r] = make([]Cell, newCols)
			for c := range lines[r] {
				lines[r][c] = EmptyCell()
			}
		}
	}
	newSB, newSBWrapped = out[:start], outWrapped[:start]
	if len(newSB) > maxHistory {
		newSB = newSB[len(newSB)-maxHistory:]
		newSBWrapped = newSBWrapped[len(newSBWrapped)-maxHistory:]
	}
	newY = absCursor - start
	return newSB, newSBWrapped, lines, linesWrapped, min(newX, newCols-1), newY
}

func isUTF8Prefix(p []byte) bool {
	if len(p) == 0 {
		return false
	}
	var need int
	switch b := p[0]; {
	case b >= 0xC2 && b <= 0xDF:
		need = 2
	case b >= 0xE0 && b <= 0xEF:
		need = 3
	case b >= 0xF0 && b <= 0xF4:
		need = 4
	default:
		return false
	}
	if len(p) >= need {
		return false
	}
	for _, c := range p[1:] {
		if c < 0x80 || c > 0xBF {
			return false
		}
	}
	return true
}

func (t *Terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	n := len(p)
	if len(t.pendingUTF8) != 0 {
		p = append(t.pendingUTF8, p...)
		t.pendingUTF8 = nil
	}
	idx := 0
	for idx < len(p) {
		if !utf8.FullRune(p[idx:]) {
			if isUTF8Prefix(p[idx:]) {
				t.pendingUTF8 = append([]byte(nil), p[idx:]...)
				break
			}

			t.processRune(utf8.RuneError)
			idx++
			continue
		}
		r, size := utf8.DecodeRune(p[idx:])
		idx += size
		t.processRune(r)
	}

	return n, nil
}

func (t *Terminal) Flush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.pendingUTF8) != 0 {
		t.pendingUTF8 = nil
		t.processRune(utf8.RuneError)
	}
}

func (t *Terminal) processRune(r rune) {
	switch t.state {
	case stateNormal:
		switch r {
		case '\x1b':
			t.state = stateEscape
		case '\n':
			t.lineFeed()
			if t.lineFeedMode {
				t.cursorX = 0
			}
			t.wrapNext = false
		case '\x0e': // SO: map G1 into GL
			t.gl = 1
		case '\x0f': // SI: map G0 into GL
			t.gl = 0
		case '\v', '\f':

			t.lineFeed()
			t.wrapNext = false
		case '\r':
			t.cursorX = 0
			t.wrapNext = false
		case '\b':
			if t.cursorX > 0 {
				t.cursorX--
			}
			t.wrapNext = false
		case '\t':
			t.cursorX = (t.cursorX/8 + 1) * 8
			if t.cursorX >= t.cols {
				t.cursorX = t.cols - 1
			}
			t.wrapNext = false
		case '\a':
		case '\x00':
		default:

			if r >= ' ' && r != 0x7f && !(r >= 0x80 && r <= 0x9f) {
				t.putChar(r)
			}
		}

	case stateEscape:
		switch r {
		case '[':
			t.state = stateCSI
			t.csiRaw = ""
			t.csiPrivate = false
			t.csiLeader = 0
			t.csiIntermediates = ""
		case ']':
			t.state = stateOSC
			t.oscBuffer = nil
		case 'P', 'X', '^', '_':
			// DCS / SOS / PM / APC: swallow the payload up to the string terminator.
			t.state = stateOSCDiscard
		case '(', ')', '*', '+':
			t.charsetTarget = int(r - '(')
			t.state = stateCharset
		case '$':
			// Multibyte charset designation (ESC $ ( C and kin):
			// swallow it; those charsets are not translated.
			t.charsetTarget = -1
			t.state = stateCharset
		case 'n': // LS2
			t.gl = 2
			t.state = stateNormal
		case 'o': // LS3
			t.gl = 3
			t.state = stateNormal
		case 'N': // SS2
			t.singleShift = 3
			t.state = stateNormal
		case 'O': // SS3
			t.singleShift = 4
			t.state = stateNormal
		case '7':
			t.saveCursor()
			t.state = stateNormal
		case '8':
			t.restoreCursor()
			t.state = stateNormal
		case 'M':
			t.reverseIndex()
			t.state = stateNormal
		case '=', '>':
			t.state = stateNormal
		default:
			t.state = stateNormal
		}

	case stateCharset:
		if r >= 0x20 && r <= 0x2f {
			// Intermediate byte of a multi-byte designation; the
			// final byte still designates the set.
			return
		}
		if t.charsetTarget < 0 && r >= '(' && r <= '+' {
			// ESC $ ( C: the set selector follows the '$'.
			return
		}
		if r >= 0x30 && r <= 0x7e && t.charsetTarget >= 0 {
			t.g[t.charsetTarget] = r
		}
		t.state = stateNormal

	case stateCSI:
		if r == '\x1b' {
			t.state = stateEscape
			return
		}
		if r == '\x18' || r == '\x1a' {
			t.state = stateNormal
			return
		}
		if (r == '?' || r == '>' || r == '=' || r == '<') &&
			t.csiLeader == 0 && t.csiRaw == "" && t.csiIntermediates == "" {
			t.csiLeader = r
			if r == '?' {
				t.csiPrivate = true
			}
			return
		}
		if (r >= '0' && r <= '9') || r == ';' || r == ':' {
			if len(t.csiRaw) < 512 {
				t.csiRaw += string(r)
			}
			return
		}
		if r >= 0x20 && r <= 0x2f {
			if len(t.csiIntermediates) < 8 {
				t.csiIntermediates += string(r)
			}
			return
		}

		t.executeCSI(r)
		t.state = stateNormal

	case stateOSC:
		if r == '\x18' || r == '\x1a' {
			t.state = stateNormal
			return
		}
		switch r {
		case '\a':
			t.executeOSC()
			t.state = stateNormal
		case '\x1b':
			t.state = stateOSCEscape
		default:
			limit := 4096
			if len(t.oscBuffer) >= 3 && t.oscBuffer[0] == '5' &&
				t.oscBuffer[1] == '2' && t.oscBuffer[2] == ';' {
				// Clipboard payloads are legitimately larger.
				limit = 256 * 1024
			}
			if len(t.oscBuffer) < limit {
				t.oscBuffer = append(t.oscBuffer, r)
			} else {
				t.oscBuffer = nil
				t.state = stateOSCDiscard
			}
		}

	case stateOSCDiscard:

		switch r {
		case '\a', '\x18', '\x1a':
			t.state = stateNormal
		case '\x1b':
			t.state = stateOSCDiscardEscape
		}

	case stateOSCDiscardEscape:
		if r == '\\' {
			t.state = stateNormal
		} else {
			t.state = stateEscape
			t.processRune(r)
		}

	case stateOSCEscape:
		if r == '\\' {
			t.executeOSC()
			t.state = stateNormal
		} else {
			t.executeOSC()
			t.state = stateEscape
			t.processRune(r)
		}
	}
}

func (t *Terminal) putChar(r rune) {
	r = t.translateCharset(r)
	w := RuneWidth(r)
	if w == 0 {
		if IsZeroWidthAttachable(r) {
			t.attachZeroWidth(r)
		}
		return
	}

	if t.wrapNext {
		if t.autoWrap {
			t.cursorX = 0
			t.lineFeed()

			t.activeWrapped()[t.cursorY] = true
		}
		t.wrapNext = false
	}

	grid := t.activeGrid()

	if w == 2 && t.cursorX == t.cols-1 {
		if t.autoWrap {
			t.cursorX = 0
			t.lineFeed()
			t.activeWrapped()[t.cursorY] = true
			grid = t.activeGrid()
		} else {
			return
		}
	}

	if t.cursorY >= 0 && t.cursorY < t.rows && t.cursorX >= 0 && t.cursorX < t.cols {
		if t.insertMode {
			row := grid[t.cursorY]
			for c := t.cols - 1; c >= t.cursorX+w; c-- {
				row[c] = row[c-w]
			}
			for c := t.cursorX; c < t.cursorX+w && c < t.cols; c++ {
				row[c] = t.emptyCell()
			}
			t.fixRowWide(row)
		}
		if c := grid[t.cursorY][t.cursorX]; c.Continuation || c.Wide {
			t.clearWidePairAt(grid, t.cursorY, t.cursorX)
		}
		grid[t.cursorY][t.cursorX] = Cell{
			Char:               r,
			FG:                 t.currFG,
			BG:                 t.currBG,
			FGKind:             t.currFGKind,
			BGKind:             t.currBGKind,
			FGIdx:              int16(t.currFGIdx),
			BGIdx:              int16(t.currBGIdx),
			Bold:               t.currBold,
			Dim:                t.currDim,
			Italic:             t.currItalic,
			Blink:              t.currBlink,
			Underline:          t.currUnderlineStyle != UnderlineStyleNone,
			Inverse:            t.currInverse,
			Strikethrough:      t.currStrikethrough,
			UnderlineStyle:     t.currUnderlineStyle,
			UnderlineColor:     t.currULColor,
			UnderlineColorKind: t.currULKind,
			UnderlineColorIdx:  int16(t.currULIdx),
			Link:               t.currLink,
			Wide:               w == 2,
		}
		if w == 2 && t.cursorX+1 < t.cols {
			grid[t.cursorY][t.cursorX+1] = Cell{
				Continuation:       true,
				FG:                 t.currFG,
				BG:                 t.currBG,
				FGKind:             t.currFGKind,
				BGKind:             t.currBGKind,
				FGIdx:              int16(t.currFGIdx),
				BGIdx:              int16(t.currBGIdx),
				Underline:          t.currUnderlineStyle != UnderlineStyleNone,
				UnderlineStyle:     t.currUnderlineStyle,
				UnderlineColor:     t.currULColor,
				UnderlineColorKind: t.currULKind,
				UnderlineColorIdx:  int16(t.currULIdx),
				Link:               t.currLink,
			}
		}
	}

	t.cursorX += w
	if t.cursorX >= t.cols {
		t.cursorX = t.cols - 1
		if t.autoWrap {
			t.wrapNext = true
		}
	}
}

func (t *Terminal) attachZeroWidth(r rune) {
	grid := t.activeGrid()
	if t.cursorY < 0 || t.cursorY >= t.rows || t.cursorX <= 0 {
		return
	}
	x := t.cursorX - 1
	if grid[t.cursorY][x].Continuation {
		x--
		if x < 0 {
			return
		}
	}
	prev := &grid[t.cursorY][x]
	if prev.Char == 0 || prev.Char == ' ' {
		return
	}

	extra := prev.ExtraRunes()
	attached := make([]rune, len(extra)+1)
	copy(attached, extra)
	attached[len(extra)] = r
	prev.Extra = &attached
}

func (t *Terminal) clearWidePairAt(grid [][]Cell, y, x int) {
	if y < 0 || y >= len(grid) || x < 0 || x >= len(grid[y]) {
		return
	}
	if grid[y][x].Continuation && x > 0 {
		grid[y][x-1] = t.emptyCell()
	} else if grid[y][x].Wide && x+1 < len(grid[y]) {
		grid[y][x+1] = t.emptyCell()
	}
}

func (t *Terminal) fixRowWide(row []Cell) {
	for x := 0; x < len(row); x++ {
		switch {
		case row[x].Continuation:
			if x == 0 || !row[x-1].Wide {
				row[x] = t.emptyCell()
			}
		case row[x].Wide:
			if x+1 >= len(row) || !row[x+1].Continuation {
				row[x].Wide = false
			}
		}
	}
}

func (t *Terminal) lineFeed() {
	if t.cursorY == t.scrollBottom {
		t.scrollUp(1)
	} else if t.cursorY < t.rows-1 {
		t.cursorY++
	}
}

func (t *Terminal) scrollUp(count int) {
	grid := t.activeGrid()
	wrapped := t.activeWrapped()

	for c := 0; c < count; c++ {
		recycled := grid[t.scrollTop]
		if t.scrollTop == 0 && !t.isAlt && t.maxHistory > 0 {
			if t.output.pending {
				t.output.start--
			}
			enteringWrapped := wrapped[0]
			if len(t.scrollback) == t.maxHistory {
				recycled = t.scrollback[0]
			} else {
				recycled = nil
			}

			if len(t.scrollback) == cap(t.scrollback) && len(t.scrollback) >= t.maxHistory {
				if len(t.historyStore) != 2*t.maxHistory {
					t.historyStore = make([][]Cell, 2*t.maxHistory)
				}
				copy(t.historyStore, t.scrollback)
				clear(t.historyStore[len(t.scrollback):])
				t.scrollback = t.historyStore[:len(t.scrollback)]
				if len(t.historyStoreWrapped) != 2*t.maxHistory {
					t.historyStoreWrapped = make([]bool, 2*t.maxHistory)
				}
				copy(t.historyStoreWrapped, t.scrollbackWrapped)
				clear(t.historyStoreWrapped[len(t.scrollbackWrapped):])
				t.scrollbackWrapped = t.historyStoreWrapped[:len(t.scrollbackWrapped)]
			}
			t.scrollback = append(t.scrollback, grid[0])
			t.scrollbackWrapped = append(t.scrollbackWrapped, enteringWrapped)
			if len(t.scrollback) > t.maxHistory {
				t.scrollback[0] = nil
				t.scrollback = t.scrollback[1:]
				t.scrollbackWrapped = t.scrollbackWrapped[1:]
			} else if t.scrollOff > 0 {
				t.scrollOff++
			}
		}

		for r := t.scrollTop; r < t.scrollBottom; r++ {
			grid[r] = grid[r+1]
			wrapped[r] = wrapped[r+1]
		}

		if len(recycled) != t.cols {
			recycled = t.makeRow()
		} else {
			for i := range recycled {
				recycled[i] = EmptyCell()
			}
		}
		grid[t.scrollBottom] = recycled
		wrapped[t.scrollBottom] = false
	}
	if t.scrollOff > len(t.scrollback) {
		t.scrollOff = len(t.scrollback)
	}
}

func (t *Terminal) reverseIndex() {
	if t.cursorY == t.scrollTop {
		grid := t.activeGrid()
		wrapped := t.activeWrapped()
		recycled := grid[t.scrollBottom]
		for r := t.scrollBottom; r > t.scrollTop; r-- {
			grid[r] = grid[r-1]
			wrapped[r] = wrapped[r-1]
		}
		for i := range recycled {
			recycled[i] = EmptyCell()
		}
		grid[t.scrollTop] = recycled
		wrapped[t.scrollTop] = false
	} else if t.cursorY > 0 {
		t.cursorY--
	}
}

// savedCursor is the DECSC/DECSET 1048 save slot: position, rendition,
// charsets and origin mode.
type savedCursor struct {
	x, y     int
	wrapNext bool
	fg, bg   Color
	fgKind   ColorKind
	bgKind   ColorKind
	fgIdx    int
	bgIdx    int
	bold     bool
	dim      bool
	italic   bool
	blink    bool
	inverse  bool
	strike   bool
	ulStyle  UnderlineStyle
	ulColor  Color
	ulKind   ColorKind
	ulIdx    int
	g        [4]rune
	gl       int
	origin   bool
}

func (t *Terminal) saveCursor() {
	t.saved = savedCursor{
		x: t.cursorX, y: t.cursorY, wrapNext: t.wrapNext,
		fg: t.currFG, bg: t.currBG,
		fgKind: t.currFGKind, bgKind: t.currBGKind,
		fgIdx: t.currFGIdx, bgIdx: t.currBGIdx,
		bold: t.currBold, dim: t.currDim, italic: t.currItalic,
		blink: t.currBlink, inverse: t.currInverse, strike: t.currStrikethrough,
		ulStyle: t.currUnderlineStyle, ulColor: t.currULColor,
		ulKind: t.currULKind, ulIdx: t.currULIdx,
		g: t.g, gl: t.gl, origin: t.originMode,
	}
}

func (t *Terminal) restoreCursor() {
	sv := t.saved
	t.cursorX = sv.x
	t.cursorY = sv.y
	t.wrapNext = sv.wrapNext
	if t.cursorX >= t.cols {
		t.cursorX = t.cols - 1
	}
	if t.cursorX < 0 {
		t.cursorX = 0
	}
	if t.cursorY >= t.rows {
		t.cursorY = t.rows - 1
	}
	if t.cursorY < 0 {
		t.cursorY = 0
	}
	t.currFG, t.currBG = sv.fg, sv.bg
	t.currFGKind, t.currBGKind = sv.fgKind, sv.bgKind
	t.currFGIdx, t.currBGIdx = sv.fgIdx, sv.bgIdx
	t.currBold, t.currDim, t.currItalic = sv.bold, sv.dim, sv.italic
	t.currBlink, t.currInverse, t.currStrikethrough = sv.blink, sv.inverse, sv.strike
	t.currUnderlineStyle = sv.ulStyle
	t.currULColor, t.currULKind, t.currULIdx = sv.ulColor, sv.ulKind, sv.ulIdx
	// A zero designation means the slot was never saved (zero value);
	// keep the live charsets rather than blanking them.
	if sv.g[0] != 0 {
		t.g = sv.g
		t.gl = sv.gl
	}
	t.originMode = sv.origin
}

// csiParam is one semicolon-separated CSI parameter with its colon
// sub-parameters, so forms like 38:2::r:g:b and 4:3 survive parsing
// alongside the semicolon forms.
type csiParam struct {
	val  int
	has  bool
	subs []csiSub
}

type csiSub struct {
	val int
	has bool
}

func parseCSINum(text string) (int, bool) {
	if text == "" {
		return 0, false
	}
	n := 0
	for _, r := range text {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
		if n > 1000000 {
			n = 1000000
		}
	}
	return n, true
}

func parseCSIParams(raw string) []csiParam {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ";")
	if len(parts) > 32 {
		parts = parts[:32]
	}
	params := make([]csiParam, len(parts))
	for i, part := range parts {
		fields := strings.Split(part, ":")
		params[i].val, params[i].has = parseCSINum(fields[0])
		for _, f := range fields[1:] {
			v, has := parseCSINum(f)
			params[i].subs = append(params[i].subs, csiSub{val: v, has: has})
		}
	}
	return params
}

func (t *Terminal) executeCSI(cmd rune) {
	params := parseCSIParams(t.csiRaw)
	args := make([]int, len(params))
	for i, param := range params {
		args[i] = param.val
	}

	arg := func(idx, defaultVal int) int {
		if idx < len(args) && args[idx] > 0 {
			return args[idx]
		}
		return defaultVal
	}

	// Sequences with intermediate bytes: only DECSCUSR and DECRQM are
	// implemented; anything else (DECSTR, DECSCL, ...) is ignored
	// rather than mis-executed as its final byte.
	// A stray space before h/l is tolerated as a plain mode set.
	if t.csiIntermediates != "" &&
		!(t.csiIntermediates == " " && (cmd == 'h' || cmd == 'l')) {
		switch {
		case t.csiIntermediates == " " && cmd == 'q' && t.csiLeader == 0:
			if style := arg(0, 0); style <= 6 {
				t.cursorStyle = CursorStyle(style)
			}
		case t.csiIntermediates == "$" && cmd == 'p' &&
			(t.csiLeader == 0 || t.csiLeader == '?'):
			t.answerDECRQM(t.csiLeader == '?', args)
		}
		return
	}

	// Leader sequences: Kitty keyboard, DA2, DEC private modes. Plain
	// CSI s / CSI u (SCO save/restore) have no leader and fall through.
	switch t.csiLeader {
	case '>':
		switch cmd {
		case 'c':
			if arg(0, 0) == 0 {
				// Secondary DA: VT220 class, matching DA1.
				t.sendResponse([]byte("\x1b[>1;10;0c"))
			}
		case 'u':
			t.kittyPush(arg(0, 0))
		}
		return
	case '<':
		if cmd == 'u' {
			t.kittyPop(arg(0, 1))
		}
		return
	case '=':
		if cmd == 'u' {
			t.kittySet(arg(0, 0), arg(1, 1))
		}
		return
	case '?':
		switch cmd {
		case 'h', 'l':
			for _, mode := range args {
				t.setDECMode(mode, cmd == 'h')
			}
			return
		case 'u':
			t.sendResponse([]byte(fmt.Sprintf("\x1b[?%du", t.KittyKeyboardFlagsLocked())))
			return
		case 'n':
			if arg(0, 0) == 6 {
				// DECXCPR: extended cursor position report.
				t.sendResponse([]byte(fmt.Sprintf("\x1b[?%d;%d;1R",
					t.reportRow(), t.cursorX+1)))
			}
			return
		case 'J', 'K':
			// Selective erase: fall through to the plain erase.
		default:
			return
		}
	}

	grid := t.activeGrid()

	wrapped := t.activeWrapped()

	switch cmd {
	case 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'f', 'd', 'J', 'K':
		t.wrapNext = false
	}

	// In origin mode the cursor is confined to the scroll region.
	minY, maxY := 0, t.rows-1
	if t.originMode {
		minY, maxY = t.scrollTop, t.scrollBottom
	}
	clampY := func() {
		if t.cursorY < minY {
			t.cursorY = minY
		}
		if t.cursorY > maxY {
			t.cursorY = maxY
		}
	}

	switch cmd {
	case 'A':
		n := arg(0, 1)
		if n > t.rows {
			n = t.rows
		}
		t.cursorY -= n
		clampY()

	case 'B':
		n := arg(0, 1)
		if n > t.rows {
			n = t.rows
		}
		t.cursorY += n
		clampY()

	case 'C':
		n := arg(0, 1)
		if n > t.cols {
			n = t.cols
		}
		t.cursorX += n
		if t.cursorX >= t.cols {
			t.cursorX = t.cols - 1
		}

	case 'D':
		n := arg(0, 1)
		if n > t.cols {
			n = t.cols
		}
		t.cursorX -= n
		if t.cursorX < 0 {
			t.cursorX = 0
		}

	case 'E':
		n := arg(0, 1)
		if n > t.rows {
			n = t.rows
		}
		t.cursorY += n
		clampY()
		t.cursorX = 0

	case 'F':
		n := arg(0, 1)
		if n > t.rows {
			n = t.rows
		}
		t.cursorY -= n
		clampY()
		t.cursorX = 0

	case 'G':
		col := arg(0, 1) - 1
		if col < 0 {
			col = 0
		}
		if col >= t.cols {
			col = t.cols - 1
		}
		t.cursorX = col

	case 'H', 'f':
		row := arg(0, 1) - 1
		col := arg(1, 1) - 1
		if t.originMode {
			row += t.scrollTop
		}
		if row < minY {
			row = minY
		}
		if row > maxY {
			row = maxY
		}
		if col < 0 {
			col = 0
		}
		if col >= t.cols {
			col = t.cols - 1
		}
		t.cursorX = col
		t.cursorY = row

	case 'J':
		mode := 0
		if len(args) > 0 {
			mode = args[0]
		}
		switch mode {
		case 0:
			for c := t.cursorX; c < t.cols; c++ {
				grid[t.cursorY][c] = t.emptyCell()
			}
			t.fixRowWide(grid[t.cursorY])
			for r := t.cursorY + 1; r < t.rows; r++ {
				grid[r] = t.emptyRow()
				wrapped[r] = false
			}
		case 1:
			for r := 0; r < t.cursorY; r++ {
				grid[r] = t.emptyRow()
				wrapped[r] = false
			}
			for c := 0; c <= t.cursorX && c < t.cols; c++ {
				grid[t.cursorY][c] = t.emptyCell()
			}
			t.fixRowWide(grid[t.cursorY])
		case 2:
			for r := 0; r < t.rows; r++ {
				grid[r] = t.emptyRow()
				wrapped[r] = false
			}
		case 3:
			t.output = outputHistory{}
			t.eraseEpoch++
			t.scrollback = nil
			t.scrollbackWrapped = nil
			t.historyStore = nil
			t.historyStoreWrapped = nil
			t.scrollOff = 0
		}

	case 'K':
		mode := 0
		if len(args) > 0 {
			mode = args[0]
		}
		switch mode {
		case 0:
			for c := t.cursorX; c < t.cols; c++ {
				grid[t.cursorY][c] = t.emptyCell()
			}
		case 1:
			for c := 0; c <= t.cursorX && c < t.cols; c++ {
				grid[t.cursorY][c] = t.emptyCell()
			}
		case 2:
			for c := 0; c < t.cols; c++ {
				grid[t.cursorY][c] = t.emptyCell()
			}
		}
		t.fixRowWide(grid[t.cursorY])

	case 'd':
		row := arg(0, 1) - 1
		if t.originMode {
			row += t.scrollTop
		}
		if row < minY {
			row = minY
		}
		if row > maxY {
			row = maxY
		}
		t.cursorY = row

	case 'S':
		n := arg(0, 1)
		if n > t.rows {
			n = t.rows
		}
		t.scrollUp(n)

	case 'T':
		n := arg(0, 1)
		if n > t.rows {
			n = t.rows
		}
		for i := 0; i < n; i++ {
			for r := t.scrollBottom; r > t.scrollTop; r-- {
				grid[r] = grid[r-1]
				wrapped[r] = wrapped[r-1]
			}
			grid[t.scrollTop] = t.emptyRow()
			wrapped[t.scrollTop] = false
		}

	case '@':
		n := arg(0, 1)
		if n > t.cols {
			n = t.cols
		}
		row := grid[t.cursorY]
		for c := t.cols - 1; c >= t.cursorX; c-- {
			if c-n >= t.cursorX {
				row[c] = row[c-n]
			} else {
				row[c] = t.emptyCell()
			}
		}
		t.fixRowWide(row)

	case 'X':
		n := arg(0, 1)
		if n > t.cols {
			n = t.cols
		}
		row := grid[t.cursorY]
		for c := t.cursorX; c < t.cursorX+n && c < t.cols; c++ {
			row[c] = t.emptyCell()
		}
		t.fixRowWide(row)

	case 's':
		t.saveCursor()

	case 'u':
		t.restoreCursor()

	case 'L':
		if t.cursorY >= t.scrollTop && t.cursorY <= t.scrollBottom {
			n := arg(0, 1)
			if n > t.rows {
				n = t.rows
			}
			for i := 0; i < n; i++ {
				for r := t.scrollBottom; r > t.cursorY; r-- {
					grid[r] = grid[r-1]
					wrapped[r] = wrapped[r-1]
				}
				grid[t.cursorY] = t.emptyRow()
				wrapped[t.cursorY] = false
			}
		}

	case 'M':
		if t.cursorY >= t.scrollTop && t.cursorY <= t.scrollBottom {
			n := arg(0, 1)
			if n > t.rows {
				n = t.rows
			}
			for i := 0; i < n; i++ {
				for r := t.cursorY; r < t.scrollBottom; r++ {
					grid[r] = grid[r+1]
					wrapped[r] = wrapped[r+1]
				}
				grid[t.scrollBottom] = t.emptyRow()
				wrapped[t.scrollBottom] = false
			}
		}

	case 'P':
		n := arg(0, 1)
		if n > t.cols {
			n = t.cols
		}
		row := grid[t.cursorY]
		for c := t.cursorX; c < t.cols; c++ {
			if c+n < t.cols {
				row[c] = row[c+n]
			} else {
				row[c] = t.emptyCell()
			}
		}
		t.fixRowWide(row)

	case 'r':
		top := arg(0, 1) - 1
		bottom := arg(1, t.rows) - 1

		if top >= 0 && bottom < t.rows && top <= bottom {
			t.scrollTop = top
			t.scrollBottom = bottom
		} else {
			t.scrollTop = 0
			t.scrollBottom = t.rows - 1
		}
		t.cursorX = 0
		t.cursorY = t.homeRow()

	case 'm':
		t.executeSGR(params)

	case 'n':
		switch arg(0, 0) {
		case 6:
			t.sendResponse([]byte(fmt.Sprintf("\x1b[%d;%dR",
				t.reportRow(), t.cursorX+1)))
		case 5:
			t.sendResponse([]byte("\x1b[0n"))
		}

	case 'c':
		if arg(0, 0) == 0 {
			// Primary DA: VT220 class (62) with ANSI color (22),
			// matching the implemented charset/mode/colour support.
			t.sendResponse([]byte("\x1b[?62;22c"))
		}

	case 't':
		switch arg(0, 0) {
		case 22:
			t.pushTitle(arg(1, 0))
		case 23:
			t.popTitle(arg(1, 0))
		case 18:
			// Report text area size in characters.
			t.sendResponse([]byte(fmt.Sprintf("\x1b[8;%d;%dt", t.rows, t.cols)))
		}

	case 'h', 'l':
		// DEC private modes were dispatched by leader above; this is
		// the ANSI mode set.
		enable := cmd == 'h'
		for _, mode := range args {
			switch mode {
			case 4:
				t.insertMode = enable
			case 20:
				t.lineFeedMode = enable
			}
		}
	}
}

func clampByte(v int) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

// sgrColorSpec reads an extended colour after SGR 38/48/58 at params[i],
// accepting both the semicolon form (38;2;r;g;b, 38;5;n) and the colon
// form (38:2::r:g:b, 38:2:r:g:b, 38:5:n). It returns the colour and how
// many extra parameters the semicolon form consumed. A truncated spec
// still consumes its 5/2 marker so it is not reinterpreted as blink/dim.
func (t *Terminal) sgrColorSpec(params []csiParam, i int) (Color, ColorKind, int, int, bool) {
	param := params[i]
	if len(param.subs) > 0 {
		subs := param.subs
		switch subs[0].val {
		case 5:
			if len(subs) >= 2 {
				idx := subs[1].val
				return t.ansi256(idx), ColorKindANSI256, idx, 0, true
			}
		case 2:
			var r, g, b int
			switch {
			case len(subs) >= 5: // 2 : colorspace : r : g : b
				r, g, b = subs[2].val, subs[3].val, subs[4].val
			case len(subs) == 4: // 2 : r : g : b
				r, g, b = subs[1].val, subs[2].val, subs[3].val
			default:
				return 0, ColorKindDefault, 0, 0, false
			}
			return RGB(clampByte(r), clampByte(g), clampByte(b)), ColorKindRGB, 0, 0, true
		}
		return 0, ColorKindDefault, 0, 0, false
	}
	if i+1 >= len(params) {
		return 0, ColorKindDefault, 0, 0, false
	}
	switch params[i+1].val {
	case 5:
		if i+2 < len(params) {
			idx := params[i+2].val
			return t.ansi256(idx), ColorKindANSI256, idx, 2, true
		}
		return 0, ColorKindDefault, 0, 1, false
	case 2:
		if i+4 < len(params) {
			return RGB(clampByte(params[i+2].val), clampByte(params[i+3].val),
				clampByte(params[i+4].val)), ColorKindRGB, 0, 4, true
		}
		consumed := len(params) - 1 - i
		if consumed > 4 {
			consumed = 4
		}
		return 0, ColorKindDefault, 0, consumed, false
	}
	return 0, ColorKindDefault, 0, 0, false
}

func (t *Terminal) executeSGR(params []csiParam) {
	if len(params) == 0 {
		params = []csiParam{{val: 0, has: true}}
	}

	setFG := func(c Color, kind ColorKind, idx int) {
		t.currFG, t.currFGKind, t.currFGIdx = c, kind, idx
	}
	setBG := func(c Color, kind ColorKind, idx int) {
		t.currBG, t.currBGKind, t.currBGIdx = c, kind, idx
	}

	for i := 0; i < len(params); i++ {
		code := params[i].val
		switch {
		case code == 0:
			setFG(ColorDefaultFG, ColorKindDefault, 0)
			setBG(ColorDefaultBG, ColorKindDefault, 0)
			t.currBold = false
			t.currDim = false
			t.currItalic = false
			t.currBlink = false
			t.currUnderlineStyle = UnderlineStyleNone
			t.currULColor, t.currULKind, t.currULIdx = 0, ColorKindDefault, 0
			t.currInverse = false
			t.currStrikethrough = false

		case code == 1:
			t.currBold = true
		case code == 2:
			t.currDim = true
		case code == 3:
			t.currItalic = true
		case code == 4:
			if len(params[i].subs) > 0 {
				if style := params[i].subs[0].val; style <= int(UnderlineStyleDashed) {
					t.currUnderlineStyle = UnderlineStyle(style)
				}
			} else {
				t.currUnderlineStyle = UnderlineStyleSingle
			}
		case code == 5 || code == 6:
			t.currBlink = true
		case code == 7:
			t.currInverse = true
		case code == 9:
			t.currStrikethrough = true
		case code == 21:
			t.currUnderlineStyle = UnderlineStyleDouble
		case code == 22:
			t.currBold = false
			t.currDim = false
		case code == 23:
			t.currItalic = false
		case code == 24:
			t.currUnderlineStyle = UnderlineStyleNone
		case code == 25:
			t.currBlink = false
		case code == 27:
			t.currInverse = false
		case code == 29:
			t.currStrikethrough = false

		case code >= 30 && code <= 37:
			setFG(t.themeANSI(code-30), ColorKindANSI16, code-30)
		case code == 38:
			c, kind, idx, consumed, ok := t.sgrColorSpec(params, i)
			if ok {
				setFG(c, kind, idx)
			}
			i += consumed
		case code == 39:
			setFG(ColorDefaultFG, ColorKindDefault, 0)

		case code >= 40 && code <= 47:
			setBG(t.themeANSI(code-40), ColorKindANSI16, code-40)
		case code == 48:
			c, kind, idx, consumed, ok := t.sgrColorSpec(params, i)
			if ok {
				setBG(c, kind, idx)
			}
			i += consumed
		case code == 49:
			setBG(ColorDefaultBG, ColorKindDefault, 0)

		case code == 58:
			c, kind, idx, consumed, ok := t.sgrColorSpec(params, i)
			if ok {
				t.currULColor, t.currULKind, t.currULIdx = c, kind, idx
			}
			i += consumed
		case code == 59:
			t.currULColor, t.currULKind, t.currULIdx = 0, ColorKindDefault, 0

		case code >= 90 && code <= 97:
			setFG(t.themeANSI(code-90+8), ColorKindANSI16, code-90+8)
		case code >= 100 && code <= 107:
			setBG(t.themeANSI(code-100+8), ColorKindANSI16, code-100+8)
		}
	}
}

func sanitizeTitle(val string) string {
	var sb strings.Builder
	for _, r := range val {
		if r >= 32 && r != 127 && r != '\x1b' {
			sb.WriteRune(r)
		}
	}
	sanitized := sb.String()
	if r := []rune(sanitized); len(r) > 256 {
		sanitized = string(r[:256])
	}
	return sanitized
}

func (t *Terminal) setTitle(val string) {
	t.title = sanitizeTitle(val)
	select {
	case t.TitleChan <- t.title:
	default:
	}
}

func (t *Terminal) executeOSC() {
	content := string(t.oscBuffer)
	parts := strings.SplitN(content, ";", 2)
	if len(parts) != 2 {
		return
	}
	cmd, val := parts[0], parts[1]
	switch cmd {
	case "133":
		t.outputMarker(val)
	case "0":
		t.iconTitle = sanitizeTitle(val)
		t.setTitle(val)
	case "1":
		t.iconTitle = sanitizeTitle(val)
	case "2":
		t.setTitle(val)
	case "8":
		t.executeOSC8(val)
	case "52":
		t.executeOSC52(val)
	}
}

// executeOSC8 handles OSC 8 ; params ; URI. An empty URI ends the link.
func (t *Terminal) executeOSC8(val string) {
	params, uri, found := strings.Cut(val, ";")
	if !found {
		return
	}
	if uri == "" {
		t.currLink = nil
		return
	}
	for _, r := range uri {
		if r < 0x20 || r == 0x7f {
			return
		}
	}
	link := &Hyperlink{URI: uri}
	for _, kv := range strings.Split(params, ":") {
		if id, ok := strings.CutPrefix(kv, "id="); ok {
			link.ID = id
		}
	}
	t.currLink = link
}

// executeOSC52 handles OSC 52 ; selection ; data. Set requests are
// queued decoded for the app; a "?" query is queued as a query and
// never answered by the terminal itself.
func (t *Terminal) executeOSC52(val string) {
	selection, data, found := strings.Cut(val, ";")
	if !found {
		return
	}
	if selection == "" {
		selection = "c"
	}
	req := ClipboardRequest{Selection: selection}
	if data == "?" {
		req.Query = true
	} else {
		decoded, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(data)
			if err != nil {
				return
			}
		}
		req.Data = string(decoded)
	}
	select {
	case t.ClipboardChan <- req:
	default:
	}
}
