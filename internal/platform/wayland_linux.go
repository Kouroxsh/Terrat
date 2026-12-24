//go:build linux

package platform

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jezek/xgb/xproto"
	"golang.org/x/sys/unix"
)

// Native Wayland backend. It speaks the wire protocol directly over the
// compositor socket: wl_compositor + xdg-shell for the window, wl_shm for
// pixels, wl_seat for keyboard/pointer, wl_data_device (plus the primary
// selection protocol where offered) for the clipboard, xdg-decoration for
// client-side decorations, fractional-scale + viewporter for HiDPI, and
// cursor-shape with a drawn-cursor fallback. No CGO, no extra dependencies.
//
// Everything is mapped onto the same Event types and Window methods as the
// X11 backend, including X11 modifier/button State bits and wheel-as-button
// Detail 4/5 press events, so internal/app needs no Wayland-specific code.

// --- wire encoding -------------------------------------------------------

type wlArg struct {
	kind byte // 'u' uint, 'i' int, 'f' fixed, 's' string, 'a' array
	u    uint32
	s    string
	b    []byte
}

func argU(v uint32) wlArg  { return wlArg{kind: 'u', u: v} }
func argI(v int32) wlArg   { return wlArg{kind: 'i', u: uint32(v)} }
func argF(v float64) wlArg { return wlArg{kind: 'f', u: uint32(int32(v * 256))} }
func argS(v string) wlArg  { return wlArg{kind: 's', s: v} }

func encodeMessage(id uint32, opcode uint16, args ...wlArg) []byte {
	size := 8
	for _, a := range args {
		switch a.kind {
		case 's':
			size += 4 + align4(len(a.s)+1)
		case 'a':
			size += 4 + align4(len(a.b))
		default:
			size += 4
		}
	}
	buf := make([]byte, 0, size)
	buf = binary.LittleEndian.AppendUint32(buf, id)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(size)<<16|uint32(opcode))
	for _, a := range args {
		switch a.kind {
		case 's':
			buf = binary.LittleEndian.AppendUint32(buf, uint32(len(a.s)+1))
			buf = append(buf, a.s...)
			buf = append(buf, 0)
			for len(buf)%4 != 0 {
				buf = append(buf, 0)
			}
		case 'a':
			buf = binary.LittleEndian.AppendUint32(buf, uint32(len(a.b)))
			buf = append(buf, a.b...)
			for len(buf)%4 != 0 {
				buf = append(buf, 0)
			}
		default:
			buf = binary.LittleEndian.AppendUint32(buf, a.u)
		}
	}
	return buf
}

func align4(n int) int { return (n + 3) &^ 3 }

type wlReader struct {
	body []byte
	off  int
}

func (r *wlReader) u32() uint32 {
	if r.off+4 > len(r.body) {
		r.off = len(r.body)
		return 0
	}
	v := binary.LittleEndian.Uint32(r.body[r.off:])
	r.off += 4
	return v
}
func (r *wlReader) i32() int32     { return int32(r.u32()) }
func (r *wlReader) fixed() float64 { return float64(r.i32()) / 256 }
func (r *wlReader) str() string {
	n := int(r.u32())
	if n <= 0 || r.off+n > len(r.body) {
		r.off = len(r.body)
		return ""
	}
	s := strings.TrimRight(string(r.body[r.off:r.off+n]), "\x00")
	r.off += align4(n)
	return s
}
func (r *wlReader) array() []byte {
	n := int(r.u32())
	if n < 0 || r.off+n > len(r.body) {
		r.off = len(r.body)
		return nil
	}
	b := r.body[r.off : r.off+n]
	r.off += align4(n)
	return b
}

// --- backend state -------------------------------------------------------

type wlPool struct {
	id     uint32
	data   []byte // mmap
	refs   int    // live buffers using this pool
	width  int
	height int
}

type wlBuffer struct {
	id     uint32
	pool   *wlPool
	offset int
	busy   bool
	dead   bool // retired by a resize; destroy on release
}

type wlOffer struct {
	id      uint32
	mimes   []string
	primary bool
}

type wlSource struct {
	id      uint32
	text    string
	primary bool
}

type waylandWindow struct {
	owner *Window
	conn  *net.UnixConn

	mu       sync.Mutex
	nextID   uint32
	freeIDs  []uint32
	closed   bool
	eventCh  chan Event
	done     chan struct{}
	loopDone chan struct{}
	closeOne sync.Once

	// globals / objects
	registry, compositor, shm, wmBase, seat  uint32
	dataMgr, primaryMgr                      uint32
	decorationMgr, fractionalMgr, viewporter uint32
	cursorShapeMgr                           uint32
	surface, xdgSurface, toplevel            uint32
	pointer, keyboard                        uint32
	dataDevice, primaryDevice                uint32
	decoration, fractional, viewport         uint32
	cursorShapeDev                           uint32
	seatCaps                                 uint32
	seatVersion                              uint32
	compositorVersion                        uint32

	syncCallback uint32
	registryDone chan struct{}
	configuredCh chan struct{}
	startupErr   error
	startupOnce  sync.Once

	// window state (logical size from configure, physical = logical*scale)
	title          string
	logicalW       int
	logicalH       int
	pendingW       int
	pendingH       int
	configured     bool
	maximized      bool
	fullscreen     bool
	minW, minH     int
	opacity        float64
	scale120       int // fractional scale * 120; 120 = 100%
	outputScale    map[uint32]int
	surfaceOutputs map[uint32]bool
	useFractional  bool

	// buffers / frame pacing
	pool         *wlPool
	buffers      map[uint32]*wlBuffer
	framePending bool
	frameIDs     map[uint32]bool
	pendingPix   []byte
	pendingPixW  int
	pendingPixH  int
	lastSentW    int
	lastSentH    int

	// input state
	pointerX, pointerY float64
	pointerInside      bool
	enterSerial        uint32
	lastSerial         uint32
	buttonState        uint16 // X11 button mask bits
	modState           uint16 // X11 modifier bits
	keymap             *Keymap
	compose            *KeyHandler // dead-key composition state only
	modRaw             ModifierState
	pressed            map[uint32]KeyPressEvent // evdev key -> stored press
	repeatRate         int
	repeatDelay        int
	repeatKey          uint32
	nextRepeat         time.Time
	axisAccum          float64 // value120 accumulator
	axisSeen120        bool
	axisFixedAccum     float64

	// cursor
	cursorType     CursorType
	cursorSurfaces map[CursorType]uint32
	cursorBuffers  map[CursorType]uint32

	// clipboard
	offers         map[uint32]*wlOffer
	sources        map[uint32]*wlSource
	selectionOffer uint32
	primaryOffer   uint32
	clipSource     uint32
	primSource     uint32
}

