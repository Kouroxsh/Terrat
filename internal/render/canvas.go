package render

import (
	"fmt"
	"math"
	"strings"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

const (
	PreferencesHeaderHeight = 48
	HeaderHeight            = 34
	PaddingLeft             = 16
	PaddingRight            = 16
	PaddingTop              = 12
	PaddingBottom           = 14
)

type TabInfo struct {
	ID      int
	Title   string
	Active  bool
	HasBell bool
}

type TabHitBox struct {
	ID        int
	StartX    int
	EndX      int
	CloseX    int
	CloseEndX int
}

type SearchMatch struct {
	Row      int
	StartCol int
	EndCol   int
}

type URLRange struct {
	Row      int
	StartCol int
	EndCol   int
	URL      string
}

type DiagnosticInfo struct {
	IsError    bool
	Message    string
	Suggestion string
	QuickFix   string
}

var mcDirt16x16 = [16][16]uint32{
	{0x231810, 0x271a12, 0x241810, 0x1f150e, 0x241810, 0x2b1d14, 0x271a12, 0x241810, 0x231810, 0x20160f, 0x241810, 0x271a12, 0x2b1d14, 0x241810, 0x1f150e, 0x231810},
	{0x271a12, 0x2b1d14, 0x271a12, 0x241810, 0x1c130d, 0x241810, 0x2f2017, 0x2b1d14, 0x241810, 0x271a12, 0x2b1d14, 0x332319, 0x271a12, 0x1c130d, 0x241810, 0x271a12},
	{0x241810, 0x271a12, 0x1a110b, 0x170f09, 0x241810, 0x2b1d14, 0x271a12, 0x241810, 0x1c130d, 0x2b1d14, 0x37261a, 0x2b1d14, 0x241810, 0x241810, 0x2b1d14, 0x241810},
	{0x20160f, 0x1c130d, 0x241810, 0x241810, 0x2b1d14, 0x241810, 0x1f150e, 0x1c130d, 0x241810, 0x241810, 0x2b1d14, 0x241810, 0x1f150e, 0x271a12, 0x2f2017, 0x271a12},
	{0x241810, 0x241810, 0x2b1d14, 0x2f2017, 0x271a12, 0x1c130d, 0x241810, 0x271a12, 0x2b1d14, 0x1c130d, 0x241810, 0x1c130d, 0x241810, 0x2b1d14, 0x271a12, 0x20160f},
	{0x2b1d14, 0x2f2017, 0x271a12, 0x241810, 0x1f150e, 0x241810, 0x2b1d14, 0x332319, 0x271a12, 0x241810, 0x2b1d14, 0x271a12, 0x241810, 0x20160f, 0x241810, 0x241810},
	{0x271a12, 0x241810, 0x1c130d, 0x241810, 0x271a12, 0x2b1d14, 0x271a12, 0x2b1d14, 0x241810, 0x2f2017, 0x2b1d14, 0x241810, 0x1c130d, 0x241810, 0x2b1d14, 0x271a12},
	{0x241810, 0x1c130d, 0x241810, 0x2b1d14, 0x332319, 0x271a12, 0x1c130d, 0x241810, 0x271a12, 0x271a12, 0x20160f, 0x241810, 0x271a12, 0x2b1d14, 0x271a12, 0x241810},
	{0x20160f, 0x241810, 0x2b1d14, 0x271a12, 0x241810, 0x1f150e, 0x241810, 0x2b1d14, 0x37261a, 0x2b1d14, 0x241810, 0x1c130d, 0x241810, 0x241810, 0x1f150e, 0x20160f},
	{0x241810, 0x2b1d14, 0x271a12, 0x20160f, 0x241810, 0x271a12, 0x2b1d14, 0x241810, 0x2b1d14, 0x241810, 0x1c130d, 0x241810, 0x2b1d14, 0x2f2017, 0x271a12, 0x241810},
	{0x2b1d14, 0x271a12, 0x1c130d, 0x241810, 0x2b1d14, 0x332319, 0x271a12, 0x1c130d, 0x241810, 0x271a12, 0x2b1d14, 0x271a12, 0x241810, 0x2b1d14, 0x241810, 0x2b1d14},
	{0x271a12, 0x241810, 0x271a12, 0x2b1d14, 0x241810, 0x271a12, 0x20160f, 0x241810, 0x2b1d14, 0x2f2017, 0x241810, 0x20160f, 0x271a12, 0x241810, 0x1c130d, 0x271a12},
	{0x241810, 0x20160f, 0x2b1d14, 0x271a12, 0x1c130d, 0x241810, 0x271a12, 0x2b1d14, 0x271a12, 0x241810, 0x1c130d, 0x241810, 0x2b1d14, 0x332319, 0x271a12, 0x241810},
	{0x1f150e, 0x241810, 0x241810, 0x1c130d, 0x241810, 0x2b1d14, 0x37261a, 0x271a12, 0x20160f, 0x241810, 0x271a12, 0x2b1d14, 0x271a12, 0x241810, 0x20160f, 0x1f150e},
	{0x241810, 0x271a12, 0x2b1d14, 0x241810, 0x271a12, 0x271a12, 0x2b1d14, 0x241810, 0x241810, 0x2b1d14, 0x2f2017, 0x241810, 0x1c130d, 0x241810, 0x271a12, 0x241810},
	{0x271a12, 0x2b1d14, 0x241810, 0x20160f, 0x241810, 0x20160f, 0x241810, 0x271a12, 0x2b1d14, 0x271a12, 0x241810, 0x1c130d, 0x241810, 0x2b1d14, 0x241810, 0x271a12},
}

var mcDeepslate16x16 = [16][16]uint32{
	{0x181a18, 0x1c1f1c, 0x181a18, 0x141614, 0x181a18, 0x1e221e, 0x1c1f1c, 0x181a18, 0x181a18, 0x151715, 0x181a18, 0x1c1f1c, 0x222622, 0x181a18, 0x141614, 0x181a18},
	{0x1c1f1c, 0x222622, 0x1c1f1c, 0x181a18, 0x121412, 0x181a18, 0x242824, 0x1e221e, 0x181a18, 0x1c1f1c, 0x1e221e, 0x262a26, 0x1c1f1c, 0x121412, 0x181a18, 0x1c1f1c},
	{0x181a18, 0x1c1f1c, 0x121412, 0x101210, 0x181a18, 0x1e221e, 0x1c1f1c, 0x181a18, 0x121412, 0x1e221e, 0x262b26, 0x1e221e, 0x181a18, 0x181a18, 0x1e221e, 0x181a18},
	{0x151715, 0x121412, 0x181a18, 0x181a18, 0x1e221e, 0x181a18, 0x141614, 0x121412, 0x181a18, 0x181a18, 0x1e221e, 0x181a18, 0x141614, 0x1c1f1c, 0x242824, 0x1c1f1c},
	{0x181a18, 0x181a18, 0x1e221e, 0x242824, 0x1c1f1c, 0x121412, 0x181a18, 0x1c1f1c, 0x1e221e, 0x121412, 0x181a18, 0x121412, 0x181a18, 0x1e221e, 0x1c1f1c, 0x151715},
	{0x1e221e, 0x242824, 0x1c1f1c, 0x181a18, 0x141614, 0x181a18, 0x1e221e, 0x262a26, 0x1c1f1c, 0x181a18, 0x1e221e, 0x1c1f1c, 0x181a18, 0x151715, 0x181a18, 0x181a18},
	{0x1c1f1c, 0x181a18, 0x121412, 0x181a18, 0x1c1f1c, 0x1e221e, 0x1c1f1c, 0x1e221e, 0x181a18, 0x242824, 0x1e221e, 0x181a18, 0x121412, 0x181a18, 0x1e221e, 0x1c1f1c},
	{0x181a18, 0x121412, 0x181a18, 0x1e221e, 0x262a26, 0x1c1f1c, 0x121412, 0x181a18, 0x1c1f1c, 0x1c1f1c, 0x151715, 0x181a18, 0x1c1f1c, 0x1e221e, 0x1c1f1c, 0x181a18},
	{0x151715, 0x181a18, 0x1e221e, 0x1c1f1c, 0x181a18, 0x141614, 0x181a18, 0x1e221e, 0x282e28, 0x1e221e, 0x181a18, 0x121412, 0x181a18, 0x181a18, 0x141614, 0x151715},
	{0x181a18, 0x1e221e, 0x1c1f1c, 0x151715, 0x181a18, 0x1c1f1c, 0x1e221e, 0x181a18, 0x1e221e, 0x181a18, 0x121412, 0x181a18, 0x1e221e, 0x242824, 0x1c1f1c, 0x181a18},
	{0x1e221e, 0x1c1f1c, 0x121412, 0x181a18, 0x1e221e, 0x262a26, 0x1c1f1c, 0x121412, 0x181a18, 0x1c1f1c, 0x1e221e, 0x1c1f1c, 0x181a18, 0x1e221e, 0x181a18, 0x1e221e},
	{0x1c1f1c, 0x181a18, 0x1c1f1c, 0x1e221e, 0x181a18, 0x1c1f1c, 0x151715, 0x181a18, 0x1e221e, 0x242824, 0x181a18, 0x151715, 0x1c1f1c, 0x181a18, 0x121412, 0x1c1f1c},
	{0x181a18, 0x151715, 0x1e221e, 0x1c1f1c, 0x121412, 0x181a18, 0x1c1f1c, 0x1e221e, 0x1c1f1c, 0x181a18, 0x121412, 0x181a18, 0x1e221e, 0x262a26, 0x1c1f1c, 0x181a18},
	{0x141614, 0x181a18, 0x181a18, 0x121412, 0x181a18, 0x1e221e, 0x282e28, 0x1c1f1c, 0x151715, 0x181a18, 0x1c1f1c, 0x1e221e, 0x1c1f1c, 0x181a18, 0x151715, 0x141614},
	{0x181a18, 0x1c1f1c, 0x1e221e, 0x181a18, 0x1c1f1c, 0x1c1f1c, 0x1e221e, 0x181a18, 0x181a18, 0x1e221e, 0x242824, 0x181a18, 0x121412, 0x181a18, 0x1c1f1c, 0x181a18},
	{0x1c1f1c, 0x1e221e, 0x181a18, 0x151715, 0x181a18, 0x151715, 0x181a18, 0x1c1f1c, 0x1e221e, 0x1c1f1c, 0x181a18, 0x121412, 0x181a18, 0x1e221e, 0x181a18, 0x1c1f1c},
}

func FillPattern16x16(buf []byte, stride, x, y, w, h int, pattern *[16][16]uint32) {
	if w <= 0 || h <= 0 || stride <= 0 {
		return
	}
	for py := max(0, y); py < min(len(buf)/stride, y+h); py++ {
		bufRowOffset := py * stride
		patY := py & 15

		for px := max(0, x); px < min(stride/4, x+w); px++ {
			patX := px & 15
			pixel := pattern[patY][patX]

			p := bufRowOffset + px*4
			buf[p+0] = byte(pixel)
			buf[p+1] = byte(pixel >> 8)
			buf[p+2] = byte(pixel >> 16)
			buf[p+3] = 0xff
		}
	}
}

func DrawMinecraftButton(buf []byte, stride, x, y, w, h int, selected bool) {
	DrawRectBorder(buf, stride, x, y, w, h, 0x000000)

	hiColor := uint32(0x8a8a8a)
	shColor := uint32(0x282828)
	topFill := uint32(0x525252)
	botFill := uint32(0x424242)

	if selected {
		hiColor = 0xffffff
		shColor = 0x5a5a5a
		topFill = 0x6e6e6e
		botFill = 0x5a5a5a
	}

	halfH := (h - 2) / 2
	FillRect(buf, stride, x+1, y+1, w-2, halfH, topFill)
	FillRect(buf, stride, x+1, y+1+halfH, w-2, h-2-halfH, botFill)

	DrawHLine(buf, stride, x+1, y+1, w-2, hiColor)
	DrawVLine(buf, stride, x+1, y+1, h-2, hiColor)

	DrawHLine(buf, stride, x+1, y+h-2, w-2, shColor)
	DrawVLine(buf, stride, x+w-2, y+1, h-2, shColor)
	DrawHLine(buf, stride, x+2, y+h-3, w-4, shColor)
}

func DrawMinecraftBlock(buf []byte, stride, x, y int, blockType string) {
	size := 12
	DrawRectBorder(buf, stride, x, y, size, size, 0x000000)

	var hiCol, shCol, fillCol, dotCol uint32
	switch blockType {
	case "redstone":
		hiCol = 0xff6666
		shCol = 0x660000
		fillCol = 0xb81818
		dotCol = 0xffaaaa
	case "gold":
		hiCol = 0xffea75
		shCol = 0x7a5700
		fillCol = 0xdca316
		dotCol = 0xfff6a8
	case "emerald":
		hiCol = 0x70ff94
		shCol = 0x0c6922
		fillCol = 0x1db347
		dotCol = 0xa8ffbe
	case "diamond":
		hiCol = 0x9bffff
		shCol = 0x126b78
		fillCol = 0x35c9d6
		dotCol = 0xd6ffff
	}

	DrawHLine(buf, stride, x+1, y+1, size-2, hiCol)
	DrawVLine(buf, stride, x+1, y+1, size-2, hiCol)
	DrawHLine(buf, stride, x+1, y+size-2, size-2, shCol)
	DrawVLine(buf, stride, x+size-2, y+1, size-2, shCol)

	FillRect(buf, stride, x+2, y+2, size-4, size-4, fillCol)

	switch blockType {
	case "redstone":
		FillRect(buf, stride, x+5, y+4, 2, 4, dotCol)
		FillRect(buf, stride, x+4, y+5, 4, 2, dotCol)
	case "gold":
		DrawHLine(buf, stride, x+4, y+4, 3, dotCol)
		DrawHLine(buf, stride, x+5, y+7, 3, dotCol)
	case "emerald":
		FillRect(buf, stride, x+4, y+4, 2, 2, dotCol)
		FillRect(buf, stride, x+6, y+6, 2, 2, dotCol)
	case "diamond":
		FillRect(buf, stride, x+5, y+3, 2, 2, dotCol)
		FillRect(buf, stride, x+4, y+5, 4, 2, dotCol)
		FillRect(buf, stride, x+5, y+7, 2, 1, dotCol)
	}
}

type Canvas struct {
	Width  int
	Height int
	Stride int
	Pixels []byte

	fontEngine       *FontEngine
	cols             int
	rows             int
	arabicRuns       []arabicVisualRun
	searchHighlights []byte

	// App-driven attribute state; see attrs.go.
	blinkPhaseSet   bool
	blinkOn         bool
	hoverLinkID     string
	hoverLinkURI    string
	windowUnfocused bool

	TabHitBoxes          []TabHitBox
	NewTabHitBox         [4]int
	PrefModalBox         [5]int
	PrefStart, PrefCount int
}

func NewCanvas(fe *FontEngine) *Canvas {
	return &Canvas{
		fontEngine: fe,
	}
}

const maxCanvasDimension = 16384

func (c *Canvas) Resize(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	if width > maxCanvasDimension {
		width = maxCanvasDimension
	}
	if height > maxCanvasDimension {
		height = maxCanvasDimension
	}
	c.Width = width
	c.Height = height
	c.Stride = width * 4

	needed := height * c.Stride
	if cap(c.Pixels) < needed || cap(c.Pixels) > 2*needed {
		c.Pixels = make([]byte, needed)
	} else {
		c.Pixels = c.Pixels[:needed]
	}

	availW := width - (PaddingLeft + PaddingRight)
	availH := height - (HeaderHeight + PaddingTop + PaddingBottom)

	if availW < c.fontEngine.CharWidth() {
		availW = c.fontEngine.CharWidth()
	}
	if availH < c.fontEngine.CharHeight() {
		availH = c.fontEngine.CharHeight()
	}

	c.cols = availW / c.fontEngine.CharWidth()
	c.rows = availH / c.fontEngine.CharHeight()
}

func (c *Canvas) Cols() int {
	return c.cols
}

func (c *Canvas) Rows() int {
	return c.rows
}

func (c *Canvas) setPixel(x, y int, pixel uint32) {
	if x < 0 || x >= c.Width || y < 0 || y >= c.Height {
		return
	}
	p := y*c.Stride + x*4
	if p >= 0 && p+3 < len(c.Pixels) {
		c.Pixels[p+0] = byte(pixel)
		c.Pixels[p+1] = byte(pixel >> 8)
		c.Pixels[p+2] = byte(pixel >> 16)
		c.Pixels[p+3] = 0xff
	}
}

// Render draws the whole window for a single terminal that fills the content
// area: chrome, the terminal grid and the window border.
func (c *Canvas) Render(term *terminal.Terminal, cursorBlink bool, hudInfo string, tabs []TabInfo, searchMatches []SearchMatch, activeSearchIdx int, hoveredURL *URLRange, ghostText string, diag *DiagnosticInfo) {
	c.RenderChrome(term.Theme(), hudInfo, tabs)
	c.RenderPane(term, c.FullPaneView(), cursorBlink, searchMatches, activeSearchIdx, hoveredURL, ghostText, diag)
	c.RenderBorder(term.Theme())
}

// PaneView says where a terminal grid is drawn.
type PaneView struct {
	// X, Y, W, H is the grid area in pixels.
	X, Y, W, H int
	// Focused panes draw the cursor, ghost text and diagnostics, and record
	// the RTL runs used by LogicalColumnAt.
	Focused bool
	// ScrollX is the scrollbar's left edge; TrackY and TrackH its track.
	ScrollX, TrackY, TrackH int
}

// ContentRect is the area panes are laid out in: the window minus the header
// and padding.
func (c *Canvas) ContentRect() (x, y, w, h int) {
	x = PaddingLeft
	y = HeaderHeight + PaddingTop
	w = max(c.Width-PaddingLeft-PaddingRight, c.fontEngine.CharWidth())
	h = max(c.Height-HeaderHeight-PaddingTop-PaddingBottom, c.fontEngine.CharHeight())
	return
}

// FullPaneView is the view of a single pane filling the content area, with the
// scrollbar in the right padding as it has always been drawn.
func (c *Canvas) FullPaneView() PaneView {
	x, y, w, h := c.ContentRect()
	return PaneView{
		X: x, Y: y, W: w, H: h,
		Focused: true,
		ScrollX: c.Width - 7,
		TrackY:  HeaderHeight + 4,
		TrackH:  c.Height - HeaderHeight - 8,
	}
}

// RenderBorder draws the 1px window border.
func (c *Canvas) RenderBorder(th *terminal.Theme) {
	DrawRectBorder(c.Pixels, c.Stride, 0, 0, c.Width, c.Height, th.Border.ToPixel())
}

// RenderDividers draws a line in the middle of every gap between panes and,
// when focused is non-empty, an accent frame around the focused pane.
func (c *Canvas) RenderDividers(th *terminal.Theme, gaps []PaneView, focused PaneView) {
	line := th.HeaderLine.ToPixel()
	for _, g := range gaps {
		if g.W >= g.H {
			DrawHLine(c.Pixels, c.Stride, g.X, g.Y+g.H/2, g.W, line)
		} else {
			DrawVLine(c.Pixels, c.Stride, g.X+g.W/2, g.Y, g.H, line)
		}
	}
	if focused.W > 0 && focused.H > 0 {
		DrawRectBorder(c.Pixels, c.Stride, focused.X-7, focused.Y-7, focused.W+14, focused.H+14, th.Cursor.ToPixel())
	}
}

// RenderChrome draws the window background, header, tab bar, window buttons
// and the HUD.
func (c *Canvas) RenderChrome(th *terminal.Theme, hudInfo string, tabs []TabInfo) {

	charW := c.fontEngine.CharWidth()
	charH := c.fontEngine.CharHeight()

	defaultBGPixel := th.BG.ToPixel()
	headerBGPixel := th.HeaderBG.ToPixel()
	headerLinePixel := th.HeaderLine.ToPixel()
	closeDotPixel := th.CloseDot.ToPixel()
	mutedTextPixel := th.MutedText.ToPixel()

	isMC := (th.ID == "minecraft")

	if isMC {
		FillPattern16x16(c.Pixels, c.Stride, 0, 0, c.Width, c.Height, &mcDeepslate16x16)
		DrawHLine(c.Pixels, c.Stride, 0, HeaderHeight-1, c.Width, 0x000000)
		DrawHLine(c.Pixels, c.Stride, 0, HeaderHeight, c.Width, 0x282f28)
	} else {
		FillRect(c.Pixels, c.Stride, 0, 0, c.Width, c.Height, defaultBGPixel)

		FillRect(c.Pixels, c.Stride, 0, 0, c.Width, HeaderHeight, headerBGPixel)
		DrawHLine(c.Pixels, c.Stride, 0, HeaderHeight-1, c.Width, headerLinePixel)
	}

	titleY := max(0, (HeaderHeight-charH)/2)
	c.TabHitBoxes = c.TabHitBoxes[:0]
	c.NewTabHitBox = [4]int{0, 0, 0, 0}

	curXTab := 12
	availTabWidth := c.Width - 120 - curXTab - 40
	if availTabWidth < 80 {
		availTabWidth = 80
	}

	tabCount := len(tabs)
	if tabCount == 0 {
		tabCount = 1
	}
	tabW := availTabWidth / tabCount
	if tabW > 180 {
		tabW = 180
	}
	if tabW < 75 {
		tabW = 75
	}

	if !isMC {
		curXTab = c.renderFlatTabs(th, tabs, availTabWidth)
	}
	for i, tab := range tabs {
		if !isMC {
			break
		}
		tStartX := curXTab
		tEndX := curXTab + tabW

		if isMC {
			if tab.Active {
				FillPattern16x16(c.Pixels, c.Stride, tStartX, 0, tabW, HeaderHeight, &mcDeepslate16x16)
				DrawRectBorder(c.Pixels, c.Stride, tStartX, 0, tabW, HeaderHeight, 0x000000)
				DrawHLine(c.Pixels, c.Stride, tStartX+1, 1, tabW-2, 0x5a5e5a)
				DrawVLine(c.Pixels, c.Stride, tStartX+1, 1, HeaderHeight-2, 0x5a5e5a)
				DrawVLine(c.Pixels, c.Stride, tEndX-2, 1, HeaderHeight-2, 0x181a18)
				DrawHLine(c.Pixels, c.Stride, tStartX+1, HeaderHeight-1, tabW-2, 0x181a18)
			} else {
				FillRect(c.Pixels, c.Stride, tStartX+1, 3, tabW-2, HeaderHeight-5, 0x121412)
				DrawRectBorder(c.Pixels, c.Stride, tStartX+1, 3, tabW-2, HeaderHeight-5, 0x0a0c0a)
				DrawHLine(c.Pixels, c.Stride, tStartX+2, 4, tabW-4, 0x1e221e)
			}
		}

		maxChars := (tabW - 36) / charW
		disp := ""
		{
			disp = fmt.Sprintf("%d: %s", i+1, tab.Title)
			if tab.Title == "" {
				disp = fmt.Sprintf("%d: bash", i+1)
			}
		}
		disp = truncateString(disp, maxChars, "…")
		tTextY := max(0, (HeaderHeight-charH)/2)
		closeX := tEndX - 18
		closeEndX := tEndX - 4

		if isMC {
			if tab.Active {
				c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, tStartX+10, tTextY, disp, 0xffffff, 0x3f3f3f, true)
				c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, closeX, tTextY, "×", 0xff5555, 0x3f1515, true)
			} else {
				c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, tStartX+10, tTextY, disp, 0x888888, 0x222222, false)
				c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, closeX, tTextY, "×", 0x555555, 0x151515, false)
			}
		}

		c.TabHitBoxes = append(c.TabHitBoxes, TabHitBox{
			ID:        tab.ID,
			StartX:    tStartX,
			EndX:      tEndX,
			CloseX:    closeX - 4,
			CloseEndX: closeEndX + 4,
		})

		curXTab += tabW
	}

	btnW := 26
	btnH := 20
	btnX := curXTab + 6
	if !isMC {
		btnX = curXTab + 2
	}
	btnY := (HeaderHeight - btnH) / 2
	plusCharX := btnX + (btnW-charW)/2
	plusCharY := (HeaderHeight - charH) / 2
	if isMC {
		DrawMinecraftButton(c.Pixels, c.Stride, btnX, btnY, btnW, btnH, false)
		c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, plusCharX, plusCharY, "+", 0x55ff55, 0x153f15, true)
	} else {
		px := btnX + btnW/2 - 5
		py := HeaderHeight/2 - 5
		DrawHLine(c.Pixels, c.Stride, px, py+5, 11, mutedTextPixel)
		DrawVLine(c.Pixels, c.Stride, px+5, py, 11, mutedTextPixel)
	}
	c.NewTabHitBox = [4]int{btnX - 2, btnX + btnW + 2, 0, HeaderHeight}

	winBtnW := 36
	settingsBtnX := c.Width - winBtnW*4
	minBtnX := c.Width - winBtnW*3
	maxBtnX := c.Width - winBtnW*2
	closeBtnX := c.Width - winBtnW

	if isMC {
		DrawMinecraftBlock(c.Pixels, c.Stride, settingsBtnX+12, 11, "diamond")
		DrawMinecraftBlock(c.Pixels, c.Stride, minBtnX+12, 11, "gold")
		DrawMinecraftBlock(c.Pixels, c.Stride, maxBtnX+12, 11, "emerald")
		DrawMinecraftBlock(c.Pixels, c.Stride, closeBtnX+12, 11, "redstone")
	} else {
		// One 1px line weight and a 10px box for every icon, all in the
		// muted colour, centred in their 36px slots.
		midY := HeaderHeight / 2
		btnFG := mutedTextPixel
		top := midY - 5

		// settings: two sliders with square knobs
		sx := settingsBtnX + 12
		DrawHLine(c.Pixels, c.Stride, sx, midY-3, 12, btnFG)
		FillRect(c.Pixels, c.Stride, sx+7, midY-5, 3, 5, btnFG)
		DrawHLine(c.Pixels, c.Stride, sx, midY+3, 12, btnFG)
		FillRect(c.Pixels, c.Stride, sx+2, midY+1, 3, 5, btnFG)

		// a short divider between the app's button and the window's
		DrawVLine(c.Pixels, c.Stride, minBtnX, midY-7, 14, headerLinePixel)

		DrawHLine(c.Pixels, c.Stride, minBtnX+13, midY, 10, btnFG)
		DrawRectBorder(c.Pixels, c.Stride, maxBtnX+13, top, 10, 10, btnFG)
		c.drawCross(closeBtnX+13, top, 10, btnFG)
		_ = closeDotPixel
	}

	if hudInfo == "" {
		hudInfo = fmt.Sprintf("%dx%d", c.cols, c.rows)
	}
	hudLen := displayWidth(hudInfo)
	hudX := settingsBtnX - (hudLen * charW) - 16
	if hudX > btnX+btnW+16 {
		if isMC {
			c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, hudX, titleY, hudInfo, 0x55ffff, 0x153f3f, true)
		} else {
			c.fontEngine.DrawString(c.Pixels, c.Stride, hudX, titleY, hudInfo, mutedTextPixel, headerBGPixel, false)
		}
	}

}

