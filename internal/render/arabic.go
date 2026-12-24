package render

import (
	"bytes"
	"image"
	"math"
	"os"
	"sort"
	"sync"
	"unicode"

	"github.com/go-text/typesetting/di"
	gtfont "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
	"golang.org/x/text/unicode/bidi"

	"github.com/Kouroxsh/Terrat/assets"
)

// arabicRune identifies text that needs contextual shaping. Join controls and
// marks must remain in the input passed to the shaper. Tatweel (U+0640) and
// the Arabic punctuation marks are script=Common in Unicode, so they are
// listed explicitly; without tatweel here a stretched word such as "بـــا"
// broke into three separately drawn pieces and lost its joins.
func arabicRune(r rune) bool {
	if isInvisibleFormat(r) {
		return false
	}
	switch r {
	case '\u200c', '\u200d', // ZWNJ, ZWJ
		'\u0640',                     // tatweel
		'\u060c', '\u061b', '\u061f', // ، ؛ ؟
		'\u066a', '\u066b', '\u066c', '\u066d', // ٪ ٫ ٬ ٭
		'\u0670': // superscript alef
		return true
	}
	return unicode.Is(unicode.Arabic, r) || (r >= '\u064b' && r <= '\u065f')
}

type arabicWidthKey struct {
	text string
	size float64
}
type arabicMaskKey struct {
	arabicWidthKey
	width, height, baseline int
}

type arabicRenderer struct {
	// mu guards the caches and the shaper, which keeps internal buffers.
	// Font-size changes clear the caches from another goroutine than the
	// one rendering.
	mu         sync.Mutex
	face       *gtfont.Face
	liftRatio  float64 // fraction of the size the baseline is raised by
	sizeScale  float64 // applied to the requested size so tall glyphs fit the cell
	shaper     shaping.HarfbuzzShaper
	cache      map[arabicMaskKey]*GlyphMask
	widthCache map[arabicWidthKey]int
}

const (
	bundledArabicSizeScale = 0.92
	bundledArabicLiftRatio = 0.06
)

// baselineLift returns how many pixels to raise the Arabic baseline above the
// terminal's, so deep descenders (پ ج ی) are not clipped by the cell.
func (a *arabicRenderer) baselineLift(size float64) int {
	return int(math.Ceil(size * a.liftRatio))
}

// arabicFontCandidates are tried after the bundled font; tests may override it.
var arabicFontCandidates = []string{
	"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
	"/usr/share/fonts/truetype/noto/NotoNaskhArabic-Regular.ttf",
	"/usr/share/fonts/truetype/freefont/FreeSans.ttf",
}

// supportsPersian reports whether face has the Persian-specific letters.
func supportsPersian(face *gtfont.Face) bool {
	for _, r := range "پچژگکی" {
		if _, ok := face.NominalGlyph(r); !ok {
			return false
		}
	}
	return true
}

// hasGlyph reports whether the Arabic face can draw r itself. Embedded
// Latin or punctuation the face lacks must not join a shaped run, where it
// would come out as .notdef instead of using the fallback chain.
func (a *arabicRenderer) hasGlyph(r rune) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.face.NominalGlyph(r)
	return ok
}

func (a *arabicRenderer) clearCaches() {
	a.mu.Lock()
	clear(a.cache)
	clear(a.widthCache)
	a.mu.Unlock()
}

func newArabicRenderer() *arabicRenderer {
	newRenderer := func(face *gtfont.Face, sizeScale, liftRatio float64) *arabicRenderer {
		return &arabicRenderer{face: face, sizeScale: sizeScale, liftRatio: liftRatio, cache: make(map[arabicMaskKey]*GlyphMask), widthCache: make(map[arabicWidthKey]int)}
	}
	// Prefer the bundled font so output looks the same everywhere.
	if face, err := gtfont.ParseTTF(bytes.NewReader(assets.ArabicFontTTF)); err == nil && supportsPersian(face) {
		// Plex Arabic has tall ascenders and deep descenders; shrink it a little.
		return newRenderer(face, bundledArabicSizeScale, bundledArabicLiftRatio)
	}
	for _, path := range arabicFontCandidates {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		face, err := gtfont.ParseTTF(f)
		f.Close()
		if err == nil && supportsPersian(face) {
			return newRenderer(face, 1, 0)
		}
	}
	return nil
}