func waylandSocketPath() (string, error) {
	display := os.Getenv("WAYLAND_DISPLAY")
	if display == "" {
		display = "wayland-0"
	}
	if filepath.IsAbs(display) {
		return display, nil
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		return "", fmt.Errorf("XDG_RUNTIME_DIR is not set, cannot find Wayland socket %q", display)
	}
	return filepath.Join(runtimeDir, display), nil
}

func newWaylandWindow(owner *Window, title string, width, height uint16) (*waylandWindow, error) {
	path, err := waylandSocketPath()
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("cannot connect to Wayland compositor at %s: %w", path, err)
	}
	w := &waylandWindow{
		owner:          owner,
		conn:           conn,
		nextID:         2,
		eventCh:        make(chan Event, 1024),
		done:           make(chan struct{}),
		loopDone:       make(chan struct{}),
		title:          title,
		logicalW:       int(width),
		logicalH:       int(height),
		pendingW:       int(width),
		pendingH:       int(height),
		minW:           320,
		minH:           180,
		opacity:        1,
		scale120:       120,
		outputScale:    map[uint32]int{},
		surfaceOutputs: map[uint32]bool{},
		buffers:        map[uint32]*wlBuffer{},
		frameIDs:       map[uint32]bool{},
		pressed:        map[uint32]KeyPressEvent{},
		cursorSurfaces: map[CursorType]uint32{},
		cursorBuffers:  map[CursorType]uint32{},
		offers:         map[uint32]*wlOffer{},
		sources:        map[uint32]*wlSource{},
		registryDone:   make(chan struct{}),
		configuredCh:   make(chan struct{}),
	}
	go w.readLoop()

	// wl_display.get_registry + sync to learn the globals.
	w.mu.Lock()
	w.registry = w.allocIDLocked()
	w.sendLocked(1, 1, argU(w.registry))
	w.syncCallback = w.allocIDLocked()
	w.sendLocked(1, 0, argU(w.syncCallback))
	w.mu.Unlock()

	select {
	case <-w.registryDone:
	case <-time.After(3 * time.Second):
		w.Close()
		return nil, fmt.Errorf("Wayland compositor did not answer registry sync")
	}
	w.mu.Lock()
	startupErr := w.startupErr
	missing := []string{}
	if w.compositor == 0 {
		missing = append(missing, "wl_compositor")
	}
	if w.shm == 0 {
		missing = append(missing, "wl_shm")
	}
	if w.wmBase == 0 {
		missing = append(missing, "xdg_wm_base")
	}
	w.mu.Unlock()
	if startupErr != nil {
		w.Close()
		return nil, startupErr
	}
	if len(missing) > 0 {
		w.Close()
		return nil, fmt.Errorf("Wayland compositor lacks required globals: %s", strings.Join(missing, ", "))
	}

	w.mu.Lock()
	w.setupSurfaceLocked()
	w.mu.Unlock()

	select {
	case <-w.configuredCh:
	case <-time.After(3 * time.Second):
		w.Close()
		return nil, fmt.Errorf("Wayland compositor did not configure the window")
	}
	w.mu.Lock()
	startupErr = w.startupErr
	w.mu.Unlock()
	if startupErr != nil {
		w.Close()
		return nil, startupErr
	}
	return w, nil
}

func (w *waylandWindow) failStartup(err error) {
	w.startupOnce.Do(func() {
		w.mu.Lock()
		if w.startupErr == nil {
			w.startupErr = err
		}
		w.mu.Unlock()
		select {
		case <-w.registryDone:
		default:
			close(w.registryDone)
		}
		select {
		case <-w.configuredCh:
		default:
			close(w.configuredCh)
		}
	})
}

// setupSurfaceLocked creates the surface/toplevel and commits with no
// buffer, which asks the compositor for the initial configure.
func (w *waylandWindow) setupSurfaceLocked() {
	w.surface = w.allocIDLocked()
	w.sendLocked(w.compositor, 0, argU(w.surface)) // create_surface
	w.xdgSurface = w.allocIDLocked()
	w.sendLocked(w.wmBase, 2, argU(w.xdgSurface), argU(w.surface)) // get_xdg_surface
	w.toplevel = w.allocIDLocked()
	w.sendLocked(w.xdgSurface, 1, argU(w.toplevel)) // get_toplevel
	w.sendLocked(w.toplevel, 2, argS(w.title))      // set_title
	w.sendLocked(w.toplevel, 3, argS("terrat"))     // set_app_id
	w.sendLocked(w.toplevel, 8, argI(int32(w.minW)), argI(int32(w.minH)))
	if w.decorationMgr != 0 {
		w.decoration = w.allocIDLocked()
		w.sendLocked(w.decorationMgr, 1, argU(w.decoration), argU(w.toplevel))
		w.sendLocked(w.decoration, 1, argU(1)) // set_mode: client_side
	}
	if w.fractionalMgr != 0 && w.viewporter != 0 {
		w.fractional = w.allocIDLocked()
		w.sendLocked(w.fractionalMgr, 1, argU(w.fractional), argU(w.surface))
		w.viewport = w.allocIDLocked()
		w.sendLocked(w.viewporter, 1, argU(w.viewport), argU(w.surface))
		w.useFractional = true
	}
	if w.dataMgr != 0 && w.seat != 0 {
		w.dataDevice = w.allocIDLocked()
		w.sendLocked(w.dataMgr, 1, argU(w.dataDevice), argU(w.seat))
	}
	if w.primaryMgr != 0 && w.seat != 0 {
		w.primaryDevice = w.allocIDLocked()
		w.sendLocked(w.primaryMgr, 1, argU(w.primaryDevice), argU(w.seat))
	}
	w.sendLocked(w.surface, 6) // commit
}

func (w *waylandWindow) allocIDLocked() uint32 {
	if n := len(w.freeIDs); n > 0 {
		id := w.freeIDs[n-1]
		w.freeIDs = w.freeIDs[:n-1]
		return id
	}
	id := w.nextID
	w.nextID++
	return id
}

