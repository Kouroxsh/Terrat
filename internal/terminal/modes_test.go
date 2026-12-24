package terminal

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func drainResponses(term *Terminal) []string {
	var out []string
	for {
		select {
		case resp := <-term.ResponseChan:
			out = append(out, string(resp))
		default:
			return out
		}
	}
}

func TestSynchronizedOutput2026(t *testing.T) {
	term := New(80, 24)
	if term.SynchronizedOutput() {
		t.Fatal("sync output on at startup")
	}
	writeTerminal(t, term, "\x1b[?2026h")
	if !term.SynchronizedOutput() {
		t.Fatal("sync output not on after DECSET 2026")
	}
	start, ok := term.SynchronizedOutputStart()
	if !ok || start.IsZero() {
		t.Fatalf("sync start = %v, %v", start, ok)
	}
	if term.SynchronizedOutputExpired(time.Hour) {
		t.Fatal("fresh frame reported expired")
	}
	if !term.SynchronizedOutputExpired(0) {
		t.Fatal("zero timeout should expire immediately")
	}
	// A repeated BSU must not restart the frame clock.
	writeTerminal(t, term, "\x1b[?2026h")
	if again, _ := term.SynchronizedOutputStart(); !again.Equal(start) {
		t.Fatalf("repeated BSU moved start: %v -> %v", start, again)
	}
	writeTerminal(t, term, "\x1b[?2026l")
	if term.SynchronizedOutput() {
		t.Fatal("sync output still on after DECRST 2026")
	}
	if _, ok := term.SynchronizedOutputStart(); ok {
		t.Fatal("sync start still reported after ESU")
	}
}

func TestFocusAndMouseModes(t *testing.T) {
	term := New(80, 24)
	if term.FocusEvent(true) != nil {
		t.Fatal("focus event produced before DECSET 1004")
	}
	writeTerminal(t, term, "\x1b[?1004h")
	if !term.FocusReporting() {
		t.Fatal("focus reporting not on")
	}
	if got := string(term.FocusEvent(true)); got != "\x1b[I" {
		t.Fatalf("focus in = %q", got)
	}
	if got := string(term.FocusEvent(false)); got != "\x1b[O" {
		t.Fatalf("focus out = %q", got)
	}
	writeTerminal(t, term, "\x1b[?1004l")
	if term.FocusReporting() || term.FocusEvent(true) != nil {
		t.Fatal("focus reporting still on after reset")
	}

	// 1000/1002/1003 are distinct flags with fallback.
	writeTerminal(t, term, "\x1b[?1000h")
	if term.MouseMode() != MouseModeNormal || !term.MouseTracking() {
		t.Fatalf("mode = %v after 1000", term.MouseMode())
	}
	writeTerminal(t, term, "\x1b[?1002h")
	if term.MouseMode() != MouseModeButtonEvent {
		t.Fatalf("mode = %v after 1002", term.MouseMode())
	}
	writeTerminal(t, term, "\x1b[?1003h")
	if term.MouseMode() != MouseModeAnyEvent {
		t.Fatalf("mode = %v after 1003", term.MouseMode())
	}
	writeTerminal(t, term, "\x1b[?1003l")
	if term.MouseMode() != MouseModeButtonEvent {
		t.Fatalf("mode = %v after 1003 reset, want button-event fallback", term.MouseMode())
	}
	writeTerminal(t, term, "\x1b[?1002l")
	if term.MouseMode() != MouseModeNormal {
		t.Fatalf("mode = %v after 1002 reset, want normal fallback", term.MouseMode())
	}
	writeTerminal(t, term, "\x1b[?1000l")
	if term.MouseMode() != MouseModeNone || term.MouseTracking() {
		t.Fatal("mouse still tracking after all resets")
	}

	writeTerminal(t, term, "\x1b[?1015h\x1b[?1006h")
	if !term.MouseURXVT() || !term.MouseSGR() {
		t.Fatal("1015/1006 encodings not recorded")
	}
	writeTerminal(t, term, "\x1b[?1015l")
	if term.MouseURXVT() || !term.MouseSGR() {
		t.Fatal("1015 reset disturbed 1006")
	}
}

