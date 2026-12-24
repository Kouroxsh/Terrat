package render

import (
	"bytes"
	"os"
	"testing"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

// attrScene is a small pane rendered at the origin over the theme
// background, so tests can assert exact pixels per cell.
type attrScene struct {
	fe         *FontEngine
	c          *Canvas
	term       *terminal.Terminal
	cols, rows int
}

func newAttrScene(t *testing.T, size float64, cols, rows int, seq string) *attrScene {
	t.Helper()
	fe, err := NewFontEngine(size)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fe.Close)
	c := NewCanvas(fe)
	c.Resize(cols*fe.CharWidth()+32, rows*fe.CharHeight()+32)
	term := terminal.New(cols, rows)
	if _, err := term.Write([]byte(seq)); err != nil {
		t.Fatal(err)
	}
	return &attrScene{fe: fe, c: c, term: term, cols: cols, rows: rows}
}

func (s *attrScene) render(focused, cursorBlink bool) {
	s.renderHover(focused, cursorBlink, nil)
}

func (s *attrScene) renderHover(focused, cursorBlink bool, hovered *URLRange) {
	FillRect(s.c.Pixels, s.c.Stride, 0, 0, s.c.Width, s.c.Height, s.term.Theme().BG.ToPixel())
	v := PaneView{X: 0, Y: 0, W: s.cols * s.fe.CharWidth(), H: s.rows * s.fe.CharHeight(), Focused: focused}
	s.c.RenderPane(s.term, v, cursorBlink, nil, 0, hovered, "", nil)
}

// px returns the 0xRRGGBB pixel at absolute coordinates.
func (s *attrScene) px(x, y int) uint32 {
	p := y*s.c.Stride + x*4
	return uint32(s.c.Pixels[p+2])<<16 | uint32(s.c.Pixels[p+1])<<8 | uint32(s.c.Pixels[p])
}

// cellPx returns the pixel at (dx, dy) inside cell (col, row).
func (s *attrScene) cellPx(col, row, dx, dy int) uint32 {
	return s.px(col*s.fe.CharWidth()+dx, row*s.fe.CharHeight()+dy)
}

// countInCell counts pixels of colour in a cell, and the set of rows
// (cell-relative) they appear on.
func (s *attrScene) countInCell(col, row int, colour uint32) (int, map[int]bool) {
	n := 0
	rows := map[int]bool{}
	for dy := 0; dy < s.fe.CharHeight(); dy++ {
		for dx := 0; dx < s.fe.CharWidth(); dx++ {
			if s.cellPx(col, row, dx, dy) == colour {
				n++
				rows[dy] = true
			}
		}
	}
	return n, rows
}

const (
	whiteOnBlack = "\x1b[38;2;255;255;255;48;2;0;0;0m"
	redUL        = "\x1b[58;2;255;0;0m"
)

func TestDimBlendsForegroundTowardBackground(t *testing.T) {
	plain := newAttrScene(t, 13, 4, 2, whiteOnBlack+"█")
	plain.render(true, false)
	if got := plain.cellPx(0, 0, 2, 2); got != 0xffffff {
		t.Fatalf("plain block = %06x, want ffffff", got)
	}
	dim := newAttrScene(t, 13, 4, 2, whiteOnBlack+"\x1b[2m█")
	dim.render(true, false)
	if got := dim.cellPx(0, 0, 2, 2); got != 0x808080 {
		t.Fatalf("dim block = %06x, want 808080 (halfway to black)", got)
	}
	// The default underline colour dims with the text.
	dimUL := newAttrScene(t, 13, 4, 2, whiteOnBlack+"\x1b[2;4m ")
	dimUL.render(true, false)
	m := dimUL.c.decoMetrics()
	if got := dimUL.cellPx(0, 0, 1, m.underlineY); got != 0x808080 {
		t.Fatalf("dim underline = %06x, want 808080", got)
	}
}