// renderFlatTabs draws the tab strip for every theme but Minecraft and
// returns the x just past the last tab.
//
// Each tab is as wide as its label. The active one sits on a raised,
// rounded surface with a cursor-coloured block before its label, the mark
// from the logo; the others are muted, with a faint block. Switching tabs
// only changes colours, so nothing moves.
func (c *Canvas) renderFlatTabs(th *terminal.Theme, tabs []TabInfo, avail int) int {
	charW := c.fontEngine.CharWidth()
	charH := c.fontEngine.CharHeight()
	headerBG := th.HeaderBG.ToPixel()
	fg := th.FG.ToPixel()
	muted := th.MutedText.ToPixel()
	surface := mixPixel(headerBG, fg, 0.075)
	if !th.IsDark {
		surface = mixPixel(headerBG, fg, 0.06)
	}

	const (
		padL   = 10 // edge to the cursor block
		markW  = 5  // the cursor block
		markG  = 8  // block to label
		closeG = 12 // label to the cross
		closeW = 7
		padR   = 10
		gap    = 2
		tabTop = 5
	)
	chrome := padL + markW + markG + closeG + closeW + padR
	n := max(len(tabs), 1)
	maxW := min(240, (avail-gap*n)/n)
	maxChars := max(3, (maxW-chrome)/charW)

	x := 8
	textY := max(0, (HeaderHeight-charH)/2)
	midY := HeaderHeight / 2
	for _, tab := range tabs {
		label := truncateString(tabLabel(tab.Title), maxChars, "…")
		w := max(chrome+displayWidth(label)*charW, 84)

		bg, textPix, crossPix := headerBG, muted, mixPixel(headerBG, muted, 0.5)
		markPix := mixPixel(headerBG, muted, 0.35)
		if tab.Active {
			bg, textPix, crossPix, markPix = surface, fg, muted, th.Cursor.ToPixel()
			c.fillRoundRect(x, tabTop, w, HeaderHeight-tabTop*2, 6, surface)
		}
		FillRect(c.Pixels, c.Stride, x+padL, midY-6, markW, 12, markPix)
		tx := x + padL + markW + markG
		c.fontEngine.DrawString(c.Pixels, c.Stride, tx, textY, label, textPix, bg, false)
		cx := x + w - padR - closeW
		c.drawCross(cx, midY-closeW/2, closeW, crossPix)

		c.TabHitBoxes = append(c.TabHitBoxes, TabHitBox{
			ID:        tab.ID,
			StartX:    x,
			EndX:      x + w,
			CloseX:    cx - 5,
			CloseEndX: cx + closeW + 5,
		})
		x += w + gap
	}
	return x
}

