package terminal

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

// MouseMode is the DEC mouse reporting level. The three DEC modes are
// independent flags; the effective level is the highest one still set, so
// resetting 1003 falls back to a still-set 1002 or 1000.
type MouseMode int

const (
	MouseModeNone        MouseMode = iota
	MouseModeNormal                // DEC 1000: press/release only
	MouseModeButtonEvent           // DEC 1002: press/release + motion while a button is held
	MouseModeAnyEvent              // DEC 1003: press/release + all motion
)

// CursorStyle is a DECSCUSR cursor shape (CSI Ps SP q).
type CursorStyle int

const (
	CursorStyleDefault           CursorStyle = 0
	CursorStyleBlinkingBlock     CursorStyle = 1
	CursorStyleSteadyBlock       CursorStyle = 2
	CursorStyleBlinkingUnderline CursorStyle = 3
	CursorStyleSteadyUnderline   CursorStyle = 4
	CursorStyleBlinkingBar       CursorStyle = 5
	CursorStyleSteadyBar         CursorStyle = 6
)

// Blinking reports whether the style blinks. The default style (0) is
// treated as a blinking block, matching xterm.
func (s CursorStyle) Blinking() bool {
	return s == CursorStyleDefault || s == CursorStyleBlinkingBlock ||
		s == CursorStyleBlinkingUnderline || s == CursorStyleBlinkingBar
}

// Kitty keyboard enhancement flags (CSI > flags u and friends).
const (
	KittyFlagDisambiguateEscapes = 1 << iota
	KittyFlagReportEventTypes
	KittyFlagReportAlternateKeys
	KittyFlagReportAllKeys
	KittyFlagReportAssociatedText
)

const kittyFlagMask = KittyFlagDisambiguateEscapes | KittyFlagReportEventTypes |
	KittyFlagReportAlternateKeys | KittyFlagReportAllKeys | KittyFlagReportAssociatedText

// ClipboardRequest is one OSC 52 request queued for the app. For a set
// request Data is the decoded payload (empty means clear). For a query
// (Query true) the terminal deliberately does not answer on its own: the
// app decides whether to reply, e.g. with ClipboardResponse written to
// the PTY, or to ignore the query entirely.
type ClipboardRequest struct {
	Selection string // OSC 52 selection parameter, "c" when unspecified
	Data      string
	Query     bool
}

// ClipboardResponse formats an OSC 52 reply carrying data for selection,
// for the app to write to the PTY when it chooses to answer a query.
func ClipboardResponse(selection, data string) []byte {
	if selection == "" {
		selection = "c"
	}
	selection = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == ';' {
			return -1
		}
		return r
	}, selection)
	if selection == "" {
		selection = "c"
	}
	return []byte("\x1b]52;" + selection + ";" +
		base64.StdEncoding.EncodeToString([]byte(data)) + "\x07")
}

// DrainClipboardRequests returns every queued OSC 52 request without
// blocking. Requests also arrive on ClipboardChan for apps that prefer
// to select on it; draining here consumes from that same queue.
func (t *Terminal) DrainClipboardRequests() []ClipboardRequest {
	var out []ClipboardRequest
	for {
		select {
		case req := <-t.ClipboardChan:
			out = append(out, req)
		default:
			return out
		}
	}
}

// SynchronizedOutput reports whether DEC 2026 synchronized output is
// active: the app is mid-frame and presenting should be deferred until
// it clears or the start time ages past the app's timeout.
func (t *Terminal) SynchronizedOutput() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.syncOutput
}

// SynchronizedOutputStart returns when the current synchronized-output
// frame began. Repeated DECSET 2026 while already active keeps the
// original start, so a stuck app cannot extend the frame forever.
func (t *Terminal) SynchronizedOutputStart() (time.Time, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.syncStart, t.syncOutput
}

// SynchronizedOutputExpired reports whether synchronized output has been
// active for at least timeout, i.e. the app should present anyway.
func (t *Terminal) SynchronizedOutputExpired(timeout time.Duration) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.syncOutput && time.Since(t.syncStart) >= timeout
}

// FocusReporting reports whether DEC 1004 focus reporting is enabled.
func (t *Terminal) FocusReporting() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.focusReporting
}

// FocusEvent returns the sequence to write to the PTY for a focus change,
// or nil when the app has not enabled DEC 1004.
func (t *Terminal) FocusEvent(focused bool) []byte {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if !t.focusReporting {
		return nil
	}
	if focused {
		return []byte("\x1b[I")
	}
	return []byte("\x1b[O")
}

