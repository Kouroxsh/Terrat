package welcome

import "math"

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func clamp01(t float64) float64 {
	if t < 0 {
		return 0
	}
	if t > 1 {
		return 1
	}
	return t
}

// progress maps t in [t0, t1] to 0..1.
func progress(t, t0, t1 float64) float64 {
	if t1 <= t0 {
		if t >= t1 {
			return 1
		}
		return 0
	}
	return clamp01((t - t0) / (t1 - t0))
}

// bezier evaluates a CSS-style cubic-bezier(x1, y1, x2, y2) timing curve.
func bezier(x1, y1, x2, y2, t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	cx := 3 * x1
	bx := 3*(x2-x1) - cx
	ax := 1 - cx - bx
	cy := 3 * y1
	by := 3*(y2-y1) - cy
	ay := 1 - cy - by
	u := t
	for i := 0; i < 8; i++ {
		x := ((ax*u+bx)*u+cx)*u - t
		d := (3*ax*u+2*bx)*u + cx
		if math.Abs(x) < 1e-6 {
			break
		}
		if math.Abs(d) < 1e-6 {
			break
		}
		u -= x / d
	}
	if u < 0 || u > 1 || math.IsNaN(u) {
		lo, hi := 0.0, 1.0
		u = t
		for i := 0; i < 30; i++ {
			x := ((ax*u+bx)*u + cx) * u
			if x < t {
				lo = u
			} else {
				hi = u
			}
			u = (lo + hi) / 2
		}
	}
	return ((ay*u+by)*u + cy) * u
}

func easeInOut(t float64) float64 { return bezier(0.65, 0, 0.35, 1, t) }
func easeOut(t float64) float64   { return bezier(0.22, 1, 0.36, 1, t) }
func smooth(t float64) float64    { t = clamp01(t); return t * t * (3 - 2*t) }

// Keyframe tracks mirror the After Effects style keys of the logo motion
// (assets/logo-motion/build_motion.py): each mode is a temporal ease with
// zero speed and the influence below.
type key struct {
	t, v float64
	m    byte // 'h' hold, 'e' ease, 'o' out, 'i' in, 'l' linear, 's' snap
}

type track []key

func influence(m byte) (in, out float64) {
	switch m {
	case 'e':
		return 0.75, 0.75
	case 'o':
		return 0.20, 0.85
	case 'i':
		return 0.85, 0.20
	case 's':
		return 0.40, 0.95
	}
	return 0.001, 0.001
}

func (tr track) at(t float64) float64 {
	if len(tr) == 0 {
		return 0
	}
	if t <= tr[0].t {
		return tr[0].v
	}
	for i := 0; i+1 < len(tr); i++ {
		a, b := tr[i], tr[i+1]
		if t >= b.t {
			continue
		}
		if a.m == 'h' {
			return a.v
		}
		_, oa := influence(a.m)
		ib, _ := influence(b.m)
		return lerp(a.v, b.v, bezier(oa, 0, 1-ib, 1, progress(t, a.t, b.t)))
	}
	return tr[len(tr)-1].v
}

// ---- the logo motion, in its own 1080 wide design space ----

const (
	dW      = 1080.0
	dCX     = dW / 2
	dCY     = 966.0 // the typing line; the finished lockup is centred on it too
	fsType  = 120.0
	adv     = 72.0
	base    = 1002.0
	curH    = 128.0
	curCY   = base - 36
	rnd     = 10.0
	kMark   = adv / 112.0
	barW    = 472 * kMark
	barH    = 112 * kMark
	stemW   = 112 * kMark
	stemH   = 284 * kMark
	markTop = 690.0
	barCY   = markTop + barH/2
	stemTop = markTop + (448-292)*kMark
	stemCY  = stemTop + stemH/2
	stemBot = stemTop + stemH
	wmS     = 0.8
	wmBase  = 1140.0
	tagFS   = 44.0
	tagAdv  = 26.4
	tagBase = 1238.0
	tagline = "type wrong. run right."

	tL1Enter  = 1.62
	tL1Hint   = 0.92
	tL1Clear  = 1.48
	tL2Hint   = 2.62
	tL2Clear  = 3.12
	tTrans    = 3.30
	tTransEnd = 3.62
	tBarPop0  = 3.62
	tBarPop1  = 3.74
	tBarGrow0 = 3.74
	tBarGrow1 = 3.96
	tTagStart = 4.02
	tTagStep  = 0.028

	// introEnd is when the finished lockup has settled and is held.
	introEnd = tTagStart + 22*tTagStep + 0.1
)

var (
	l1T    = [3]float64{0.53, 0.63, 0.71}
	l1Swap = [2]float64{1.02, 1.32}
	l2T    = [6]float64{1.98, 2.06, 2.13, 2.23, 2.29, 2.37}
	l2Swap = [2]float64{2.72, 3.02}

	trGX, trGY, trGS track
	trStemX, trStemY track
	trStemSY         track
	trBarY, trBarSX  track
	trCam            track
)