// fillRoundRect fills a rectangle with corners of radius r, blending the
// corner edges into what is already there so they come out smooth.
func (c *Canvas) fillRoundRect(x, y, w, h, r int, pixel uint32) {
	if w <= 0 || h <= 0 {
		return
	}
	r = min(r, w/2, h/2)
	FillRect(c.Pixels, c.Stride, x+r, y, w-2*r, h, pixel)
	FillRect(c.Pixels, c.Stride, x, y+r, r, h-2*r, pixel)
	FillRect(c.Pixels, c.Stride, x+w-r, y+r, r, h-2*r, pixel)
	rf := float64(r)
	for dy := 0; dy < r; dy++ {
		for dx := 0; dx < r; dx++ {
			// distance from this pixel's centre to the corner circle's centre
			ddx, ddy := rf-float64(dx)-0.5, rf-float64(dy)-0.5
			cov := rf + 0.5 - math.Sqrt(ddx*ddx+ddy*ddy)
			if cov <= 0 {
				continue
			}
			cov = min(cov, 1)
			c.blendPixel(x+dx, y+dy, pixel, cov)
			c.blendPixel(x+w-1-dx, y+dy, pixel, cov)
			c.blendPixel(x+dx, y+h-1-dy, pixel, cov)
			c.blendPixel(x+w-1-dx, y+h-1-dy, pixel, cov)
		}
	}
}

