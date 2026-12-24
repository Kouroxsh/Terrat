package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

func visualString(s string) string {
	rs := []rune(s)
	var out []rune
	for _, i := range visualOrder(s) {
		out = append(out, rs[i])
	}
	return string(out)
}

func TestVisualOrderMixedDirection(t *testing.T) {
	cases := []struct{ in, want string }{
		{"سلام دنیا", "ایند مالس"},
		{"می‌خواهم", "مهاوخ‌یم"},
		{"سلام!", "!مالس"},
		{"(سلام)", ")مالس("},
		{"«سلام»", "»مالس«"},
		{"سلام، دنیا؟", "؟ایند ،مالس"},
		// Embedded Latin keeps its internal order and lands between the
		// Persian segments it was typed between.
		{"فایل config.go رو باز کن", "نک زاب ور config.go لیاف"},
		// Numbers keep reading order inside an RTL line, in all three
		// digit sets, with decimal separators.
		{"سلام 123 دنیا", "ایند 123 مالس"},
		{"قیمت ۱۲۳ تومان", "ناموت ۱۲۳ تمیق"},
		{"قیمت 123.45 تومان", "ناموت 123.45 تمیق"},
		{"۱۲۳٫۴۵", "۱۲۳٫۴۵"},
		{"نسخه 2.0 منتشر شد", "دش رشتنم 2.0 هخسن"},
	}
	for _, tc := range cases {
		if got := visualString(tc.in); got != tc.want {
			t.Errorf("visualOrder(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestVisualOrderNeutralizesBidiControls(t *testing.T) {
	// An override must not reverse the digits after it: the control is
	// neutralized before the bidi algorithm sees the text.
	for _, ctrl := range []string{"\u202e", "\u202d", "\u2066", "\u2067", "\u2068", "\u200f", "\u061c"} {
		got := visualString("سلام" + ctrl + "123")
		if !strings.Contains(got, "123") {
			t.Errorf("control %U reordered digits: visual %q", []rune(ctrl)[0], got)
		}
	}
}

func TestRTLSpansSegmentation(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	cases := []struct {
		in   string
		want []rtlSpan
	}{
		{"سلام دنیا", []rtlSpan{{0, 9}}},
		{"فایل config.go رو باز کن", []rtlSpan{{0, 24}}},
		{"قیمت ۱۲۳ تومان و $45", []rtlSpan{{0, 20}}},
		{"سلام!", []rtlSpan{{0, 5}}},
		{"(سلام)", []rtlSpan{{0, 6}}},
		{"«سلام»", []rtlSpan{{0, 6}}},
		{"$45 تومان", []rtlSpan{{0, 9}}},
		{"بـــا", []rtlSpan{{0, 5}}}, // tatweel stays in the run
		// A trailing English word keeps left-to-right shell order.
		{"سلام hello", []rtlSpan{{0, 4}}},
		{"hello سلام دنیا", []rtlSpan{{6, 15}}},
		{"سلام: hello", []rtlSpan{{0, 4}}},
		// A bidi control breaks the run and is never shaped.
		{"سلام\u202e123", []rtlSpan{{0, 4}}},
		{"hello world", nil},
	}
	for _, tc := range cases {
		got := rtlSpans([]rune(tc.in), a.hasGlyph)
		if len(got) != len(tc.want) {
			t.Errorf("rtlSpans(%q) = %v, want %v", tc.in, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("rtlSpans(%q) = %v, want %v", tc.in, got, tc.want)
			}
		}
	}
}

func TestTatweelAndPresentationFormsShape(t *testing.T) {
	if !arabicRune('\u0640') {
		t.Fatal("tatweel must be part of an Arabic run")
	}
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	stretched := a.shape("بـــا", 80, 28, 20, 18)
	plain := a.shape("با", 80, 28, 20, 18)
	if bytes.Equal(stretched.Alpha, plain.Alpha) {
		t.Fatal("tatweel had no effect on shaping")
	}
	for _, s := range []string{"ﷲ", "ﻻ", "ﷺ", "مَرحَبًا", "لآ", "لإ", "لأ"} {
		m := a.shape(s, 80, 28, 20, 18)
		ink := false
		for _, p := range m.Alpha {
			if p != 0 {
				ink = true
			}
		}
		if !ink {
			t.Errorf("%q shaped to a blank mask", s)
		}
	}
}

func TestLamAlefClusterSpan(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	glyphs := a.shapeArabicRuns([]rune("لا"), 16)
	if len(glyphs) != 1 {
		t.Fatalf("lam-alef shaped to %d glyphs, want 1 ligature", len(glyphs))
	}
	m := a.shape("لا", 40, 28, 20, 16)
	found := false
	for i, cl := range m.Clusters {
		if cl == 0 && m.ClusterEnds[i] == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("lam-alef pixels do not span both runes: clusters=%v ends=%v", m.Clusters, m.ClusterEnds)
	}
}

func TestArabicIndicDigitsKeepOrder(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	for _, text := range []string{"سلام ٠١٢٣ دنیا", "سلام ۰۱۲۳ دنیا", "۱۲۳٫۴۵"} {
		rs := []rune(text)
		var got []rune
		for _, g := range a.shapeArabicRuns(rs, 16) {
			if g.ClusterIndex >= 0 && g.ClusterIndex < len(rs) {
				r := rs[g.ClusterIndex]
				if (r >= '٠' && r <= '٩') || (r >= '۰' && r <= '۹') || r == '٫' {
					got = append(got, r)
				}
			}
		}
		want := strings.Map(func(r rune) rune {
			if (r >= '٠' && r <= '٩') || (r >= '۰' && r <= '۹') || r == '٫' {
				return r
			}
			return -1
		}, text)
		if string(got) != want {
			t.Errorf("%q: digits shaped as %q, want %q", text, got, want)
		}
	}
}

func renderText(t *testing.T, text string) (*Canvas, *FontEngine, *terminal.Terminal) {
	t.Helper()
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fe.Close)
	c := NewCanvas(fe)
	c.Resize(900, 200)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte(text))
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	return c, fe, term
}

func TestCanvasMixedLineIsOneRun(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	c, _, _ := renderText(t, "فایل config.go رو باز کن")
	if len(c.arabicRuns) != 1 {
		t.Fatalf("expected one shaped run, got %d", len(c.arabicRuns))
	}
	run := c.arabicRuns[0]
	if run.start != 0 {
		t.Fatalf("run starts at %d, want 0", run.start)
	}
	// First visual cluster belongs to the last word (کن), the embedded
	// file name's clusters ascend, and the last visual cluster is فایل.
	var cols []int
	for _, cl := range run.clusters {
		if cl >= 0 && (len(cols) == 0 || cols[len(cols)-1] != cl) {
			cols = append(cols, cl)
		}
	}
	if len(cols) == 0 || cols[0] < 20 {
		t.Fatalf("visual run does not start with the last Persian word: %v", cols)
	}
	if cols[len(cols)-1] > 3 {
		t.Fatalf("visual run does not end with the first Persian word: %v", cols)
	}
	// config.go occupies logical columns 5..13 and must appear in order.
	var latin []int
	for _, cl := range cols {
		if cl >= 5 && cl <= 13 {
			latin = append(latin, cl)
		}
	}
	for i := 1; i < len(latin); i++ {
		if latin[i] <= latin[i-1] {
			t.Fatalf("embedded Latin out of order: %v", latin)
		}
	}
	// Every Latin column is reachable, counting a column covered by the
	// previous glyph's cluster span (HarfBuzz merges "g." into one
	// cluster in this font).
	covered := make(map[int]bool)
	for i, cl := range run.clusters {
		if cl < 0 {
			continue
		}
		end := cl + 1
		if i < len(run.clusterEnds) && run.clusterEnds[i] > end {
			end = run.clusterEnds[i]
		}
		for col := cl; col < end; col++ {
			covered[col] = true
		}
	}
	for col := 5; col <= 13; col++ {
		if !covered[col] {
			t.Fatalf("embedded Latin column %d unreachable: clusters %v", col, latin)
		}
	}
}

func TestLogicalVisualRoundTrip(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	for _, text := range []string{"سلام دنیا", "فایل config.go رو باز کن", "قیمت ۱۲۳ تومان و $45", "می‌خواهم"} {
		c, _, _ := renderText(t, text)
		// Logical columns are grid columns; ZWNJ rides on its base cell.
		cols := len([]rune(strings.ReplaceAll(text, "\u200c", "")))
		for col := 0; col < cols; col++ {
			px, ok := c.VisualPixelXForColumn(0, col)
			if !ok {
				t.Errorf("%q col %d has no visual position", text, col)
				continue
			}
			if got := c.LogicalColumnAt(px, 0, -99); got != col {
				// A ligature's second column maps back to its first;
				// that is the one allowed asymmetry.
				if got != col-1 {
					t.Errorf("%q col %d -> pixel %d -> col %d", text, col, px, got)
				}
			}
		}
	}
}

func TestSelectionGeometryInRTL(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	c, fe, term := renderText(t, "سلام دنیا")
	// Select the first logical word; visually it is the right half.
	term.StartSelection(0, 0)
	term.UpdateSelection(3, 0)
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	bg := term.Theme().SelectionBG.ToPixel()
	isSel := func(x int) bool {
		i := (HeaderHeight+PaddingTop)*c.Stride + x*4
		return c.Pixels[i] == byte(bg) && c.Pixels[i+1] == byte(bg>>8) && c.Pixels[i+2] == byte(bg>>16)
	}
	run := c.arabicRuns[0]
	right := run.pixelX + len(run.clusters) - 1
	left := run.pixelX
	foundRight, foundLeft := false, false
	for x := right - fe.CharWidth(); x <= right; x++ {
		if isSel(x) {
			foundRight = true
		}
	}
	for x := left; x < left+fe.CharWidth(); x++ {
		if isSel(x) {
			foundLeft = true
		}
	}
	if !foundRight {
		t.Fatal("selection of first logical word not drawn on the visual right")
	}
	if foundLeft {
		t.Fatal("selection leaked to the visual left (last logical word)")
	}
}

func TestCursorInsideRTLRun(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(900, 200)
	term := terminal.New(c.Cols(), c.Rows())
	// Cursor on the second cell of lam-alef: the whole ligature is the
	// cursor cell, so cursor background must appear inside the run.
	_, _ = term.Write([]byte("لا\x1b[D"))
	c.Render(term, true, "", nil, nil, 0, nil, "", nil)
	cursor := term.Theme().Cursor.ToPixel()
	found := false
	for y := HeaderHeight + PaddingTop; y < HeaderHeight+PaddingTop+fe.CharHeight(); y++ {
		for x := PaddingLeft; x < PaddingLeft+4*fe.CharWidth(); x++ {
			i := y*c.Stride + x*4
			if c.Pixels[i] == byte(cursor) && c.Pixels[i+1] == byte(cursor>>8) && c.Pixels[i+2] == byte(cursor>>16) {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("cursor on lam-alef second cell drew no cursor background")
	}
}

func TestBidiControlDrawnAsReplacement(t *testing.T) {
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	replacement := fe.GetGlyph('\ufffd', false)
	for _, r := range []rune{'\u202e', '\u202a', '\u2066', '\u200f', '\u061c', '\u2060', '\ufeff'} {
		got := fe.GetGlyph(r, false)
		if got.Width != replacement.Width || !bytes.Equal(got.Alpha, replacement.Alpha) {
			t.Errorf("control %U not drawn as replacement", r)
		}
	}
	// And in the grid it breaks the run instead of reordering digits.
	if newArabicRenderer() == nil {
		return
	}
	c, _, _ := renderText(t, "سلام\u202e123")
	if len(c.arabicRuns) != 1 || c.arabicRuns[0].start != 0 {
		t.Fatalf("unexpected runs around control: %+v", c.arabicRuns)
	}
	if got := c.arabicRuns[0].logicalWidth; got > 4*c.fontEngine.CharWidth() {
		t.Fatalf("run swallowed the control and digits: width %d", got)
	}
}