func TestItalicShearsGlyph(t *testing.T) {
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	base := fe.GetGlyph('H', false)
	sheared := fe.ItalicMask(base)
	if sheared.Width <= base.Width {
		t.Fatalf("sheared width %d, want > %d", sheared.Width, base.Width)
	}
	if again := fe.ItalicMask(base); again != sheared {
		t.Fatal("italic mask not cached")
	}
	centroid := func(mask *GlyphMask, y0, y1 int) float64 {
		sum, n := 0.0, 0.0
		for y := y0; y < y1 && y < mask.Height; y++ {
			for x := 0; x < mask.Width; x++ {
				a := float64(mask.Alpha[y*mask.Width+x])
				sum += float64(x) * a
				n += a
			}
		}
		return sum / n
	}
	third := base.Height / 3
	topLean := centroid(sheared, 0, third) - centroid(sheared, base.Height-third, base.Height)
	if topLean < 1 {
		t.Fatalf("sheared top-vs-bottom centroid lean = %.2f, want >= 1px right", topLean)
	}

	plain := newAttrScene(t, 13, 4, 2, "H")
	plain.render(true, false)
	italic := newAttrScene(t, 13, 4, 2, "\x1b[3mH")
	italic.render(true, false)
	if bytes.Equal(plain.c.Pixels, italic.c.Pixels) {
		t.Fatal("italic H rendered identical to plain H")
	}
}

func TestBlinkPhases(t *testing.T) {
	seq := whiteOnBlack + "\x1b[5m█"
	s := newAttrScene(t, 13, 4, 2, seq)
	// Before the app drives the phase, blink follows the cursor phase.
	s.render(true, true)
	if got := s.cellPx(0, 0, 2, 2); got != 0xffffff {
		t.Fatalf("blink on (cursor phase) = %06x, want ffffff", got)
	}
	s.render(true, false)
	if got := s.cellPx(0, 0, 2, 2); got != 0x000000 {
		t.Fatalf("blink off (cursor phase) = %06x, want 000000", got)
	}
	// Once set, the phase is independent of the cursor phase.
	s.c.SetBlinkPhase(true)
	s.render(true, false)
	if got := s.cellPx(0, 0, 2, 2); got != 0xffffff {
		t.Fatalf("blink on (set phase) = %06x, want ffffff", got)
	}
	s.c.SetBlinkPhase(false)
	s.render(true, true)
	if got := s.cellPx(0, 0, 2, 2); got != 0x000000 {
		t.Fatalf("blink off (set phase) = %06x, want 000000", got)
	}

	// Decorations hide with the glyph.
	ul := newAttrScene(t, 13, 4, 2, whiteOnBlack+"\x1b[5;4m"+redUL+" ")
	ul.c.SetBlinkPhase(false)
	ul.render(true, true)
	if n, _ := ul.countInCell(0, 0, 0xff0000); n != 0 {
		t.Fatalf("blink off left %d underline pixels", n)
	}
	ul.c.SetBlinkPhase(true)
	ul.render(true, true)
	if n, _ := ul.countInCell(0, 0, 0xff0000); n == 0 {
		t.Fatal("blink on drew no underline")
	}

	// A block cursor on a blinking cell reveals it.
	cur := newAttrScene(t, 13, 4, 2, whiteOnBlack+"\x1b[5mA\x1b[H")
	cur.c.SetBlinkPhase(false)
	cur.render(true, true)
	if got, want := cur.cellPx(0, 0, 0, 0), uint32(cur.term.Theme().Cursor); got != want {
		t.Fatalf("cursor over blink cell corner = %06x, want cursor %06x", got, want)
	}
}