// blendPixel mixes pixel over what is at (x, y) with coverage a.
func (c *Canvas) blendPixel(x, y int, pixel uint32, a float64) {
	if x < 0 || x >= c.Width || y < 0 || y >= c.Height {
		return
	}
	p := y*c.Stride + x*4
	under := uint32(c.Pixels[p+2])<<16 | uint32(c.Pixels[p+1])<<8 | uint32(c.Pixels[p])
	c.setPixel(x, y, mixPixel(under, pixel, a))
}

// tabLabel shortens a shell title like "user@host: ~/src/terrat" to the
// last folder ("terrat"); other titles are kept as they are.
func tabLabel(title string) string {
	if title == "" {
		return "bash"
	}
	i := strings.Index(title, ": ")
	if i <= 0 || !strings.Contains(title[:i], "@") {
		return title
	}
	path := strings.TrimSpace(title[i+2:])
	if path == "~" || path == "/" || path == "" {
		return path
	}
	path = strings.TrimSuffix(path, "/")
	if j := strings.LastIndex(path, "/"); j >= 0 {
		path = path[j+1:]
	}
	return path
}

// mixPixel blends two 0xRRGGBB pixels; t=0 gives a, t=1 gives b.
func mixPixel(a, b uint32, t float64) uint32 {
	ch := func(sh uint) uint32 {
		x, y := float64((a>>sh)&0xff), float64((b>>sh)&0xff)
		return uint32(x+(y-x)*t+0.5) << sh
	}
	return 0xff000000 | ch(16) | ch(8) | ch(0)
}

// drawCross draws a size x size "×" with 1px diagonal strokes.
func (c *Canvas) drawCross(x, y, size int, pixel uint32) {
	for i := 0; i < size; i++ {
		c.setPixel(x+i, y+i, pixel)
		c.setPixel(x+size-1-i, y+i, pixel)
	}
}

