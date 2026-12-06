package app

import (
	"fmt"
	"os"
	"time"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/platform"
	"github.com/Kouroxsh/Terrat/internal/render"
	"github.com/Kouroxsh/Terrat/internal/terminal"
	"github.com/Kouroxsh/Terrat/internal/welcome"
)

// StartWelcome shows the first-run welcome before the terminal. The shell
// starts behind it as usual, so the terminal is ready when it is revealed.
func (a *App) StartWelcome() {
	w, err := welcome.New(welcome.Options{
		Theme:      a.config.Theme,
		FontSize:   a.config.FontSize,
		Opacity:    a.config.Opacity,
		SystemDark: a.systemIsDark,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "terrat: skipping the welcome: %v\n", err)
		return
	}
	a.welcome = w
	a.welcomeOpacity = -1
}

// renderWelcome draws one frame of the welcome and hands over to the
// terminal once it is finished.
func (a *App) renderWelcome() {
	w := a.welcome
	if r, ok := w.TakeResult(); ok {
		a.applyWelcomeResult(r)
	}

	var snap []byte
	if w.WantsTerminal() {
		a.composeScreen(true)
		if cap(a.welcomeSnap) < len(a.canvas.Pixels) {
			a.welcomeSnap = make([]byte, len(a.canvas.Pixels))
		}
		a.welcomeSnap = a.welcomeSnap[:len(a.canvas.Pixels)]
		copy(a.welcomeSnap, a.canvas.Pixels)
		snap = a.welcomeSnap
	}

	w.Draw(a.canvas.Pixels, a.canvas.Width, a.canvas.Height, snap, time.Now())

	if op := w.Opacity(); op != a.welcomeOpacity {
		a.welcomeOpacity = op
		a.win.SetOpacity(op)
	}
	a.win.Blit(a.canvas.Pixels, a.currentWidth, a.currentHeight)

	if w.Done() {
		w.Close()
		a.welcome = nil
		a.welcomeSnap = nil
		a.win.SetCursorType(platform.CursorDefault)
		a.win.SetOpacity(a.config.Opacity)
	}
}

// applyWelcomeResult applies and saves the picks from the welcome.
func (a *App) applyWelcomeResult(r welcome.Result) {
	a.config.Theme = r.Theme
	a.savedThemeID = r.Theme
	a.activeTheme = terminal.ResolveTheme(r.Theme, a.systemIsDark)
	for _, p := range a.paneByID {
		p.Term.SetTheme(a.activeTheme)
	}

	if r.FontSize != a.fontEngine.FontSize() {
		if err := a.fontEngine.SetFontSize(r.FontSize); err == nil {
			a.charW = a.fontEngine.CharWidth()
			a.charH = a.fontEngine.CharHeight()
			a.canvas.Resize(int(a.currentWidth), int(a.currentHeight))
			a.relayout()
		}
	}
	a.config.FontSize = a.fontEngine.FontSize()
	a.config.Opacity = r.Opacity
	a.config.Welcomed = true
	if err := config.Save(a.config); err != nil {
		fmt.Fprintf(os.Stderr, "terrat: could not save settings: %v\n", err)
	}
}

func resizeCursor(dir int) platform.CursorType {
	switch dir {
	case platform.ResizeTopLeft:
		return platform.CursorResizeTopLeft
	case platform.ResizeTop:
		return platform.CursorResizeTop
	case platform.ResizeTopRight:
		return platform.CursorResizeTopRight
	case platform.ResizeRight:
		return platform.CursorResizeRight
	case platform.ResizeBottomRight:
		return platform.CursorResizeBottomRight
	case platform.ResizeBottom:
		return platform.CursorResizeBottom
	case platform.ResizeBottomLeft:
		return platform.CursorResizeBottomLeft
	case platform.ResizeLeft:
		return platform.CursorResizeLeft
	}
	return platform.CursorDefault
}

// handleWelcomeEvent takes the input while the welcome is showing. It
// reports whether it handled ev, and whether the app should exit.
func (a *App) handleWelcomeEvent(ev platform.Event, pendingEvent *platform.Event, xEventCh <-chan platform.Event) (handled, exit bool) {
	w := a.welcome
	W, H := int(a.currentWidth), int(a.currentHeight)

	switch e := ev.(type) {
	case platform.MotionNotifyEvent:
		last := e
	drain:
		for {
			select {
			case next, ok := <-xEventCh:
				if !ok {
					return true, true
				}
				if m, isMotion := next.(platform.MotionNotifyEvent); isMotion {
					last = m
					continue
				}
				*pendingEvent = next
				break drain
			default:
				break drain
			}
		}
		x, y := int(last.EventX), int(last.EventY)
		if dir := platform.GetResizeDirection(x, y, W, H, 8); dir != platform.ResizeNone {
			a.win.SetCursorType(resizeCursor(dir))
			return true, false
		}
		was := w.Hovering()
		w.Pointer(x, y)
		if w.Hovering() {
			a.win.SetCursorType(platform.CursorPointer)
		} else {
			a.win.SetCursorType(platform.CursorDefault)
		}
		if was != w.Hovering() || w.Hovering() {
			a.triggerRedraw()
		}
		return true, false

	case platform.ButtonPressEvent:
		x, y := int(e.EventX), int(e.EventY)
		switch e.Detail {
		case 4:
			w.Scroll(-1)
		case 5:
			w.Scroll(1)
		case 1:
			if dir := platform.GetResizeDirection(x, y, W, H, 8); dir != platform.ResizeNone {
				a.win.StartResize(dir, e.RootX, e.RootY)
				return true, false
			}
			if y < render.HeaderHeight {
				switch {
				case x >= W-36:
					a.Close()
					return true, true
				case x >= W-72:
					a.win.ToggleMaximize()
				case x >= W-108:
					a.win.Minimize()
				default:
					a.win.StartDrag(e.RootX, e.RootY)
				}
				return true, false
			}
			w.Click(x, y)
		}
		a.triggerRedraw()
		return true, false

	case platform.ExposeEvent:
		w.Shown()
		a.renderWelcome()
		return true, false

	case platform.ButtonReleaseEvent, platform.PasteNotifyEvent:
		return true, false

	case platform.KeyPressEvent:
		w.Key(e.KeySym, e.State&platform.ModShift != 0)
		a.triggerRedraw()
		return true, false
	}
	return false, false
}