func TestStrikethrough(t *testing.T) {
	s := newAttrScene(t, 13, 4, 2, whiteOnBlack+"\x1b[9m ")
	s.render(true, false)
	m := s.c.decoMetrics()
	for dx := 0; dx < s.fe.CharWidth(); dx++ {
		if got := s.cellPx(0, 0, dx, m.strikeY); got != 0xffffff {
			t.Fatalf("strike row x=%d = %06x, want ffffff", dx, got)
		}
	}
	if m.strikeY >= m.baseline {
		t.Fatalf("strikeY %d not above baseline %d", m.strikeY, m.baseline)
	}
	if got := s.cellPx(0, 0, 1, m.strikeY-2); got != 0x000000 {
		t.Fatalf("above strike = %06x, want 000000", got)
	}
}

func TestUnderlineStyles(t *testing.T) {
	for _, tc := range []struct {
		style string
		check func(t *testing.T, s *attrScene, n int, rows map[int]bool)
	}{
		{"4:1", func(t *testing.T, s *attrScene, n int, rows map[int]bool) {
			m := s.c.decoMetrics()
			if len(rows) != m.thickness || n != m.thickness*s.fe.CharWidth() {
				t.Fatalf("single: %d px on rows %v, want one full row", n, rows)
			}
			if !rows[m.underlineY] {
				t.Fatalf("single: rows %v, want underlineY %d", rows, m.underlineY)
			}
		}},
		{"4:2", func(t *testing.T, s *attrScene, n int, rows map[int]bool) {
			if len(rows) != 2 || n != 2*s.fe.CharWidth() {
				t.Fatalf("double: %d px on rows %v, want two full rows", n, rows)
			}
		}},
		{"4:3", func(t *testing.T, s *attrScene, n int, rows map[int]bool) {
			if len(rows) < 2 {
				t.Fatalf("curly: rows %v, want a wave over >= 2 rows", rows)
			}
			if n < s.fe.CharWidth()/2 {
				t.Fatalf("curly: only %d px", n)
			}
			for r := range rows {
				rowN := 0
				for dx := 0; dx < s.fe.CharWidth(); dx++ {
					if s.cellPx(0, 0, dx, r) == 0xff0000 {
						rowN++
					}
				}
				if rowN == s.fe.CharWidth() {
					t.Fatalf("curly: row %d is a straight full line", r)
				}
			}
		}},
		{"4:4", func(t *testing.T, s *attrScene, n int, rows map[int]bool) {
			if len(rows) != 1 || n == 0 || n >= s.fe.CharWidth() {
				t.Fatalf("dotted: %d px on rows %v, want gaps in one row", n, rows)
			}
		}},
		{"4:5", func(t *testing.T, s *attrScene, n int, rows map[int]bool) {
			if len(rows) != 1 || n == 0 || n >= s.fe.CharWidth() {
				t.Fatalf("dashed: %d px on rows %v, want gaps in one row", n, rows)
			}
			m := s.c.decoMetrics()
			run, longest := 0, 0
			for dx := 0; dx < s.fe.CharWidth(); dx++ {
				if s.cellPx(0, 0, dx, m.underlineY) == 0xff0000 {
					run++
					longest = max(longest, run)
				} else {
					run = 0
				}
			}
			if longest < 3 {
				t.Fatalf("dashed: longest run %d, want >= 3", longest)
			}
		}},
	} {
		s := newAttrScene(t, 13, 4, 2, whiteOnBlack+"\x1b["+tc.style+"m"+redUL+" ")
		s.render(true, false)
		n, rows := s.countInCell(0, 0, 0xff0000)
		tc.check(t, s, n, rows)
	}

	// Default underline colour is the foreground; an explicit colour is
	// not dimmed with dim text.
	def := newAttrScene(t, 13, 4, 2, whiteOnBlack+"\x1b[4m ")
	def.render(true, false)
	m := def.c.decoMetrics()
	if got := def.cellPx(0, 0, 1, m.underlineY); got != 0xffffff {
		t.Fatalf("default underline colour = %06x, want fg ffffff", got)
	}
	dimRed := newAttrScene(t, 13, 4, 2, whiteOnBlack+"\x1b[2;4m"+redUL+" ")
	dimRed.render(true, false)
	if got := dimRed.cellPx(0, 0, 1, m.underlineY); got != 0xff0000 {
		t.Fatalf("explicit underline colour under dim = %06x, want ff0000", got)
	}

	// Thickness scales with font size.
	big := newAttrScene(t, 26, 4, 2, whiteOnBlack+"\x1b[4m"+redUL+" ")
	big.render(true, false)
	bm := big.c.decoMetrics()
	if bm.thickness < 2 {
		t.Fatalf("thickness at 26pt = %d, want >= 2", bm.thickness)
	}
	if _, rows := big.countInCell(0, 0, 0xff0000); len(rows) != bm.thickness {
		t.Fatalf("underline rows at 26pt = %v, want %d", rows, bm.thickness)
	}

	// A wide character's underline spans both cells, and a ligature
	// candidate keeps a continuous underline across its cells.
	wide := newAttrScene(t, 13, 6, 2, whiteOnBlack+"\x1b[4m"+redUL+"世")
	wide.render(true, false)
	if n, _ := wide.countInCell(1, 0, 0xff0000); n != wide.fe.CharWidth() {
		t.Fatalf("wide underline in second cell = %d px, want full row", n)
	}
	lig := newAttrScene(t, 13, 6, 2, whiteOnBlack+"\x1b[4m"+redUL+"->")
	lig.render(true, false)
	for col := 0; col < 2; col++ {
		if n, _ := lig.countInCell(col, 0, 0xff0000); n != lig.fe.CharWidth() {
			t.Fatalf("ligature underline cell %d = %d px, want full row", col, n)
		}
	}
}

