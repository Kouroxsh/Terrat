package welcome

import (
	"image"
	"image/draw"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// col is an sRGB colour with float channels in 0..255.
type col struct{ r, g, b float64 }

func hex(v uint32) col {
	return col{float64(v >> 16 & 0xff), float64(v >> 8 & 0xff), float64(v & 0xff)}
}

func (c col) mix(d col, t float64) col {
	return col{c.r + (d.r-c.r)*t, c.g + (d.g-c.g)*t, c.b + (d.b-c.b)*t}
}

// rect is a float rectangle in screen pixels.
type rect struct{ x, y, w, h float64 }

func lerpRect(a, b rect, t float64) rect {
	return rect{lerp(a.x, b.x, t), lerp(a.y, b.y, t), lerp(a.w, b.w, t), lerp(a.h, b.h, t)}
}

// surface is a BGRA pixel buffer with an optional clip rectangle.
type surface struct {
	pix    []byte
	stride int
	w, h   int
	clip   image.Rectangle
}

func (s *surface) resetClip() { s.clip = image.Rect(0, 0, s.w, s.h) }

// fill paints the clip rectangle with c.
func (s *surface) fill(c col) {
	r := s.clip
	if r.Empty() {
		return
	}
	b, g, rr := byte(c.b+0.5), byte(c.g+0.5), byte(c.r+0.5)
	first := r.Min.Y*s.stride + r.Min.X*4
	n := r.Dx() * 4
	row := s.pix[first : first+n]
	for i := 0; i < n; i += 4 {
		row[i], row[i+1], row[i+2], row[i+3] = b, g, rr, 0xff
	}
	for y := r.Min.Y + 1; y < r.Max.Y; y++ {
		off := y*s.stride + r.Min.X*4
		copy(s.pix[off:off+n], row)
	}
}

// blendFrom mixes src (same size and stride as s) over s with opacity a,
// inside the clip rectangle.
func (s *surface) blendFrom(src []byte, a float64) {
	if a <= 0 || len(src) < len(s.pix) {
		return
	}
	r := s.clip
	if a >= 1 {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			off := y*s.stride + r.Min.X*4
			copy(s.pix[off:off+r.Dx()*4], src[off:off+r.Dx()*4])
		}
		return
	}
	k := int(a*256 + 0.5)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := y*s.stride + r.Min.X*4
		end := off + r.Dx()*4
		for i := off; i < end; i += 4 {
			s.pix[i] = byte((int(s.pix[i])*(256-k) + int(src[i])*k) >> 8)
			s.pix[i+1] = byte((int(s.pix[i+1])*(256-k) + int(src[i+1])*k) >> 8)
			s.pix[i+2] = byte((int(s.pix[i+2])*(256-k) + int(src[i+2])*k) >> 8)
		}
	}
}

// painter rasterises vector shapes and text with anti-aliasing at
// sub-pixel positions, then composites them onto a surface.
type painter struct {
	ras    vector.Rasterizer
	mask   []byte
	ox, oy int
	bw, bh int

	font   *sfnt.Font
	buf    sfnt.Buffer
	upem   float64
	glyphs map[rune]glyphOutline
}

type glyphOutline struct {
	segs    []sfnt.Segment
	advance float64 // in font units
	ok      bool
}

func newPainter(ttf []byte) (*painter, error) {
	f, err := sfnt.Parse(ttf)
	if err != nil {
		return nil, err
	}
	p := &painter{font: f, glyphs: make(map[rune]glyphOutline)}
	p.upem = float64(f.UnitsPerEm())
	return p, nil
}

// begin prepares the rasteriser for a shape whose bounds are bx; it
// returns false when nothing of it is inside the clip.
func (p *painter) begin(s *surface, bx rect) bool {
	r := image.Rect(int(math.Floor(bx.x))-1, int(math.Floor(bx.y))-1,
		int(math.Ceil(bx.x+bx.w))+1, int(math.Ceil(bx.y+bx.h))+1).Intersect(s.clip)
	if r.Empty() {
		return false
	}
	p.ox, p.oy, p.bw, p.bh = r.Min.X, r.Min.Y, r.Dx(), r.Dy()
	p.ras.Reset(p.bw, p.bh)
	p.ras.DrawOp = draw.Src // Reset sets it back to Over; the mask is reused
	return true
}