// RenderPane draws one terminal grid into the view's rectangle.
func (c *Canvas) RenderPane(term *terminal.Terminal, v PaneView, cursorBlink bool, searchMatches []SearchMatch, activeSearchIdx int, hoveredURL *URLRange, ghostText string, diag *DiagnosticInfo) {
	// Read the DECSCUSR style before taking the read lock: CursorStyle
	// locks itself, and a recursive read lock can deadlock behind a
	// queued writer. A style change racing this frame lands next frame.
	cursorStyle := term.CursorStyle()
	term.RLock()
	defer term.RUnlock()

	charW := c.fontEngine.CharWidth()
	charH := c.fontEngine.CharHeight()
	baseline := c.fontEngine.Baseline()
	th := term.ThemeLocked()
	defaultBGPixel := th.BG.ToPixel()
	isMC := (th.ID == "minecraft")

	cols := max(v.W/charW, 1)
	rows := max(v.H/charH, 1)

	gridStartY := v.Y
	gridStartX := v.X
	curX, curY, curVis := term.CursorLocked()
	// The focused pane of a focused window shows the DECSCUSR shape,
	// blinking only when the style blinks (a steady style ignores the
	// app's blink phase). An unfocused pane or window shows a hollow
	// block instead, steady.
	shape := cursorShapeOf(cursorStyle)
	cursorFocused := v.Focused && !c.windowUnfocused
	cursorOn := curVis && cursorFocused && (!cursorStyle.Blinking() || cursorBlink)
	blockCursor := cursorOn && shape == cursorShapeBlock
	hollowCursor := curVis && !cursorFocused
	overlayCursor := hollowCursor || (cursorOn && shape != cursorShapeBlock)
	cursorHandled := false // an RTL caret already drew this frame's cursor
	textBlinkOn := c.textBlinkOn(cursorBlink)
	renderCurX := curX
	if renderCurX >= cols && cols > 0 {
		renderCurX = cols - 1
	}
	scrollOff := term.ScrollOffLocked()
	effectiveCurY := curY
	if scrollOff > 0 {
		effectiveCurY = curY + scrollOff
	}

	var highlights []byte
	if len(searchMatches) > 0 {
		needed := cols * rows
		if cap(c.searchHighlights) < needed {
			c.searchHighlights = make([]byte, needed)
		} else {
			c.searchHighlights = c.searchHighlights[:needed]
			clear(c.searchHighlights)
		}
		highlights = c.searchHighlights

		sbLen := 0
		if !term.IsAltLocked() {
			sbLen = term.ScrollbackLenLocked()
		}
		scrollOff := term.ScrollOffLocked()
		for i, match := range searchMatches {
			y := match.Row - sbLen + scrollOff
			if y < 0 || y >= rows {
				continue
			}
			for x := max(0, match.StartCol); x <= min(cols-1, match.EndCol); x++ {
				idx := y*cols + x
				if i == activeSearchIdx {
					highlights[idx] = 2
				} else if highlights[idx] == 0 {
					highlights[idx] = 1
				}
			}
		}
	}

	if v.Focused {
		c.arabicRuns = c.arabicRuns[:0]
	}
	for y := 0; y < rows; y++ {
		cellY := gridStartY + (y * charH)

		// One pass over the row decides what is drawn as a unit: shaped
		// RTL runs (Arabic with embedded Latin, numbers and punctuation),
		// multi-cell emoji sequences, and programming ligatures. The cell
		// loop below then paints backgrounds and ordinary glyphs, and the
		// RTL runs are shaped over the top.
		rowRunes := make([]rune, cols)
		hasArabic := false
		for x := 0; x < cols; x++ {
			rowRunes[x] = term.GetCellLocked(x, y).Char
			if arabicRune(rowRunes[x]) {
				hasArabic = true
			}
		}
		var arabic *arabicRenderer
		var spans []rtlSpan
		if hasArabic {
			arabic = c.fontEngine.arabicRenderer()
			if arabic != nil {
				spans = rtlSpans(rowRunes, arabic.hasGlyph)
			}
		}
		inRTL := func(x int) bool {
			for _, span := range spans {
				if x >= span.start && x < span.end {
					return true
				}
			}
			return false
		}
		emojiSpans := c.emojiSpans(term, y, cols, inRTL)
		ligSpans := c.ligatureSpans(term, y, cols, y, highlights, renderCurX, effectiveCurY, curVis && cursorFocused && y == effectiveCurY, hoveredURL, inRTL, emojiSpans)

		for x := 0; x < cols; x++ {
			cell := term.GetCellLocked(x, y)
			cellX := gridStartX + (x * charW)

			if cell.Continuation {
				if x == renderCurX && y == effectiveCurY && effectiveCurY < rows && blockCursor {
					if isMC {
						DrawRectBorder(c.Pixels, c.Stride, cellX, cellY, charW, charH, 0x000000)
						FillRect(c.Pixels, c.Stride, cellX+1, cellY+1, charW-2, charH-2, 0x55ffff)
					} else {
						FillRect(c.Pixels, c.Stride, cellX, cellY, charW, charH, th.Cursor.ToPixel())
					}
				}
				continue
			}

			fg, bg := resolveCellColors(cell, th)

			var highlight byte
			if len(highlights) > 0 {
				highlight = highlights[y*cols+x]
			}
			isSearchMatch := highlight != 0
			isActiveSearchMatch := highlight == 2

			if isSearchMatch {
				if isActiveSearchMatch {
					bg = terminal.Color(0x9ece6a)
					fg = terminal.Color(0x15161e)
				} else {
					bg = terminal.Color(0xe0af68)
					fg = terminal.Color(0x15161e)
				}
			}

			selected := term.IsSelectedLocked(x, y)
			if selected {
				bg = th.SelectionBG
				fg = th.SelectionFG
			}

			// isCursor is the solid block cursor, which swaps the cell's
			// colours below; bar, underline and hollow cursors are an
			// overlay after the grid, so the glyph keeps its colours.
			isCursor := (x == renderCurX && y == effectiveCurY && effectiveCurY < rows && blockCursor)
			overridden := isSearchMatch || selected
			// Blink hides the glyph and its decorations in the off phase;
			// a block cursor on the cell reveals it. Dim blends the
			// foreground toward the background, unless selection or search
			// recoloured the cell.
			hidden := cell.Blink && !textBlinkOn && !isCursor
			dimmed := cell.Dim && !overridden && !isCursor
			hover := (hoveredURL != nil && y == hoveredURL.Row && x >= hoveredURL.StartCol && x <= hoveredURL.EndCol) || c.linkHovered(cell)
			_, inEmoji := emojiSpans[x]
			_, inLig := ligSpans[x]
			if isCursor {
				if isMC && !inRTL(x) && !inEmoji && !inLig {
					curW := charW
					if cell.Wide {
						curW = 2 * charW
					}
					DrawRectBorder(c.Pixels, c.Stride, cellX, cellY, curW, charH, 0x000000)
					FillRect(c.Pixels, c.Stride, cellX+1, cellY+1, curW-2, charH-2, 0x55ffff)
					DrawHLine(c.Pixels, c.Stride, cellX+1, cellY+1, curW-2, 0xaaffff)
					DrawVLine(c.Pixels, c.Stride, cellX+1, cellY+1, charH-2, 0xaaffff)
					DrawHLine(c.Pixels, c.Stride, cellX+1, cellY+charH-2, curW-2, 0x008888)
					DrawVLine(c.Pixels, c.Stride, cellX+curW-2, cellY+1, charH-2, 0x008888)
					fgPixel := uint32(0x000000)
					bgPixel := uint32(0x55ffff)
					char := cell.Char
					if char == 0 {
						char = ' '
					}
					if char != ' ' {
						mask := c.fontEngine.GetClusterGlyph(char, cell.ExtraRunes(), cell.Bold, cell.Wide)
						if cell.Italic {
							mask = c.fontEngine.ItalicMask(mask)
						}
						DrawGlyphBlit(c.Pixels, c.Stride, cellX, cellY, mask, fgPixel, bgPixel, false, baseline)
					}
					c.drawDecorations(cellX, cellY, curW, x*charW, cell, fgPixel, hover)
					if cell.Wide {
						x++
					}
					continue
				} else {
					fg, bg = bg, th.Cursor
				}
			}

			fgPixel := fg.ToPixel()
			bgPixel := bg.ToPixel()
			if dimmed {
				fgPixel = dimPixel(fgPixel, bgPixel)
			}
			if hidden {
				fgPixel = bgPixel
			}

			char := cell.Char
			if char == 0 {
				char = ' '
			}

			if inRTL(x) {
				// Drawn as a shaped run after this row's cells.
				FillRect(c.Pixels, c.Stride, cellX, cellY, charW, charH, bgPixel)
				continue
			}
			if span, ok := emojiSpans[x]; ok {
				// One joined emoji over the cells its components occupy;
				// selection or cursor on any component recolours the
				// background of the whole sequence.
				spanHover, spanOverridden, spanCursor := hover, overridden, isCursor
				for col := x; col < span.end; col++ {
					if term.IsSelectedLocked(col, y) {
						bg, fg = th.SelectionBG, th.SelectionFG
						spanOverridden = true
					}
					if col == renderCurX && y == effectiveCurY && blockCursor {
						bg = th.Cursor
						spanCursor = true
					}
					if (hoveredURL != nil && y == hoveredURL.Row && col >= hoveredURL.StartCol && col <= hoveredURL.EndCol) ||
						c.linkHovered(term.GetCellLocked(col, y)) {
						spanHover = true
					}
				}
				spanFG, spanBG := fg.ToPixel(), bg.ToPixel()
				spanDimmed := cell.Dim && !spanOverridden && !spanCursor
				if spanDimmed {
					spanFG = dimPixel(spanFG, spanBG)
				}
				FillRect(c.Pixels, c.Stride, cellX, cellY, (span.end-x)*charW, charH, spanBG)
				if !(cell.Blink && !textBlinkOn && !spanCursor) {
					mask := span.mask
					if cell.Italic {
						mask = c.fontEngine.ItalicMask(mask)
					}
					DrawGlyphBlit(c.Pixels, c.Stride, cellX, cellY, mask, spanFG, spanBG, false, baseline)
					if spanDimmed {
						// Colour glyphs ignore the foreground; dim the
						// composited result toward the background.
						c.blendRectToward(cellX, cellY, 2*charW, charH, spanBG, 0.5)
					}
					c.drawDecorations(cellX, cellY, (span.end-x)*charW, x*charW, cell, spanFG, spanHover)
				}
				x = span.end - 1
				continue
			}
			if span, ok := ligSpans[x]; ok {
				DrawGlyphBlit(c.Pixels, c.Stride, cellX, cellY, span.mask, fgPixel, bgPixel, false, baseline)
				x = span.end - 1
				continue
			}

			if char == ' ' && len(cell.ExtraRunes()) == 0 && !isCursor && underlineStyleOf(cell) == terminal.UnderlineStyleNone && !cell.Strikethrough && !hover && !isSearchMatch {
				if bg != th.BG {
					FillRect(c.Pixels, c.Stride, cellX, cellY, charW, charH, bgPixel)
				}
				continue
			}

			mask := c.fontEngine.GetClusterGlyph(char, cell.ExtraRunes(), cell.Bold, cell.Wide)
			// An emoji-presentation or keycap cluster in a single column
			// (❤️, 1️⃣) borrows the next cell when it is empty and
			// unstyled, instead of shrinking to half height.
			if !cell.Wide && mask.RGBA != nil && x+1 < cols && !isCursor {
				next := term.GetCellLocked(x+1, y)
				if (next.Char == 0 || next.Char == ' ') && !next.Inverse && !next.Underline &&
					!next.Strikethrough && next.Link == nil &&
					!term.IsSelectedLocked(x+1, y) &&
					(len(highlights) == 0 || highlights[y*cols+x+1] == 0) &&
					!(y == effectiveCurY && curVis && x+1 == renderCurX) {
					text := string(char)
					for _, m := range cell.ExtraRunes() {
						if !isInvisibleFormat(m) {
							text += string(m)
						}
					}
					if wide := c.fontEngine.GetEmojiSequenceMask(text, 2); wide != nil {
						FillRect(c.Pixels, c.Stride, cellX, cellY, 2*charW, charH, bgPixel)
						if !hidden {
							if cell.Italic {
								wide = c.fontEngine.ItalicMask(wide)
							}
							DrawGlyphBlit(c.Pixels, c.Stride, cellX, cellY, wide, fgPixel, bgPixel, false, baseline)
							if dimmed {
								c.blendRectToward(cellX, cellY, 2*charW, charH, bgPixel, 0.5)
							}
							c.drawDecorations(cellX, cellY, 2*charW, x*charW, cell, fgPixel, hover)
						}
						x++
						continue
					}
				}
			}
			cellW := charW
			if cell.Wide {
				cellW = 2 * charW
			}
			switch {
			case hidden && mask.RGBA != nil:
				// A colour glyph ignores the foreground, so hiding it
				// means painting the background only.
				FillRect(c.Pixels, c.Stride, cellX, cellY, cellW, charH, bgPixel)
			case hidden && isMC && bg == th.BG && !overridden:
				// Leave the pattern showing through.
			default:
				if cell.Italic && !hidden {
					mask = c.fontEngine.ItalicMask(mask)
				}
				if isMC && bg == th.BG && !isSearchMatch && !selected {
					DrawGlyphBlitTransparent(c.Pixels, c.Stride, cellX, cellY, mask, fgPixel, false, baseline)
				} else {
					DrawGlyphBlit(c.Pixels, c.Stride, cellX, cellY, mask, fgPixel, bgPixel, false, baseline)
				}
				if dimmed && mask.RGBA != nil {
					c.blendRectToward(cellX, cellY, cellW, charH, bgPixel, 0.5)
				}
				if !hidden {
					c.drawDecorations(cellX, cellY, cellW, x*charW, cell, fgPixel, hover)
				}
			}
			if cell.Wide {
				x++
			}
		}
		if arabic != nil {
			for _, span := range spans {
				start, x := span.start, span.end
				var rs []rune
				// rcol maps each rune of rs to its grid column; a cell may
				// carry attached zero-width marks (ZWNJ, harakat, accents
				// on embedded Latin) after its base rune. Invisible format
				// controls are dropped here and neutralized again in the
				// shaper, so they can never reorder the run.
				var rcol []int
				for col := start; col < x; col++ {
					cur := term.GetCellLocked(col, y)
					if cur.Continuation {
						continue
					}
					r := cur.Char
					if r == 0 {
						r = ' '
					}
					rs = append(rs, r)
					rcol = append(rcol, col)
					for _, m := range cur.ExtraRunes() {
						if isInvisibleFormat(m) {
							continue
						}
						rs = append(rs, m)
						rcol = append(rcol, col)
					}
				}
				text := string(rs)
				arabicSize := c.fontEngine.FontSize()
				arabicBaseline := baseline - arabic.baselineLift(arabicSize)
				logicalWidth := (x - start) * charW
				drawWidth := logicalWidth
				// Borrow only unstyled empty cells; never cover other text or
				// a cursor belonging to a different location.
				moveCursor := false
				// When the cursor sits on the empty cell right after the run, show
				// it as a caret at the visual end of the RTL text (its left edge)
				// instead of leaving a block far away at the logical column.
				endCaret := false
				if y == effectiveCurY && curVis && cursorFocused && x == renderCurX && x < cols && !isMC {
					cc := term.GetCellLocked(x, y)
					endCaret = (cc.Char == 0 || cc.Char == ' ') && !cc.Inverse && !cc.Underline &&
						((cc.BG == 0 && cc.BGKind == terminal.ColorKindDefault) || cc.BG == terminal.ColorDefaultBG || cc.BG == th.BG)
				}
				if !isMC && x < cols {
					naturalWidth := arabic.naturalWidth(text, arabicSize)
					if naturalWidth > logicalWidth {
						cursorAfter := y == effectiveCurY && curVis && cursorFocused && x == renderCurX && !endCaret
						last := start + (naturalWidth+charW-1)/charW
						if cursorAfter {
							last++
						}
						safe := last <= cols
						for col := x; safe && col < last; col++ {
							next := term.GetCellLocked(col, y)
							if (next.Char != 0 && next.Char != ' ') ||
								((next.BG != 0 || next.BGKind != terminal.ColorKindDefault) && next.BG != terminal.ColorDefaultBG && next.BG != th.BG) ||
								next.Inverse || next.Underline || term.IsSelectedLocked(col, y) ||
								(len(highlights) > 0 && highlights[y*cols+col] != 0) ||
								(y == effectiveCurY && curVis && col == renderCurX && !cursorAfter && !endCaret) {
								safe = false
							}
						}
						if safe {
							drawWidth = naturalWidth
							moveCursor = cursorAfter
						}
					}
				}
				if endCaret {
					// Erase the block the generic cell loop drew at the logical column.
					FillRect(c.Pixels, c.Stride, gridStartX+x*charW, cellY, charW, charH, th.BG.ToPixel())
				}
				if moveCursor {
					// The logical cursor was painted in the first borrowed cell.
					// Clear it before drawing the wider run and repaint it below.
					FillRect(c.Pixels, c.Stride, gridStartX+x*charW, cellY, charW, charH, th.BG.ToPixel())
				}
				mask := arabic.shape(text, drawWidth, charH, arabicBaseline, arabicSize)
				// Translate rune-index clusters into column offsets. A glyph
				// covering several runes (lam-alef, base plus harakat) maps
				// to the whole span of columns it covers.
				clusterCols := make([]int, len(mask.Clusters))
				clusterEndCols := make([]int, len(mask.Clusters))
				for i, cl := range mask.Clusters {
					if cl >= 0 && cl < len(rcol) {
						clusterCols[i] = rcol[cl] - start
						endRune := len(rs)
						if i < len(mask.ClusterEnds) && mask.ClusterEnds[i] > cl {
							endRune = min(mask.ClusterEnds[i], len(rs))
						}
						if endRune < len(rcol) {
							clusterEndCols[i] = rcol[endRune] - start
						} else {
							clusterEndCols[i] = x - start
						}
						if clusterEndCols[i] <= clusterCols[i] {
							clusterEndCols[i] = clusterCols[i] + 1
						}
					} else {
						clusterCols[i] = -1
						clusterEndCols[i] = -1
					}
				}
				if v.Focused {
					c.arabicRuns = append(c.arabicRuns, arabicVisualRun{
						row: y, pixelX: gridStartX + start*charW, start: start,
						logicalWidth: logicalWidth,
						clusters:     clusterCols, clusterEnds: clusterEndCols,
					})
				}
				// Gap pixels (spaces, padding) take the nearest cluster's
				// attributes so selection and search backgrounds stay
				// continuous across the run instead of showing holes.
				nearest := make([]int, len(mask.Clusters))
				last := -1
				for i, cl := range mask.Clusters {
					if cl >= 0 {
						last = i
					}
					nearest[i] = last
				}
				last = -1
				for i := len(mask.Clusters) - 1; i >= 0; i-- {
					if mask.Clusters[i] >= 0 {
						last = i
					}
					if nearest[i] < 0 || (last >= 0 && last-i < i-nearest[i]) {
						nearest[i] = last
					}
				}
				// Resolve each shaped pixel column's style once: the cell
				// its cluster belongs to, with search, selection and the
				// block cursor applied to any column the glyph covers (a
				// ligature cannot be half selected or half under the
				// cursor), plus dim, blink and hover.
				type colStyle struct {
					fgP, bgP uint32
					decoCell terminal.Cell
					hover    bool
					hidden   bool
					ok       bool
				}
				styles := make([]colStyle, len(mask.Clusters))
				for px := range mask.Clusters {
					src := nearest[px]
					if src < 0 {
						continue
					}
					cluster := mask.Clusters[src]
					if cluster < 0 || cluster >= len(rs) {
						continue
					}
					endRune := len(rs)
					if src < len(mask.ClusterEnds) && mask.ClusterEnds[src] > cluster {
						endRune = min(mask.ClusterEnds[src], len(rs))
					}
					col := rcol[cluster]
					shapedCell := term.GetCellLocked(col, y)
					fg, bg := resolveCellColors(shapedCell, th)
					st := colStyle{decoCell: shapedCell, ok: true}
					overridden, cursorHere := false, false
					anyDim, anyBlink := shapedCell.Dim, shapedCell.Blink
					for ri := cluster; ri < endRune; ri++ {
						c2 := rcol[ri]
						cell2 := term.GetCellLocked(c2, y)
						anyDim = anyDim || cell2.Dim
						anyBlink = anyBlink || cell2.Blink
						if underlineStyleOf(st.decoCell) == terminal.UnderlineStyleNone &&
							(underlineStyleOf(cell2) != terminal.UnderlineStyleNone || cell2.Strikethrough) {
							st.decoCell = cell2
						}
						if len(highlights) != 0 && highlights[y*cols+c2] != 0 {
							bg = terminal.Color(0xe0af68)
							if highlights[y*cols+c2] == 2 {
								bg = terminal.Color(0x9ece6a)
							}
							fg = terminal.Color(0x15161e)
							overridden = true
						}
						if term.IsSelectedLocked(c2, y) {
							fg, bg = th.SelectionFG, th.SelectionBG
							overridden = true
						}
						if c2 == renderCurX && y == effectiveCurY && blockCursor {
							fg, bg = bg, th.Cursor
							cursorHere = true
						}
						if (hoveredURL != nil && y == hoveredURL.Row && c2 >= hoveredURL.StartCol && c2 <= hoveredURL.EndCol) ||
							c.linkHovered(cell2) {
							st.hover = true
						}
					}
					st.fgP, st.bgP = fg.ToPixel(), bg.ToPixel()
					if anyDim && !overridden && !cursorHere {
						st.fgP = dimPixel(st.fgP, st.bgP)
					}
					st.hidden = anyBlink && !textBlinkOn && !cursorHere
					if st.hidden {
						st.fgP = st.bgP
					}
					styles[px] = st
				}
				// Italic shears the whole shaped run (per-glyph shear would
				// break the joins), keyed on its first real character.
				italicRun := false
				for col := start; col < x; col++ {
					cc := term.GetCellLocked(col, y)
					if !cc.Continuation && cc.Char != 0 && cc.Char != ' ' {
						italicRun = cc.Italic
						break
					}
				}
				loPx, hiPx := 0, mask.Width
				if italicRun {
					for py := 0; py < charH; py++ {
						loPx = min(loPx, italicShift(py, baseline))
						hiPx = max(hiPx, mask.Width+italicShift(py, baseline))
					}
				}
				for py := 0; py < charH; py++ {
					shift := 0
					if italicRun {
						shift = italicShift(py, baseline)
					}
					for destPx := loPx; destPx < hiPx; destPx++ {
						srcPx := destPx - shift
						if len(styles) == 0 {
							break
						}
						st := styles[min(max(srcPx, 0), len(styles)-1)]
						if !st.ok {
							continue
						}
						alpha := 0
						if srcPx >= 0 && srcPx < mask.Width {
							alpha = int(mask.Alpha[py*mask.Width+srcPx])
						}
						screenX := gridStartX + start*charW + destPx
						if screenX < 0 || screenX >= c.Width {
							continue
						}
						off := (cellY+py)*c.Stride + screenX*4
						if off < 0 || off+3 >= len(c.Pixels) {
							continue
						}
						inv := 255 - alpha
						for channel := 0; channel < 3; channel++ {
							c.Pixels[off+channel] = byte((int(byte(st.fgP>>(8*channel)))*alpha + int(byte(st.bgP>>(8*channel)))*inv) / 255)
						}
						c.Pixels[off+3] = 255
					}
				}
				// Decorations follow the cluster mapping, so a partly
				// underlined run underlines exactly its glyphs, in the
				// style and colour of the cell each column belongs to.
				for px := range mask.Clusters {
					st := styles[px]
					if !st.ok || st.hidden {
						continue
					}
					c.drawDecorationColumn(gridStartX+start*charW+px, cellY, start*charW+px, st.decoCell, st.fgP, st.hover)
				}
				if endCaret && cursorOn {
					const caretW = 2
					caretX := gridStartX + start*charW - caretW
					if start == 0 {
						caretX = gridStartX
					}
					FillRect(c.Pixels, c.Stride, caretX, cellY, caretW, charH, th.Cursor.ToPixel())
					cursorHandled = true
				}
				if moveCursor && cursorOn {
					mx := gridStartX + start*charW + drawWidth
					if shape == cursorShapeBlock {
						FillRect(c.Pixels, c.Stride, mx, cellY, charW, charH, th.Cursor.ToPixel())
					} else {
						c.drawCursorOverlay(mx, cellY, charW, charH, shape, false, th.Cursor.ToPixel())
					}
					cursorHandled = true
				}
			}
		}
	}

	if ghostText != "" && !term.IsAltLocked() && scrollOff == 0 && effectiveCurY >= 0 && effectiveCurY < rows {
		ghostY := gridStartY + (effectiveCurY * charH)
		ghostFGPixel := th.MutedText.ToPixel()
		ghostBGPixel := defaultBGPixel

		gx := curX
		for _, cluster := range graphemeClusters(ghostText) {
			w := clusterWidth(cluster)
			if w == 0 {
				continue
			}
			if gx+w > cols {
				break
			}
			empty := true
			for col := gx; col < gx+w; col++ {
				cell := term.GetCellLocked(col, effectiveCurY)
				if cell.Char != 0 && cell.Char != ' ' {
					empty = false
				}
			}
			if !empty {
				break
			}
			cellX := gridStartX + (gx * charW)
			crs := []rune(cluster)
			var mask *GlyphMask
			if arabicRune(crs[0]) {
				if a := c.fontEngine.arabicRenderer(); a != nil {
					mask = a.shape(cluster, w*charW, charH, baseline-a.baselineLift(c.fontEngine.FontSize()), c.fontEngine.FontSize())
				}
			}
			if mask == nil {
				mask = c.fontEngine.GetClusterGlyph(crs[0], crs[1:], false, w == 2)
			}
			DrawGlyphBlit(c.Pixels, c.Stride, cellX, ghostY, mask, ghostFGPixel, ghostBGPixel, false, baseline)
			gx += w
		}
	}

	// Bar, underline and hollow cursors overlay the drawn cell (after
	// ghost text, which would otherwise paint over the bar).
	if overlayCursor && !cursorHandled && effectiveCurY >= 0 && effectiveCurY < rows {
		curW := charW
		if term.GetCellLocked(renderCurX, effectiveCurY).Wide {
			curW = 2 * charW
		}
		c.drawCursorOverlay(gridStartX+renderCurX*charW, gridStartY+effectiveCurY*charH,
			curW, charH, shape, hollowCursor, th.Cursor.ToPixel())
	}

	if diag != nil && !term.IsAltLocked() && scrollOff == 0 && effectiveCurY >= 0 && effectiveCurY < rows {
		diagMsg := "💡 " + diag.Message
		if diag.Suggestion != "" {
			diagMsg += "  •  " + diag.Suggestion
		}
		if diag.QuickFix != "" {
			diagMsg += "  [Alt+Enter to fix]"
		}

		tipPadX := 10
		tipPadY := 4

		tipW := displayWidth(diagMsg)*charW + tipPadX*2
		tipH := charH + tipPadY*2

		if tipW > v.W+2 {
			tipW = v.W + 2
		}

		tipX := gridStartX + (curX * charW)
		if tipX+tipW > v.X+v.W {
			tipX = v.X + v.W - tipW
		}
		if tipX < gridStartX {
			tipX = gridStartX
		}

		tipY := gridStartY + ((effectiveCurY + 1) * charH) + 4
		if tipY+tipH > v.Y+v.H {
			tipY = gridStartY + ((effectiveCurY - 1) * charH) - 4
		}

		tipBGPix := th.HeaderBG.ToPixel()
		tipBorderPix := th.MinDot.ToPixel()
		if diag.IsError {
			tipBorderPix = th.CloseDot.ToPixel()
		}

		FillRect(c.Pixels, c.Stride, tipX, tipY, tipW, tipH, tipBGPix)
		DrawRectBorder(c.Pixels, c.Stride, tipX, tipY, tipW, tipH, tipBorderPix)

		textY := tipY + tipPadY
		c.fontEngine.DrawString(c.Pixels, c.Stride, tipX+tipPadX, textY, diagMsg, tipBorderPix, tipBGPix, true)
	}

	maxScroll := term.ScrollbackLenLocked()
	if maxScroll > 0 {
		trackY := v.TrackY
		trackH := v.TrackH
		if trackH > 24 {
			totalLines := maxScroll + rows
			thumbH := (rows * trackH) / totalLines
			if thumbH < 20 {
				thumbH = 20
			}
			if thumbH > trackH {
				thumbH = trackH
			}
			progress := float64(maxScroll-scrollOff) / float64(maxScroll)
			thumbY := trackY + int(progress*float64(trackH-thumbH))
			thumbW := 5
			thumbX := v.ScrollX

			FillRect(c.Pixels, c.Stride, thumbX, trackY, thumbW, trackH, th.HeaderBG.ToPixel())

			thumbColor := th.MutedText.ToPixel()
			if scrollOff > 0 {
				thumbColor = th.BadgeText.ToPixel()
			}
			FillRect(c.Pixels, c.Stride, thumbX, thumbY, thumbW, thumbH, thumbColor)
		}
	}

}

