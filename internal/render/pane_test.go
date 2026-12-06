package render

import (
	"testing"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

func TestRenderPaneStaysInsideItsRect(t *testing.T) {
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(1000, 600)

	v := PaneView{X: 300, Y: 100, W: 20 * fe.CharWidth(), H: 10 * fe.CharHeight(), Focused: true}
	v.ScrollX = v.X + v.W + 1
	v.TrackY, v.TrackH = v.Y, v.H

	term := terminal.New(20, 10)
	_, _ = term.Write([]byte("hello pane\r\n"))
	for i := 0; i < 40; i++ { // fill scrollback so the scrollbar is drawn
		_, _ = term.Write([]byte("line\r\n"))
	}

	const sentinel = 0x7f
	for i := range c.Pixels {
		c.Pixels[i] = sentinel
	}
	c.RenderPane(term, v, true, nil, 0, nil, "ghost", nil)

	// Allowed: the grid rect plus the scrollbar column to its right.
	inside := func(x, y int) bool {
		if x >= v.X && x < v.X+v.W && y >= v.Y && y < v.Y+v.H {
			return true
		}
		return x >= v.ScrollX && x < v.ScrollX+5 && y >= v.TrackY && y < v.TrackY+v.TrackH
	}
	changedInside := false
	for y := 0; y < c.Height; y++ {
		for x := 0; x < c.Width; x++ {
			p := y*c.Stride + x*4
			changed := c.Pixels[p] != sentinel || c.Pixels[p+1] != sentinel || c.Pixels[p+2] != sentinel
			if !changed {
				continue
			}
			if !inside(x, y) {
				t.Fatalf("pixel (%d,%d) outside the pane was drawn", x, y)
			}
			changedInside = true
		}
	}
	if !changedInside {
		t.Fatal("nothing was drawn inside the pane")
	}
}

func TestUnfocusedPaneKeepsFocusedRTLRuns(t *testing.T) {
	fe, err := NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	defer fe.Close()
	c := NewCanvas(fe)
	c.Resize(1000, 600)

	focused := terminal.New(20, 5)
	_, _ = focused.Write([]byte("سلام دنیا"))
	other := terminal.New(20, 5)
	_, _ = other.Write([]byte("plain"))

	vf := PaneView{X: 16, Y: 50, W: 20 * fe.CharWidth(), H: 5 * fe.CharHeight(), Focused: true}
	vo := vf
	vo.X += vf.W + 16
	vo.Focused = false

	c.RenderPane(focused, vf, false, nil, 0, nil, "", nil)
	if len(c.arabicRuns) == 0 {
		t.Skip("font has no Arabic shaping in this environment")
	}
	runs := len(c.arabicRuns)
	c.RenderPane(other, vo, false, nil, 0, nil, "", nil)
	if len(c.arabicRuns) != runs {
		t.Fatalf("rendering an unfocused pane changed RTL runs: %d -> %d", runs, len(c.arabicRuns))
	}
}