func TestCursorStyleDECSCUSR(t *testing.T) {
	term := New(80, 24)
	writeTerminal(t, term, "\x1b[5 q")
	if term.CursorStyle() != CursorStyleBlinkingBar {
		t.Fatalf("style = %v, want blinking bar", term.CursorStyle())
	}
	writeTerminal(t, term, "\x1b[2 q")
	if term.CursorStyle() != CursorStyleSteadyBlock || term.CursorStyle().Blinking() {
		t.Fatalf("style = %v, want steady block", term.CursorStyle())
	}
	writeTerminal(t, term, "\x1b[9 q")
	if term.CursorStyle() != CursorStyleSteadyBlock {
		t.Fatal("out-of-range DECSCUSR changed style")
	}
	writeTerminal(t, term, "\x1b[ q")
	if term.CursorStyle() != CursorStyleDefault {
		t.Fatalf("style = %v, want default", term.CursorStyle())
	}
	// DEC mode 12 toggles blinking within the current shape.
	writeTerminal(t, term, "\x1b[6 q\x1b[?12h")
	if term.CursorStyle() != CursorStyleBlinkingBar {
		t.Fatalf("style = %v after ?12h, want blinking bar", term.CursorStyle())
	}
	writeTerminal(t, term, "\x1b[?12l")
	if term.CursorStyle() != CursorStyleSteadyBar {
		t.Fatalf("style = %v after ?12l, want steady bar", term.CursorStyle())
	}
}

func TestOriginMode(t *testing.T) {
	term := New(80, 24)
	writeTerminal(t, term, "\x1b[3;6r") // scroll region rows 3-6
	writeTerminal(t, term, "\x1b[?6h")
	if !term.OriginMode() {
		t.Fatal("origin mode not on")
	}
	if x, y, _ := term.Cursor(); x != 0 || y != 2 {
		t.Fatalf("cursor = %d,%d after origin set, want home 0,2", x, y)
	}
	writeTerminal(t, term, "\x1b[1;1H")
	if _, y, _ := term.Cursor(); y != 2 {
		t.Fatalf("CUP 1;1 row = %d, want 2 (region top)", y)
	}
	writeTerminal(t, term, "\x1b[99;1H")
	if _, y, _ := term.Cursor(); y != 5 {
		t.Fatalf("CUP 99 row = %d, want clamped to region bottom 5", y)
	}
	writeTerminal(t, term, "\x1b[2d")
	if _, y, _ := term.Cursor(); y != 3 {
		t.Fatalf("VPA 2 row = %d, want 3", y)
	}
	writeTerminal(t, term, "\x1b[99A")
	if _, y, _ := term.Cursor(); y != 2 {
		t.Fatalf("CUU past top row = %d, want 2", y)
	}
	// CPR is relative to the origin.
	writeTerminal(t, term, "\x1b[3;4H\x1b[6n")
	if got := drainResponses(term); len(got) != 1 || got[0] != "\x1b[3;4R" {
		t.Fatalf("CPR = %q, want relative 3;4", got)
	}
	writeTerminal(t, term, "\x1b[?6l")
	if term.OriginMode() {
		t.Fatal("origin mode still on")
	}
	if _, y, _ := term.Cursor(); y != 0 {
		t.Fatalf("cursor row = %d after origin reset, want home 0", y)
	}
	writeTerminal(t, term, "\x1b[3;4H\x1b[6n")
	if got := drainResponses(term); len(got) != 1 || got[0] != "\x1b[3;4R" {
		t.Fatalf("absolute CPR = %q", got)
	}
}

func TestInsertMode(t *testing.T) {
	term := New(20, 5)
	writeTerminal(t, term, "abcd\x1b[1;2H\x1b[4hXY")
	if got := rowString(t, term, 0); got != "aXYbcd" {
		t.Fatalf("row = %q, want aXYbcd", got)
	}
	if !term.InsertMode() {
		t.Fatal("insert mode not reported")
	}
	writeTerminal(t, term, "\x1b[4lZ")
	if got := rowString(t, term, 0); got != "aXYZcd" {
		t.Fatalf("row = %q, want overwrite aXYZcd", got)
	}
	if term.InsertMode() {
		t.Fatal("insert mode still on after CSI 4 l")
	}
}

