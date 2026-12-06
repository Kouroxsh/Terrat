package render

import (
	"bytes"
	"image"
	"math"
	"os"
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
// marks must remain in the input passed to the shaper.
func arabicRune(r rune) bool {
	return unicode.Is(unicode.Arabic, r) || r == '\u200c' || r == '\u200d' || (r >= '\u064b' && r <= '\u065f') || r == '\u0670' || r == '\u060c' || r == '\u061b' || r == '\u061f'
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

// shapeArabicRuns applies bidi ordering before shaping each directional run.
// A digit run must be shaped left-to-right even inside an Arabic paragraph.
func (a *arabicRenderer) shapeArabicRuns(rs []rune, size float64) []shaping.Glyph {
	var paragraph bidi.Paragraph
	_, err := paragraph.SetString(string(rs), bidi.DefaultDirection(bidi.RightToLeft))
	if err != nil {
		return nil
	}
	order, err := paragraph.Order()
	if err != nil {
		return nil
	}
	var glyphs []shaping.Glyph
	for i := order.NumRuns() - 1; i >= 0; i-- {
		run := order.Run(i)
		start, end := run.Pos()
		direction := di.DirectionLTR
		if run.Direction() == bidi.RightToLeft {
			direction = di.DirectionRTL
		}
		out := a.shaper.Shape(shaping.Input{Text: rs, RunStart: start, RunEnd: end + 1, Direction: direction,
			Face: a.face, Size: fixed.Int26_6(size * a.sizeScale * 64), Script: language.Arabic, Language: language.NewLanguage("fa")})
		glyphs = append(glyphs, out.Glyphs...)
	}
	return glyphs
}

// shape returns an alpha mask for a logical Arabic run in visual order.
func (a *arabicRenderer) shape(text string, width, height, baseline int, size float64) *GlyphMask {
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
	for i := range clusters {
		clusters[i] = -1
	}
	for _, g := range glyphs {
		start := max(0, int(math.Floor(float64(originX+pen*scaleX))))
		end := min(width, int(math.Ceil(float64(originX+(pen+float32(g.XAdvance)/64)*scaleX))))
		for x := start; x < end; x++ {
			clusters[x] = g.ClusterIndex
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
				break
			}
			if x+distance < width && clusters[x+distance] >= 0 {
				clusters[x] = clusters[x+distance]
				break
			}
		}
	}
	m := &GlyphMask{Width: width, Height: height, Alpha: mask.Pix, Clusters: clusters}
	if len(a.cache) >= 1024 {
		clear(a.cache)
	}
	a.cache[key] = m
	return m
}

// arabicVisualRun maps pixels from the last frame back to logical grid columns.
type arabicVisualRun struct {
	row, pixelX, start int
	clusters           []int
}

// LogicalColumnAt maps a mouse position in a shaped Arabic run to its source cell.
func (c *Canvas) LogicalColumnAt(pixelX, row, fallback int) int {
	for _, run := range c.arabicRuns {
		x := pixelX - run.pixelX
		if run.row == row && x >= 0 && x < len(run.clusters) && run.clusters[x] >= 0 {
			return run.start + run.clusters[x]
		}
	}
	return fallback
}
