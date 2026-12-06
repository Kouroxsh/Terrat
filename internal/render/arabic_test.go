package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

func TestArabicShapingAndJoinControl(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	joined := a.shape("میبندم", 140, 28, 20, 18)
	separated := a.shape("می\u200cبندم", 140, 28, 20, 18)
	if bytes.Equal(joined.Alpha, separated.Alpha) {
		t.Fatal("zero-width non-joiner did not affect shaping")
	}
	empty := true
	for _, p := range joined.Alpha {
		if p != 0 {
			empty = false
			break
		}
	}
	if empty {
		t.Fatal("Arabic shaping produced an empty image")
	}
	if got := a.shape("میبندم", 140, 28, 20, 18); got != joined {
		t.Fatal("expected shaped run to be cached")
	}
}

func TestArabicRunClassification(t *testing.T) {
	for _, r := range "سلامپژگ،\u200c\u064e" {
		if !arabicRune(r) {
			t.Errorf("%U should be part of an Arabic run", r)
		}
	}
	for _, r := range "A1" {
		if arabicRune(r) {
			t.Errorf("%U should not be an Arabic rune", r)
		}
	}
}

func TestCanvasRendersArabicInsteadOfReplacement(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(500, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("سلام دنیا"))
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	shaped := bytes.Clone(c.Pixels)
	fe.arabic = nil
	fe.arabicLoaded = true
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	if bytes.Equal(shaped, c.Pixels) {
		t.Fatal("canvas did not draw the shaped Arabic text")
	}
}

func TestArabicClustersFollowVisualOrder(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	m := a.shape("سلام", 100, 30, 22, 20)
	first, last := -1, -1
	for _, c := range m.Clusters {
		if c >= 0 {
			if first < 0 {
				first = c
			}
			last = c
		}
	}
	if first <= last {
		t.Fatalf("expected right-to-left cluster order, got %d then %d", first, last)
	}
}