// cellSpan is a range of columns drawn as one glyph mask: a joined emoji
// sequence or a programming ligature.
type cellSpan struct {
	start, end int
	mask       *GlyphMask
}

// emojiSpans finds multi-cell emoji sequences in a row: ZWJ chains
// (👨‍👩‍👧), skin-tone pairs (👍🏽) and flag pairs (🇮🇷). Each is shaped to
// the single glyph the emoji font provides and drawn in two cells, however
// many columns its components occupy in the grid. When the font has no
// joined glyph the components keep their own cells.
func (c *Canvas) emojiSpans(term *terminal.Terminal, y, cols int, inRTL func(int) bool) map[int]cellSpan {
	spans := make(map[int]cellSpan)
	cellText := func(cell terminal.Cell) string {
		rs := []rune{cell.Char}
		for _, m := range cell.ExtraRunes() {
			if !isInvisibleFormat(m) {
				rs = append(rs, m)
			}
		}
		return string(rs)
	}
	hasZWJ := func(cell terminal.Cell) bool {
		for _, m := range cell.ExtraRunes() {
			if m == '\u200d' {
				return true
			}
		}
		return false
	}
	for x := 0; x < cols; {
		cell := term.GetCellLocked(x, y)
		if inRTL(x) || cell.Continuation {
			x++
			continue
		}
		// Flag: two regional indicators, one cell each.
		if isRegionalIndicator(cell.Char) && x+1 < cols {
			next := term.GetCellLocked(x+1, y)
			if isRegionalIndicator(next.Char) && !next.Continuation {
				text := cellText(cell) + cellText(next)
				if mask := c.fontEngine.GetEmojiSequenceMask(text, 2); mask != nil {
					spans[x] = cellSpan{x, x + 2, mask}
					x += 2
					continue
				}
			}
		}
		// Wide emoji, possibly joined to skin tones and ZWJ components.
		if cell.Wide && isEmojiRune(cell.Char) && x+1 < cols {
			end := x + 2
			text := cellText(cell)
			joined := false
			for end+1 < cols {
				next := term.GetCellLocked(end, y)
				last := term.GetCellLocked(end-2, y)
				if next.Wide && isSkinTone(next.Char) {
					text += cellText(next)
					end += 2
					joined = true
					continue
				}
				if hasZWJ(last) && next.Wide && isEmojiRune(next.Char) {
					text += cellText(next)
					end += 2
					joined = true
					continue
				}
				break
			}
			if joined {
				if mask := c.fontEngine.GetEmojiSequenceMask(text, 2); mask != nil {
					spans[x] = cellSpan{x, end, mask}
					x = end
					continue
				}
			}
			x += 2
			continue
		}
		x++
	}
	return spans
}

