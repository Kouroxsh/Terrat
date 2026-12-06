// Package welcome draws Terrat's first-run experience: the logo motion,
// played live in the window rather than from a video, a few setup
// questions typed as terminal lines, and the hand-off to the terminal.
package welcome

import (
	"fmt"
	"math"
	"time"

	"github.com/Kouroxsh/Terrat/assets"
	"github.com/Kouroxsh/Terrat/internal/render"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

// Options are the settings the welcome starts from.
type Options struct {
	Theme      string
	FontSize   float64
	Opacity    float64
	SystemDark bool
}

// Result is what the user picked.
type Result struct {
	Theme    string
	FontSize float64
	Opacity  float64
}

type phase int

const (
	phIntro phase = iota
	phSetup
	phLaunch
	phDone
)

const (
	leadIn     = 0.25 // a beat of the lone cursor before typing starts
	introHold  = 5.05 // intro time at which setup takes over on its own
	morphDur   = 0.9
	launchDur  = 0.5
	headerH    = render.HeaderHeight
	stepsCount = 3
)

var themeOptions = []string{"auto", "tokyo-night", "catppuccin-mocha", "tokyo-day", "solarized-light", "minecraft"}

// palette is the set of colours the setup screens are drawn with; it is
// eased from one theme to the next.
type palette struct {
	bg, fg, dim, faint, accent, accentInk col
	headerBG, border, muted, closeDot     col
	ansi                                  [8]col
	cursor                                col
}

func (a palette) mix(b palette, t float64) palette {
	r := palette{
		bg: a.bg.mix(b.bg, t), fg: a.fg.mix(b.fg, t), dim: a.dim.mix(b.dim, t), faint: a.faint.mix(b.faint, t),
		accent: a.accent.mix(b.accent, t), accentInk: a.accentInk.mix(b.accentInk, t),
		headerBG: a.headerBG.mix(b.headerBG, t), border: a.border.mix(b.border, t),
		muted: a.muted.mix(b.muted, t), closeDot: a.closeDot.mix(b.closeDot, t), cursor: a.cursor.mix(b.cursor, t),
	}
	for i := range r.ansi {
		r.ansi[i] = a.ansi[i].mix(b.ansi[i], t)
	}
	return r
}

func (a palette) distance(b palette) float64 {
	d := func(x, y col) float64 { return math.Abs(x.r-y.r) + math.Abs(x.g-y.g) + math.Abs(x.b-y.b) }
	return d(a.bg, b.bg) + d(a.fg, b.fg) + d(a.accent, b.accent) + d(a.ansi[1], b.ansi[1]) + d(a.ansi[4], b.ansi[4])
}

func brandPalette() palette {
	p := palette{bg: cInk, fg: cPaper, dim: cDim, faint: cInk.mix(cPaper, 0.22), accent: cLime, accentInk: cInk,
		headerBG: cInk, border: cInk.mix(cPaper, 0.18), muted: cDim, closeDot: cDim, cursor: cPaper}
	for i := range p.ansi {
		p.ansi[i] = cPaper
	}
	return p
}

func themePalette(th *terminal.Theme) palette {
	bg, fg := hex(uint32(th.BG)), hex(uint32(th.FG))
	p := palette{
		bg: bg, fg: fg,
		dim:      bg.mix(fg, 0.62),
		faint:    bg.mix(fg, 0.16),
		headerBG: hex(uint32(th.HeaderBG)),
		border:   hex(uint32(th.HeaderLine)),
		muted:    hex(uint32(th.MutedText)),
		closeDot: hex(uint32(th.CloseDot)),
		cursor:   hex(uint32(th.Cursor)),
	}
	if th.IsDark {
		p.accent, p.accentInk = cLime, cInk
	} else {
		p.accent, p.accentInk = hex(uint32(th.Cursor)), bg
	}
	for i := range p.ansi {
		p.ansi[i] = hex(uint32(th.ANSI[i]))
	}
	return p
}

// Welcome is the first-run experience. It is driven from the app's event
// loop: Draw renders a frame, the input methods feed it events.
type Welcome struct {
	p   *painter
	opt Options

	started   bool
	visible   bool
	firstDraw time.Time
	start     time.Time
	t         float64 // seconds since start
	lastT     float64

	phase phase

	// intro -> setup
	setupAt   float64
	frozen    float64 // intro time the setup picked up from
	fromLogo  bool    // the lockup was finished, so it morphs into the header
	skipped   bool
	introSnap lockup

	// setup
	step    int
	stepAt  float64
	sel     [stepsCount]int
	marker  float64
	hover   int
	hoverOn int // 0 none, 1 option
	fonts   []float64
	opas    []float64
	pal     palette
	palInit bool

	// hit boxes from the last frame
	rows []rect

	// launch
	launchAt    float64
	resultTaken bool

	preview map[float64]*render.FontEngine
}

// New prepares a welcome. It fails only when the bundled font is broken.
func New(opt Options) (*Welcome, error) {
	p, err := newPainter(assets.MonoFontTTF)
	if err != nil {
		return nil, fmt.Errorf("welcome font: %w", err)
	}
	w := &Welcome{p: p, opt: opt, hover: -1, preview: make(map[float64]*render.FontEngine)}

	w.fonts = []float64{11, 12, 13, 14, 16, 18}
	w.fonts = insertSorted(w.fonts, opt.FontSize, false)
	w.opas = []float64{1.0, 0.95, 0.90, 0.85, 0.80}
	w.opas = insertSorted(w.opas, opt.Opacity, true)

	for i, o := range themeOptions {
		if o == opt.Theme {
			w.sel[0] = i
		}
	}
	for i, f := range w.fonts {
		if math.Abs(f-opt.FontSize) < 0.01 {
			w.sel[1] = i
		}
	}
	for i, o := range w.opas {
		if math.Abs(o-opt.Opacity) < 0.01 {
			w.sel[2] = i
		}
	}
	w.marker = float64(w.sel[0])
	return w, nil
}

func insertSorted(list []float64, v float64, desc bool) []float64 {
	for _, x := range list {
		if math.Abs(x-v) < 0.01 {
			return list
		}
	}
	out := make([]float64, 0, len(list)+1)
	done := false
	for _, x := range list {
		if !done && ((!desc && v < x) || (desc && v > x)) {
			out = append(out, v)
			done = true
		}
		out = append(out, x)
	}
	if !done {
		out = append(out, v)
	}
	return out
}

// Close frees the preview fonts.
func (w *Welcome) Close() {
	for _, fe := range w.preview {
		fe.Close()
	}
	w.preview = nil
}

func (w *Welcome) theme() *terminal.Theme {
	return terminal.ResolveTheme(themeOptions[w.sel[0]], w.opt.SystemDark)
}

func (w *Welcome) result() Result {
	return Result{Theme: themeOptions[w.sel[0]], FontSize: w.fonts[w.sel[1]], Opacity: w.opas[w.sel[2]]}
}

// Shown tells the welcome its window is on screen.
func (w *Welcome) Shown() { w.visible = true }

// Done reports whether the terminal has fully taken over.
func (w *Welcome) Done() bool { return w.phase == phDone }

// WantsTerminal reports whether the next frame needs a picture of the
// terminal (pass it to Draw as snap).
func (w *Welcome) WantsTerminal() bool { return w.phase == phLaunch || w.phase == phDone }

// TakeResult returns the user's picks once, as soon as they are final, so
// the app can apply them before the terminal is revealed.
func (w *Welcome) TakeResult() (Result, bool) {
	if w.phase < phLaunch || w.resultTaken {
		return Result{}, false
	}
	w.resultTaken = true
	return w.result(), true
}

// Opacity is the window opacity the welcome wants right now.
func (w *Welcome) Opacity() float64 {
	if w.phase == phSetup && w.step < 2 || w.phase == phIntro {
		return 1
	}
	return w.opas[w.sel[2]]
}

// Hovering reports whether the pointer is over something clickable.
func (w *Welcome) Hovering() bool { return w.phase == phSetup && w.hoverOn != 0 }

// Animating reports whether frames should keep coming without input.
func (w *Welcome) Animating() bool {
	switch w.phase {
	case phIntro, phLaunch:
		return true
	case phDone:
		return false
	}
	ts := w.t - w.setupAt
	if ts < morphDur+1.6 || w.t-w.stepAt < 1.4 {
		return true
	}
	if math.Abs(w.marker-float64(w.sel[w.step])) > 0.002 {
		return true
	}
	return w.pal.distance(themePalette(w.theme())) > 0.6
}

// ---- input

// Key handles a key press by its X keysym.
func (w *Welcome) Key(keysym uint32, shift bool) {
	if keysym >= 0xffe1 && keysym <= 0xffee { // modifiers alone
		return
	}
	switch w.phase {
	case phIntro:
		w.skip()
		return
	case phSetup:
	default:
		return
	}
	n := w.optionCount(w.step)
	switch keysym {
	case 0xff52, 'k', 'K': // up
		w.choose(w.sel[w.step] - 1)
	case 0xff54, 'j', 'J': // down
		w.choose(w.sel[w.step] + 1)
	case 0xff50: // home
		w.choose(0)
	case 0xff57: // end
		w.choose(n - 1)
	case 0xff53, 'l', 'L': // right
		w.choose(w.sel[w.step] + 1)
	case 0xff51, 'h', 'H': // left
		w.choose(w.sel[w.step] - 1)
	case 0xff0d, 0xff8d, ' ': // enter, space
		w.next()
	case 0xff09: // tab
		if shift {
			w.back()
		} else {
			w.next()
		}
	case 0xfe20: // shift+tab
		w.back()
	case 0xff08: // backspace
		w.back()
	case 0xff1b, 'q', 'Q': // esc
		w.launch()
	default:
		if keysym >= '1' && keysym <= '9' && int(keysym-'1') < n {
			w.choose(int(keysym - '1'))
		}
	}
}

// Scroll moves the selection by one row.
func (w *Welcome) Scroll(dir int) {
	if w.phase == phSetup {
		w.choose(w.sel[w.step] + dir)
	}
}

// Pointer tracks the mouse for hover feedback.
func (w *Welcome) Pointer(x, y int) {
	px, py := float64(x), float64(y)
	in := func(r rect) bool { return px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h }
	w.hover, w.hoverOn = -1, 0
	if w.phase != phSetup {
		return
	}
	for i, r := range w.rows {
		if in(r) {
			w.hover, w.hoverOn = i, 1
			return
		}
	}
}

// Click handles a left click inside the window body.
func (w *Welcome) Click(x, y int) {
	switch w.phase {
	case phIntro:
		w.skip()
		return
	case phSetup:
	default:
		return
	}
	w.Pointer(x, y)
	if w.hoverOn == 1 {
		if w.hover == w.sel[w.step] {
			w.next()
		} else {
			w.choose(w.hover)
		}
	}
}

func (w *Welcome) optionCount(step int) int {
	switch step {
	case 0:
		return len(themeOptions)
	case 1:
		return len(w.fonts)
	}
	return len(w.opas)
}

func (w *Welcome) choose(i int) {
	n := w.optionCount(w.step)
	w.sel[w.step] = max(0, min(n-1, i))
}

func (w *Welcome) next() {
	if w.step == stepsCount-1 {
		w.launch()
		return
	}
	w.step++
	w.stepAt = w.t
	w.marker = float64(w.sel[w.step])
}

func (w *Welcome) back() {
	if w.step == 0 {
		return
	}
	w.step--
	w.stepAt = w.t
	w.marker = float64(w.sel[w.step])
}

func (w *Welcome) skip() {
	if w.phase != phIntro || !w.started {
		return
	}
	w.skipped = true
	w.beginSetup()
}

func (w *Welcome) beginSetup() {
	w.frozen = w.t - leadIn
	w.fromLogo = w.frozen >= tBarGrow1+0.06
	w.phase = phSetup
	w.setupAt = w.t
	w.stepAt = w.t
}

func (w *Welcome) launch() {
	if w.phase != phSetup {
		return
	}
	w.phase = phLaunch
	w.launchAt = w.t
}

// ---- drawing

func (w *Welcome) fontFor(size float64) *render.FontEngine {
	if fe, ok := w.preview[size]; ok {
		return fe
	}
	fe, err := render.NewFontEngine(size)
	if err != nil {
		return nil
	}
	w.preview[size] = fe
	return fe
}

// Draw renders one frame into pix (BGRA, width*4 stride). snap is a
// picture of the terminal in the same format, used while handing over.
func (w *Welcome) Draw(pix []byte, width, height int, snap []byte, now time.Time) {
	// the clock starts once the window is on screen, so the first beat of
	// the motion is not lost while the window maps
	if !w.started {
		if w.firstDraw.IsZero() {
			w.firstDraw = now
		}
		if w.visible || now.Sub(w.firstDraw) > 700*time.Millisecond {
			w.started, w.start = true, now
		}
	}
	w.lastT = w.t
	if w.started {
		w.t = now.Sub(w.start).Seconds()
	}
	dt := math.Max(0, math.Min(0.1, w.t-w.lastT))

	s := &surface{pix: pix, stride: width * 4, w: width, h: height}
	s.resetClip()

	if w.phase == phIntro && w.t-leadIn >= introHold {
		w.beginSetup()
	}

	target := themePalette(w.theme())
	if !w.palInit {
		w.pal, w.palInit = target, true
	} else {
		w.pal = w.pal.mix(target, 1-math.Exp(-dt*11))
	}
	w.marker += (float64(w.sel[w.step]) - w.marker) * (1 - math.Exp(-dt*22))

	switch w.phase {
	case phIntro:
		w.drawIntroFrame(s)
	case phSetup:
		w.drawSetup(s, 1)
	case phLaunch, phDone:
		w.drawLaunch(s, snap)
	}
}

func (w *Welcome) introView(width, height int) view {
	fit := introFit(width, height)
	ti := w.t - leadIn
	if w.phase != phIntro {
		ti = w.frozen
	}
	return view{cx: float64(width) / 2, cy: float64(height)/2 + 6, k: fit * trCam.at(math.Max(ti, 0))}
}

func (w *Welcome) drawIntroFrame(s *surface) {
	s.fill(cInk)
	v := w.introView(s.w, s.h)
	w.introSnap = w.drawIntro(s, w.t-leadIn, v, 1, 1, false)
	w.drawWindowButtons(s, brandPalette(), 0.55, false)
}

// headerLockup is where the small logo sits in the title bar.
func headerLockup() lockup {
	const markH = 16.0
	ks := markH / (stemBot - markTop)
	bx, by := 16.0, (float64(headerH)-markH)/2
	return lockup{
		bar:    rect{bx, by, barW * ks, barH * ks},
		stem:   rect{bx + (barW-stemW)/2*ks, by + (stemTop-markTop)*ks, stemW * ks, stemH * ks},
		radius: 1.2,
		wmX:    bx + barW*ks + 9,
		wmB:    by + markH - 1.5,
		wmSize: 16,
	}
}

// setupPalette is the palette blended from the brand colours while the
// intro hands over to the setup.
func (w *Welcome) setupPalette() palette {
	ts := w.t - w.setupAt
	d := morphDur
	if !w.fromLogo {
		d = 0.6
	}
	return brandPalette().mix(w.pal, easeInOut(progress(ts, 0, d)))
}

// drawSetup draws the questions. fade (0..1) scales everything but the
// background; the launch uses it to clear the stage.
func (w *Welcome) drawSetup(s *surface, fade float64) {
	ts := w.t - w.setupAt
	pal := w.setupPalette()
	if w.phase == phLaunch {
		pal = w.pal
	}
	s.fill(pal.bg)

	// the logo: either it morphs from the finished lockup into the title
	// bar, or (skipped early) the intro fades out and the small logo fades in
	hl := headerLockup()
	if w.fromLogo {
		mp := easeInOut(progress(ts, 0, morphDur))
		if mp < 1 {
			v := w.introView(s.w, s.h)
			w.introSnap = w.drawIntro(s, w.frozen, v, 1, 1-smooth(progress(ts, 0, 0.3)), true)
		}
		lk := w.introSnap
		markCol := cPaper.mix(pal.fg, mp)
		bar := lerpRect(lk.bar, hl.bar, mp)
		stem := lerpRect(lk.stem, hl.stem, mp)
		rad := lerp(lk.radius, hl.radius, mp)
		w.p.rrect(s, bar, rad, markCol, fade)
		w.p.rrect(s, stem, rad, markCol, fade)
		w.p.text(s, "terrat", lerp(lk.wmX, hl.wmX, mp), lerp(lk.wmB, hl.wmB, mp), lerp(lk.wmSize, hl.wmSize, mp), markCol, fade)
	} else {
		if a := 1 - smooth(progress(ts, 0, 0.32)); a > 0 {
			v := w.introView(s.w, s.h)
			w.drawIntro(s, w.frozen, v, a, 1, false)
		}
		a := smooth(progress(ts, 0.18, 0.6)) * fade
		w.p.rrect(s, hl.bar, hl.radius, pal.fg, a)
		w.p.rrect(s, hl.stem, hl.radius, pal.fg, a)
		w.p.text(s, "terrat", hl.wmX, hl.wmB, hl.wmSize, pal.fg, a)
	}

	in := ts - 0.62
	if !w.fromLogo {
		in = ts - 0.2
	}
	cp := easeOut(progress(in, 0, 0.7)) * fade
	w.drawWindowButtons(s, pal, math.Max(0.55*(1-cp/fade), cp), true)
	if cp <= 0 {
		w.rows = w.rows[:0]
		return
	}
	w.drawPrompt(s, pal, cp)
}

var stepLabels = [stepsCount]string{"theme", "size", "opacity"}

const (
	labelCols = 9
	typeStep  = 0.011
)

// value is the option text of step i, option j, as it is typed.
func (w *Welcome) value(i, j int) string {
	switch i {
	case 0:
		return themeOptions[j]
	case 1:
		return fmt.Sprintf("%g", w.fonts[j])
	}
	return fmt.Sprintf("%.0f", w.opas[j]*100)
}

func pixelOf(c col) uint32 {
	return uint32(c.r+0.5)<<16 | uint32(c.g+0.5)<<8 | uint32(c.b+0.5) | 0xff000000
}

// drawPrompt draws the questions as lines typed into the terminal's own
// grid, in its font at the size being picked: the answered ones keep only
// the choice, the open one lists its options with the choice inverted.
func (w *Welcome) drawPrompt(s *surface, pal palette, a float64) {
	fe := w.fontFor(w.fonts[w.sel[1]])
	if fe == nil || a <= 0 {
		return
	}
	cw, chh := fe.CharWidth(), fe.CharHeight()
	x0, y0 := render.PaddingLeft, headerH+render.PaddingTop
	cols := max(labelCols+8, (s.w-x0-render.PaddingRight)/cw)
	str := func(t string, col, row int, fg, under col, alpha float64) {
		px := pixelOf(under.mix(fg, alpha))
		for k, ch := range []rune(t) {
			if ch != ' ' {
				render.DrawGlyphBlitTransparent(s.pix, s.stride, x0+(col+k)*cw, y0+row*chh, fe.GetGlyph(ch, false), px, false, fe.Baseline())
			}
		}
	}
	cell := func(col, row int) rect {
		return rect{float64(x0 + col*cw), float64(y0 + row*chh), float64(cw), float64(chh)}
	}

	row := 0
	for i := 0; i < w.step; i++ {
		str(stepLabels[i], 0, row, pal.dim, pal.bg, a)
		str(w.value(i, w.sel[i]), labelCols, row, pal.fg, pal.bg, a)
		row++
	}

	// the open line, typed in
	start := w.stepAt
	if w.step == 0 {
		in := 0.62
		if !w.fromLogo {
			in = 0.2
		}
		start = math.Max(start, w.setupAt+in)
	}
	typed := int(math.Max(0, w.t-start) / typeStep)
	label := stepLabels[w.step]
	k := 0
	vis := func(t string) string {
		n := max(0, min(len(t), typed-k))
		k += len(t)
		return t[:n]
	}
	str(vis(label), 0, row, pal.dim, pal.bg, a)
	k = labelCols

	n := w.optionCount(w.step)
	if cap(w.rows) < n {
		w.rows = make([]rect, n)
	}
	w.rows = w.rows[:n]
	col, r := labelCols, row
	type pos struct{ col, row int }
	at := make([]pos, n)
	for j := 0; j < n; j++ {
		v := w.value(w.step, j)
		if col+len(v) > cols && col > labelCols {
			col, r = labelCols, r+1
		}
		at[j] = pos{col, r}
		c := cell(col, r)
		w.rows[j] = rect{c.x - float64(cw), c.y, float64((len(v) + 2) * cw), c.h}
		col += len(v) + 2
	}
	total := k
	for j := 0; j < n; j++ {
		total += len(w.value(w.step, j)) + 2
	}
	done := typed >= total
	hlA := 0.0
	if done {
		hlA = smooth(progress(w.t, start+float64(total)*typeStep, start+float64(total)*typeStep+0.1)) * a
	}

	// the highlight glides between options
	m := math.Max(0, math.Min(float64(n-1), w.marker))
	j0 := int(m)
	j1 := min(n-1, j0+1)
	f := m - float64(j0)
	r0, r1 := cell(at[j0].col, at[j0].row), cell(at[j1].col, at[j1].row)
	w0, w1 := float64(len(w.value(w.step, j0))*cw), float64(len(w.value(w.step, j1))*cw)
	if at[j0].row != at[j1].row {
		f = math.Round(f)
	}
	hl := rect{lerp(r0.x, r1.x, f) - float64(cw)/2, lerp(r0.y, r1.y, f), lerp(w0, w1, f) + float64(cw), r0.h}
	w.p.rrect(s, hl, 0, pal.accent, hlA)

	for j := 0; j < n; j++ {
		v := vis(w.value(w.step, j))
		k += 2
		fg, under := pal.dim, pal.bg
		if j == w.sel[w.step] {
			fg = pal.fg.mix(pal.accentInk, hlA/math.Max(a, 1e-6))
			under = pal.bg.mix(pal.accent, hlA/math.Max(a, 1e-6))
		} else if w.hoverOn == 1 && w.hover == j {
			fg = pal.fg
		}
		str(v, at[j].col, at[j].row, fg, under, a)
	}

	if !done {
		// the cursor leads the typing
		p := typed
		c, rr := p, row
		if p >= labelCols {
			c = -1
			kk := labelCols
			for j := 0; j < n && c < 0; j++ {
				l := len(w.value(w.step, j)) + 2
				if p < kk+l {
					c, rr = at[j].col+(p-kk), at[j].row
				}
				kk += l
			}
		}
		if c >= 0 {
			w.p.rrect(s, cell(c, rr), 0, pal.cursor, a)
		}
		return
	}
	hint := "<- -> enter"
	if w.step > 0 {
		hint += "   backspace back"
	}
	last := at[n-1]
	hc := last.col + len(w.value(w.step, n-1)) + 3
	if hc+len(hint) > cols {
		hc, last.row = labelCols, last.row+1
	}
	str(hint, hc, last.row, pal.dim.mix(pal.bg, 0.45), pal.bg, hlA)
}

// drawLaunch fades the questions out and the real terminal in. The
// prompt sits where the questions were, in the same font and colours, and
// the last frame is exactly the terminal, so there is no seam.
func (w *Welcome) drawLaunch(s *surface, snap []byte) {
	tl := w.t - w.launchAt
	if progress(tl, 0, launchDur) >= 1 {
		w.phase = phDone
	}
	if w.phase == phDone && snap != nil {
		s.blendFrom(snap, 1)
		return
	}
	pal := w.pal
	fade := 1 - smooth(progress(tl, 0, 0.3))
	s.fill(pal.bg)
	hl := headerLockup()
	w.p.rrect(s, hl.bar, hl.radius, pal.fg, fade)
	w.p.rrect(s, hl.stem, hl.radius, pal.fg, fade)
	w.p.text(s, "terrat", hl.wmX, hl.wmB, hl.wmSize, pal.fg, fade)
	w.drawWindowButtons(s, pal, 1, true)
	w.drawPrompt(s, pal, fade)
	if snap != nil {
		s.blendFrom(snap, smooth(progress(tl, 0.08, 0.48)))
	}
}

// drawWindowButtons draws the title bar buttons where the terminal draws
// them, so they stay put when the terminal takes over.
func (w *Welcome) drawWindowButtons(s *surface, pal palette, a float64, settings bool) {
	if a <= 0 {
		return
	}
	W := float64(s.w)
	mid := float64(headerH / 2)
	c := pal.bg.mix(pal.muted, a)
	line := func(x, y, ww, hh float64) { w.p.rrect(s, rect{x, y, ww, hh}, 0, c, 1) }
	if settings {
		sx := W - 36*4 + 13
		line(sx, mid-3, 10, 1)
		line(sx+7, mid-5, 1, 5)
		line(sx, mid+3, 10, 1)
		line(sx+2, mid+1, 1, 5)
	}
	mx := W - 36*3 + 13
	line(mx, mid, 10, 2)
	qx := W - 36*2 + 13
	qy := float64((headerH - 10) / 2)
	w.p.ring(s, rect{qx, qy, 10, 10}, 0, 1, c, 1)
	cc := pal.bg.mix(pal.closeDot, a)
	cx := W - 36 + 13
	cy := float64((headerH - 9) / 2)
	p := w.p
	if p.begin(s, rect{cx - 1, cy - 1, 12, 12}) {
		// two strokes of the close cross, 2px wide like the terminal's
		p.moveTo(cx, cy)
		p.lineTo(cx+2, cy)
		p.lineTo(cx+11, cy+9)
		p.lineTo(cx+9, cy+9)
		p.ras.ClosePath()
		p.moveTo(cx+9, cy)
		p.lineTo(cx+11, cy)
		p.lineTo(cx+2, cy+9)
		p.lineTo(cx, cy+9)
		p.ras.ClosePath()
		p.finish(s, cc, 1)
	}
}