func TestAltScreenClearSemantics(t *testing.T) {
	term := New(20, 5)
	writeTerminal(t, term, "main")
	// 47: no clear on entry or exit; alt content survives a round trip.
	writeTerminal(t, term, "\x1b[?47h\x1b[Halt1")
	writeTerminal(t, term, "\x1b[?47l")
	if got := rowString(t, term, 0); got != "main" {
		t.Fatalf("main row = %q after 47 exit", got)
	}
	writeTerminal(t, term, "\x1b[?47h")
	if got := rowString(t, term, 0); got != "alt1" {
		t.Fatalf("alt row = %q after 47 re-entry, want preserved alt1", got)
	}
	writeTerminal(t, term, "\x1b[?47l")
	// 1047: clears on entry and on exit.
	writeTerminal(t, term, "\x1b[?1047h")
	if got := rowString(t, term, 0); got != "" {
		t.Fatalf("alt row = %q after 1047 entry, want cleared", got)
	}
	writeTerminal(t, term, "\x1b[Halt2\x1b[?1047l")
	writeTerminal(t, term, "\x1b[?47h")
	if got := rowString(t, term, 0); got != "" {
		t.Fatalf("alt row = %q after 1047 exit then 47 entry, want cleared", got)
	}
	writeTerminal(t, term, "\x1b[?47l")
	// 1049: saves cursor, clears on entry, restores cursor on exit.
	writeTerminal(t, term, "\x1b[2;3H\x1b[?1049h\x1b[Hvim")
	if got := rowString(t, term, 0); got != "vim" {
		t.Fatalf("alt row = %q in 1049", got)
	}
	writeTerminal(t, term, "\x1b[?1049l")
	if x, y, _ := term.Cursor(); x != 2 || y != 1 {
		t.Fatalf("cursor = %d,%d after 1049 exit, want restored 2,1", x, y)
	}
	if got := rowString(t, term, 0); got != "main" {
		t.Fatalf("main row = %q after 1049 exit", got)
	}
}

func TestAltScreenLeaveKeepsIndependentModes(t *testing.T) {
	term := New(20, 5)
	// Modes set before entering, and modes set inside, are the app's:
	// leaving 1049 must not clear them.
	writeTerminal(t, term, "\x1b[?1h\x1b[?1000h\x1b[?1049h")
	writeTerminal(t, term, "\x1b[?1003h\x1b[?1006h\x1b[?2004h\x1b[?1004h")
	writeTerminal(t, term, "\x1b[?1049l")
	if !term.AppCursor() {
		t.Fatal("app cursor cleared by leaving 1049")
	}
	if term.MouseMode() != MouseModeAnyEvent {
		t.Fatalf("mouse mode = %v after leaving 1049, want any-event kept", term.MouseMode())
	}
	if !term.MouseSGR() || !term.BracketedPaste() || !term.FocusReporting() {
		t.Fatal("encoding/paste/focus modes cleared by leaving 1049")
	}
}

func TestCharsets(t *testing.T) {
	term := New(20, 5)
	// G0 DEC Special Graphics, then back to ASCII.
	writeTerminal(t, term, "\x1b(0lqk\x1b(Bq")
	if got := rowString(t, term, 0); got != "┌─┐q" {
		t.Fatalf("row = %q, want ┌─┐q", got)
	}
}

func TestCharsetG1AndSaveRestore(t *testing.T) {
	term := New(20, 5)
	writeTerminal(t, term, "\x1b)0\x0eq\x0fq") // SO: G1 special, SI: G0 ASCII
	if got := rowString(t, term, 0); got != "─q" {
		t.Fatalf("row = %q, want ─q", got)
	}
	// Saved cursor carries charset designations and GL mapping.
	writeTerminal(t, term, "\r\nq\x1b(0\x1b7\x1b(B\x1b8q")
	if got := rowString(t, term, 1); got != "q─" {
		t.Fatalf("row = %q, want q─ (charset restored)", got)
	}
	if term.ActiveCharset() != '0' {
		t.Fatalf("active charset = %q, want '0'", term.ActiveCharset())
	}
	// Multibyte designation is swallowed, not leaked as text.
	term3 := New(20, 5)
	writeTerminal(t, term3, "\x1b$(Cok")
	if got := rowString(t, term3, 0); got != "ok" {
		t.Fatalf("ESC $ ( C leaked: %q", got)
	}
	// SS2 single shift uses G2 for one character only.
	term2 := New(20, 5)
	writeTerminal(t, term2, "\x1b*0\x1bNqq")
	if got := rowString(t, term2, 0); got != "─q" {
		t.Fatalf("SS2 row = %q, want ─q", got)
	}
}