// MouseMode returns the effective DEC mouse reporting level.
func (t *Terminal) MouseMode() MouseMode {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.mouseModeLocked()
}

func (t *Terminal) mouseModeLocked() MouseMode {
	switch {
	case t.mouse1003:
		return MouseModeAnyEvent
	case t.mouse1002:
		return MouseModeButtonEvent
	case t.mouse1000:
		return MouseModeNormal
	}
	return MouseModeNone
}

// MouseURXVT reports whether DEC 1015 (URXVT) mouse encoding is enabled:
// CSI 32+button ; col ; row M. DEC 1006 (SGR) encoding takes precedence
// when both are set.
func (t *Terminal) MouseURXVT() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.mouseURXVT
}

// MouseUTF8 reports whether DEC 1005 (UTF-8) mouse encoding is enabled.
func (t *Terminal) MouseUTF8() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.mouseUTF8
}

// CursorStyle returns the DECSCUSR cursor style last requested.
func (t *Terminal) CursorStyle() CursorStyle {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cursorStyle
}

// OriginMode reports whether DEC 6 origin mode is enabled.
func (t *Terminal) OriginMode() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.originMode
}

// InsertMode reports whether CSI 4 insert mode is enabled.
func (t *Terminal) InsertMode() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.insertMode
}

// Title returns the current window title (OSC 0/2, title stack pops).
func (t *Terminal) Title() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.title
}

// IconTitle returns the current icon title (OSC 0/1).
func (t *Terminal) IconTitle() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.iconTitle
}

// ActiveCharset returns the designation rune of the charset currently
// mapped into GL ('B' for ASCII, '0' for DEC Special Graphics).
func (t *Terminal) ActiveCharset() rune {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.g[t.gl]
}

// KittyKeyboardFlags returns the current Kitty keyboard enhancement
// flags, 0 when the stack is empty or all flags are clear.
func (t *Terminal) KittyKeyboardFlags() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.KittyKeyboardFlagsLocked()
}

func (t *Terminal) KittyKeyboardFlagsLocked() int {
	if len(t.kittyStack) == 0 {
		return 0
	}
	return t.kittyStack[len(t.kittyStack)-1]
}

// reportRow is the 1-based cursor row for CPR, relative to the scroll
// region top in origin mode.
func (t *Terminal) reportRow() int {
	row := t.cursorY + 1
	if t.originMode {
		row = t.cursorY - t.scrollTop + 1
	}
	if row < 1 {
		row = 1
	}
	if row > t.rows {
		row = t.rows
	}
	return row
}

// HyperlinkAt returns the OSC 8 link covering a viewport cell, for app
// hit-testing. The continuation half of a wide character resolves to the
// link of its lead cell.
func (t *Terminal) HyperlinkAt(x, y int) (Hyperlink, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.HyperlinkAtLocked(x, y)
}

func (t *Terminal) HyperlinkAtLocked(x, y int) (Hyperlink, bool) {
	cell := t.GetCellLocked(x, y)
	if cell.Link == nil && cell.Continuation && x > 0 {
		cell = t.GetCellLocked(x-1, y)
	}
	if cell.Link == nil {
		return Hyperlink{}, false
	}
	return *cell.Link, true
}

func (t *Terminal) sendResponse(resp []byte) {
	select {
	case t.ResponseChan <- resp:
	default:
	}
}