// fitArabicRun keeps both the advances and visible ink inside the allocated
// grid width, including glyphs with negative bearings or wide isolated forms.
func arabicRunBounds(glyphs []shaping.Glyph) (left, right float32) {
	var advance float32
	for _, g := range glyphs {
		x := advance + float32(g.XOffset+g.XBearing)/64
		end := x + float32(g.Width)/64
		if x < left {
			left = x
		}
		if end > right {
			right = end
		}
		advance += float32(g.XAdvance) / 64
	}
	if advance > right {
		right = advance
	}
	return left, right
}

func fitArabicRun(glyphs []shaping.Glyph, width int) (origin, scale float32) {
	left, right := arabicRunBounds(glyphs)
	scale = 1
	available := float32(width)
	if available > 1 {
		available -= 0.5
	}
	if right-left > available && right > left {
		scale = available / (right - left)
	}
	return -left * scale, scale
}

// naturalWidth returns enough pixels for the run without horizontal squeezing.
// The cache is reset when the font size changes.
func (a *arabicRenderer) naturalWidth(text string, size float64) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := arabicWidthKey{text: text, size: size}
	if width, ok := a.widthCache[key]; ok {
		return width
	}
	left, right := arabicRunBounds(a.shapeArabicRuns([]rune(text), size))
	width := int(math.Ceil(float64(right - left + 0.5)))
	if len(a.widthCache) >= 1024 {
		clear(a.widthCache)
	}
	a.widthCache[key] = width
	return width
}

// bidiRun is one directional segment of a line, in visual order.
type bidiRun struct {
	start, end int // rune indices, end exclusive
	rtl        bool
}

// bidiRuns resolves the Unicode bidi algorithm for rs (already neutralized)
// with a right-to-left paragraph direction, returning runs left to right as
// they should be drawn. Embedded Latin words and numbers keep their internal
// left-to-right order; Persian/Arabic-Indic and ASCII digits alike stay in
// reading order inside their number.
func bidiRuns(rs []rune) ([]bidiRun, error) {
	var paragraph bidi.Paragraph
	if _, err := paragraph.SetString(string(rs), bidi.DefaultDirection(bidi.RightToLeft)); err != nil {
		return nil, err
	}
	order, err := paragraph.Order()
	if err != nil {
		return nil, err
	}
	runs := make([]bidiRun, 0, order.NumRuns())
	for i := order.NumRuns() - 1; i >= 0; i-- {
		run := order.Run(i)
		start, end := run.Pos()
		runs = append(runs, bidiRun{start: start, end: end + 1, rtl: run.Direction() == bidi.RightToLeft})
	}
	return runs, nil
}

// bidiOrder lists logical rune indices in visual left-to-right order.
func bidiOrder(rs []rune) ([]int, error) {
	runs, err := bidiRuns(rs)
	if err != nil {
		return nil, err
	}
	out := make([]int, 0, len(rs))
	for _, run := range runs {
		if run.rtl {
			for i := run.end - 1; i >= run.start; i-- {
				out = append(out, i)
			}
		} else {
			for i := run.start; i < run.end; i++ {
				out = append(out, i)
			}
		}
	}
	return out, nil
}

var shapingFeatures = []shaping.FontFeature{
	{Tag: ot.MustNewTag("liga"), Value: 1},
	{Tag: ot.MustNewTag("clig"), Value: 1},
	{Tag: ot.MustNewTag("calt"), Value: 1},
}