func TestSGRAttributesAndResets(t *testing.T) {
	term := New(20, 5)
	writeTerminal(t, term, "\x1b[1;2;3;5;9mA")
	cell := term.GetCell(0, 0)
	if !cell.Bold || !cell.Dim || !cell.Italic || !cell.Blink || !cell.Strikethrough {
		t.Fatalf("attrs = %+v, want bold/dim/italic/blink/strike", cell)
	}
	writeTerminal(t, term, "\x1b[22mB") // clears bold and dim
	cell = term.GetCell(1, 0)
	if cell.Bold || cell.Dim || !cell.Italic {
		t.Fatalf("after 22: %+v", cell)
	}
	writeTerminal(t, term, "\x1b[23;25;29mC")
	cell = term.GetCell(2, 0)
	if cell.Italic || cell.Blink || cell.Strikethrough {
		t.Fatalf("after 23/25/29: %+v", cell)
	}
	writeTerminal(t, term, "\x1b[1;2;3;5;7;9;4:3m\x1b[0mD")
	cell = term.GetCell(3, 0)
	if cell.Bold || cell.Dim || cell.Italic || cell.Blink || cell.Inverse ||
		cell.Strikethrough || cell.Underline || cell.UnderlineStyle != UnderlineStyleNone {
		t.Fatalf("after reset: %+v", cell)
	}
}

func TestUnderlineStylesAndColor(t *testing.T) {
	term := New(20, 5)
	styles := []string{"4:1", "4:2", "4:3", "4:4", "4:5"}
	for i, s := range styles {
		writeTerminal(t, term, "\x1b["+s+"mX")
		cell := term.GetCell(i, 0)
		if cell.UnderlineStyle != UnderlineStyle(i+1) || !cell.Underline {
			t.Fatalf("%s: style = %v underline = %v", s, cell.UnderlineStyle, cell.Underline)
		}
	}
	writeTerminal(t, term, "\x1b[4:0mX")
	if cell := term.GetCell(5, 0); cell.Underline || cell.UnderlineStyle != UnderlineStyleNone {
		t.Fatalf("4:0: %+v", cell)
	}
	// Underline colour, semicolon and colon forms; 59 resets it.
	writeTerminal(t, term, "\x1b[4:3;58;2;10;20;30mX")
	cell := term.GetCell(6, 0)
	if cell.UnderlineColor != RGB(10, 20, 30) || cell.UnderlineColorKind != ColorKindRGB {
		t.Fatalf("58;2 colour = %06x kind %v", uint32(cell.UnderlineColor), cell.UnderlineColorKind)
	}
	writeTerminal(t, term, "\x1b[58:2::40:50:60mX")
	cell = term.GetCell(7, 0)
	if cell.UnderlineColor != RGB(40, 50, 60) {
		t.Fatalf("58:2:: colour = %06x", uint32(cell.UnderlineColor))
	}
	writeTerminal(t, term, "\x1b[58:5:196mX")
	cell = term.GetCell(8, 0)
	if cell.UnderlineColor != RGB(255, 0, 0) || cell.UnderlineColorKind != ColorKindANSI256 ||
		cell.UnderlineColorIdx != 196 {
		t.Fatalf("58:5:196 = %06x kind %v idx %d",
			uint32(cell.UnderlineColor), cell.UnderlineColorKind, cell.UnderlineColorIdx)
	}
	writeTerminal(t, term, "\x1b[59mX")
	cell = term.GetCell(9, 0)
	if cell.UnderlineColorKind != ColorKindDefault {
		t.Fatalf("after 59 kind = %v", cell.UnderlineColorKind)
	}
	// Plain 4 and 24 keep working through the style field.
	writeTerminal(t, term, "\x1b[4mX\x1b[24mY")
	if c := term.GetCell(10, 0); !c.Underline || c.UnderlineStyle != UnderlineStyleSingle {
		t.Fatalf("plain 4: %+v", c)
	}
	if c := term.GetCell(11, 0); c.Underline {
		t.Fatalf("plain 24: %+v", c)
	}
}