func (p *painter) moveTo(x, y float64) {
	p.ras.MoveTo(float32(x-float64(p.ox)), float32(y-float64(p.oy)))
}
func (p *painter) lineTo(x, y float64) {
	p.ras.LineTo(float32(x-float64(p.ox)), float32(y-float64(p.oy)))
}
func (p *painter) cubeTo(ax, ay, bx, by, x, y float64) {
	fx, fy := float64(p.ox), float64(p.oy)
	p.ras.CubeTo(float32(ax-fx), float32(ay-fy), float32(bx-fx), float32(by-fy), float32(x-fx), float32(y-fy))
}
func (p *painter) quadTo(ax, ay, x, y float64) {
	fx, fy := float64(p.ox), float64(p.oy)
	p.ras.QuadTo(float32(ax-fx), float32(ay-fy), float32(x-fx), float32(y-fy))
}

// finish rasterises the accumulated path and blends c over s with opacity a.
func (p *painter) finish(s *surface, c col, a float64) {
	if a <= 0.001 {
		return
	}
	n := p.bw * p.bh
	if cap(p.mask) < n {
		p.mask = make([]byte, n)
	}
	p.mask = p.mask[:n]
	dst := &image.Alpha{Pix: p.mask, Stride: p.bw, Rect: image.Rect(0, 0, p.bw, p.bh)}
	p.ras.Draw(dst, dst.Rect, image.Opaque, image.Point{})

	k := int(math.Min(a, 1)*256 + 0.5)
	cb, cg, cr := int(c.b+0.5), int(c.g+0.5), int(c.r+0.5)
	for y := 0; y < p.bh; y++ {
		row := p.mask[y*p.bw : (y+1)*p.bw]
		off := (p.oy+y)*s.stride + p.ox*4
		for x, m := range row {
			if m == 0 {
				continue
			}
			al := int(m) * k >> 8
			i := off + x*4
			if al >= 255 {
				s.pix[i], s.pix[i+1], s.pix[i+2] = byte(cb), byte(cg), byte(cr)
				continue
			}
			inv := 255 - al
			s.pix[i] = byte((cb*al + int(s.pix[i])*inv) / 255)
			s.pix[i+1] = byte((cg*al + int(s.pix[i+1])*inv) / 255)
			s.pix[i+2] = byte((cr*al + int(s.pix[i+2])*inv) / 255)
		}
	}
}

// rrect fills a rounded rectangle.
func (p *painter) rrect(s *surface, r rect, radius float64, c col, a float64) {
	if r.w <= 0 || r.h <= 0 || a <= 0.001 {
		return
	}
	if !p.begin(s, r) {
		return
	}
	p.rrectPath(r, radius)
	p.finish(s, c, a)
}

func (p *painter) rrectPath(r rect, radius float64) {
	rad := math.Max(0, math.Min(radius, math.Min(r.w, r.h)/2))
	x, y, w, h := r.x, r.y, r.w, r.h
	if rad < 0.01 {
		p.moveTo(x, y)
		p.lineTo(x+w, y)
		p.lineTo(x+w, y+h)
		p.lineTo(x, y+h)
		p.ras.ClosePath()
		return
	}
	k := 0.5522847498 * rad
	p.moveTo(x+rad, y)
	p.lineTo(x+w-rad, y)
	p.cubeTo(x+w-rad+k, y, x+w, y+rad-k, x+w, y+rad)
	p.lineTo(x+w, y+h-rad)
	p.cubeTo(x+w, y+h-rad+k, x+w-rad+k, y+h, x+w-rad, y+h)
	p.lineTo(x+rad, y+h)
	p.cubeTo(x+rad-k, y+h, x, y+h-rad+k, x, y+h-rad)
	p.lineTo(x, y+rad)
	p.cubeTo(x, y+rad-k, x+rad-k, y, x+rad, y)
	p.ras.ClosePath()
}