// ligatureSpans finds operator sequences the primary font ligates, in
// uniformly styled cells with no cursor, selection, search highlight or URL
// hover on them. Anything else keeps per-cell glyphs, so the grid, cursor
// and selection geometry never move.
func (c *Canvas) ligatureSpans(term *terminal.Terminal, y, cols, row int, highlights []byte, renderCurX, effectiveCurY int, curVis bool, hoveredURL *URLRange, inRTL func(int) bool, emojiSpans map[int]cellSpan) map[int]cellSpan {
	spans := make(map[int]cellSpan)
	memo := make(map[string]*GlyphMask)
	blocked := func(x int) bool {
		if inRTL(x) {
			return true
		}
		for start, span := range emojiSpans {
			if x >= start && x < span.end {
				return true
			}
		}
		return false
	}
	for x := 0; x < cols; {
		cell := term.GetCellLocked(x, y)
		// Styled cells keep per-cell glyphs: a ligature mask has no way
		// to be half dim, italic, blinking, struck through or linked.
		if blocked(x) || cell.Continuation || cell.Wide || cell.Bold || cell.Underline || cell.Inverse ||
			cell.Dim || cell.Italic || cell.Blink || cell.Strikethrough || cell.Link != nil ||
			cell.Char < 0x21 || cell.Char > 0x7e || len(cell.ExtraRunes()) != 0 {
			x++
			continue
		}
		matched := false
		for _, op := range ligatureOperators {
			n := len(op)
			if x+n > cols || rune(op[0]) != cell.Char {
				continue
			}
			ok := true
			for i := 0; i < n; i++ {
				cc := term.GetCellLocked(x+i, y)
				if blocked(x+i) || cc.Char != rune(op[i]) || cc.Continuation || cc.Wide ||
					cc.Bold || cc.Underline || cc.Inverse || cc.Dim || cc.Italic || cc.Blink ||
					cc.Strikethrough || cc.Link != nil || len(cc.ExtraRunes()) != 0 ||
					cc.FG != cell.FG || cc.BG != cell.BG ||
					term.IsSelectedLocked(x+i, y) ||
					(len(highlights) > 0 && highlights[row*cols+x+i] != 0) ||
					(curVis && row == effectiveCurY && x+i == renderCurX) ||
					(hoveredURL != nil && hoveredURL.Row == row && x+i >= hoveredURL.StartCol && x+i <= hoveredURL.EndCol) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			mask, seen := memo[op]
			if !seen {
				mask = c.fontEngine.LigatureMask(op, false)
				memo[op] = mask
			}
			if mask != nil {
				spans[x] = cellSpan{x, x + n, mask}
				x += n
				matched = true
			}
			break
		}
		if !matched {
			x++
		}
	}
	return spans
}

type PrefOption struct {
	ID       string
	Label    string
	Value    string
	IsToggle bool
	Enabled  bool
}

func (c *Canvas) RenderPreferencesModal(th *terminal.Theme, selectedIdx int, options []PrefOption, savedID string) (modalX, modalY, modalW, modalH, rowH int) {
	charW := c.fontEngine.CharWidth()
	charH := c.fontEngine.CharHeight()

	maxChars := 28
	for _, opt := range options {
		l := displayWidth(opt.Label) + 4
		if opt.IsToggle {
			l += 8
		} else if opt.Value != "" {
			l += displayWidth(opt.Value) + 3
		}
		if l > maxChars {
			maxChars = l
		}
	}

	if th.ID == "minecraft" {
		modalW = maxChars*charW + 44
		if modalW < 300 {
			modalW = 300
		}
		rowH = charH + 14
		if rowH < 30 {
			rowH = 30
		}
		headerH := 40
		footerH := 36
		modalH = headerH + 4 + len(options)*rowH + footerH

		if modalW > c.Width-20 {
			modalW = c.Width - 20
		}
		if modalH > c.Height-HeaderHeight-10 {
			modalH = c.Height - HeaderHeight - 10
		}

		modalW = max(1, modalW)
		modalH = max(1, modalH)

		modalX = c.Width - modalW - 12
		if modalX < 6 {
			modalX = 6
		}
		modalY = HeaderHeight + 6

		c.PrefModalBox = [5]int{modalX, modalY, modalW, modalH, rowH}

		FillPattern16x16(c.Pixels, c.Stride, modalX, modalY, modalW, modalH, &mcDirt16x16)

		DrawRectBorder(c.Pixels, c.Stride, modalX, modalY, modalW, modalH, 0x000000)
		DrawRectBorder(c.Pixels, c.Stride, modalX+1, modalY+1, modalW-2, modalH-2, 0x000000)
		DrawHLine(c.Pixels, c.Stride, modalX+2, modalY+2, modalW-4, 0xc6c6c6)
		DrawVLine(c.Pixels, c.Stride, modalX+2, modalY+2, modalH-4, 0xc6c6c6)
		DrawHLine(c.Pixels, c.Stride, modalX+2, modalY+modalH-3, modalW-4, 0x373737)
		DrawVLine(c.Pixels, c.Stride, modalX+modalW-3, modalY+2, modalH-4, 0x373737)

		DrawHLine(c.Pixels, c.Stride, modalX+4, modalY+headerH-2, modalW-8, 0x140e09)
		DrawHLine(c.Pixels, c.Stride, modalX+4, modalY+headerH-1, modalW-8, 0x3e291c)

		title := "Settings"
		titleX := modalX + (modalW-displayWidth(title)*charW)/2
		c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, titleX, modalY+max(0, (headerH-charH)/2), title, 0xffff55, 0x3f3f15, true)

		optStartY := modalY + headerH + 4
		c.prefRange(selectedIdx, len(options), (modalH-headerH-footerH-4)/rowH)
		for i, opt := range options[c.PrefStart : c.PrefStart+c.PrefCount] {
			rowY := optStartY + i*rowH
			isSelected := (i+c.PrefStart == selectedIdx)

			btnX := modalX + 12
			btnW := modalW - 24
			btnH := rowH - 4

			DrawMinecraftButton(c.Pixels, c.Stride, btnX, rowY, btnW, btnH, isSelected)

			textY := rowY + (btnH-charH)/2
			prefix := "  "
			labelColor := uint32(0xe0e0e0)
			labelShadow := uint32(0x383838)

			if isSelected {
				prefix = "> "
				labelColor = 0xffffa0
				labelShadow = 0x3f3f20
			}

			c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, btnX+10, textY, prefix+opt.Label, labelColor, labelShadow, isSelected)

			if opt.IsToggle {
				badge := "[OFF]"
				badgeColor := uint32(0x777777)
				badgeShadow := uint32(0x1f1f1f)
				if opt.Enabled {
					badge = "[ON]"
					badgeColor = uint32(0x55ff55)
					badgeShadow = uint32(0x153f15)
				}
				badgeX := btnX + btnW - (displayWidth(badge) * charW) - 12
				c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, badgeX, textY, badge, badgeColor, badgeShadow, true)
			} else if opt.Value != "" {
				badgeX := btnX + btnW - (displayWidth(opt.Value) * charW) - 12
				c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, badgeX, textY, opt.Value, 0x55ffff, 0x153f3f, true)
			} else if opt.ID == savedID {
				activeBadge := "[SAVED]"
				badgeX := btnX + btnW - (displayWidth(activeBadge) * charW) - 12
				c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, badgeX, textY, activeBadge, 0x55ff55, 0x153f15, true)
			}
		}

		footerY := modalY + modalH - footerH
		DrawHLine(c.Pixels, c.Stride, modalX+4, footerY, modalW-8, 0x140e09)
		DrawHLine(c.Pixels, c.Stride, modalX+4, footerY+1, modalW-8, 0x3e291c)

		hints := "Click/Enter: Toggle  ESC: Close"
		hintsX := modalX + (modalW-displayWidth(hints)*charW)/2
		c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, hintsX, footerY+(footerH-charH)/2, hints, 0xa0a0a0, 0x282828, false)

		return modalX, modalY, modalW, modalH, rowH
	}

	modalW = max(340, maxChars*charW+40)
	rowH = max(34, charH+18)
	headerH := PreferencesHeaderHeight
	footerH := max(34, charH+16)
	modalH = headerH + 4 + len(options)*rowH + 8 + footerH
	modalW = min(modalW, c.Width-20)
	modalH = min(modalH, c.Height-HeaderHeight-10)

	modalW = max(1, modalW)
	modalH = max(1, modalH)
	modalX = max(6, c.Width-modalW-12)
	modalY = HeaderHeight + 6
	c.PrefModalBox = [5]int{modalX, modalY, modalW, modalH, rowH}

	bg := th.BG.ToPixel()
	fg := th.FG.ToPixel()
	line := th.HeaderLine.ToPixel()
	accent := th.Cursor.ToPixel()
	secondary := th.ANSI[7].ToPixel()
	FillRect(c.Pixels, c.Stride, modalX, modalY, modalW, modalH, bg)
	c.fontEngine.DrawString(c.Pixels, c.Stride, modalX+20, modalY+max(0, (headerH-charH)/2), "Settings", fg, bg, true)
	DrawHLine(c.Pixels, c.Stride, modalX+20, modalY+headerH-1, modalW-40, line)

	optStartY := modalY + headerH + 4
	footerY := modalY + modalH - footerH
	c.prefRange(selectedIdx, len(options), (footerY-optStartY)/rowH)
	for i, opt := range options[c.PrefStart : c.PrefStart+c.PrefCount] {
		rowY := optStartY + i*rowH
		if rowY+rowH > footerY {
			break
		}
		rowBG := bg
		if i+c.PrefStart == selectedIdx {
			rowBG = th.HeaderBG.ToPixel()
			FillRect(c.Pixels, c.Stride, modalX+8, rowY+2, modalW-16, rowH-4, rowBG)
			FillRect(c.Pixels, c.Stride, modalX+8, rowY+8, 2, rowH-16, accent)
		}
		if opt.ID == "theme" {
			DrawHLine(c.Pixels, c.Stride, modalX+20, rowY, modalW-40, line)
		}
		textY := rowY + (rowH-charH)/2
		rightX := modalX + modalW - 20
		label := truncateString(opt.Label, max(1, (modalW-132)/charW), "…")
		c.fontEngine.DrawString(c.Pixels, c.Stride, modalX+20, textY, label, fg, rowBG, false)

		switch {
		case opt.ID == "search":
			value := "Open >"
			c.fontEngine.DrawString(c.Pixels, c.Stride, rightX-displayWidth(value)*charW, textY, value, secondary, rowBG, false)
		case opt.IsToggle:
			const switchW, switchH = 28, 14
			x := rightX - switchW
			y := rowY + (rowH-switchH)/2
			track := th.Border.ToPixel()
			knobX := x + 3
			if opt.Enabled {
				track = accent
				knobX = x + switchW - 11
			}
			FillRect(c.Pixels, c.Stride, x, y, switchW, switchH, track)
			knob := fg
			if opt.Enabled {
				knob = bg
			}
			FillRect(c.Pixels, c.Stride, knobX, y+3, 8, 8, knob)
		default:
			value := opt.Value
			if value == "" && opt.ID == savedID {
				value = "Saved"
			}
			value = truncateString(value, max(1, (modalW/2-40)/charW), "…")
			valueX := rightX - (displayWidth(value)+2)*charW
			c.fontEngine.DrawString(c.Pixels, c.Stride, valueX, textY, value, fg, rowBG, false)
			c.fontEngine.DrawString(c.Pixels, c.Stride, rightX-charW, textY, ">", secondary, rowBG, false)
		}
	}

	DrawHLine(c.Pixels, c.Stride, modalX+20, footerY, modalW-40, line)
	hint := "Enter to toggle"
	if selectedIdx >= 0 && selectedIdx < len(options) {
		if options[selectedIdx].ID == "search" {
			hint = "Enter to open"
		} else if !options[selectedIdx].IsToggle {
			hint = "Left/Right to adjust"
		}
	}
	textY := footerY + (footerH-charH)/2
	closeHint := "Esc close"
	if displayWidth(hint)*charW+displayWidth(closeHint)*charW+52 <= modalW {
		c.fontEngine.DrawString(c.Pixels, c.Stride, modalX+20, textY, hint, secondary, bg, false)
	}
	c.fontEngine.DrawString(c.Pixels, c.Stride, modalX+modalW-20-displayWidth(closeHint)*charW, textY, closeHint, secondary, bg, false)
	DrawRectBorder(c.Pixels, c.Stride, modalX, modalY, modalW, modalH, th.Border.ToPixel())

	return modalX, modalY, modalW, modalH, rowH
}