// setDECMode applies one DEC private mode set/reset. Caller holds the lock.
func (t *Terminal) setDECMode(mode int, enable bool) {
	switch mode {
	case 1:
		t.appCursor = enable
	case 6:
		if t.originMode != enable {
			t.originMode = enable
			t.cursorX = 0
			t.cursorY = t.homeRow()
			t.wrapNext = false
		}
	case 7:
		t.autoWrap = enable
		t.wrapNext = false
	case 12:
		// Start/stop blinking cursor, expressed through DECSCUSR style.
		if enable {
			switch t.cursorStyle {
			case CursorStyleSteadyBlock, CursorStyleDefault:
				t.cursorStyle = CursorStyleBlinkingBlock
			case CursorStyleSteadyUnderline:
				t.cursorStyle = CursorStyleBlinkingUnderline
			case CursorStyleSteadyBar:
				t.cursorStyle = CursorStyleBlinkingBar
			}
		} else {
			switch t.cursorStyle {
			case CursorStyleBlinkingBlock, CursorStyleDefault:
				t.cursorStyle = CursorStyleSteadyBlock
			case CursorStyleBlinkingUnderline:
				t.cursorStyle = CursorStyleSteadyUnderline
			case CursorStyleBlinkingBar:
				t.cursorStyle = CursorStyleSteadyBar
			}
		}
	case 25:
		t.cursorVisible = enable
	case 47:
		if enable {
			t.enterAlt(47, false)
		} else {
			t.leaveAlt()
		}
	case 1047:
		if enable {
			t.enterAlt(1047, true)
		} else if t.isAlt {
			t.clearAlt()
			t.leaveAlt()
		}
	case 1048:
		if enable {
			t.saveCursor()
		} else {
			t.restoreCursor()
		}
	case 1049:
		if enable {
			if !t.isAlt {
				t.saveCursor()
				t.enterAlt(1049, true)
			}
		} else if t.isAlt {
			via := t.altVia
			t.leaveAlt()
			if via == 1049 {
				// Restore the cursor saved on entry. Modes the app set
				// independently (app cursor, mouse, bracketed paste,
				// focus, ...) are the app's to reset; leaving the
				// alternate screen must not clear them.
				t.restoreCursor()
			}
		}
	case 1000:
		t.mouse1000 = enable
	case 1002:
		t.mouse1002 = enable
	case 1003:
		t.mouse1003 = enable
	case 1004:
		t.focusReporting = enable
	case 1005:
		t.mouseUTF8 = enable
	case 1006:
		t.mouseSGR = enable
	case 1015:
		t.mouseURXVT = enable
	case 2004:
		t.bracketedPaste = enable
	case 2026:
		if enable {
			if !t.syncOutput {
				t.syncOutput = true
				t.syncStart = time.Now()
			}
		} else {
			t.syncOutput = false
			t.syncStart = time.Time{}
		}
	}
}

// decModeState reports a DEC private mode for DECRQM: 1 set, 2 reset,
// 0 not recognized.
func (t *Terminal) decModeState(mode int) int {
	state := func(on bool) int {
		if on {
			return 1
		}
		return 2
	}
	switch mode {
	case 1:
		return state(t.appCursor)
	case 6:
		return state(t.originMode)
	case 7:
		return state(t.autoWrap)
	case 12:
		return state(t.cursorStyle.Blinking())
	case 25:
		return state(t.cursorVisible)
	case 47, 1047, 1049:
		return state(t.isAlt && t.altVia == mode)
	case 1000:
		return state(t.mouse1000)
	case 1002:
		return state(t.mouse1002)
	case 1003:
		return state(t.mouse1003)
	case 1004:
		return state(t.focusReporting)
	case 1005:
		return state(t.mouseUTF8)
	case 1006:
		return state(t.mouseSGR)
	case 1015:
		return state(t.mouseURXVT)
	case 2004:
		return state(t.bracketedPaste)
	case 2026:
		return state(t.syncOutput)
	}
	return 0
}

// ansiModeState reports an ANSI mode for DECRQM.
func (t *Terminal) ansiModeState(mode int) int {
	state := func(on bool) int {
		if on {
			return 1
		}
		return 2
	}
	switch mode {
	case 4:
		return state(t.insertMode)
	case 20:
		return state(t.lineFeedMode)
	}
	return 0
}

// answerDECRQM replies to CSI ? Ps $ p (private) or CSI Ps $ p.
func (t *Terminal) answerDECRQM(private bool, modes []int) {
	if len(modes) == 0 {
		modes = []int{0}
	}
	for _, mode := range modes {
		var resp string
		if private {
			resp = fmt.Sprintf("\x1b[?%d;%d$y", mode, t.decModeState(mode))
		} else {
			resp = fmt.Sprintf("\x1b[%d;%d$y", mode, t.ansiModeState(mode))
		}
		t.sendResponse([]byte(resp))
	}
}

func (t *Terminal) homeRow() int {
	if t.originMode {
		return t.scrollTop
	}
	return 0
}

func (t *Terminal) clearAlt() {
	for r := range t.altLines {
		t.altLines[r] = t.makeRow()
	}
	clear(t.altWrapped)
}