func TestColonColorForms(t *testing.T) {
	term := New(20, 5)
	writeTerminal(t, term, "\x1b[38:2::10:20:30mA")
	if got := term.GetCell(0, 0).FG; got != RGB(10, 20, 30) {
		t.Fatalf("38:2:: FG = %06x", uint32(got))
	}
	writeTerminal(t, term, "\x1b[38:2:1:2:3mB")
	if got := term.GetCell(1, 0).FG; got != RGB(1, 2, 3) {
		t.Fatalf("38:2: FG = %06x", uint32(got))
	}
	writeTerminal(t, term, "\x1b[48:5:196mC")
	if got := term.GetCell(2, 0).BG; got != RGB(255, 0, 0) {
		t.Fatalf("48:5:196 BG = %06x", uint32(got))
	}
	// Semicolon forms still work, and following codes are not eaten.
	writeTerminal(t, term, "\x1b[38;2;7;8;9;1mD")
	cell := term.GetCell(3, 0)
	if cell.FG != RGB(7, 8, 9) || !cell.Bold {
		t.Fatalf("38;2;...;1 = %06x bold %v", uint32(cell.FG), cell.Bold)
	}
	writeTerminal(t, term, "\x1b[48;5;21mE")
	if cell := term.GetCell(4, 0); cell.BGKind != ColorKindANSI256 || cell.BGIdx != 21 {
		t.Fatalf("48;5;21 kind %v idx %d", cell.BGKind, cell.BGIdx)
	}
	// A truncated spec must not reinterpret its marker as blink/dim.
	writeTerminal(t, term, "\x1b[0;38;5mF")
	if cell := term.GetCell(5, 0); cell.Blink {
		t.Fatal("truncated 38;5 set blink")
	}
	writeTerminal(t, term, "\x1b[38;2;1mG")
	if cell := term.GetCell(6, 0); cell.Dim {
		t.Fatal("truncated 38;2 set dim")
	}
}

func TestOSC8Hyperlinks(t *testing.T) {
	term := New(40, 5)
	writeTerminal(t, term, "\x1b]8;id=lnk1;https://example.com/a;b\x07click\x1b]8;;\x07 plain")
	link, ok := term.HyperlinkAt(0, 0)
	if !ok || link.URI != "https://example.com/a;b" || link.ID != "lnk1" {
		t.Fatalf("link = %+v, %v", link, ok)
	}
	if _, ok := term.HyperlinkAt(4, 0); !ok {
		t.Fatal("last link cell has no link")
	}
	if _, ok := term.HyperlinkAt(6, 0); ok {
		t.Fatal("cell after link end still linked")
	}
	if got := rowString(t, term, 0); got != "click plain" {
		t.Fatalf("row = %q", got)
	}
	// Wide character: continuation cell resolves to the same link.
	writeTerminal(t, term, "\r\n\x1b]8;;https://example.com\x07\u4e16\x1b]8;;\x07")
	if link, ok := term.HyperlinkAt(1, 1); !ok || link.URI != "https://example.com" {
		t.Fatalf("continuation link = %+v, %v", link, ok)
	}
}

func TestOSC52Clipboard(t *testing.T) {
	term := New(40, 5)
	payload := base64.StdEncoding.EncodeToString([]byte("hello clipboard"))
	writeTerminal(t, term, "\x1b]52;c;"+payload+"\x07")
	reqs := term.DrainClipboardRequests()
	if len(reqs) != 1 || reqs[0].Query || reqs[0].Selection != "c" ||
		reqs[0].Data != "hello clipboard" {
		t.Fatalf("requests = %+v", reqs)
	}
	// Query is queued for the app, never auto-answered.
	writeTerminal(t, term, "\x1b]52;p;?\x07")
	reqs = term.DrainClipboardRequests()
	if len(reqs) != 1 || !reqs[0].Query || reqs[0].Selection != "p" {
		t.Fatalf("query requests = %+v", reqs)
	}
	if got := drainResponses(term); len(got) != 0 {
		t.Fatalf("terminal auto-answered clipboard query: %q", got)
	}
	// Invalid base64 is dropped; empty data is a clear request.
	writeTerminal(t, term, "\x1b]52;c;!!!not-base64!!!\x07")
	if reqs := term.DrainClipboardRequests(); len(reqs) != 0 {
		t.Fatalf("invalid payload queued: %+v", reqs)
	}
	writeTerminal(t, term, "\x1b]52;;\x07")
	reqs = term.DrainClipboardRequests()
	if len(reqs) != 1 || reqs[0].Selection != "c" || reqs[0].Data != "" || reqs[0].Query {
		t.Fatalf("clear request = %+v", reqs)
	}
	if got := string(ClipboardResponse("c", "hi")); got != "\x1b]52;c;aGk=\x07" {
		t.Fatalf("ClipboardResponse = %q", got)
	}
}

