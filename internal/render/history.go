package render

import (
	"strings"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

func (c *Canvas) HostBadge(x, y, w, h int, label string, color terminal.Color) {
	if w < 12 {
		return
	}
	bg := color.ToPixel()
	fg := uint32(0xff10131a)
	if ((bg>>16&255)*299 + (bg>>8&255)*587 + (bg&255)*114) < 135000 {
		fg = 0xffffffff
	}
	FillRect(c.Pixels, c.Stride, x, y, w, h, bg)
	c.fontEngine.DrawString(c.Pixels, c.Stride, x+5, y+2, truncateString(label, max(1, (w-10)/c.fontEngine.CharWidth()), "…"), fg, bg, true)
}

func (c *Canvas) History(th *terminal.Theme, title, help, query string, lines []string, offset, first, last int, progress float64, diff bool) {
	w, h := c.Width, c.Height
	cw, ch := c.fontEngine.CharWidth(), c.fontEngine.CharHeight()
	if w < 48 || h < HeaderHeight+4*ch {
		return
	}
	bg, bar, fg := th.BG.ToPixel(), th.HeaderBG.ToPixel(), th.FG.ToPixel()
	draw := func(y int, s string, color, back uint32, bold bool) {
		c.fontEngine.DrawString(c.Pixels, c.Stride, 16, y, truncateString(s, (w-32)/cw, "…"), color, back, bold)
	}
	FillRect(c.Pixels, c.Stride, 1, HeaderHeight, w-2, h-HeaderHeight-1, bg)
	FillRect(c.Pixels, c.Stride, 1, HeaderHeight, w-2, ch+12, bar)
	draw(HeaderHeight+5, title, th.Cursor.ToPixel(), bar, true)
	y := HeaderHeight + ch + 18
	for i := offset; i < len(lines) && y+ch <= h-ch-30; i++ {
		s := lines[i]
		color, back := fg, bg
		if diff && strings.HasPrefix(s, "+ ") {
			color = 0xff70c497
		}
		if diff && strings.HasPrefix(s, "- ") {
			color = 0xffef7979
		}
		if (i >= first && i <= last) || (query != "" && strings.Contains(strings.ToLower(s), strings.ToLower(query))) {
			color, back = th.SelectionFG.ToPixel(), th.SelectionBG.ToPixel()
			FillRect(c.Pixels, c.Stride, 10, y, w-20, ch, back)
		}
		draw(y, s, color, back, false)
		y += ch
	}
	y = h - ch - 20
	FillRect(c.Pixels, c.Stride, 16, y, w-32, 3, th.HeaderLine.ToPixel())
	x := int(float64(w-32) * progress)
	FillRect(c.Pixels, c.Stride, 16, y, x, 3, th.Cursor.ToPixel())
	FillRect(c.Pixels, c.Stride, 13+x, y-3, 7, 9, th.Cursor.ToPixel())
	draw(h-ch-7, help, th.MutedText.ToPixel(), bg, false)
}