func TestHyperlinkHoverUnderline(t *testing.T) {
	seq := whiteOnBlack + "\x1b]8;id=lnk1;https://example.com\x07  \x1b]8;;\x07"
	s := newAttrScene(t, 13, 6, 2, seq)
	m := s.c.decoMetrics()
	underlined := func() bool {
		return s.cellPx(0, 0, 1, m.underlineY) == 0xffffff &&
			s.cellPx(1, 0, 1, m.underlineY) == 0xffffff
	}
	s.render(true, false)
	if underlined() {
		t.Fatal("link underlined without hover")
	}
	s.c.SetHoveredLink("lnk1", "")
	s.render(true, false)
	if !underlined() {
		t.Fatal("link not underlined on hover by id")
	}
	s.c.SetHoveredLink("other", "")
	s.render(true, false)
	if underlined() {
		t.Fatal("link underlined for a different id")
	}
	s.c.SetHoveredLink("", "https://example.com")
	s.render(true, false)
	if !underlined() {
		t.Fatal("link not underlined on hover by URI")
	}
	s.c.SetHoveredLink("", "")
	s.render(true, false)
	if underlined() {
		t.Fatal("link still underlined after hover cleared")
	}
	// The regex-URL hover range still underlines plain text.
	plain := newAttrScene(t, 13, 6, 2, whiteOnBlack+"  ")
	plain.renderHover(true, false, &URLRange{Row: 0, StartCol: 0, EndCol: 1})
	if plain.cellPx(0, 0, 1, m.underlineY) != 0xffffff {
		t.Fatal("hovered URL range no longer underlines")
	}
}