func (w *waylandWindow) sendLocked(id uint32, opcode uint16, args ...wlArg) {
	if w.closed {
		return
	}
	_, _ = w.conn.Write(encodeMessage(id, opcode, args...))
}

// sendFDLocked sends one message with a file descriptor attached. The fd
// argument itself is not part of the wire bytes.
func (w *waylandWindow) sendFDLocked(id uint32, opcode uint16, fd int, args ...wlArg) {
	if w.closed {
		return
	}
	_, _, _ = w.conn.WriteMsgUnix(encodeMessage(id, opcode, args...), syscall.UnixRights(fd), nil)
}

func (w *waylandWindow) physicalSizeLocked() (int, int) {
	scale := float64(w.scale120) / 120
	return int(math.Round(float64(w.logicalW) * scale)),
		int(math.Round(float64(w.logicalH) * scale))
}

// Scale reports the current output scale (1.0 at 100%).
func (w *waylandWindow) Scale() float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return float64(w.scale120) / 120
}

// --- read loop / dispatch ------------------------------------------------

type fdQueue struct{ fds []int }

func (q *fdQueue) pop() int {
	if len(q.fds) == 0 {
		return -1
	}
	fd := q.fds[0]
	q.fds = q.fds[1:]
	return fd
}

func (w *waylandWindow) readLoop() {
	defer close(w.loopDone)
	defer close(w.eventCh)
	var buf []byte
	fds := &fdQueue{}
	tmp := make([]byte, 32768)
	oob := make([]byte, 256)
	for {
		w.mu.Lock()
		repeatAt := w.nextRepeat
		w.mu.Unlock()
		if !repeatAt.IsZero() {
			_ = w.conn.SetReadDeadline(repeatAt)
		} else {
			_ = w.conn.SetReadDeadline(time.Time{})
		}
		n, oobn, _, _, err := w.conn.ReadMsgUnix(tmp, oob)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				w.fireRepeat()
				continue
			}
			select {
			case <-w.done:
			default:
				w.failStartup(fmt.Errorf("Wayland connection lost: %w", err))
			}
			return
		}
		if oobn > 0 {
			if cmsgs, err := syscall.ParseSocketControlMessage(oob[:oobn]); err == nil {
				for _, cmsg := range cmsgs {
					if rights, err := syscall.ParseUnixRights(&cmsg); err == nil {
						fds.fds = append(fds.fds, rights...)
					}
				}
			}
		}
		buf = append(buf, tmp[:n]...)
		for len(buf) >= 8 {
			id := binary.LittleEndian.Uint32(buf)
			word := binary.LittleEndian.Uint32(buf[4:])
			size := int(word >> 16)
			opcode := uint16(word)
			if size < 8 || size > 1<<20 {
				w.failStartup(fmt.Errorf("Wayland protocol error: bad message size %d", size))
				return
			}
			if len(buf) < size {
				break
			}
			body := make([]byte, size-8)
			copy(body, buf[8:size])
			buf = buf[size:]
			for _, ev := range w.dispatch(id, opcode, body, fds) {
				select {
				case w.eventCh <- ev:
				case <-w.done:
					return
				}
			}
		}
	}
}

func (w *waylandWindow) dispatch(id uint32, opcode uint16, body []byte, fds *fdQueue) []Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := &wlReader{body: body}
	switch {
	case id == 1: // wl_display
		if opcode == 0 { // error
			obj := r.u32()
			code := r.u32()
			msg := r.str()
			err := fmt.Errorf("Wayland protocol error on object %d (code %d): %s", obj, code, msg)
			if !w.configured {
				// failStartup takes the lock; release it first.
				w.mu.Unlock()
				w.failStartup(err)
				w.mu.Lock()
			} else {
				fmt.Fprintf(os.Stderr, "terrat: %v\n", err)
			}
		} else if opcode == 1 { // delete_id
			w.freeIDs = append(w.freeIDs, r.u32())
		}
	case id == w.registry:
		if opcode == 0 { // global
			name := r.u32()
			iface := r.str()
			version := r.u32()
			w.bindGlobalLocked(name, iface, version)
		}
	case id == w.syncCallback && opcode == 0:
		select {
		case <-w.registryDone:
		default:
			close(w.registryDone)
		}
	case w.frameIDs[id] && opcode == 0: // wl_callback.done for frame
		delete(w.frameIDs, id)
		w.framePending = false
		w.presentPendingLocked()
	case id == w.wmBase && opcode == 0: // ping
		w.sendLocked(w.wmBase, 3, argU(r.u32())) // pong
	case id == w.seat && opcode == 0: // capabilities
		w.seatCaps = r.u32()
		if w.seatCaps&1 != 0 && w.pointer == 0 {
			w.pointer = w.allocIDLocked()
			w.sendLocked(w.seat, 0, argU(w.pointer))
			if w.cursorShapeMgr != 0 {
				w.cursorShapeDev = w.allocIDLocked()
				w.sendLocked(w.cursorShapeMgr, 1, argU(w.cursorShapeDev), argU(w.pointer))
			}
		}
		if w.seatCaps&2 != 0 && w.keyboard == 0 {
			w.keyboard = w.allocIDLocked()
			w.sendLocked(w.seat, 1, argU(w.keyboard))
		}
		// A removed capability must release its object, or some
		// compositors (wlroots) never deliver input again when the
		// capability returns (keyboard hotplug, layout/device swap).
		if w.seatCaps&1 == 0 && w.pointer != 0 {
			if w.seatVersion >= 3 {
				w.sendLocked(w.pointer, 1) // wl_pointer.release
			}
			w.pointer = 0
			w.cursorShapeDev = 0
		}
		if w.seatCaps&2 == 0 && w.keyboard != 0 {
			if w.seatVersion >= 3 {
				w.sendLocked(w.keyboard, 0) // wl_keyboard.release
			}
			w.keyboard = 0
			return w.releaseAllKeysLocked()
		}
	case id == w.surface:
		return w.surfaceEventLocked(opcode, r)
	case id == w.xdgSurface && opcode == 0: // configure
		serial := r.u32()
		w.sendLocked(w.xdgSurface, 4, argU(serial)) // ack_configure
		return w.applyConfigureLocked()
	case id == w.toplevel:
		return w.toplevelEventLocked(opcode, r)
	case id == w.pointer:
		return w.pointerEventLocked(opcode, r)
	case id == w.keyboard:
		return w.keyboardEventLocked(opcode, r, fds)
	case id == w.fractional && opcode == 0: // preferred_scale
		scale := int(r.u32())
		if scale > 0 && scale != w.scale120 {
			w.scale120 = scale
			if w.configured {
				return []Event{w.configureEventLocked()}
			}
		}
	case w.outputScale != nil && isOutputID(w, id):
		if opcode == 3 { // scale
			w.outputScale[id] = int(r.u32())
			return w.recomputeOutputScaleLocked()
		}
	case id == w.dataDevice:
		return w.dataDeviceEventLocked(opcode, r, false)
	case id == w.primaryDevice:
		return w.dataDeviceEventLocked(opcode, r, true)
	default:
		if buf, ok := w.buffers[id]; ok && opcode == 0 { // wl_buffer.release
			buf.busy = false
			if buf.dead {
				w.destroyBufferLocked(buf)
			} else {
				w.presentPendingLocked()
			}
			return nil
		}
		if offer, ok := w.offers[id]; ok {
			if opcode == 0 { // offer(mime)
				offer.mimes = append(offer.mimes, r.str())
			}
			return nil
		}
		if src, ok := w.sources[id]; ok {
			return w.sourceEventLocked(src, opcode, r, fds)
		}
	}
	return nil
}

