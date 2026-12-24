package render

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"sync"

	gtfont "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Color emoji, in pure Go with the dependencies already vendored.
//
// The vendored go-text/typesetting exposes CBDT/CBLC and sbix bitmap glyphs
// (GlyphBitmap, usually PNG) and SVG-table glyphs with an outline fallback,
// so a CBDT font such as Noto Color Emoji renders in full color: HarfBuzz
// shaping turns a ZWJ sequence, flag pair, skin-tone pair or keycap into the
// single glyph the font provides, and the PNG strike is scaled into the
// cell. What it does not expose is COLR/CPAL layered glyphs, so a COLR-only
// emoji font (Segoe UI Emoji, newer Twemoji builds) cannot be drawn in
// color here; such a font still contributes its monochrome outline if it has
// one, and otherwise the monochrome symbol fallback chain takes over. No
// CGO and no new dependency are involved either way.

var candidateEmojiFonts = []string{
	"/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf",
	"/usr/share/fonts/truetype/noto/NotoEmoji-Regular.ttf",
	"/usr/share/fonts/truetype/twemoji/TwemojiMozilla.ttf",
	"/usr/share/fonts/opentype/noto/NotoColorEmoji.ttf",
	"/usr/share/fonts/truetype/apple/AppleColorEmoji.ttf",
}

type emojiRenderer struct {
	mu     sync.Mutex
	face   *gtfont.Face
	shaper shaping.HarfbuzzShaper
	cache  map[emojiMaskKey]*GlyphMask
}

type emojiMaskKey struct {
	text          string
	width, height int
}

func loadEmojiRenderer() *emojiRenderer {
	for _, path := range candidateEmojiFonts {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		face, err := gtfont.ParseTTF(f)
		f.Close()
		if err != nil {
			continue
		}
		// Must actually cover a common emoji; a same-named stub or a
		// text font would otherwise shadow the monochrome fallbacks.
		if _, ok := face.NominalGlyph('\U0001f600'); !ok {
			continue
		}
		return &emojiRenderer{face: face, cache: make(map[emojiMaskKey]*GlyphMask)}
	}
	return nil
}

func (e *emojiRenderer) clearCache() {
	e.mu.Lock()
	clear(e.cache)
	e.mu.Unlock()
}

