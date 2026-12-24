package render

import (
	"bytes"
	"os"
	"sync"
	"testing"
	"time"

	gtfont "github.com/go-text/typesetting/font"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

func TestGraphemeWidths(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"abc", 3},
		{"e\u0301", 1},         // combining accent
		{"سلام", 4},            // Persian letters
		{"می‌خواهم", 7},        // ZWNJ is zero width
		{"مَرحَبًا", 5},        // harakat are zero width
		{"👨\u200d👩\u200d👧", 2}, // ZWJ family is one emoji
		{"🇮🇷", 2},              // flag pair
		{"👍🏽", 2},              // skin tone modifier
		{"1️⃣", 2},             // keycap
		{"❤️", 2},              // emoji presentation
		{"☀️", 2},              // emoji presentation
		{"💡 hi", 5},            // wide emoji plus text
		{"日本語", 6},             // CJK wide
		{"a\u202eb", 3},        // control counts as its replacement
		{"فایل config.go", 14}, // mixed line
	}
	for _, tc := range cases {
		if got := displayWidth(tc.in); got != tc.want {
			t.Errorf("displayWidth(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestTruncateNeverSplitsCluster(t *testing.T) {
	if got := truncateString("👨\u200d👩\u200d👧abc", 3, "…"); got != "👨\u200d👩\u200d👧…" {
		t.Errorf("truncateString split the family emoji: %q", got)
	}
	if got := truncateString("e\u0301e\u0301e\u0301", 2, "…"); got != "e\u0301…" {
		t.Errorf("truncateString split a combining mark: %q", got)
	}
	if got := truncateQueryEnd("ab👍🏽", 2); got != "👍🏽" {
		t.Errorf("truncateQueryEnd split skin tone: %q", got)
	}
	if got := truncateString("سلام دنیا", 5, "…"); displayWidth(got) > 5 {
		t.Errorf("truncateString(%q) wider than 5 cells", got)
	}
}

func waitFallbacks(t *testing.T, fe *FontEngine) {
	t.Helper()
	_ = fe.GetWideGlyph('😀', false) // triggers the background load
	deadline := time.Now().Add(10 * time.Second)
	for !fe.fallbacksReady() {
		if time.Now().After(deadline) {
			t.Fatal("fallback load did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func maskHasInk(m *GlyphMask) bool {
	if m == nil {
		return false
	}
	for _, a := range m.Alpha {
		if a != 0 {
			return true
		}
	}
	return false
}

func TestCombiningMarkOverlay(t *testing.T) {
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	waitFallbacks(t, fe)
	plain := fe.GetGlyph('e', false)
	accented := fe.GetClusterGlyph('e', []rune{'\u0301'}, false, false)
	if !maskHasInk(accented) {
		t.Fatal("accented e is blank")
	}
	if bytes.Equal(plain.Alpha, accented.Alpha) {
		t.Fatal("combining acute was dropped")
	}
	// In the grid too: the accent cell renders differently from plain e.
	c := NewCanvas(fe)
	c.Resize(500, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("e\u0301"))
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	accentedPixels := bytes.Clone(c.Pixels)
	term2 := terminal.New(c.Cols(), c.Rows())
	_, _ = term2.Write([]byte("e"))
	c.Render(term2, false, "", nil, nil, 0, nil, "", nil)
	if bytes.Equal(accentedPixels, c.Pixels) {
		t.Fatal("grid dropped the combining accent")
	}
}

func TestColorEmojiAndSequences(t *testing.T) {
	if _, err := os.Stat("/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf"); err != nil {
		t.Skip("no Noto Color Emoji on this system")
	}
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	waitFallbacks(t, fe)

	mask := fe.GetWideGlyph('😀', false)
	if mask.RGBA == nil {
		t.Fatal("emoji did not render in color")
	}
	colored := false
	for i := 0; i+3 < len(mask.RGBA); i += 4 {
		r, g, b, a := mask.RGBA[i], mask.RGBA[i+1], mask.RGBA[i+2], mask.RGBA[i+3]
		if a > 200 && r > 200 && g > 150 && b < 100 {
			colored = true // the yellow face
		}
	}
	if !colored {
		t.Fatal("color emoji mask has no yellow pixels")
	}

	for _, seq := range []string{"👨\u200d👩\u200d👧", "🇮🇷", "👍🏽", "❤️", "1️⃣"} {
		m := fe.GetEmojiSequenceMask(seq, 2)
		if m == nil || m.RGBA == nil || !maskHasInk(m) {
			t.Errorf("sequence %q did not shape to one color glyph", seq)
		}
	}

	// In the grid a ZWJ family occupies six columns but draws one emoji in
	// the first two; the rest is background, not three separate people.
	c := NewCanvas(fe)
	c.Resize(500, 150)
	term := terminal.New(c.Cols(), c.Rows())
	_, _ = term.Write([]byte("👨\u200d👩\u200d👧x"))
	c.Render(term, false, "", nil, nil, 0, nil, "", nil)
	bg := term.Theme().BG.ToPixel()
	isBG := func(x, y int) bool {
		i := y*c.Stride + x*4
		return c.Pixels[i] == byte(bg) && c.Pixels[i+1] == byte(bg>>8) && c.Pixels[i+2] == byte(bg>>16)
	}
	y := HeaderHeight + PaddingTop + fe.CharHeight()/2
	ink := false
	for x := PaddingLeft; x < PaddingLeft+2*fe.CharWidth(); x++ {
		if !isBG(x, y) {
			ink = true
		}
	}
	if !ink {
		t.Fatal("family emoji drew nothing in its first two cells")
	}
	for x := PaddingLeft + 2*fe.CharWidth(); x < PaddingLeft+6*fe.CharWidth(); x++ {
		if !isBG(x, y) {
			t.Fatalf("family emoji components leaked into column pixel %d", x)
		}
	}
}

func TestFallbackChainAndNotdef(t *testing.T) {
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	waitFallbacks(t, fe)
	// Symbols the mono primary lacks come from the fallback chain.
	for _, r := range []rune{'✓', 'λ', 'Ж', '☀'} {
		if m := fe.GetGlyph(r, false); !maskHasInk(m) {
			t.Errorf("%U rendered blank through the fallback chain", r)
		}
	}
	// A codepoint no font has gets the notdef box, not a blank or a crash.
	m := fe.GetGlyph('\U0010fffe', false)
	if !maskHasInk(m) {
		t.Fatal("missing glyph did not produce the notdef box")
	}
}

func TestLigatureShaping(t *testing.T) {
	// The bundled Arabic face ligates lam-alef; through the ligature path
	// that proves merge detection, grid-advance acceptance and clusters.
	// A Latin operator ligature takes the identical path when the primary
	// font (Fira Code, JetBrains Mono, Cascadia) provides one.
	a := newArabicRenderer()
	if a == nil {
		t.Skip("Arabic font not installed")
	}
	mask := shapeLigatureMask(a.face, "لا", 16, 4, 20, 15)
	if mask == nil {
		t.Fatal("lam-alef ligature was rejected")
	}
	if mask.Width != 8 {
		t.Fatalf("ligature mask width %d, want 8 (two cells)", mask.Width)
	}
	covered := false
	for i, cl := range mask.Clusters {
		if cl == 0 && mask.ClusterEnds[i] == 2 {
			covered = true
		}
	}
	if !covered {
		t.Fatal("ligature clusters do not cover both runes")
	}
	// No ligature, no mask: ordinary letters and a mono font without
	// operator ligatures keep per-cell glyphs.
	if m := shapeLigatureMask(a.face, "ab", 16, 8, 20, 15); m != nil {
		t.Fatal("plain letters were treated as a ligature")
	}
	if data, err := os.ReadFile("/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf"); err == nil {
		face, err := gtfont.ParseTTF(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if m := shapeLigatureMask(face, "->", 16, 10, 20, 15); m != nil {
			t.Fatal("DejaVu Sans Mono has no -> ligature but one was produced")
		}
	}
	// Advance that would break the grid is rejected even for a real
	// ligature.
	if m := shapeLigatureMask(a.face, "لا", 16, 20, 20, 15); m != nil {
		t.Fatal("ligature with grid-breaking advance was accepted")
	}
}

func TestDrawStringPersianAndClusters(t *testing.T) {
	fe, err := NewFontEngine(16)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	waitFallbacks(t, fe)
	const w, h = 400, 40
	draw := func(s string) []byte {
		buf := make([]byte, w*h*4)
		fe.DrawString(buf, w*4, 0, 0, s, 0xffffff, 0x000000, false)
		return buf
	}
	if newArabicRenderer() != nil {
		persian := draw("سلام دنیا")
		boxes := draw("���� ����")
		if bytes.Equal(persian, boxes) {
			t.Fatal("DrawString showed replacement boxes for Persian")
		}
	}
	// A combining mark does not advance: the x after e+acute sits in the
	// same cell as the x after plain e.
	withMark := draw("e\u0301x")
	plain := draw("ex")
	charW := fe.CharWidth()
	xInk := func(buf []byte) bool {
		for y := 0; y < fe.CharHeight(); y++ {
			for x := charW; x < 2*charW; x++ {
				if buf[(y*w+x)*4+2] != 0 {
					return true
				}
			}
		}
		return false
	}
	if !xInk(withMark) || !xInk(plain) {
		t.Fatal("x after a combining cluster is not in the second cell")
	}
	// A wide emoji advances two cells.
	emoji := draw("💡x")
	found := false
	for y := 0; y < fe.CharHeight(); y++ {
		for x := 2 * charW; x < 3*charW; x++ {
			if emoji[(y*w+x)*4+2] != 0 {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("x after a wide emoji is not in the third cell")
	}
}

func TestConcurrentRenderAndZoom(t *testing.T) {
	fe, err := NewFontEngine(14)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			c := NewCanvas(fe)
			c.Resize(700, 200)
			term := terminal.New(c.Cols(), c.Rows())
			_, _ = term.Write([]byte("سلام دنیا config.go 👨\u200d👩\u200d👧 e\u0301 ->"))
			for i := 0; i < 20; i++ {
				c.Render(term, i%2 == 0, "", nil, nil, 0, nil, "", nil)
				_ = fe.GetClusterGlyph('e', []rune{'\u0301'}, false, false)
				_ = fe.LigatureMask("->", false)
			}
		}(g)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_ = fe.SetFontSize(13 + float64(i%5))
		}
	}()
	wg.Wait()
}