// shapeArabicRuns applies bidi ordering before shaping each directional run.
// A digit or Latin run must be shaped left-to-right even inside an Arabic
// paragraph. Invisible format controls are neutralized first, so an override
// character in program output can never reorder what is drawn. The caller
// must hold a.mu.
func (a *arabicRenderer) shapeArabicRuns(rs []rune, size float64) []shaping.Glyph {
	rs = neutralizeControls(rs)
	runs, err := bidiRuns(rs)
	if err != nil {
		return nil
	}
	var glyphs []shaping.Glyph
	for _, run := range runs {
		direction := di.DirectionLTR
		script := language.Latin
		for _, r := range rs[run.start:run.end] {
			if arabicRune(r) {
				script = language.Arabic
				break
			}
		}
		if run.rtl {
			direction = di.DirectionRTL
		}
		out := a.shaper.Shape(shaping.Input{Text: rs, RunStart: run.start, RunEnd: run.end, Direction: direction,
			Face: a.face, Size: fixed.Int26_6(size * a.sizeScale * 64), Script: script, Language: language.NewLanguage("fa"),
			FontFeatures: shapingFeatures})
		glyphs = append(glyphs, out.Glyphs...)
	}
	return glyphs
}

// shape returns an alpha mask for a logical Arabic run in visual order.
func (a *arabicRenderer) shape(text string, width, height, baseline int, size float64) *GlyphMask {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := arabicMaskKey{arabicWidthKey: arabicWidthKey{text: text, size: size}, width: width, height: height, baseline: baseline}
	if m := a.cache[key]; m != nil {
		return m
	}
	rs := []rune(text)
	glyphs := a.shapeArabicRuns(rs, size)
	originX, scaleX := fitArabicRun(glyphs, width)
	mask := image.NewAlpha(image.Rect(0, 0, width, height))
	v := vector.NewRasterizer(width, height)
	scale := float32(size*a.sizeScale) / float32(a.face.Upem())
	pen := float32(0)
	clusters := make([]int, width)
	clusterEnds := make([]int, width)
	for i := range clusters {
		clusters[i] = -1
		clusterEnds[i] = -1
	}
	// A glyph may cover several runes (lam-alef, a base plus its harakat).
	// Its logical span runs to the next distinct cluster, so selection,
	// cursor and mouse mapping treat the whole ligature as one unit instead
	// of losing every rune after the first.
	spanEnd := make(map[int]int, len(glyphs))
	{
		seen := make(map[int]bool, len(glyphs))
		var starts []int
		for _, g := range glyphs {
			if g.ClusterIndex >= 0 && !seen[g.ClusterIndex] {
				seen[g.ClusterIndex] = true
				starts = append(starts, g.ClusterIndex)
			}
		}
		sort.Ints(starts)
		for i, c := range starts {
			if i+1 < len(starts) {
				spanEnd[c] = starts[i+1]
			} else {
				spanEnd[c] = len(rs)
			}
		}
	}
	for _, g := range glyphs {
		start := max(0, int(math.Floor(float64(originX+pen*scaleX))))
		end := min(width, int(math.Ceil(float64(originX+(pen+float32(g.XAdvance)/64)*scaleX))))
		for x := start; x < end; x++ {
			clusters[x] = g.ClusterIndex
			clusterEnds[x] = spanEnd[g.ClusterIndex]
		}
		// A narrow glyph (the dot in "config.go") can lose every pixel
		// column to its neighbours when the run is squeezed into its
		// cells; keep its centre column so mouse and selection mapping
		// still reach it.
		if g.XAdvance > 0 && width > 0 {
			centre := int(originX + (pen+float32(g.XAdvance)/128)*scaleX)
			if centre >= 0 && centre < width {
				clusters[centre] = g.ClusterIndex
				clusterEnds[centre] = spanEnd[g.ClusterIndex]
			}
		}
		outline, ok := a.face.GlyphData(g.GlyphID).(gtfont.GlyphOutline)
		if ok {
			x := originX + (pen+float32(g.XOffset)/64)*scaleX
			y := float32(baseline) - float32(g.YOffset)/64
			for _, s := range outline.Segments {
				p := func(i int) (float32, float32) { return x + s.Args[i].X*scale*scaleX, y - s.Args[i].Y*scale }
				switch s.Op {
				case ot.SegmentOpMoveTo:
					x1, y1 := p(0)
					v.MoveTo(x1, y1)
				case ot.SegmentOpLineTo:
					x1, y1 := p(0)
					v.LineTo(x1, y1)
				case ot.SegmentOpQuadTo:
					x1, y1 := p(0)
					x2, y2 := p(1)
					v.QuadTo(x1, y1, x2, y2)
				case ot.SegmentOpCubeTo:
					x1, y1 := p(0)
					x2, y2 := p(1)
					x3, y3 := p(2)
					v.CubeTo(x1, y1, x2, y2, x3, y3)
				}
			}
		}
		pen += float32(g.XAdvance) / 64
	}
	v.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	// Glyph outlines can overhang their advances. Keep those pixels visible
	// and associate them with the nearest cluster instead of discarding them.
	for x, cluster := range clusters {
		if cluster >= 0 {
			continue
		}
		ink := false
		for y := 0; y < height; y++ {
			if mask.Pix[y*mask.Stride+x] != 0 {
				ink = true
				break
			}
		}
		if !ink {
			continue
		}
		for distance := 1; distance < width; distance++ {
			if x-distance >= 0 && clusters[x-distance] >= 0 {
				clusters[x] = clusters[x-distance]
				clusterEnds[x] = clusterEnds[x-distance]
				break
			}
			if x+distance < width && clusters[x+distance] >= 0 {
				clusters[x] = clusters[x+distance]
				clusterEnds[x] = clusterEnds[x+distance]
				break
			}
		}
	}
	m := &GlyphMask{Width: width, Height: height, Alpha: mask.Pix, Clusters: clusters, ClusterEnds: clusterEnds}
	if len(a.cache) >= 1024 {
		clear(a.cache)
	}
	a.cache[key] = m
	return m
}