func isOutputID(w *waylandWindow, id uint32) bool {
	_, ok := w.outputScale[id]
	return ok
}

func (w *waylandWindow) bindGlobalLocked(name uint32, iface string, version uint32) {
	bind := func(maxVersion uint32) uint32 {
		v := version
		if v > maxVersion {
			v = maxVersion
		}
		id := w.allocIDLocked()
		w.sendLocked(w.registry, 0, argU(name), argS(iface), argU(v), argU(id))
		return id
	}
	switch iface {
	case "wl_compositor":
		if w.compositor == 0 {
			w.compositorVersion = version
			if w.compositorVersion > 4 {
				w.compositorVersion = 4
			}
			w.compositor = bind(4)
		}
	case "wl_shm":
		if w.shm == 0 {
			w.shm = bind(1)
		}
	case "xdg_wm_base":
		if w.wmBase == 0 {
			w.wmBase = bind(2)
		}
	case "wl_seat":
		if w.seat == 0 {
			// Version 8 is where wl_pointer.axis_value120 appears.
			w.seatVersion = version
			if w.seatVersion > 8 {
				w.seatVersion = 8
			}
			w.seat = bind(8)
		}
	case "wl_data_device_manager":
		if w.dataMgr == 0 {
			w.dataMgr = bind(3)
		}
	case "zwp_primary_selection_device_manager_v1":
		if w.primaryMgr == 0 {
			w.primaryMgr = bind(1)
		}
	case "zxdg_decoration_manager_v1":
		if w.decorationMgr == 0 {
			w.decorationMgr = bind(1)
		}
	case "wp_fractional_scale_manager_v1":
		if w.fractionalMgr == 0 {
			w.fractionalMgr = bind(1)
		}
	case "wp_viewporter":
		if w.viewporter == 0 {
			w.viewporter = bind(1)
		}
	case "wp_cursor_shape_manager_v1":
		if w.cursorShapeMgr == 0 {
			w.cursorShapeMgr = bind(1)
		}
	case "wl_output":
		id := bind(3)
		w.outputScale[id] = 1
	}
}

func (w *waylandWindow) surfaceEventLocked(opcode uint16, r *wlReader) []Event {
	switch opcode {
	case 0: // enter(output)
		w.surfaceOutputs[r.u32()] = true
		return w.recomputeOutputScaleLocked()
	case 1: // leave(output)
		delete(w.surfaceOutputs, r.u32())
		return w.recomputeOutputScaleLocked()
	}
	return nil
}

// recomputeOutputScaleLocked applies integer output scaling when the
// fractional-scale protocol is unavailable.
func (w *waylandWindow) recomputeOutputScaleLocked() []Event {
	if w.useFractional {
		return nil
	}
	scale := 1
	for id := range w.surfaceOutputs {
		if s := w.outputScale[id]; s > scale {
			scale = s
		}
	}
	if scale*120 != w.scale120 {
		w.scale120 = scale * 120
		if w.configured {
			return []Event{w.configureEventLocked()}
		}
	}
	return nil
}

func (w *waylandWindow) toplevelEventLocked(opcode uint16, r *wlReader) []Event {
	switch opcode {
	case 0: // configure(width, height, states)
		w.pendingW = int(r.i32())
		w.pendingH = int(r.i32())
		states := r.array()
		w.maximized, w.fullscreen = false, false
		for i := 0; i+4 <= len(states); i += 4 {
			switch binary.LittleEndian.Uint32(states[i:]) {
			case 1:
				w.maximized = true
			case 2:
				w.fullscreen = true
			}
		}
	case 1: // close
		return []Event{CloseRequestEvent{}}
	}
	return nil
}

func (w *waylandWindow) configureEventLocked() Event {
	pw, ph := w.physicalSizeLocked()
	w.lastSentW, w.lastSentH = pw, ph
	return ConfigureNotifyEvent{Width: uint16(pw), Height: uint16(ph)}
}

func (w *waylandWindow) applyConfigureLocked() []Event {
	if w.pendingW > 0 {
		w.logicalW = w.pendingW
	}
	if w.pendingH > 0 {
		w.logicalH = w.pendingH
	}
	first := !w.configured
	w.configured = true
	if first {
		select {
		case <-w.configuredCh:
		default:
			close(w.configuredCh)
		}
	}
	pw, ph := w.physicalSizeLocked()
	var events []Event
	if pw != w.lastSentW || ph != w.lastSentH {
		events = append(events, w.configureEventLocked())
	}
	if first {
		events = append(events, ExposeEvent{})
	}
	w.presentPendingLocked()
	return events
}

// --- pixels --------------------------------------------------------------