func TestTitleIconAndStack(t *testing.T) {
	term := New(40, 5)
	writeTerminal(t, term, "\x1b]0;both\x07")
	if term.Title() != "both" || term.IconTitle() != "both" {
		t.Fatalf("title %q icon %q after OSC 0", term.Title(), term.IconTitle())
	}
	writeTerminal(t, term, "\x1b]1;icon\x07\x1b]2;window\x07")
	if term.Title() != "window" || term.IconTitle() != "icon" {
		t.Fatalf("title %q icon %q after OSC 1/2", term.Title(), term.IconTitle())
	}
	// Push both, change, pop both.
	writeTerminal(t, term, "\x1b[22t\x1b]0;temp\x07\x1b[23t")
	if term.Title() != "window" || term.IconTitle() != "icon" {
		t.Fatalf("after pop title %q icon %q", term.Title(), term.IconTitle())
	}
	// Selector 2 pushes/pops only the window title.
	writeTerminal(t, term, "\x1b[22;2t\x1b]2;other\x07\x1b]1;icon2\x07\x1b[23;2t")
	if term.Title() != "window" || term.IconTitle() != "icon2" {
		t.Fatalf("selector pop title %q icon %q", term.Title(), term.IconTitle())
	}
	// Popping an empty stack is a no-op.
	writeTerminal(t, term, "\x1b[23t\x1b[23t")
	if term.Title() != "window" {
		t.Fatalf("empty pop changed title to %q", term.Title())
	}
}

func TestDECRQM(t *testing.T) {
	term := New(40, 5)
	writeTerminal(t, term, "\x1b[?2026$p\x1b[?25$p\x1b[?9999$p\x1b[4$p\x1b[20$p")
	got := drainResponses(term)
	want := []string{"\x1b[?2026;2$y", "\x1b[?25;1$y", "\x1b[?9999;0$y",
		"\x1b[4;2$y", "\x1b[20;2$y"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("DECRQM = %q, want %q", got, want)
	}
	writeTerminal(t, term, "\x1b[?2026h\x1b[?1003h\x1b[4h\x1b[20h")
	writeTerminal(t, term, "\x1b[?2026$p\x1b[?1003$p\x1b[?1000$p\x1b[4$p\x1b[20$p")
	got = drainResponses(term)
	want = []string{"\x1b[?2026;1$y", "\x1b[?1003;1$y", "\x1b[?1000;2$y",
		"\x1b[4;1$y", "\x1b[20;1$y"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("DECRQM set = %q, want %q", got, want)
	}
	// LNM: LF also returns to column 0.
	writeTerminal(t, term, "ab\ncd")
	if got := rowString(t, term, 1); got != "cd" {
		t.Fatalf("LNM row = %q, want cd", got)
	}
}