func gx(n int) float64 { return dW/2 - float64(n+1)*adv/2 }

func init() {
	trGX = track{{0, gx(0), 'h'}}
	for i, t := range l1T {
		trGX = append(trGX, key{t, gx(i), 'o'}, key{t + 0.12, gx(i + 1), 'e'})
	}
	trGX = append(trGX, key{tL1Enter, gx(3), 'o'}, key{tL1Enter + 0.22, gx(0), 'e'})
	for i, t := range l2T {
		trGX = append(trGX, key{t, gx(i), 'o'}, key{t + 0.12, gx(i + 1), 'e'})
	}
	wmX := dW/2 - wmS*6*adv/2
	wmY := wmBase - wmS*base
	trGX = append(trGX, key{tTrans, gx(6), 's'}, key{tTransEnd, wmX, 's'})
	trGY = track{{0, 0, 'h'}, {tTrans, 0, 's'}, {tTransEnd, wmY, 's'}}
	trGS = track{{0, 1, 'h'}, {tTrans, 1, 's'}, {tTransEnd, wmS, 's'}}

	curAbsX := gx(6) + adv*6 + adv/2
	trStemX = track{{tTrans, curAbsX, 's'}, {tTransEnd, dW / 2, 's'}}
	trStemY = track{{tTrans, curCY, 's'}, {tTransEnd, stemCY, 's'}}
	trStemSY = track{{tTrans, curH / stemH, 's'}, {tTrans + 0.16, 1.12, 'o'}, {tTransEnd, 1, 's'}}

	trBarY = track{{tBarPop0, stemTop + barH/2, 'o'}, {tBarPop1, barCY, 's'}}
	sx0 := stemW / barW
	trBarSX = track{{tBarGrow0, sx0, 'o'}, {tBarGrow0 + 0.15, 1.06, 'o'}, {tBarGrow1 + 0.06, 1, 'e'}}

	trCam = track{{0, 1.25, 'h'}, {3.9, 1.25, 'o'}, {6.85, 1.30, 'l'}}
}

// view maps design space to the screen: the design point (dCX, dCY) lands
// on (cx, cy) and one design pixel is k screen pixels (camera included).
type view struct{ cx, cy, k float64 }

func (v view) x(x float64) float64 { return v.cx + (x-dCX)*v.k }
func (v view) y(y float64) float64 { return v.cy + (y-dCY)*v.k }
func (v view) r(x, y, w, h float64) rect {
	return rect{v.x(x), v.y(y), w * v.k, h * v.k}
}

// introFit is the design-to-screen scale before the camera zoom.
func introFit(w, h int) float64 {
	fit := math.Min(float64(w)*0.82/(tagline_w()*1.30), float64(h-34)*0.80/(580*1.30))
	return math.Min(fit, 1.0)
}

func tagline_w() float64 { return float64(len(tagline)) * tagAdv }

// lockup is where the pieces of the finished logo sit on screen.
type lockup struct {
	bar, stem rect
	radius    float64
	wmX, wmB  float64 // wordmark origin and baseline
	wmSize    float64
}

// introPalette holds the brand colours.
var (
	cInk   = hex(0x111318)
	cPaper = hex(0xf2f3f5)
	cDim   = hex(0x9a9ea8)
	cLime  = hex(0xe8ff47)
)