func (w *waylandWindow) Blit(pixels []byte, width, height uint16) {
	if len(pixels) == 0 || width == 0 || height == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if cap(w.pendingPix) < len(pixels) {
		w.pendingPix = make([]byte, len(pixels))
	}
	w.pendingPix = w.pendingPix[:len(pixels)]
	copy(w.pendingPix, pixels)
	w.pendingPixW, w.pendingPixH = int(width), int(height)
	w.presentPendingLocked()
}

func (w *waylandWindow) presentPendingLocked() {
	if !w.configured || w.framePending || w.pendingPix == nil || w.closed {
		return
	}
	width, height := w.pendingPixW, w.pendingPixH
	if pw, ph := w.physicalSizeLocked(); abs(width-pw) > 1 || abs(height-ph) > 1 {
		return // stale frame from before a resize; app re-renders at new size
	}
	buf := w.freeBufferLocked(width, height)
	if buf == nil {
		return // both buffers busy; release handler retries
	}
	dst := buf.pool.data[buf.offset : buf.offset+width*height*4]
	src := w.pendingPix
	if w.opacity >= 0.999 {
		copy(dst, src)
	} else {
		// Whole-window opacity has no Wayland protocol; bake it into the
		// buffer as premultiplied alpha.
		o := w.opacity
		for i := 0; i+3 < len(src) && i+3 < len(dst); i += 4 {
			dst[i] = byte(float64(src[i]) * o)
			dst[i+1] = byte(float64(src[i+1]) * o)
			dst[i+2] = byte(float64(src[i+2]) * o)
			dst[i+3] = byte(255 * o)
		}
	}
	buf.busy = true
	w.sendLocked(w.surface, 1, argU(buf.id), argI(0), argI(0)) // attach
	if w.useFractional {
		w.sendLocked(w.viewport, 2, argI(int32(w.logicalW)), argI(int32(w.logicalH)))
	} else if w.scale120 != 120 && w.compositorVersion >= 3 {
		w.sendLocked(w.surface, 8, argI(int32(w.scale120/120))) // set_buffer_scale
	}
	w.sendLocked(w.xdgSurface, 3, argI(0), argI(0),
		argI(int32(w.logicalW)), argI(int32(w.logicalH))) // set_window_geometry
	if w.compositorVersion >= 4 {
		w.sendLocked(w.surface, 9, argI(0), argI(0), argI(int32(width)), argI(int32(height))) // damage_buffer
	} else {
		w.sendLocked(w.surface, 2, argI(0), argI(0), argI(int32(w.logicalW)), argI(int32(w.logicalH))) // damage
	}
	frameID := w.allocIDLocked()
	w.frameIDs[frameID] = true
	w.framePending = true
	w.sendLocked(w.surface, 3, argU(frameID)) // frame
	w.sendLocked(w.surface, 6)                // commit
	w.pendingPix = nil
}

func (w *waylandWindow) freeBufferLocked(width, height int) *wlBuffer {
	if w.pool == nil || w.pool.width != width || w.pool.height != height {
		if !w.newPoolLocked(width, height) {
			return nil
		}
	}
	for _, buf := range w.buffers {
		if buf.pool == w.pool && !buf.busy && !buf.dead {
			return buf
		}
	}
	return nil
}

func (w *waylandWindow) newPoolLocked(width, height int) bool {
	frame := width * height * 4
	size := frame * 2
	fd, err := unix.MemfdCreate("terrat-shm", 0)
	if err != nil {
		f, ferr := os.CreateTemp(os.Getenv("XDG_RUNTIME_DIR"), "terrat-shm-*")
		if ferr != nil {
			return false
		}
		fd = int(f.Fd())
		_ = os.Remove(f.Name())
		defer f.Close()
	} else {
		defer unix.Close(fd)
	}
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		return false
	}
	data, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return false
	}
	// Retire the old pool's buffers.
	if w.pool != nil {
		for _, buf := range w.buffers {
			if buf.pool == w.pool {
				buf.dead = true
				if !buf.busy {
					w.destroyBufferLocked(buf)
				}
			}
		}
	}
	pool := &wlPool{id: w.allocIDLocked(), data: data, width: width, height: height}
	w.sendFDLocked(w.shm, 0, fd, argU(pool.id), argI(int32(size))) // create_pool
	for i := 0; i < 2; i++ {
		buf := &wlBuffer{id: w.allocIDLocked(), pool: pool, offset: i * frame}
		pool.refs++
		w.buffers[buf.id] = buf
		// create_buffer(id, offset, width, height, stride, format ARGB8888)
		w.sendLocked(pool.id, 0, argU(buf.id), argI(int32(buf.offset)),
			argI(int32(width)), argI(int32(height)), argI(int32(width*4)), argU(0))
	}
	w.pool = pool
	return true
}

func (w *waylandWindow) destroyBufferLocked(buf *wlBuffer) {
	w.sendLocked(buf.id, 0) // wl_buffer.destroy
	delete(w.buffers, buf.id)
	buf.pool.refs--
	if buf.pool.refs == 0 {
		w.sendLocked(buf.pool.id, 1) // wl_shm_pool.destroy
		_ = unix.Munmap(buf.pool.data)
	}
}

// --- pointer -------------------------------------------------------------

func (w *waylandWindow) stateLocked() uint16 {
	return w.modState | w.buttonState
}