func TestArabicRunPreservesCellColorsAndSelection(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(20)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(500, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("\x1b[38;2;255;0;0mسل\x1b[38;2;0;255;0mام\x1b[0m"))
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	var red, green bool
	for y := HeaderHeight + PaddingTop; y < HeaderHeight+PaddingTop+fe.CharHeight(); y++ {
		for x := PaddingLeft; x < PaddingLeft+4*fe.CharWidth(); x++ {
			i := y*c.Stride + x*4
			b, g, r := c.Pixels[i], c.Pixels[i+1], c.Pixels[i+2]
			if int(r) > int(g)*2 && int(r) > int(b)*2 && r > 100 {
				red = true
			}
			if int(g) > int(r)*2 && int(g) > int(b)*2 && g > 100 {
				green = true
			}
		}
	}
	if !red || !green {
		t.Fatalf("expected red and green glyphs, got red=%v green=%v", red, green)
	}
	term.StartSelection(0, 0)
	term.UpdateSelection(1, 0)
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	bg := term.Theme().SelectionBG.ToPixel()
	found := false
	for y := HeaderHeight + PaddingTop; y < HeaderHeight+PaddingTop+fe.CharHeight(); y++ {
		for x := PaddingLeft; x < PaddingLeft+4*fe.CharWidth(); x++ {
			i := y*c.Stride + x*4
			if c.Pixels[i] == byte(bg) && c.Pixels[i+1] == byte(bg>>8) && c.Pixels[i+2] == byte(bg>>16) {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("selected Arabic cluster has no selection background")
	}
}

func TestArabicMouseCoordinatesMapToLogicalCells(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(20)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(500, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("سلام"))
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	if len(c.arabicRuns) != 1 {
		t.Fatalf("expected one run, got %d", len(c.arabicRuns))
	}
	run := c.arabicRuns[0]
	first, last := -1, -1
	for i, cluster := range run.clusters {
		if cluster >= 0 {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 || c.LogicalColumnAt(run.pixelX+first, 0, 99) <= c.LogicalColumnAt(run.pixelX+last, 0, 99) {
		t.Fatal("visual positions should map back to logical right-to-left columns")
	}
	if got := c.LogicalColumnAt(run.pixelX+first, 1, 99); got != 99 {
		t.Fatalf("wrong row changed fallback to %d", got)
	}
}

func TestArabicInkHasClusterAtDefaultSize(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	for _, text := range []string{"سلام", "فارسی", "مَرحَبا", "می‌بندم"} {
		m := a.shape(text, len([]rune(text))*fe.CharWidth(), fe.CharHeight(), fe.Baseline(), 13)
		for y := 0; y < m.Height; y++ {
			for x := 0; x < m.Width; x++ {
				if m.Alpha[y*m.Width+x] != 0 && m.Clusters[x] < 0 {
					t.Fatalf("%q: ink at %d,%d was not mapped to a cluster", text, x, y)
				}
			}
		}
	}
}

func TestIsolatedArabicGlyphFitsCell(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	for _, size := range []float64{8, 13, 16, 24, 32} {
		if err := fe.SetFontSize(size); err != nil {
			t.Fatal(err)
		}
		for _, r := range "بپتثجچسشصضطظعغفقکگلمنهی" {
			rs := []rune{r}
			out := a.shaper.Shape(shaping.Input{Text: rs, RunEnd: 1, Direction: di.DirectionRTL, Face: a.face, Size: fixed.Int26_6(size * 64), Script: language.Arabic, Language: language.NewLanguage("fa")})
			origin, scale := fitArabicRun(out.Glyphs, fe.CharWidth())
			pen := float32(0)
			for _, g := range out.Glyphs {
				left := origin + (pen+float32(g.XOffset+g.XBearing)/64)*scale
				right := left + float32(g.Width)/64*scale
				if left < -0.01 || right > float32(fe.CharWidth())+0.01 {
					t.Errorf("%q at %.0f: ink bounds %.2f..%.2f outside %dpx cell", r, size, left, right, fe.CharWidth())
				}
				pen += float32(g.XAdvance) / 64
			}
			mask := a.shape(string(r), fe.CharWidth(), fe.CharHeight(), fe.Baseline(), size)
			found := false
			for _, alpha := range mask.Alpha {
				if alpha != 0 {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%q at %.0f: no glyph pixels", r, size)
			}
		}
	}
}

func TestArabicRunKeepsDigitsInReadingOrder(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	for _, text := range []string{"سلام ۱۲۳ دنیا", "سلام 123 دنیا"} {
		rs := []rune(text)
		glyphs := a.shapeArabicRuns(rs, 16)
		var got []rune
		for _, g := range glyphs {
			if g.ClusterIndex >= 0 && g.ClusterIndex < len(rs) {
				r := rs[g.ClusterIndex]
				if (r >= '0' && r <= '9') || (r >= '۰' && r <= '۹') {
					got = append(got, r)
				}
			}
		}
		want := "۱۲۳"
		if strings.Contains(text, "123") {
			want = "123"
		}
		if string(got) != want {
			t.Errorf("%q: digits rendered in order %q, want %q", text, string(got), want)
		}
	}
}

func TestEditableIsolatedArabicUsesNaturalWidthWhenSpaceAvailable(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(500, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("ب"))
	c.Render(term, true, "", nil, nil, 0, nil, "", nil)
	if len(c.arabicRuns) != 1 {
		t.Fatalf("expected one Arabic run, got %d", len(c.arabicRuns))
	}
	size := fe.FontSize()
	natural := a.naturalWidth("ب", size)
	if natural <= fe.CharWidth() {
		t.Skip("installed font's isolated beh fits in a cell")
	}
	if got := len(c.arabicRuns[0].clusters); got != natural {
		t.Fatalf("run width %d, want natural width %d", got, natural)
	}
	glyphs := a.shapeArabicRuns([]rune("ب"), size)
	_, scale := fitArabicRun(glyphs, natural)
	if scale != 1 {
		t.Fatalf("glyph was squeezed by factor %v", scale)
	}
	cursor := term.Theme().Cursor.ToPixel()
	isCursor := func(x int) bool {
		pixel := c.Pixels[(HeaderHeight+PaddingTop)*c.Stride+x*4:]
		return pixel[0] == byte(cursor) && pixel[1] == byte(cursor>>8) && pixel[2] == byte(cursor>>16)
	}
	// The caret sits at the visual (left) end of the right-to-left text, and
	// no stray block is left at the logical column after the run.
	if !isCursor(PaddingLeft) {
		t.Fatal("caret was not drawn at the left end of the run")
	}
	if isCursor(PaddingLeft + natural) {
		t.Fatal("cursor block left behind after the run")
	}
}

func TestArabicExpansionNeverCoversExistingText(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(500, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("بZ\x1b[D"))
	c.Render(term, true, "", nil, nil, 0, nil, "", nil)
	if len(c.arabicRuns) != 1 {
		t.Fatalf("expected one run, got %d", len(c.arabicRuns))
	}
	if got := len(c.arabicRuns[0].clusters); got != fe.CharWidth() {
		t.Fatalf("run expanded across occupied next cell: %d", got)
	}
}

func TestArabicGlyphsFitSharedBaseline(t *testing.T) {
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	for _, text := range []string{"ب", "پ", "آ", "گ", "ج", "سلام", "مَرحَبا", "می‌بندم"} {
		glyphs := a.shapeArabicRuns([]rune(text), fe.FontSize())
		for _, g := range glyphs {
			top := float64(fe.Baseline()-a.baselineLift(fe.FontSize())) - float64(g.YOffset+g.YBearing)/64
			bottom := top - float64(g.Height)/64
			if top < -0.01 || bottom > float64(fe.CharHeight())+0.01 {
				t.Errorf("%q: ink %.2f..%.2f outside %dpx line", text, top, bottom, fe.CharHeight())
			}
		}
	}
}

func TestArabicOutputUsesNaturalWidthWithEmptyAdjacentCells(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(500, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("ب\r\n"))
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	if len(c.arabicRuns) != 1 {
		t.Fatalf("expected one Arabic run, got %d", len(c.arabicRuns))
	}
	size := fe.FontSize()
	natural := fe.arabic.naturalWidth("ب", size)
	if natural > fe.CharWidth() && len(c.arabicRuns[0].clusters) != natural {
		t.Fatalf("output was squeezed despite empty cells")
	}
}

func TestArabicUsesTerminalForegroundAndBackground(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(500, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("\x1b[38;2;64;230;120;48;2;25;35;45mب"))
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	if len(c.arabicRuns) != 1 {
		t.Fatal("missing Arabic run")
	}
	mask := fe.arabic.shape("ب", len(c.arabicRuns[0].clusters), fe.CharHeight(), fe.Baseline()-fe.arabic.baselineLift(fe.FontSize()), fe.FontSize())
	fg := [3]int{120, 230, 64}
	bg := [3]int{45, 35, 25}
	checked := false
	for y := 0; y < mask.Height; y++ {
		for x, cluster := range mask.Clusters {
			alpha := int(mask.Alpha[y*mask.Width+x])
			if cluster < 0 || alpha == 0 {
				continue
			}
			off := (HeaderHeight+PaddingTop+y)*c.Stride + (PaddingLeft+x)*4
			for channel := 0; channel < 3; channel++ {
				want := byte((fg[channel]*alpha + bg[channel]*(255-alpha)) / 255)
				if c.Pixels[off+channel] != want {
					t.Fatalf("channel %d got %d want %d", channel, c.Pixels[off+channel], want)
				}
			}
			checked = true
		}
	}
	if !checked {
		t.Fatal("no Arabic glyph pixels checked")
	}
}

func TestRenderWideCharsAndAttachedZWNJ(t *testing.T) {
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(500, 150)

	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("日本 X"))
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	if m := fe.GetWideGlyph('日', false); m.Width != fe.charWidth*2 {
		t.Fatalf("wide mask width = %d, want %d", m.Width, fe.charWidth*2)
	}

	if newArabicRenderer() == nil {
		return
	}
	joined := terminal.New(c.Cols(), c.Rows())
	_, _ = joined.Write([]byte("میبندم"))
	c.Render(joined, false, "", nil, nil, 0, nil, "", nil)
	a := bytes.Clone(c.Pixels)
	split := terminal.New(c.Cols(), c.Rows())
	_, _ = split.Write([]byte("می‌بندم"))
	c.Render(split, false, "", nil, nil, 0, nil, "", nil)
	if bytes.Equal(a, c.Pixels) {
		t.Fatal("attached ZWNJ did not change the rendered run")
	}
	if got := c.LogicalColumnAt(c.arabicRuns[0].pixelX+1, c.arabicRuns[0].row, -5); got < 0 {
		t.Fatalf("mouse mapping lost: %d", got)
	}
}

func TestBundledArabicFontLoadsWithoutSystemFonts(t *testing.T) {
	old := arabicFontCandidates
	arabicFontCandidates = nil
	t.Cleanup(func() { arabicFontCandidates = old })
	a := newArabicRenderer()
	if a == nil {
		t.Fatal("bundled Persian/Arabic font did not load")
	}
	if a.sizeScale != bundledArabicSizeScale {
		t.Fatal("expected the bundled font to be used")
	}
	for _, r := range "پچژگکیآ" {
		if _, ok := a.face.NominalGlyph(r); !ok {
			t.Fatalf("bundled font lacks %q", r)
		}
	}
}

func TestCaretFollowsShortPersianTextInsteadOfLogicalColumn(t *testing.T) {
	if newArabicRenderer() == nil {
		t.Skip("Arabic font not installed")
	}
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(900, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("$ تایپ کردن به زبان فارسی"))
	c.Render(term, true, "", nil, nil, 0, nil, "", nil)
	cursor := term.Theme().Cursor.ToPixel()
	isCursor := func(x, y int) bool {
		p := c.Pixels[y*c.Stride+x*4:]
		return p[0] == byte(cursor) && p[1] == byte(cursor>>8) && p[2] == byte(cursor>>16)
	}
	y := HeaderHeight + PaddingTop + fe.CharHeight()/2
	logicalX := PaddingLeft + (2+len([]rune("تایپ کردن به زبان فارسی")))*fe.CharWidth() + 2
	if isCursor(logicalX, y) {
		t.Fatal("block cursor left far away at the logical column")
	}
	run := c.arabicRuns[0]
	found := false
	for x := run.pixelX - 3; x < run.pixelX; x++ {
		if isCursor(x, y) {
			found = true
		}
	}
	if !found {
		t.Fatal("caret not drawn at the left end of the Persian text")
	}
}
