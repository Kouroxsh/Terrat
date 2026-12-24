//go:build linux

package platform

import (
	"os"

	"golang.org/x/sys/unix"
)

// Cursor shapes. Where the compositor offers wp_cursor_shape_v1 the shape
// is set by name; otherwise a small cursor is drawn into an shm buffer and
// attached to a dedicated cursor surface. Either way the shape must be
// re-applied on every pointer enter with that enter's serial.

var cursorShapeNames = map[CursorType]uint32{
	CursorDefault:           1,  // default
	CursorText:              9,  // text
	CursorPointer:           4,  // pointer
	CursorResizeTopLeft:     21, // nw_resize
	CursorResizeTop:         19, // n_resize
	CursorResizeTopRight:    20, // ne_resize
	CursorResizeRight:       18, // e_resize
	CursorResizeBottomRight: 23, // se_resize
	CursorResizeBottom:      22, // s_resize
	CursorResizeBottomLeft:  24, // sw_resize
	CursorResizeLeft:        25, // w_resize
}

func (w *waylandWindow) SetCursorType(ct CursorType) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ct == w.cursorType && w.pointerInside {
		return
	}
	w.cursorType = ct
	if w.pointerInside {
		w.applyCursorLocked()
	}
}

func (w *waylandWindow) applyCursorLocked() {
	if w.pointer == 0 || w.enterSerial == 0 {
		return
	}
	if w.cursorShapeDev != 0 {
		shape := cursorShapeNames[w.cursorType]
		if shape == 0 {
			shape = 1
		}
		w.sendLocked(w.cursorShapeDev, 1, argU(w.enterSerial), argU(shape))
		return
	}
	surface, hotX, hotY := w.cursorSurfaceLocked(w.cursorType)
	if surface == 0 {
		return
	}
	// wl_pointer.set_cursor(serial, surface, hotspot_x, hotspot_y)
	w.sendLocked(w.pointer, 0, argU(w.enterSerial), argU(surface),
		argI(int32(hotX)), argI(int32(hotY)))
}

const cursorSize = 24

func (w *waylandWindow) cursorSurfaceLocked(ct CursorType) (uint32, int, int) {
	if id, ok := w.cursorSurfaces[ct]; ok {
		hotX, hotY := cursorHotspot(ct)
		return id, hotX, hotY
	}
	pixels := drawCursor(ct)
	size := cursorSize * cursorSize * 4
	fd, err := unix.MemfdCreate("terrat-cursor", 0)
	if err != nil {
		f, ferr := os.CreateTemp(os.Getenv("XDG_RUNTIME_DIR"), "terrat-cursor-*")
		if ferr != nil {
			return 0, 0, 0
		}
		fd = int(f.Fd())
		_ = os.Remove(f.Name())
		defer f.Close()
	} else {
		defer unix.Close(fd)
	}
	if unix.Ftruncate(fd, int64(size)) != nil {
		return 0, 0, 0
	}
	data, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return 0, 0, 0
	}
	copy(data, pixels)
	poolID := w.allocIDLocked()
	w.sendFDLocked(w.shm, 0, fd, argU(poolID), argI(int32(size)))
	bufferID := w.allocIDLocked()
	w.sendLocked(poolID, 0, argU(bufferID), argI(0),
		argI(cursorSize), argI(cursorSize), argI(cursorSize*4), argU(0))
	w.sendLocked(poolID, 1) // pool no longer needed once buffer exists
	surfaceID := w.allocIDLocked()
	w.sendLocked(w.compositor, 0, argU(surfaceID))
	w.sendLocked(surfaceID, 1, argU(bufferID), argI(0), argI(0))
	w.sendLocked(surfaceID, 2, argI(0), argI(0), argI(cursorSize), argI(cursorSize))
	w.sendLocked(surfaceID, 6) // commit
	_ = unix.Munmap(data)
	w.cursorSurfaces[ct] = surfaceID
	w.cursorBuffers[ct] = bufferID
	hotX, hotY := cursorHotspot(ct)
	return surfaceID, hotX, hotY
}