func (w *waylandWindow) pointerEventLocked(opcode uint16, r *wlReader) []Event {
	scale := float64(w.scale120) / 120
	px := int16(w.pointerX * scale)
	py := int16(w.pointerY * scale)
	switch opcode {
	case 0: // enter(serial, surface, x, y)
		w.enterSerial = r.u32()
		w.lastSerial = w.enterSerial
		_ = r.u32()
		w.pointerX, w.pointerY = r.fixed(), r.fixed()
		w.pointerInside = true
		w.applyCursorLocked()
	case 1: // leave(serial, surface)
		w.pointerInside = false
	case 2: // motion(time, x, y)
		_ = r.u32()
		w.pointerX, w.pointerY = r.fixed(), r.fixed()
		px, py = int16(w.pointerX*scale), int16(w.pointerY*scale)
		return []Event{MotionNotifyEvent{
			EventX: px, EventY: py, RootX: px, RootY: py, State: w.stateLocked(),
		}}
	case 3: // button(serial, time, button, state)
		serial := r.u32()
		w.lastSerial = serial
		_ = r.u32()
		button := r.u32()
		pressed := r.u32() == 1
		var detail uint8
		var mask uint16
		switch button {
		case 0x110: // BTN_LEFT
			detail, mask = 1, ButtonMask1
		case 0x112: // BTN_MIDDLE
			detail, mask = 2, 1<<9
		case 0x111: // BTN_RIGHT
			detail, mask = 3, 1<<10
		case 0x113: // BTN_SIDE
			detail, mask = 8, 1<<11
		case 0x114: // BTN_EXTRA
			detail, mask = 9, 1<<12
		default:
			return nil
		}
		if pressed {
			ev := ButtonPressEvent{Detail: detail, State: w.stateLocked(),
				EventX: px, EventY: py, RootX: px, RootY: py}
			w.buttonState |= mask
			return []Event{ev}
		}
		w.buttonState &^= mask
		return []Event{ButtonReleaseEvent{Detail: detail, State: w.stateLocked(),
			EventX: px, EventY: py, RootX: px, RootY: py}}
	case 4: // axis(time, axis, value)
		_ = r.u32()
		axis := r.u32()
		value := r.fixed()
		if axis != 0 { // vertical only; the app has no horizontal wheel
			return nil
		}
		if w.axisSeen120 {
			return nil // value120 events carry the real delta
		}
		w.axisFixedAccum += value
		return w.wheelEventsLocked(&w.axisFixedAccum, 10, px, py)
	case 8: // axis_discrete(axis, discrete)
		axis := r.u32()
		discrete := r.i32()
		if axis != 0 || w.axisSeen120 {
			return nil
		}
		accum := float64(discrete)
		return w.wheelEventsLocked(&accum, 1, px, py)
	case 9: // axis_value120(axis, value120)
		axis := r.u32()
		value := r.i32()
		if axis != 0 {
			return nil
		}
		w.axisSeen120 = true
		w.axisFixedAccum = 0
		w.axisAccum += float64(value)
		return w.wheelEventsLocked(&w.axisAccum, 120, px, py)
	}
	return nil
}

// wheelEventsLocked turns accumulated axis delta into X11-style wheel
// button presses: Detail 4 scrolls up, 5 scrolls down.
func (w *waylandWindow) wheelEventsLocked(accum *float64, perNotch float64, px, py int16) []Event {
	var events []Event
	for *accum <= -perNotch {
		*accum += perNotch
		events = append(events, ButtonPressEvent{Detail: 4, State: w.stateLocked(),
			EventX: px, EventY: py, RootX: px, RootY: py})
	}
	for *accum >= perNotch {
		*accum -= perNotch
		events = append(events, ButtonPressEvent{Detail: 5, State: w.stateLocked(),
			EventX: px, EventY: py, RootX: px, RootY: py})
	}
	return events
}

// --- keyboard ------------------------------------------------------------

func (w *waylandWindow) keyboardEventLocked(opcode uint16, r *wlReader, fds *fdQueue) []Event {
	switch opcode {
	case 0: // keymap(format, fd, size)
		format := r.u32()
		size := int(r.u32())
		fd := fds.pop()
		if fd < 0 {
			return nil
		}
		defer unix.Close(fd)
		if format != 1 || size <= 0 { // 1 = xkb_v1
			return nil
		}
		// Read the fd directly: wrapping it in os.File would leave a
		// finalizer that can close a reused fd number later.
		data := make([]byte, 0, size)
		chunk := make([]byte, 8192)
		for len(data) < size {
			n, err := unix.Read(fd, chunk)
			if n > 0 {
				data = append(data, chunk[:n]...)
			}
			if err != nil || n == 0 {
				break
			}
		}
		if len(data) == 0 {
			return nil
		}
		if km, err := ParseKeymap(strings.TrimRight(string(data), "\x00")); err == nil {
			w.keymap = km
			if w.compose == nil {
				w.compose = &KeyHandler{}
			}
			w.modState = w.normalizedModStateLocked()
			return []Event{MappingNotifyEvent{}}
		}
	case 1: // enter(serial, surface, keys)
		w.lastSerial = r.u32()
		_ = r.u32() // surface
		keys := r.array()
		events := []Event{FocusInEvent{}}
		// The modifiers event for the new focus arrives after
		// enter, so seed the modifier state from the held keys
		// themselves; otherwise ctrl+f held across a focus change
		// would synthesize as a plain f.
		if w.keymap != nil {
			for i := 0; i+4 <= len(keys); i += 4 {
				key := binary.LittleEndian.Uint32(keys[i:])
				if res, ok := w.keymap.Lookup(key, w.modRaw); ok {
					w.modState |= modifierBitForKeysym(res.KeysymCode)
				}
			}
		}
		// Keys already held when focus arrives are listed here and
		// get no separate key event; without synthesizing their
		// presses, the first keystroke after a focus change is lost.
		for len(keys) >= 4 {
			key := binary.LittleEndian.Uint32(keys)
			keys = keys[4:]
			if ev, _ := w.translateKeyLocked(key); ev != nil {
				w.pressed[key] = *ev
				events = append(events, *ev)
			}
		}
		return events
	case 2: // leave(serial, surface)
		// Releases for keys still held go out before the focus
		// change; their physical releases happen elsewhere and
		// would otherwise never be reported.
		events := w.releaseAllKeysLocked()
		w.modRaw.Depressed, w.modRaw.Latched = 0, 0
		w.modState = w.normalizedModStateLocked()
		return append(events, FocusOutEvent{})
	case 3: // key(serial, time, key, state)
		w.lastSerial = r.u32()
		_ = r.u32()
		key := r.u32()
		pressed := r.u32() == 1
		if !pressed {
			if w.repeatKey == key {
				w.nextRepeat = time.Time{}
				w.repeatKey = 0
			}
			stored, ok := w.pressed[key]
			delete(w.pressed, key)
			if !ok {
				// Release without a press we saw (focus arrived
				// mid-hold before the enter keys were stored, or
				// the press was unmapped): report it from a fresh
				// lookup so the app can drop the key.
				ev, _ := w.translateKeyLocked(key)
				if ev == nil {
					return nil
				}
				if w.compose != nil && isDeadKeysym(xproto.Keysym(ev.KeySym)) {
					// A release must not arm dead-key composition.
					w.compose.pendingDead = 0
				}
				stored = *ev
			}
			return []Event{releaseEvent(stored, w.modState, w.stillPressedLocked())}
		}
		ev, repeatable := w.translateKeyLocked(key)
		if ev == nil {
			return nil
		}
		w.pressed[key] = *ev
		if repeatable && w.repeatRate > 0 {
			w.repeatKey = key
			delay := w.repeatDelay
			if delay <= 0 {
				delay = 400
			}
			w.nextRepeat = time.Now().Add(time.Duration(delay) * time.Millisecond)
		} else {
			// A modifier or dead key press takes over from the
			// key that was repeating.
			w.repeatKey = 0
			w.nextRepeat = time.Time{}
		}
		return []Event{*ev}
	case 4: // modifiers(serial, depressed, latched, locked, group)
		_ = r.u32()
		w.modRaw = ModifierState{
			Depressed: Modifiers(r.u32()),
			Latched:   Modifiers(r.u32()),
			Locked:    Modifiers(r.u32()),
			Group:     int(r.u32()),
		}
		w.modState = w.normalizedModStateLocked()
	case 5: // repeat_info(rate, delay)
		w.repeatRate = int(r.i32())
		w.repeatDelay = int(r.i32())
	}
	return nil
}