func TestKittyKeyboard(t *testing.T) {
	term := New(40, 5)
	writeTerminal(t, term, "\x1b[?u")
	if got := drainResponses(term); len(got) != 1 || got[0] != "\x1b[?0u" {
		t.Fatalf("query = %q", got)
	}
	writeTerminal(t, term, "\x1b[>1u")
	if term.KittyKeyboardFlags() != KittyFlagDisambiguateEscapes {
		t.Fatalf("flags = %d after push 1", term.KittyKeyboardFlags())
	}
	writeTerminal(t, term, "\x1b[>5u\x1b[?u")
	if got := drainResponses(term); len(got) != 1 || got[0] != "\x1b[?5u" {
		t.Fatalf("query after push 5 = %q", got)
	}
	// '<' must not leak as text (the old bug printed a literal u).
	writeTerminal(t, term, "\x1b[<u")
	if term.KittyKeyboardFlags() != 1 {
		t.Fatalf("flags = %d after pop, want 1", term.KittyKeyboardFlags())
	}
	if got := rowString(t, term, 0); got != "" {
		t.Fatalf("kitty sequences leaked text: %q", got)
	}
	// Set with OR then AND-NOT.
	writeTerminal(t, term, "\x1b[=8;2u")
	if term.KittyKeyboardFlags() != 1|8 {
		t.Fatalf("flags = %d after =8;2", term.KittyKeyboardFlags())
	}
	writeTerminal(t, term, "\x1b[=1;3u")
	if term.KittyKeyboardFlags() != 8 {
		t.Fatalf("flags = %d after =1;3", term.KittyKeyboardFlags())
	}
	writeTerminal(t, term, "\x1b[=3;1u")
	if term.KittyKeyboardFlags() != 3 {
		t.Fatalf("flags = %d after =3;1", term.KittyKeyboardFlags())
	}
	// Pop with count, past the bottom of the stack.
	writeTerminal(t, term, "\x1b[>7u\x1b[<9u")
	if term.KittyKeyboardFlags() != 0 {
		t.Fatalf("flags = %d after over-pop", term.KittyKeyboardFlags())
	}
	// Unknown flag bits are masked off.
	writeTerminal(t, term, "\x1b[>255u")
	if term.KittyKeyboardFlags() != kittyFlagMask {
		t.Fatalf("flags = %d, want masked %d", term.KittyKeyboardFlags(), kittyFlagMask)
	}
	writeTerminal(t, term, "\x1b[<u")
	// Plain CSI s / CSI u are still SCO save/restore.
	writeTerminal(t, term, "\x1b[3;5H\x1b[s\x1b[1;1H\x1b[u")
	if x, y, _ := term.Cursor(); x != 4 || y != 2 {
		t.Fatalf("SCO restore cursor = %d,%d, want 4,2", x, y)
	}
	// modifyOtherKeys and friends stay ignored, no text leak.
	writeTerminal(t, term, "\x1b[>4;1m\x1b[=7c")
	if got := rowString(t, term, 0); got != "" {
		t.Fatalf("leader sequences leaked: %q", got)
	}
}

func TestSavedCursorNewState(t *testing.T) {
	term := New(40, 10)
	writeTerminal(t, term, "\x1b[3;6r\x1b[?6h")              // origin in region
	writeTerminal(t, term, "\x1b[2;3;4:3;58;2;1;2;3m\x1b(0") // dim italic curly + colour + charset
	writeTerminal(t, term, "\x1b7")                          // DECSC
	writeTerminal(t, term, "\x1b[0m\x1b(B\x1b[?6l")
	if term.OriginMode() {
		t.Fatal("origin still on before restore")
	}
	writeTerminal(t, term, "\x1b8q")
	cell := term.GetCell(0, 2)
	if cell.Char != '─' {
		t.Fatalf("char = %q, want charset-translated ─", cell.Char)
	}
	if !cell.Dim || !cell.Italic || cell.UnderlineStyle != UnderlineStyleCurly ||
		cell.UnderlineColor != RGB(1, 2, 3) {
		t.Fatalf("restored attrs = %+v", cell)
	}
	if !term.OriginMode() {
		t.Fatal("origin mode not restored")
	}
}

func TestDeviceAttributes(t *testing.T) {
	term := New(40, 5)
	writeTerminal(t, term, "\x1b[c\x1b[>c\x1b[>0c")
	got := drainResponses(term)
	want := []string{"\x1b[?62;22c", "\x1b[>1;10;0c", "\x1b[>1;10;0c"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("DA = %q, want %q", got, want)
	}
}

// Crafted TUI streams in the shape of real programs.