func TestCursorShapes(t *testing.T) {
	cursorOf := func(s *attrScene) uint32 { return uint32(s.term.Theme().Cursor) }

	// Steady bar: visible in the blink-off phase, only at the left edge.
	bar := newAttrScene(t, 13, 6, 2, "\x1b[6 qab\x1b[H")
	bar.render(true, false)
	for dy := 0; dy < bar.fe.CharHeight(); dy++ {
		if got := bar.cellPx(0, 0, 0, dy); got != cursorOf(bar) {
			t.Fatalf("steady bar y=%d = %06x, want cursor", dy, got)
		}
	}
	if got := bar.cellPx(0, 0, bar.fe.CharWidth()-1, 0); got == cursorOf(bar) {
		t.Fatal("bar cursor fills the cell like a block")
	}
	// Blinking bar follows the phase.
	blinkBar := newAttrScene(t, 13, 6, 2, "\x1b[5 qab\x1b[H")
	blinkBar.render(true, false)
	if n, _ := blinkBar.countInCell(0, 0, cursorOf(blinkBar)); n != 0 {
		t.Fatalf("blinking bar in off phase left %d cursor px", n)
	}
	blinkBar.render(true, true)
	if got := blinkBar.cellPx(0, 0, 0, 0); got != cursorOf(blinkBar) {
		t.Fatal("blinking bar missing in on phase")
	}

	// Steady underline: bottom row, full width, blink phase ignored.
	ul := newAttrScene(t, 13, 6, 2, "\x1b[4 qab\x1b[H")
	ul.render(true, false)
	for dx := 0; dx < ul.fe.CharWidth(); dx++ {
		if got := ul.cellPx(0, 0, dx, ul.fe.CharHeight()-1); got != cursorOf(ul) {
			t.Fatalf("underline cursor x=%d = %06x, want cursor", dx, got)
		}
	}
	if got := ul.cellPx(0, 0, 0, 0); got == cursorOf(ul) {
		t.Fatal("underline cursor fills the cell like a block")
	}

	// Steady block ignores the phase; blinking and default follow it.
	steady := newAttrScene(t, 13, 6, 2, "\x1b[2 qab\x1b[H")
	steady.render(true, false)
	if got := steady.cellPx(0, 0, 0, 0); got != cursorOf(steady) {
		t.Fatal("steady block hidden in blink-off phase")
	}
	for _, style := range []string{"\x1b[1 q", "\x1b[0 q", ""} {
		s := newAttrScene(t, 13, 6, 2, style+"ab\x1b[H")
		s.render(true, false)
		if got := s.cellPx(0, 0, 0, 0); got == cursorOf(s) {
			t.Fatalf("style %q: block shown in blink-off phase", style)
		}
		s.render(true, true)
		if got := s.cellPx(0, 0, 0, 0); got != cursorOf(s) {
			t.Fatalf("style %q: block missing in blink-on phase", style)
		}
	}

	// Hollow in an unfocused pane, whatever the shape.
	hollow := newAttrScene(t, 13, 6, 2, "\x1b[6 qab\x1b[H")
	hollow.render(false, true)
	if got := hollow.cellPx(0, 0, 0, 0); got != cursorOf(hollow) {
		t.Fatal("unfocused pane: hollow border missing")
	}
	if got := hollow.cellPx(0, 0, hollow.fe.CharWidth()-1, hollow.fe.CharHeight()-1); got != cursorOf(hollow) {
		t.Fatal("unfocused pane: hollow border incomplete")
	}
	if got := hollow.cellPx(0, 0, 2, 2); got == cursorOf(hollow) {
		t.Fatal("unfocused pane: cursor is solid, want hollow")
	}
	// Hollow in the focused pane of an unfocused window.
	win := newAttrScene(t, 13, 6, 2, "\x1b[2 qab\x1b[H")
	win.c.SetWindowFocused(false)
	win.render(true, true)
	if got := win.cellPx(0, 0, 2, 2); got == cursorOf(win) {
		t.Fatal("unfocused window: cursor is solid, want hollow")
	}
	if got := win.cellPx(0, 0, 0, 0); got != cursorOf(win) {
		t.Fatal("unfocused window: hollow border missing")
	}
	win.c.SetWindowFocused(true)
	win.render(true, true)
	if got := win.cellPx(0, 0, 2, 2); got != cursorOf(win) {
		t.Fatal("refocused window: block cursor not solid")
	}

	// An underline cursor under a wide character spans both cells.
	wide := newAttrScene(t, 13, 6, 2, "\x1b[4 q世\x1b[H")
	wide.render(true, false)
	if got := wide.cellPx(1, 0, 1, wide.fe.CharHeight()-1); got != cursorOf(wide) {
		t.Fatal("wide underline cursor does not reach the second cell")
	}
}