// normalizedModStateLocked resolves the raw wl_keyboard modifiers
// into semantic State bits through the keymap.
func (w *waylandWindow) normalizedModStateLocked() uint16 {
	if w.keymap != nil {
		return w.keymap.NormalizeState(w.modRaw.Effective())
	}
	return uint16(w.modRaw.Effective()) & 0xff
}

func (w *waylandWindow) stillPressedLocked() []KeyPressEvent {
	out := make([]KeyPressEvent, 0, len(w.pressed))
	for _, ev := range w.pressed {
		out = append(out, ev)
	}
	return out
}

// releaseAllKeysLocked synthesizes releases for every stored press
// and clears the pressed set and any pending repeat.
func (w *waylandWindow) releaseAllKeysLocked() []Event {
	if len(w.pressed) == 0 {
		w.nextRepeat = time.Time{}
		w.repeatKey = 0
		return nil
	}
	events := make([]Event, 0, len(w.pressed))
	for _, ev := range synthesizedReleases(w.stillPressedLocked()) {
		events = append(events, ev)
	}
	w.pressed = map[uint32]KeyPressEvent{}
	w.nextRepeat = time.Time{}
	w.repeatKey = 0
	return events
}

func (w *waylandWindow) translateKeyLocked(evdevKey uint32) (*KeyPressEvent, bool) {
	if w.keymap == nil {
		return nil, false
	}
	res, ok := w.keymap.Lookup(evdevKey, w.modRaw)
	if !ok || res.KeysymCode == 0 {
		return nil, false
	}
	if w.compose == nil {
		w.compose = &KeyHandler{}
	}
	// A modifier key's press carries its own bit, whether or not the
	// compositor's modifiers event for it has arrived yet.
	state := w.modState | modifierBitForKeysym(res.KeysymCode)
	appCursor := w.owner != nil && w.owner.AppCursorFunc != nil && w.owner.AppCursorFunc()
	altScreen := w.owner != nil && w.owner.AltScreenFunc != nil && w.owner.AltScreenFunc()
	b, act := w.compose.translateKeysym(xproto.Keysym(res.KeysymCode), state, appCursor, altScreen)
	repeatable := !res.Dead && !(res.KeysymCode >= 0xffe1 && res.KeysymCode <= 0xffee) &&
		res.KeysymCode != 0xff7f
	return &KeyPressEvent{
		Detail: byte(evdevKey + 8), State: state, PressState: state,
		KeySym: res.KeysymCode, Bytes: b, Action: act, Type: KeyPress,
		Rune: res.UnshiftedRune, ShiftedRune: res.ShiftedRune,
		BaseRune: res.BaseRune, Text: keyText(state, b),
	}, repeatable
}

func (w *waylandWindow) fireRepeat() {
	w.mu.Lock()
	stored, ok := w.pressed[w.repeatKey]
	if w.repeatKey == 0 || !ok || w.repeatRate <= 0 {
		w.nextRepeat = time.Time{}
		w.mu.Unlock()
		return
	}
	if w.compose == nil {
		w.compose = &KeyHandler{}
	}
	appCursor := w.owner != nil && w.owner.AppCursorFunc != nil && w.owner.AppCursorFunc()
	altScreen := w.owner != nil && w.owner.AltScreenFunc != nil && w.owner.AltScreenFunc()
	ev := w.compose.repeatEvent(stored, w.modState, appCursor, altScreen)
	w.nextRepeat = time.Now().Add(time.Second / time.Duration(w.repeatRate))
	w.mu.Unlock()
	select {
	case w.eventCh <- ev:
	case <-w.done:
	}
}

// --- clipboard -----------------------------------------------------------

func (w *waylandWindow) dataDeviceEventLocked(opcode uint16, r *wlReader, primary bool) []Event {
	if primary {
		switch opcode {
		case 0: // data_offer(id)
			id := r.u32()
			w.offers[id] = &wlOffer{id: id, primary: true}
		case 1: // selection(offer)
			if old := w.primaryOffer; old != 0 {
				w.sendLocked(old, 1) // primary offer destroy
				delete(w.offers, old)
			}
			w.primaryOffer = r.u32()
		}
		return nil
	}
	switch opcode {
	case 0: // data_offer(id)
		id := r.u32()
		w.offers[id] = &wlOffer{id: id}
	case 5: // selection(offer)
		if old := w.selectionOffer; old != 0 {
			w.sendLocked(old, 2) // wl_data_offer.destroy
			delete(w.offers, old)
		}
		w.selectionOffer = r.u32()
	}
	return nil
}

func (w *waylandWindow) sourceEventLocked(src *wlSource, opcode uint16, r *wlReader, fds *fdQueue) []Event {
	// wl_data_source: target0 send1 cancelled2 ...;
	// zwp_primary_selection_source_v1: send0 cancelled1.
	sendOp, cancelOp := uint16(1), uint16(2)
	if src.primary {
		sendOp, cancelOp = 0, 1
	}
	switch opcode {
	case sendOp:
		_ = r.str() // mime type
		fd := fds.pop()
		if fd < 0 {
			return nil
		}
		text := src.text
		go func() {
			f := os.NewFile(uintptr(fd), "selection")
			_, _ = io.WriteString(f, text)
			_ = f.Close()
		}()
	case cancelOp:
		delete(w.sources, src.id)
		if w.clipSource == src.id {
			w.clipSource = 0
		}
		if w.primSource == src.id {
			w.primSource = 0
		}
	}
	return nil
}

