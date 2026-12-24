package render

import (
	"math"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

// Canvas inputs the app drives for attributes that depend on time or the
// pointer. All of them default to the behaviour the app already had, so
// nothing changes until the app starts calling them.

// SetBlinkPhase sets the visible phase for SGR blink (5) text. Until the
// app calls it, blink text follows the cursorBlink argument of Render /
// RenderPane, which the app already toggles on its cursor timer; calling
// it decouples text blink from the cursor (a steady cursor can then sit
// next to blinking text, and vice versa). The app must schedule a redraw
// when it flips the phase.
func (c *Canvas) SetBlinkPhase(on bool) {
	c.blinkPhaseSet = true
	c.blinkOn = on
}

// SetHoveredLink marks the OSC 8 hyperlink under the pointer; its cells
// gain an underline (links are not underlined otherwise, matching common
// terminals). Pass the id and/or URI from terminal.HyperlinkAt: a
// non-empty id matches every disjoint run of that link, a URI alone
// matches every link to that target, and both together must both match.
// Empty id and URI clear the hover. The pointer cursor itself is the
// app's job.
func (c *Canvas) SetHoveredLink(id, uri string) {
	c.hoverLinkID, c.hoverLinkURI = id, uri
}

// SetWindowFocused tells the canvas whether the window has focus. An
// unfocused window draws the focused pane's cursor as a hollow block
// instead of its DECSCUSR shape; unfocused panes always draw hollow.
// Defaults to focused.
func (c *Canvas) SetWindowFocused(focused bool) {
	c.windowUnfocused = !focused
}

// resolveCellColors maps a cell's colours through the theme defaults
// and inverse video. The colour kind decides what is default, so an
// explicit truecolor black (0x000000) is not mistaken for unset.
func resolveCellColors(cell terminal.Cell, th *terminal.Theme) (fg, bg terminal.Color) {
	fg, bg = cell.FG, cell.BG
	if fg == terminal.ColorDefaultFG || (fg == 0 && cell.FGKind == terminal.ColorKindDefault) {
		fg = th.FG
	}
	if bg == terminal.ColorDefaultBG || (bg == 0 && cell.BGKind == terminal.ColorKindDefault) {
		bg = th.BG
	}
	if cell.Inverse {
		fg, bg = bg, fg
	}
	return fg, bg
}

func (c *Canvas) linkHovered(cell terminal.Cell) bool {
	if cell.Link == nil || (c.hoverLinkID == "" && c.hoverLinkURI == "") {
		return false
	}
	if c.hoverLinkID != "" && cell.Link.ID != c.hoverLinkID {
		return false
	}
	if c.hoverLinkURI != "" && cell.Link.URI != c.hoverLinkURI {
		return false
	}
	return true
}

// textBlinkOn is the current visible phase for blinking text.
func (c *Canvas) textBlinkOn(cursorBlink bool) bool {
	if c.blinkPhaseSet {
		return c.blinkOn
	}
	return cursorBlink
}

// dimPixel blends a foreground halfway toward its background: SGR dim.
func dimPixel(fgPixel, bgPixel uint32) uint32 {
	return mixPixel(bgPixel, fgPixel, 0.5)
}

// blendRectToward mixes every pixel of a rect toward pixel by t. It dims
// colour glyphs (emoji), whose own colours ignore the foreground.
func (c *Canvas) blendRectToward(x, y, w, h int, pixel uint32, t float64) {
	for py := max(0, y); py < min(c.Height, y+h); py++ {
		for px := max(0, x); px < min(c.Width, x+w); px++ {
			c.blendPixel(px, py, pixel, t)
		}
	}
}

// underlineStyleOf resolves the legacy bool: a cell with Underline set but
// no style (written before styles existed) is single.
func underlineStyleOf(cell terminal.Cell) terminal.UnderlineStyle {
	if cell.UnderlineStyle != terminal.UnderlineStyleNone {
		return cell.UnderlineStyle
	}
	if cell.Underline {
		return terminal.UnderlineStyleSingle
	}
	return terminal.UnderlineStyleNone
}

// decoMetrics is the decoration geometry for the current font size:
// position and thickness scale with the font, clamped inside the cell so
// a decoration never paints into the row below (which would overpaint
// it anyway).
type decoMetrics struct {
	charW, charH, baseline int
	thickness              int
	underlineY             int // top of a single underline, cell-relative
	strikeY                int
}

func (c *Canvas) decoMetrics() decoMetrics {
	size := c.fontEngine.FontSize()
	charH := c.fontEngine.CharHeight()
	baseline := c.fontEngine.Baseline()
	thickness := max(1, int(size/12+0.5))
	underlineY := min(baseline+1, charH-thickness)
	strikeY := baseline - max(2, int(size*0.28+0.5))
	strikeY = min(max(strikeY, 0), max(0, charH-thickness))
	return decoMetrics{
		charW: c.fontEngine.CharWidth(), charH: charH, baseline: baseline,
		thickness: thickness, underlineY: max(0, underlineY), strikeY: strikeY,
	}
}

// drawDecorations paints the underline (in its style and colour) and the
// strikethrough for a run of width pixels starting at (x, y). phaseX is
// the run's pixel offset from the grid's left edge, so dotted, dashed
// and curly patterns stay continuous across cells and cluster spans.
// fgPixel is the cell's effective foreground (already dimmed): the
// default underline colour and the strikethrough colour. hover adds a
// single underline for a hovered link or URL when the cell has no
// underline style of its own.
func (c *Canvas) drawDecorations(x, y, width, phaseX int, cell terminal.Cell, fgPixel uint32, hover bool) {
	for dx := 0; dx < width; dx++ {
		c.drawDecorationColumn(x+dx, y, phaseX+dx, cell, fgPixel, hover)
	}
}

// drawDecorationColumn paints one pixel column of a cell's decorations.
// The RTL path calls it per shaped pixel column, with the cell that
// column's cluster belongs to, so a partly underlined run underlines
// exactly the glyphs it should.
func (c *Canvas) drawDecorationColumn(screenX, cellY, phaseX int, cell terminal.Cell, fgPixel uint32, hover bool) {
	m := c.decoMetrics()
	t := m.thickness
	style := underlineStyleOf(cell)
	if style == terminal.UnderlineStyleNone && hover {
		style = terminal.UnderlineStyleSingle
	}
	if style != terminal.UnderlineStyleNone {
		ulPixel := fgPixel
		if cell.UnderlineColorKind != terminal.ColorKindDefault {
			ulPixel = cell.UnderlineColor.ToPixel()
		}
		paint := func(yy int) {
			for i := 0; i < t; i++ {
				c.setPixel(screenX, cellY+yy+i, ulPixel)
			}
		}
		switch style {
		case terminal.UnderlineStyleSingle:
			paint(m.underlineY)
		case terminal.UnderlineStyleDouble:
			gap := max(1, t)
			y0 := min(m.underlineY, m.charH-2*t-gap)
			paint(max(0, y0))
			paint(max(0, y0) + t + gap)
		case terminal.UnderlineStyleCurly:
			amp := max(1, t)
			period := float64(max(6, m.charW))
			center := m.baseline + 1
			center = min(max(center, amp), max(amp, m.charH-1-amp-(t-1)))
			off := int(math.Round(float64(amp) * math.Sin(2*math.Pi*float64(phaseX)/period)))
			paint(center + off)
		case terminal.UnderlineStyleDotted:
			period := max(3, 3*t)
			if ((phaseX%period)+period)%period < max(1, t) {
				paint(m.underlineY)
			}
		case terminal.UnderlineStyleDashed:
			period := max(6, m.charW)
			if ((phaseX%period)+period)%period < period*2/3 {
				paint(m.underlineY)
			}
		}
	}
	if cell.Strikethrough {
		for i := 0; i < t; i++ {
			c.setPixel(screenX, cellY+m.strikeY+i, fgPixel)
		}
	}
}

type cursorShape int

const (
	cursorShapeBlock cursorShape = iota
	cursorShapeUnderline
	cursorShapeBar
)

func cursorShapeOf(style terminal.CursorStyle) cursorShape {
	switch style {
	case terminal.CursorStyleBlinkingUnderline, terminal.CursorStyleSteadyUnderline:
		return cursorShapeUnderline
	case terminal.CursorStyleBlinkingBar, terminal.CursorStyleSteadyBar:
		return cursorShapeBar
	default:
		return cursorShapeBlock
	}
}

// drawCursorOverlay paints a non-block cursor (underline, bar) or the
// hollow block shown when the pane or window is unfocused, over a cell
// rect already drawn normally. A solid block cursor is not drawn here:
// it swaps the cell's colours in the cell loop, so the glyph stays
// readable in the background colour.
func (c *Canvas) drawCursorOverlay(x, y, w, h int, shape cursorShape, hollow bool, pixel uint32) {
	if w <= 0 || h <= 0 {
		return
	}
	size := c.fontEngine.FontSize()
	bar := max(2, int(size/12+0.5)+1)
	switch {
	case hollow:
		border := max(1, int(size/18+0.5))
		for i := 0; i < border; i++ {
			DrawRectBorder(c.Pixels, c.Stride, x+i, y+i, w-2*i, h-2*i, pixel)
		}
	case shape == cursorShapeBar:
		FillRect(c.Pixels, c.Stride, x, y, min(bar, w), h, pixel)
	case shape == cursorShapeUnderline:
		FillRect(c.Pixels, c.Stride, x, y+h-min(bar, h), w, min(bar, h), pixel)
	}
}