func TestVimLikeStream(t *testing.T) {
	term := New(40, 10)
	writeTerminal(t, term, "shell prompt $ ")
	// vim startup: title stack, alt screen, app cursor, mouse, paste,
	// kitty flags, bar cursor for insert mode.
	writeTerminal(t, term, "\x1b[22;0t\x1b]2;file.go\x07")
	writeTerminal(t, term, "\x1b[?1049h\x1b[?1h\x1b[?1002h\x1b[?1006h\x1b[?2004h\x1b[>1u")
	writeTerminal(t, term, "\x1b[?2026h\x1b[H\x1b[38:2::200:200:200mpackage main\x1b[?2026l")
	writeTerminal(t, term, "\x1b[5 q")
	if !term.IsAlt() || !term.AppCursor() || term.MouseMode() != MouseModeButtonEvent ||
		!term.MouseSGR() || !term.BracketedPaste() || term.KittyKeyboardFlags() != 1 ||
		term.CursorStyle() != CursorStyleBlinkingBar || term.SynchronizedOutput() {
		t.Fatal("vim-like state not established")
	}
	if got := rowString(t, term, 0); got != "package main" {
		t.Fatalf("alt row = %q", got)
	}
	// vim exit: unwinds its own modes, restores title.
	writeTerminal(t, term, "\x1b[<u\x1b[?2004l\x1b[?1006l\x1b[?1002l\x1b[?1l\x1b[2 q\x1b[?1049l\x1b[23;0t")
	if term.IsAlt() || term.AppCursor() || term.MouseTracking() ||
		term.BracketedPaste() || term.KittyKeyboardFlags() != 0 {
		t.Fatal("vim-like teardown left modes set")
	}
	if got := rowString(t, term, 0); got != "shell prompt $" {
		t.Fatalf("main row = %q after vim exit", got)
	}
}

func TestTmuxLikeStream(t *testing.T) {
	term := New(40, 10)
	// tmux probing: DECRQM for sync output, DA, kitty query.
	writeTerminal(t, term, "\x1b[?2026$p\x1b[c\x1b[?u")
	got := drainResponses(term)
	want := []string{"\x1b[?2026;2$y", "\x1b[?62;22c", "\x1b[?0u"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("probe replies = %q, want %q", got, want)
	}
	// tmux session: focus, mouse any-event + SGR, sync frames, OSC 52.
	writeTerminal(t, term, "\x1b[?1004h\x1b[?1003h\x1b[?1006h")
	payload := base64.StdEncoding.EncodeToString([]byte("copied in tmux"))
	writeTerminal(t, term, "\x1b[?2026h\x1b[Hstatus line\x1b[?2026l")
	writeTerminal(t, term, "\x1b]52;c;"+payload+"\x07")
	if !term.FocusReporting() || term.MouseMode() != MouseModeAnyEvent {
		t.Fatal("tmux modes not set")
	}
	reqs := term.DrainClipboardRequests()
	if len(reqs) != 1 || reqs[0].Data != "copied in tmux" {
		t.Fatalf("clipboard = %+v", reqs)
	}
}

func TestHtopLessLikeStream(t *testing.T) {
	term := New(40, 10)
	// htop/less: alt screen, ACS line drawing via G1, dim meters.
	writeTerminal(t, term, "\x1b[?1049h\x1b[?25l")
	writeTerminal(t, term, "\x1b)0\x0e\x1b[Hlqk\x0f")
	writeTerminal(t, term, "\r\n\x1b[2m  1 [||||    42.0%]\x1b[22m")
	writeTerminal(t, term, "\r\n\x1b[3;9;4:4mnotes\x1b[23;29;24m")
	if got := rowString(t, term, 0); got != "┌─┐" {
		t.Fatalf("ACS row = %q, want ┌─┐", got)
	}
	if cell := term.GetCell(2, 1); !cell.Dim {
		t.Fatalf("meter cell not dim: %+v", cell)
	}
	cell := term.GetCell(0, 2)
	if !cell.Italic || !cell.Strikethrough || cell.UnderlineStyle != UnderlineStyleDotted {
		t.Fatalf("notes cell = %+v", cell)
	}
	writeTerminal(t, term, "\x1b[?25h\x1b[?1049l")
	if term.IsAlt() {
		t.Fatal("still in alt after less exit")
	}
	if _, _, vis := term.Cursor(); !vis {
		t.Fatal("cursor still hidden after less exit")
	}
}