func cursorHotspot(ct CursorType) (int, int) {
	switch ct {
	case CursorDefault, CursorPointer:
		return 2, 1
	default:
		return cursorSize / 2, cursorSize / 2
	}
}

// drawCursor renders a 24x24 BGRA cursor with a dark outline and light
// fill, visible on both light and dark backgrounds.
func drawCursor(ct CursorType) []byte {
	img := make([]byte, cursorSize*cursorSize*4)
	set := func(x, y int, dark bool) {
		if x < 0 || y < 0 || x >= cursorSize || y >= cursorSize {
			return
		}
		i := (y*cursorSize + x) * 4
		v := byte(0xf2)
		if dark {
			v = 0x14
		}
		img[i], img[i+1], img[i+2], img[i+3] = v, v, v, 0xff
	}
	// filled polygon with 1px outline, via scanline point-in-polygon
	poly := func(pts [][2]int) {
		for y := 0; y < cursorSize; y++ {
			for x := 0; x < cursorSize; x++ {
				if pointInPoly(x, y, pts) {
					edge := !pointInPoly(x-1, y, pts) || !pointInPoly(x+1, y, pts) ||
						!pointInPoly(x, y-1, pts) || !pointInPoly(x, y+1, pts)
					set(x, y, edge)
				}
			}
		}
	}
	line := func(x0, y0, x1, y1, thick int) {
		steps := max(abs(x1-x0), abs(y1-y0))
		if steps == 0 {
			steps = 1
		}
		for s := 0; s <= steps; s++ {
			x := x0 + (x1-x0)*s/steps
			y := y0 + (y1-y0)*s/steps
			for dy := -thick; dy <= thick; dy++ {
				for dx := -thick; dx <= thick; dx++ {
					set(x+dx, y+dy, max(abs(dx), abs(dy)) == thick)
				}
			}
		}
	}
	arrow := [][2]int{{2, 1}, {2, 17}, {7, 13}, {10, 20}, {13, 19}, {10, 12}, {16, 12}}
	switch ct {
	case CursorText:
		line(12, 3, 12, 20, 1)
		line(7, 3, 17, 3, 1)
		line(7, 20, 17, 20, 1)
	case CursorPointer:
		// pointing hand, simplified
		poly([][2]int{{8, 11}, {8, 4}, {11, 4}, {11, 10}, {13, 8}, {15, 9},
			{16, 11}, {18, 12}, {17, 19}, {14, 22}, {9, 22}, {6, 17}, {6, 13}})
	case CursorResizeTop, CursorResizeBottom:
		line(12, 3, 12, 20, 1)
		poly([][2]int{{12, 1}, {8, 7}, {16, 7}})
		poly([][2]int{{12, 22}, {8, 16}, {16, 16}})
	case CursorResizeLeft, CursorResizeRight:
		line(3, 12, 20, 12, 1)
		poly([][2]int{{1, 12}, {7, 8}, {7, 16}})
		poly([][2]int{{22, 12}, {16, 8}, {16, 16}})
	case CursorResizeTopLeft, CursorResizeBottomRight:
		line(5, 5, 18, 18, 1)
		poly([][2]int{{3, 3}, {10, 4}, {4, 10}})
		poly([][2]int{{20, 20}, {13, 19}, {19, 13}})
	case CursorResizeTopRight, CursorResizeBottomLeft:
		line(18, 5, 5, 18, 1)
		poly([][2]int{{20, 3}, {13, 4}, {19, 10}})
		poly([][2]int{{3, 20}, {10, 19}, {4, 13}})
	default:
		poly(arrow)
	}
	return img
}

func pointInPoly(x, y int, pts [][2]int) bool {
	inside := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		xi, yi := pts[i][0], pts[i][1]
		xj, yj := pts[j][0], pts[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