// shape renders text as one emoji glyph in a width x height cell, or returns
// nil when the font has no single glyph for the sequence (the caller then
// draws the components separately, monochrome if need be).
func (e *emojiRenderer) shape(text string, width, height int, size float64) *GlyphMask {
	if width <= 0 || height <= 0 {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	key := emojiMaskKey{text, width, height}
	if m, ok := e.cache[key]; ok {
		return m
	}
	m := e.shapeLocked(text, width, height, size)
	if len(e.cache) >= 1024 {
		clear(e.cache)
	}
	e.cache[key] = m // nil results are cached too: unsupported stays cheap
	return m
}

func (e *emojiRenderer) shapeLocked(text string, width, height int, size float64) *GlyphMask {
	rs := []rune(text)
	if len(rs) == 0 {
		return nil
	}
	out := e.shaper.Shape(shaping.Input{
		Text: rs, RunEnd: len(rs), Face: e.face,
		Size: fixed.Int26_6(size * 64), Script: language.LookupScript(rs[0]),
		FontFeatures: shapingFeatures,
	})
	if len(out.Glyphs) != 1 || out.Glyphs[0].GlyphID == 0 {
		return nil
	}
	switch data := e.face.GlyphData(out.Glyphs[0].GlyphID).(type) {
	case gtfont.GlyphBitmap:
		if data.Format != gtfont.PNG {
			return nil
		}
		img, err := png.Decode(bytes.NewReader(data.Data))
		if err != nil {
			return nil
		}
		return scaleImageToMask(img, width, height)
	case gtfont.GlyphSVG:
		// No SVG rasterizer is vendored; the outline the spec requires
		// alongside is the monochrome fallback.
		return outlineToMask(data.Outline, e.face.Upem(), width, height)
	case gtfont.GlyphOutline:
		return outlineToMask(data, e.face.Upem(), width, height)
	}
	return nil
}

// scaleImageToMask box-downscales (or nearest-upscales) img to fit the cell,
// preserving aspect ratio and centring it. Colors are stored straight
// (non-premultiplied) RGBA; Alpha mirrors the alpha channel.
func scaleImageToMask(img image.Image, width, height int) *GlyphMask {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return nil
	}
	scale := float64(width) / float64(sw)
	if s := float64(height) / float64(sh); s < scale {
		scale = s
	}
	dw := max(1, int(float64(sw)*scale+0.5))
	dh := max(1, int(float64(sh)*scale+0.5))
	ox, oy := (width-dw)/2, (height-dh)/2
	mask := &GlyphMask{
		Width: width, Height: height,
		Alpha: make([]byte, width*height),
		RGBA:  make([]byte, width*height*4),
	}
	for y := 0; y < dh; y++ {
		y0 := b.Min.Y + y*sh/dh
		y1 := max(y0+1, b.Min.Y+(y+1)*sh/dh)
		for x := 0; x < dw; x++ {
			x0 := b.Min.X + x*sw/dw
			x1 := max(x0+1, b.Min.X+(x+1)*sw/dw)
			var rSum, gSum, bSum, aSum, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					// RGBA() returns alpha-premultiplied 16-bit values;
					// averaging those and un-premultiplying once at the
					// end avoids dark fringes around transparent edges.
					r, g, bl, a := img.At(sx, sy).RGBA()
					rSum += uint64(r)
					gSum += uint64(g)
					bSum += uint64(bl)
					aSum += uint64(a)
					n++
				}
			}
			if n == 0 || aSum == 0 {
				continue
			}
			a := aSum / n
			un := func(sum uint64) byte {
				v := (sum / n) * 0xffff / a
				if v > 0xffff {
					v = 0xffff
				}
				return byte(v >> 8)
			}
			i := (oy+y)*width + ox + x
			mask.Alpha[i] = byte(a >> 8)
			mask.RGBA[i*4+0] = un(rSum)
			mask.RGBA[i*4+1] = un(gSum)
			mask.RGBA[i*4+2] = un(bSum)
			mask.RGBA[i*4+3] = byte(a >> 8)
		}
	}
	return mask
}

// outlineToMask rasterizes a monochrome outline glyph fitted into the cell.
func outlineToMask(outline gtfont.GlyphOutline, upem uint16, width, height int) *GlyphMask {
	if upem == 0 || len(outline.Segments) == 0 {
		return nil
	}
	var minX, minY, maxX, maxY float32
	first := true
	for _, s := range outline.Segments {
		for _, p := range s.Args {
			if first {
				minX, maxX, minY, maxY = p.X, p.X, p.Y, p.Y
				first = false
				continue
			}
			minX, maxX = min(minX, p.X), max(maxX, p.X)
			minY, maxY = min(minY, p.Y), max(maxY, p.Y)
		}
	}
	if maxX <= minX || maxY <= minY {
		return nil
	}
	scale := min(float32(width)/(maxX-minX), float32(height)/(maxY-minY))
	ox := (float32(width) - (maxX-minX)*scale) / 2
	oy := (float32(height) - (maxY-minY)*scale) / 2
	maskImg := image.NewAlpha(image.Rect(0, 0, width, height))
	v := vector.NewRasterizer(width, height)
	point := func(p ot.SegmentPoint) (float32, float32) {
		return ox + (p.X-minX)*scale, oy + (maxY-p.Y)*scale
	}
	for _, s := range outline.Segments {
		switch s.Op {
		case ot.SegmentOpMoveTo:
			x, y := point(s.Args[0])
			v.MoveTo(x, y)
		case ot.SegmentOpLineTo:
			x, y := point(s.Args[0])
			v.LineTo(x, y)
		case ot.SegmentOpQuadTo:
			x1, y1 := point(s.Args[0])
			x2, y2 := point(s.Args[1])
			v.QuadTo(x1, y1, x2, y2)
		case ot.SegmentOpCubeTo:
			x1, y1 := point(s.Args[0])
			x2, y2 := point(s.Args[1])
			x3, y3 := point(s.Args[2])
			v.CubeTo(x1, y1, x2, y2, x3, y3)
		}
	}
	v.Draw(maskImg, maskImg.Bounds(), image.Opaque, image.Point{})
	return &GlyphMask{Width: width, Height: height, Alpha: maskImg.Pix}
}