// drawIntro draws the logo motion at time t. It returns where the lockup
// ended up so the next scene can pick it up from there. alpha fades all of
// it; tagAlpha fades only the tagline.
func (w *Welcome) drawIntro(s *surface, t float64, v view, alpha, tagAlpha float64, skipLockup bool) lockup {
	p := w.p
	k := v.k
	gX, gY, gS := trGX.at(t), trGY.at(t), trGS.at(t)
	// group local -> design
	lx := func(x float64) float64 { return gX + gS*x }
	ly := func(y float64) float64 { return gY + gS*y }

	hintCol := func(hint, clear float64) col {
		on := smooth(progress(t, hint, hint+0.06)) * (1 - smooth(progress(t, clear, clear+0.08)))
		return cPaper.mix(cLime, on)
	}

	// draws a typed glyph centred in its cell at local (cx, cy)
	glyph := func(ch rune, cx, cy, tIn float64, c col, a float64) {
		if t < tIn || a <= 0 {
			return
		}
		sc := track{{tIn, 1.28, 'o'}, {tIn + 0.1, 1, 'e'}}.at(t)
		size := fsType * gS * sc * k
		ox := v.x(lx(cx)) - adv/2*gS*sc*k
		by := v.y(ly(cy)) + 42*gS*sc*k
		p.text(s, string(ch), ox, by, size, c, a*alpha)
	}
	swapPos := func(from, to int, t0, t1, arc float64) (float64, float64, bool) {
		if t < t0 {
			return adv*float64(from) + adv/2, base - 42, false
		}
		e := bezier(0.6, 0, 0.3, 1, progress(t, t0, t1))
		x := lerp(adv*float64(from)+adv/2, adv*float64(to)+adv/2, e)
		return x, base - 42 + arc*math.Sin(math.Pi*e), true
	}

	// ---- line 1: "gti" -> "git", then Enter sends it up and away
	if t < tL1Enter+0.3 {
		up := track{{tL1Enter, 0, 'i'}, {tL1Enter + 0.26, -170, 'e'}}.at(t)
		fade := track{{tL1Enter + 0.02, 1, 'i'}, {tL1Enter + 0.24, 0, 'e'}}.at(t)
		glyph('g', adv/2, base-42+up, l1T[0], cPaper, fade)
		hc := hintCol(tL1Hint, tL1Clear)
		x, y, _ := swapPos(1, 2, l1Swap[0], l1Swap[1], -64)
		glyph('t', x, y+up, l1T[1], hc, fade)
		x, y, _ = swapPos(2, 1, l1Swap[0], l1Swap[1], 64)
		glyph('i', x, y+up, l1T[2], hc, fade)
	}

	// ---- line 2: "terart" -> "terrat", which becomes the wordmark
	if !skipLockup {
		for i, ch := range "terart" {
			x, y := adv*float64(i)+adv/2, base-42
			c := cPaper
			switch i {
			case 3:
				x, y, _ = swapPos(3, 4, l2Swap[0], l2Swap[1], -64)
				c = hintCol(tL2Hint, tL2Clear)
			case 4:
				x, y, _ = swapPos(4, 3, l2Swap[0], l2Swap[1], 64)
				c = hintCol(tL2Hint, tL2Clear)
			}
			glyph(ch, x, y, l2T[i], c, 1)
		}
	}

	// ---- the typing cursor
	if t < tTrans {
		n := 0
		for i, tt := range l1T {
			if t >= tt {
				n = i + 1
			}
		}
		if t >= tL1Enter {
			n = 0
			for i, tt := range l2T {
				if t >= tt {
					n = i + 1
				}
			}
		}
		on := !(t >= 0.3 && t < 0.45)
		if on {
			cx := lx(adv*float64(n) + adv/2)
			cy := ly(curCY)
			cw, ch := adv*gS, curH*gS
			p.rrect(s, v.r(cx-cw/2, cy-ch/2, cw, ch), rnd*gS*k, cPaper, alpha)
		}
	}

	// ---- the T: the cursor stretches into the stem, the bar pops out of it
	var lk lockup
	lk.radius = rnd * k
	if t >= tBarPop0 {
		by := trBarY.at(t)
		bw := barW * trBarSX.at(t)
		lk.bar = v.r(dW/2-bw/2, by-barH/2, bw, barH)
		if !skipLockup {
			p.rrect(s, lk.bar, lk.radius, cPaper, alpha)
		}
	}
	if t >= tTrans {
		sx, sy := trStemX.at(t), trStemY.at(t)
		sh := stemH * trStemSY.at(t)
		lk.stem = v.r(sx-stemW/2, sy-sh/2, stemW, sh)
		if !skipLockup {
			p.rrect(s, lk.stem, lk.radius, cPaper, alpha)
		}
	}
	lk.wmX = v.x(lx(0))
	lk.wmB = v.y(ly(base))
	lk.wmSize = fsType * gS * k

	// ---- tagline, typed fast, with its own small cursor
	if t >= tTagStart && tagAlpha > 0 {
		x0 := dW/2 - tagline_w()/2
		limeFrom := len("type wrong. ")
		typed := 0
		for i := range tagline {
			if t >= tTagStart+float64(i)*tTagStep {
				typed = i + 1
			}
		}
		if typed > 0 {
			p.text(s, tagline[:min(typed, limeFrom)], v.x(x0), v.y(tagBase), tagFS*k, cDim, alpha*tagAlpha)
			if typed > limeFrom {
				p.text(s, tagline[limeFrom:typed], v.x(x0+float64(limeFrom)*tagAdv), v.y(tagBase), tagFS*k, cLime, alpha*tagAlpha)
			}
		}
		done := tTagStart + float64(len(tagline))*tTagStep
		blinkOn := t < done+0.45 || int((t-done-0.45)/0.45)%2 == 1
		if blinkOn {
			cx := x0 + float64(typed)*tagAdv
			p.rrect(s, v.r(cx, tagBase-14-25, tagAdv, 50), 3*k, cPaper, alpha*tagAlpha)
		}
	}
	return lk
}