// enterAlt switches to the alternate screen. Mode 47 keeps whatever the
// alternate buffer held; 1047 and 1049 clear it first.
func (t *Terminal) enterAlt(mode int, clearBuffer bool) {
	if !t.isAlt {
		t.isAlt = true
		t.altVia = mode
		t.scrollTop = 0
		t.scrollBottom = t.rows - 1
		t.scrollOff = 0
	}
	if clearBuffer {
		t.clearAlt()
	}
}

func (t *Terminal) leaveAlt() {
	if !t.isAlt {
		return
	}
	t.isAlt = false
	t.altVia = 0
	t.scrollTop = 0
	t.scrollBottom = t.rows - 1
	t.scrollOff = 0
}

// pushTitle/popTitle implement CSI 22/23 t. Selector 0 is both titles,
// 1 the icon title, 2 the window title.
func (t *Terminal) pushTitle(selector int) {
	const maxStack = 32
	if selector == 0 || selector == 1 {
		if len(t.iconStack) >= maxStack {
			t.iconStack = t.iconStack[1:]
		}
		t.iconStack = append(t.iconStack, t.iconTitle)
	}
	if selector == 0 || selector == 2 {
		if len(t.titleStack) >= maxStack {
			t.titleStack = t.titleStack[1:]
		}
		t.titleStack = append(t.titleStack, t.title)
	}
}

func (t *Terminal) popTitle(selector int) {
	if selector == 0 || selector == 1 {
		if n := len(t.iconStack); n > 0 {
			t.iconTitle = t.iconStack[n-1]
			t.iconStack = t.iconStack[:n-1]
		}
	}
	if selector == 0 || selector == 2 {
		if n := len(t.titleStack); n > 0 {
			t.title = t.titleStack[n-1]
			t.titleStack = t.titleStack[:n-1]
			select {
			case t.TitleChan <- t.title:
			default:
			}
		}
	}
}

func (t *Terminal) kittyPush(flags int) {
	const maxStack = 32
	if len(t.kittyStack) >= maxStack {
		t.kittyStack = t.kittyStack[1:]
	}
	t.kittyStack = append(t.kittyStack, flags&kittyFlagMask)
}

func (t *Terminal) kittyPop(count int) {
	if count < 1 {
		count = 1
	}
	if count > len(t.kittyStack) {
		count = len(t.kittyStack)
	}
	t.kittyStack = t.kittyStack[:len(t.kittyStack)-count]
}

// kittySet applies CSI = flags ; mode u: mode 1 replaces the current
// flags, 2 sets the given bits, 3 clears them.
func (t *Terminal) kittySet(flags, mode int) {
	if len(t.kittyStack) == 0 {
		t.kittyStack = append(t.kittyStack, 0)
	}
	top := &t.kittyStack[len(t.kittyStack)-1]
	switch mode {
	case 2:
		*top |= flags
	case 3:
		*top &^= flags
	default:
		*top = flags
	}
	*top &= kittyFlagMask
}

// decSpecialGraphics maps DEC Special Graphics (charset '0') runes.
var decSpecialGraphics = map[rune]rune{
	'_': '\u00a0', '`': '\u25c6', 'a': '\u2592', 'b': '\u2409',
	'c': '\u240c', 'd': '\u240d', 'e': '\u240a', 'f': '\u00b0',
	'g': '\u00b1', 'h': '\u2424', 'i': '\u240b', 'j': '\u2518',
	'k': '\u2510', 'l': '\u250c', 'm': '\u2514', 'n': '\u253c',
	'o': '\u23ba', 'p': '\u23bb', 'q': '\u2500', 'r': '\u23bc',
	's': '\u23bd', 't': '\u251c', 'u': '\u2524', 'v': '\u2534',
	'w': '\u252c', 'x': '\u2502', 'y': '\u2264', 'z': '\u2265',
	'{': '\u03c0', '|': '\u2260', '}': '\u00a3', '~': '\u00b7',
}

// translateCharset applies the active GL charset (or a pending single
// shift) to a printable rune. Only DEC Special Graphics is translated;
// ASCII and national charsets pass through unchanged.
func (t *Terminal) translateCharset(r rune) rune {
	set := t.gl
	if t.singleShift > 0 {
		set = t.singleShift - 1
		t.singleShift = 0
	}
	if t.g[set] == '0' {
		if mapped, ok := decSpecialGraphics[r]; ok {
			return mapped
		}
	}
	return r
}
