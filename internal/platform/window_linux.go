//go:build linux

package platform

import (
	"fmt"
	"os"
	"strings"
)

// windowBackend is the display-server specific half of Window. The X11 and
// Wayland backends both implement it so the rest of the program only ever
// sees the Window method set and the Event types in event.go.
type windowBackend interface {
	SetTitle(title string)
	SetCursorType(ct CursorType)
	SetOpacity(opacity float64)
	StartResize(direction int, rootX, rootY int16)
	StartDrag(rootX, rootY int16)
	Minimize()
	ToggleMaximize()
	SetMinSize(minW, minH uint32)
	Blit(pixels []byte, width, height uint16)
	Events() <-chan Event
	SetClipboard(text string)
	SetPrimary(text string)
	Paste()
	PastePrimary()
	Close()
	Scale() float64
}

// Window is a top-level terminal window on either X11 or Wayland.
type Window struct {
	backend windowBackend

	// AppCursorFunc and AltScreenFunc are set by the app after NewWindow
	// returns; the backends consult them while translating key events.
	AppCursorFunc func() bool
	AltScreenFunc func() bool
}

// backendChoice reports which display backend to use. TERRAT_BACKEND forces
// "wayland" or "x11"; otherwise Wayland wins when WAYLAND_DISPLAY is set.
func backendChoice() (name string, forced bool) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TERRAT_BACKEND"))) {
	case "wayland":
		return "wayland", true
	case "x11":
		return "x11", true
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return "wayland", false
	}
	return "x11", false
}

func NewWindow(title string, width, height uint16, iconPath string, iconData []byte) (*Window, error) {
	w := &Window{}
	name, forced := backendChoice()
	if name == "wayland" {
		backend, err := newWaylandWindow(w, title, width, height)
		if err == nil {
			w.backend = backend
			return w, nil
		}
		if forced || os.Getenv("DISPLAY") == "" {
			return nil, err
		}
		fmt.Fprintf(os.Stderr, "terrat: Wayland backend failed (%v); falling back to X11\n", err)
	}
	backend, err := newX11Window(w, title, width, height, iconPath, iconData)
	if err != nil {
		return nil, err
	}
	w.backend = backend
	return w, nil
}

func (w *Window) SetTitle(title string)             { w.backend.SetTitle(title) }
func (w *Window) SetCursorType(ct CursorType)       { w.backend.SetCursorType(ct) }
func (w *Window) SetOpacity(opacity float64)        { w.backend.SetOpacity(opacity) }
func (w *Window) StartResize(dir int, x, y int16)   { w.backend.StartResize(dir, x, y) }
func (w *Window) StartDrag(rootX, rootY int16)      { w.backend.StartDrag(rootX, rootY) }
func (w *Window) Minimize()                         { w.backend.Minimize() }
func (w *Window) ToggleMaximize()                   { w.backend.ToggleMaximize() }
func (w *Window) SetMinSize(minW, minH uint32)      { w.backend.SetMinSize(minW, minH) }
func (w *Window) Blit(pixels []byte, wd, ht uint16) { w.backend.Blit(pixels, wd, ht) }
func (w *Window) Events() <-chan Event              { return w.backend.Events() }
func (w *Window) SetClipboard(text string)          { w.backend.SetClipboard(text) }
func (w *Window) SetPrimary(text string)            { w.backend.SetPrimary(text) }
func (w *Window) Paste()                            { w.backend.Paste() }
func (w *Window) PastePrimary()                     { w.backend.PastePrimary() }
func (w *Window) Scale() float64                    { return w.backend.Scale() }
func (w *Window) Close()                            { w.backend.Close() }