func TestRTLAttributes(t *testing.T) {
	probe := newAttrScene(t, 13, 12, 2, "سلام")
	if probe.fe.arabicRenderer() == nil {
		t.Skip("no Arabic shaping font in this environment")
	}
	// Curly underline in its own colour follows the shaped run.
	s := newAttrScene(t, 13, 12, 2, whiteOnBlack+"\x1b[4:3m"+redUL+"سلام دنیا")
	s.render(true, false)
	red := 0
	for col := 0; col < 9; col++ {
		n, _ := s.countInCell(col, 0, 0xff0000)
		red += n
	}
	if red == 0 {
		t.Fatal("no curly underline pixels under RTL run")
	}
	// Dim darkens the shaped glyphs.
	ink := func(seq string) int {
		sc := newAttrScene(t, 13, 12, 2, seq)
		sc.render(true, false)
		sum := 0
		for y := 0; y < sc.fe.CharHeight(); y++ {
			for x := 0; x < 9*sc.fe.CharWidth(); x++ {
				sum += int(sc.px(x, y) >> 16)
			}
		}
		return sum
	}
	if dim, plain := ink(whiteOnBlack+"\x1b[2mسلام دنیا"), ink(whiteOnBlack+"سلام دنیا"); dim >= plain {
		t.Fatalf("dim RTL ink %d not darker than plain %d", dim, plain)
	}
	// Blink hides the run in the off phase.
	blink := newAttrScene(t, 13, 12, 2, whiteOnBlack+"\x1b[5mسلام")
	blink.c.SetBlinkPhase(false)
	blink.render(true, true)
	for col := 0; col < 4; col++ {
		if n, _ := blink.countInCell(col, 0, 0xffffff); n != 0 {
			t.Fatalf("blink-off RTL cell %d left %d white px", col, n)
		}
	}
}

func TestEmojiAttributes(t *testing.T) {
	if _, err := os.Stat("/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf"); err != nil {
		t.Skip("no Noto Color Emoji on this system")
	}
	// Underline spans both cells of a wide colour emoji.
	s := newAttrScene(t, 16, 6, 2, whiteOnBlack+"\x1b[4m"+redUL+"😀")
	waitFallbacks(t, s.fe)
	s.render(true, false)
	if n, _ := s.countInCell(1, 0, 0xff0000); n != s.fe.CharWidth() {
		t.Fatalf("emoji underline in second cell = %d px, want full row", n)
	}
	ink := func(seq string, blinkOff bool) int {
		sc := newAttrScene(t, 16, 6, 2, seq)
		waitFallbacks(t, sc.fe)
		if blinkOff {
			sc.c.SetBlinkPhase(false)
		}
		sc.render(true, true)
		sum := 0
		for y := 0; y < sc.fe.CharHeight(); y++ {
			for x := 0; x < 2*sc.fe.CharWidth(); x++ {
				p := sc.px(x, y)
				sum += int(p>>16) + int(p>>8&0xff) + int(p&0xff)
			}
		}
		return sum
	}
	plain := ink(whiteOnBlack+"😀", false)
	if plain == 0 {
		t.Fatal("emoji drew nothing")
	}
	if dim := ink(whiteOnBlack+"\x1b[2m😀", false); dim >= plain {
		t.Fatalf("dim emoji ink %d not darker than plain %d", dim, plain)
	}
	if hidden := ink(whiteOnBlack+"\x1b[5m😀", true); hidden != 0 {
		t.Fatalf("blink-off emoji left ink %d on black", hidden)
	}
}