// arabicVisualRun maps pixels from the last frame back to logical grid columns.
type arabicVisualRun struct {
	row, pixelX, start int
	// logicalWidth is the run's width in grid pixels; the drawn mask may be
	// wider when it borrowed empty cells. Mouse positions in the borrowed
	// area still map through the glyphs actually drawn there, but gap pixels
	// beyond the logical width keep the caller's fallback so a selection
	// drag can extend past the text.
	logicalWidth int
	clusters     []int // per pixel: logical column offset, -1 for gaps
	clusterEnds  []int // per pixel: exclusive logical column offset
}

// LogicalColumnAt maps a mouse position in a shaped Arabic run to its source
// cell. Gap pixels (spaces, padding) map to the nearest cluster within the
// run's logical width instead of the caller's left-to-right guess, which is
// wrong by construction inside right-to-left text.
func (c *Canvas) LogicalColumnAt(pixelX, row, fallback int) int {
	for _, run := range c.arabicRuns {
		if run.row != row {
			continue
		}
		x := pixelX - run.pixelX
		if x < 0 || x >= len(run.clusters) {
			continue
		}
		if run.clusters[x] >= 0 {
			return run.start + run.clusters[x]
		}
		if x >= run.logicalWidth {
			continue
		}
		for d := 1; d < len(run.clusters); d++ {
			if x-d >= 0 && run.clusters[x-d] >= 0 {
				return run.start + run.clusters[x-d]
			}
			if x+d < len(run.clusters) && x+d < run.logicalWidth && run.clusters[x+d] >= 0 {
				return run.start + run.clusters[x+d]
			}
		}
	}
	return fallback
}

// VisualPixelXForColumn is the inverse of LogicalColumnAt: the centre pixel
// of the glyph(s) drawn for a logical column in a shaped run, for placing a
// caret or checking where a cell landed. ok is false when the column is not
// part of a shaped run in that row.
func (c *Canvas) VisualPixelXForColumn(row, col int) (int, bool) {
	for _, run := range c.arabicRuns {
		if run.row != row {
			continue
		}
		off := col - run.start
		first, last := -1, -1
		for x, cl := range run.clusters {
			if cl < 0 {
				continue
			}
			end := cl + 1
			if x < len(run.clusterEnds) && run.clusterEnds[x] > end {
				end = run.clusterEnds[x]
			}
			if off >= cl && off < end {
				if first < 0 {
					first = x
				}
				last = x
			}
		}
		if first >= 0 {
			return run.pixelX + (first+last)/2, true
		}
	}
	return 0, false
}