func (c *Canvas) RenderSearchBar(th *terminal.Theme, query string, matchIdx, totalMatches int) (barX, barY, barW, barH int) {
	charW := c.fontEngine.CharWidth()
	charH := c.fontEngine.CharHeight()

	barW = 380
	barH = 34
	if barW > c.Width-40 {
		barW = c.Width - 40
	}

	barW = max(1, barW)
	barX = c.Width - barW - 20
	if barX < 0 {
		barX = 0
	}
	barY = HeaderHeight + 8

	if barY >= c.Height {
		barY = max(0, c.Height-1)
	}

	if barY+barH > c.Height {
		barH = c.Height - barY
	}
	if barH < 1 {
		barH = 1
	}

	barTextY := barY + max(0, (barH-charH)/2)

	if th.ID == "minecraft" {
		FillRect(c.Pixels, c.Stride, barX, barY, barW, barH, 0x141614)
		DrawRectBorder(c.Pixels, c.Stride, barX, barY, barW, barH, 0x000000)
		DrawHLine(c.Pixels, c.Stride, barX+1, barY+1, barW-2, 0x101010)
		DrawVLine(c.Pixels, c.Stride, barX+1, barY+1, barH-2, 0x101010)
		DrawHLine(c.Pixels, c.Stride, barX+1, barY+barH-2, barW-2, 0x555555)
		DrawVLine(c.Pixels, c.Stride, barX+barW-2, barY+1, barH-2, 0x555555)

		prefix := "FIND: "
		c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, barX+12, barTextY, prefix, 0x55ffff, 0x153f3f, true)

		textX := barX + 12 + len(prefix)*charW
		dispQuery := query
		if dispQuery == "" {
			dispQuery = "_"
		}
		maxQueryChars := (barW - (len(prefix)+14)*charW)
		if displayWidth(dispQuery)*charW > maxQueryChars && maxQueryChars > 0 {
			dispQuery = truncateQueryEnd(dispQuery, maxQueryChars/charW)
		}
		c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, textX, barTextY, dispQuery, 0xffffff, 0x3f3f3f, false)

		countStr := fmt.Sprintf("(%d/%d)", matchIdx, totalMatches)
		if totalMatches == 0 && query != "" {
			countStr = "(0/0)"
		} else if query == "" {
			countStr = ""
		}
		if countStr != "" {
			countX := barX + barW - displayWidth(countStr)*charW - 12
			if countX > textX+displayWidth(dispQuery)*charW+8 {
				cntColor := uint32(0x888888)
				if totalMatches > 0 {
					cntColor = 0x55ff55
				}
				c.fontEngine.DrawStringShadow(c.Pixels, c.Stride, countX, barTextY, countStr, cntColor, MinecraftShadow(cntColor), false)
			}
		}

		return barX, barY, barW, barH
	}

	bgPix := th.HeaderBG.ToPixel()
	borderPix := th.Border.ToPixel()

	FillRect(c.Pixels, c.Stride, barX, barY, barW, barH, bgPix)
	DrawRectBorder(c.Pixels, c.Stride, barX, barY, barW, barH, borderPix)

	prefix := "FIND: "
	c.fontEngine.DrawString(c.Pixels, c.Stride, barX+12, barTextY, prefix, th.BadgeText.ToPixel(), bgPix, true)

	textX := barX + 12 + len(prefix)*charW
	dispQuery := query
	if dispQuery == "" {
		dispQuery = "_"
	}
	maxQueryChars := (barW - (len(prefix)+14)*charW)
	if displayWidth(dispQuery)*charW > maxQueryChars && maxQueryChars > 0 {
		dispQuery = truncateQueryEnd(dispQuery, maxQueryChars/charW)
	}
	c.fontEngine.DrawString(c.Pixels, c.Stride, textX, barTextY, dispQuery, th.FG.ToPixel(), bgPix, false)

	countStr := fmt.Sprintf("(%d/%d)", matchIdx, totalMatches)
	if totalMatches == 0 && query != "" {
		countStr = "(0/0)"
	} else if query == "" {
		countStr = ""
	}
	if countStr != "" {
		countX := barX + barW - displayWidth(countStr)*charW - 12
		if countX > textX+displayWidth(dispQuery)*charW+8 {
			cntColor := th.MutedText.ToPixel()
			if totalMatches > 0 {
				cntColor = th.BadgeText.ToPixel()
			}
			c.fontEngine.DrawString(c.Pixels, c.Stride, countX, barTextY, countStr, cntColor, bgPix, false)
		}
	}

	return barX, barY, barW, barH
}

func (c *Canvas) prefRange(index, total, capacity int) {
	c.PrefCount = max(0, min(total, capacity))
	c.PrefStart = max(0, min(total-c.PrefCount, index-c.PrefCount+1))
}