// stroke draws a 1-device-pixel-ish outline of a rounded rectangle by
// filling the ring between two rounded rectangles.
func (p *painter) ring(s *surface, r rect, radius, width float64, c col, a float64) {
	if !p.begin(s, r) {
		return
	}
	p.rrectPath(r, radius)
	in := rect{r.x + width, r.y + width, r.w - 2*width, r.h - 2*width}
	// inner path wound the other way so the non-zero rule leaves a hole
	rad := math.Max(0, math.Min(radius-width, math.Min(in.w, in.h)/2))
	k := 0.5522847498 * rad
	x, y, w, h := in.x, in.y, in.w, in.h
	p.moveTo(x+rad, y)
	p.cubeTo(x+rad-k, y, x, y+rad-k, x, y+rad)
	p.lineTo(x, y+h-rad)
	p.cubeTo(x, y+h-rad+k, x+rad-k, y+h, x+rad, y+h)
	p.lineTo(x+w-rad, y+h)
	p.cubeTo(x+w-rad+k, y+h, x+w, y+h-rad+k, x+w, y+h-rad)
	p.lineTo(x+w, y+rad)
	p.cubeTo(x+w, y+rad-k, x+w-rad+k, y, x+w-rad, y)
	p.ras.ClosePath()
	p.finish(s, c, a)
}

func (p *painter) outline(r rune) glyphOutline {
	if g, ok := p.glyphs[r]; ok {
		return g
	}
	var g glyphOutline
	idx, err := p.font.GlyphIndex(&p.buf, r)
	if err == nil && idx != 0 {
		ppem := fixed.Int26_6(p.upem * 64)
		segs, err := p.font.LoadGlyph(&p.buf, idx, ppem, nil)
		if err == nil {
			g.segs = append([]sfnt.Segment(nil), segs...)
			adv, err := p.font.GlyphAdvance(&p.buf, idx, ppem, font.HintingNone)
			if err == nil {
				g.advance = float64(adv) / 64
			}
			g.ok = true
		}
	}
	p.glyphs[r] = g
	return g
}

// has reports whether the font has a glyph for r.

// advance is the advance width of r at the given pixel size.
func (p *painter) advance(r rune, size float64) float64 {
	return p.outline(r).advance * size / p.upem
}

func (p *painter) textWidth(s string, size float64) float64 {
	w := 0.0
	for _, r := range s {
		w += p.advance(r, size)
	}
	return w
}

// addGlyph adds the outline of r with its origin at (x, baseline).
func (p *painter) addGlyph(r rune, x, baseline, size float64) float64 {
	g := p.outline(r)
	if !g.ok {
		return 0
	}
	k := size / p.upem / 64
	open := false
	for _, sg := range g.segs {
		a := sg.Args
		switch sg.Op {
		case sfnt.SegmentOpMoveTo:
			// the rasteriser does not close a contour on its own
			if open {
				p.ras.ClosePath()
			}
			open = true
			p.moveTo(x+float64(a[0].X)*k, baseline+float64(a[0].Y)*k)
		case sfnt.SegmentOpLineTo:
			p.lineTo(x+float64(a[0].X)*k, baseline+float64(a[0].Y)*k)
		case sfnt.SegmentOpQuadTo:
			p.quadTo(x+float64(a[0].X)*k, baseline+float64(a[0].Y)*k, x+float64(a[1].X)*k, baseline+float64(a[1].Y)*k)
		case sfnt.SegmentOpCubeTo:
			p.cubeTo(x+float64(a[0].X)*k, baseline+float64(a[0].Y)*k, x+float64(a[1].X)*k, baseline+float64(a[1].Y)*k, x+float64(a[2].X)*k, baseline+float64(a[2].Y)*k)
		}
	}
	if open {
		p.ras.ClosePath()
	}
	return g.advance * size / p.upem
}

// text draws s with its first glyph's origin at (x, baseline).
func (p *painter) text(s *surface, str string, x, baseline, size float64, c col, a float64) float64 {
	w := p.textWidth(str, size)
	if a <= 0.001 || str == "" {
		return w
	}
	if !p.begin(s, rect{x - size*0.2, baseline - size*1.05, w + size*0.4, size * 1.4}) {
		return w
	}
	cx := x
	for _, r := range str {
		cx += p.addGlyph(r, cx, baseline, size)
	}
	p.finish(s, c, a)
	return w
}