func (w *waylandWindow) setSelectionLocked(text string, primary bool) {
	if primary {
		if w.primaryMgr == 0 || w.primaryDevice == 0 {
			return
		}
		if w.primSource != 0 {
			w.sendLocked(w.primSource, 1) // destroy
			delete(w.sources, w.primSource)
			w.primSource = 0
		}
		if text == "" {
			w.sendLocked(w.primaryDevice, 0, argU(0), argU(w.lastSerial))
			return
		}
		id := w.allocIDLocked()
		w.sendLocked(w.primaryMgr, 0, argU(id)) // create_source
		w.sources[id] = &wlSource{id: id, text: text, primary: true}
		for _, mime := range []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain"} {
			w.sendLocked(id, 0, argS(mime)) // offer
		}
		w.primSource = id
		w.sendLocked(w.primaryDevice, 0, argU(id), argU(w.lastSerial)) // set_selection
		return
	}
	if w.dataMgr == 0 || w.dataDevice == 0 {
		return
	}
	if w.clipSource != 0 {
		w.sendLocked(w.clipSource, 1) // destroy
		delete(w.sources, w.clipSource)
		w.clipSource = 0
	}
	if text == "" {
		w.sendLocked(w.dataDevice, 1, argU(0), argU(w.lastSerial))
		return
	}
	id := w.allocIDLocked()
	w.sendLocked(w.dataMgr, 0, argU(id)) // create_data_source
	w.sources[id] = &wlSource{id: id, text: text}
	for _, mime := range []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain"} {
		w.sendLocked(id, 0, argS(mime)) // offer
	}
	w.clipSource = id
	w.sendLocked(w.dataDevice, 1, argU(id), argU(w.lastSerial)) // set_selection
}

func (w *waylandWindow) pasteLocked(primary bool) {
	offerID := w.selectionOffer
	if primary {
		offerID = w.primaryOffer
	}
	offer := w.offers[offerID]
	if offer == nil {
		return
	}
	mime := ""
	for _, want := range []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING"} {
		for _, have := range offer.mimes {
			if have == want {
				mime = want
				break
			}
		}
		if mime != "" {
			break
		}
	}
	if mime == "" {
		return
	}
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		return
	}
	// wl_data_offer.receive(mime, fd) / primary offer.receive(mime, fd):
	// both are opcode 1 on the data offer, 0 on the primary offer.
	receiveOp := uint16(1)
	if primary {
		receiveOp = 0
	}
	w.sendFDLocked(offerID, receiveOp, int(writeEnd.Fd()), argS(mime))
	_ = writeEnd.Close()
	go func() {
		data, _ := io.ReadAll(io.LimitReader(readEnd, 16<<20))
		_ = readEnd.Close()
		if len(data) > 0 {
			select {
			case w.eventCh <- PasteNotifyEvent{Text: string(data)}:
			case <-w.done:
			}
		}
	}()
}

// --- Window method set ---------------------------------------------------

func (w *waylandWindow) SetTitle(title string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.title = title
	if w.toplevel != 0 {
		w.sendLocked(w.toplevel, 2, argS(title))
	}
}

func (w *waylandWindow) SetOpacity(opacity float64) {
	if opacity < 0.1 {
		opacity = 0.1
	}
	if opacity > 1 {
		opacity = 1
	}
	w.mu.Lock()
	w.opacity = opacity
	w.mu.Unlock()
}

func (w *waylandWindow) StartResize(direction int, rootX, rootY int16) {
	edges := map[int]uint32{
		ResizeTopLeft: 4, ResizeTop: 1, ResizeTopRight: 7, ResizeRight: 6,
		ResizeBottomRight: 8, ResizeBottom: 2, ResizeBottomLeft: 5, ResizeLeft: 3,
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if direction == ResizeMove {
		w.sendLocked(w.toplevel, 5, argU(w.seat), argU(w.lastSerial)) // move
		return
	}
	if e, ok := edges[direction]; ok {
		w.sendLocked(w.toplevel, 6, argU(w.seat), argU(w.lastSerial), argU(e)) // resize
	}
}

func (w *waylandWindow) StartDrag(rootX, rootY int16) {
	w.StartResize(ResizeMove, rootX, rootY)
}

func (w *waylandWindow) Minimize() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sendLocked(w.toplevel, 13) // set_minimized
}

func (w *waylandWindow) ToggleMaximize() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.maximized {
		w.sendLocked(w.toplevel, 10) // unset_maximized
	} else {
		w.sendLocked(w.toplevel, 9) // set_maximized
	}
}

func (w *waylandWindow) SetMinSize(minW, minH uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.minW, w.minH = int(minW), int(minH)
	if w.toplevel != 0 {
		w.sendLocked(w.toplevel, 8, argI(int32(minW)), argI(int32(minH)))
	}
}

func (w *waylandWindow) Events() <-chan Event { return w.eventCh }

func (w *waylandWindow) SetClipboard(text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.setSelectionLocked(text, false)
}

func (w *waylandWindow) SetPrimary(text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.setSelectionLocked(text, true)
}

func (w *waylandWindow) Paste() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pasteLocked(false)
}

func (w *waylandWindow) PastePrimary() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pasteLocked(true)
}

func (w *waylandWindow) Close() {
	w.closeOne.Do(func() {
		close(w.done)
		w.mu.Lock()
		w.closed = true
		if w.toplevel != 0 {
			w.sendLocked(w.toplevel, 0)
		}
		if w.xdgSurface != 0 {
			w.sendLocked(w.xdgSurface, 0)
		}
		if w.surface != 0 {
			w.sendLocked(w.surface, 0)
		}
		w.mu.Unlock()
		_ = w.conn.Close()
		select {
		case <-w.loopDone:
		case <-time.After(2 * time.Second):
		}
		w.mu.Lock()
		for _, buf := range w.buffers {
			buf.pool.refs--
			if buf.pool.refs == 0 {
				_ = unix.Munmap(buf.pool.data)
			}
		}
		w.buffers = map[uint32]*wlBuffer{}
		w.mu.Unlock()
	})
}
