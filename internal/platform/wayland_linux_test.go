//go:build linux

package platform

import (
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// fakeCompositor speaks just enough Wayland to exercise the backend end to
// end: registry, xdg configure, shm buffers, frame callbacks, seat input
// and clipboard offers.
type fakeCompositor struct {
	t    *testing.T
	conn *net.UnixConn
	mu   sync.Mutex

	ids       map[string]uint32 // interface -> bound object id
	surface   uint32
	xdgSurf   uint32
	toplevel  uint32
	pointer   uint32
	keyboard  uint32
	dataDev   uint32
	primDev   uint32
	attached  []uint32
	commits   int
	titles    []string
	clipMime  []string
	selection uint32
	fds       []int
	offerID   uint32
}

func (f *fakeCompositor) send(id uint32, opcode uint16, args ...wlArg) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, _ = f.conn.Write(encodeMessage(id, opcode, args...))
}

func (f *fakeCompositor) sendFD(id uint32, opcode uint16, fd int, args ...wlArg) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, _, _ = f.conn.WriteMsgUnix(encodeMessage(id, opcode, args...),
		syscall.UnixRights(fd), nil)
}

func (f *fakeCompositor) serve(conn *net.UnixConn) {
	buf := []byte{}
	tmp := make([]byte, 32768)
	oob := make([]byte, 256)
	for {
		n, oobn, _, _, err := conn.ReadMsgUnix(tmp, oob)
		if err != nil {
			return
		}
		if oobn > 0 {
			if cmsgs, err := syscall.ParseSocketControlMessage(oob[:oobn]); err == nil {
				for _, cmsg := range cmsgs {
					if rights, err := syscall.ParseUnixRights(&cmsg); err == nil {
						f.mu.Lock()
						f.fds = append(f.fds, rights...)
						f.mu.Unlock()
					}
				}
			}
		}
		buf = append(buf, tmp[:n]...)
		for len(buf) >= 8 {
			id := binary.LittleEndian.Uint32(buf)
			word := binary.LittleEndian.Uint32(buf[4:])
			size := int(word >> 16)
			if size < 8 || len(buf) < size {
				break
			}
			body := make([]byte, size-8)
			copy(body, buf[8:size])
			buf = buf[size:]
			f.handle(id, uint16(word), body)
		}
	}
}

func (f *fakeCompositor) handle(id uint32, opcode uint16, body []byte) {
	r := &wlReader{body: body}
	// Snapshot shared state under the lock: the test goroutine
	// writes offerID and reads the object ids while serve runs.
	f.mu.Lock()
	ids := make(map[string]uint32, len(f.ids))
	for k, v := range f.ids {
		ids[k] = v
	}
	xdgSurf, toplevel, surface := f.xdgSurf, f.toplevel, f.surface
	selection, offerID := f.selection, f.offerID
	f.mu.Unlock()
	switch {
	case id == 1 && opcode == 1: // get_registry
		registry := r.u32()
		globals := []struct {
			name  uint32
			iface string
			ver   uint32
		}{
			{1, "wl_compositor", 5}, {2, "wl_shm", 1}, {3, "xdg_wm_base", 5},
			{4, "wl_seat", 7}, {5, "wl_data_device_manager", 3},
			{6, "zwp_primary_selection_device_manager_v1", 1},
			{7, "zxdg_decoration_manager_v1", 1},
			{8, "wp_fractional_scale_manager_v1", 1},
			{9, "wp_viewporter", 1}, {10, "wp_cursor_shape_manager_v1", 1},
			{11, "wl_output", 4},
		}
		for _, g := range globals {
			f.send(registry, 0, argU(g.name), argS(g.iface), argU(g.ver))
		}
		f.mu.Lock()
		f.ids["registry"] = registry
		f.mu.Unlock()
	case id == 1 && opcode == 0: // sync
		f.send(r.u32(), 0, argU(1))
	case id == ids["registry"] && opcode == 0: // bind
		name := r.u32()
		iface := r.str()
		_ = r.u32()
		obj := r.u32()
		f.mu.Lock()
		f.ids[iface] = obj
		f.mu.Unlock()
		_ = name
		if iface == "wl_seat" {
			f.send(obj, 0, argU(3)) // capabilities: pointer + keyboard
		}
		if iface == "wl_output" {
			f.send(obj, 3, argI(1)) // scale 1
		}
	case id == ids["wl_compositor"] && opcode == 0: // create_surface
		f.mu.Lock()
		if f.surface == 0 {
			f.surface = r.u32()
		} else {
			_ = r.u32() // cursor surface
		}
		f.mu.Unlock()
	case id == ids["xdg_wm_base"] && opcode == 2: // get_xdg_surface
		f.mu.Lock()
		f.xdgSurf = r.u32()
		f.mu.Unlock()
	case id == xdgSurf && opcode == 1: // get_toplevel
		f.mu.Lock()
		f.toplevel = r.u32()
		f.mu.Unlock()
	case id == toplevel && opcode == 2: // set_title
		f.mu.Lock()
		f.titles = append(f.titles, r.str())
		f.mu.Unlock()
	case id == ids["wl_seat"] && opcode == 0: // get_pointer
		f.mu.Lock()
		f.pointer = r.u32()
		ptr, surf := f.pointer, f.surface
		f.mu.Unlock()
		f.send(ptr, 0, argU(10), argU(surf), argF(5), argF(5)) // enter
	case id == ids["wl_seat"] && opcode == 1: // get_keyboard
		f.mu.Lock()
		f.keyboard = r.u32()
		kb, surf := f.keyboard, f.surface
		f.mu.Unlock()
		// keymap via pipe fd
		readEnd, writeEnd, err := os.Pipe()
		if err == nil {
			go func() {
				_, _ = writeEnd.WriteString(sampleKeymap)
				_ = writeEnd.Close()
			}()
			f.sendFD(kb, 0, int(readEnd.Fd()),
				argU(1), argU(uint32(len(sampleKeymap))))
			_ = readEnd.Close()
		}
		f.send(kb, 5, argI(25), argI(400))                          // repeat_info
		f.send(kb, 4, argU(11), argU(0), argU(0), argU(0), argU(0)) // modifiers
		f.send(kb, 1, argU(12), argU(surf), wlArg{kind: 'a'})       // enter
	case id == ids["wl_data_device_manager"] && opcode == 1: // get_data_device
		f.mu.Lock()
		f.dataDev = r.u32()
		f.mu.Unlock()
	case id == ids["zwp_primary_selection_device_manager_v1"] && opcode == 1:
		f.mu.Lock()
		f.primDev = r.u32()
		f.mu.Unlock()
	case id == surface && opcode == 1: // attach
		f.mu.Lock()
		f.attached = append(f.attached, r.u32())
		f.mu.Unlock()
	case id == surface && opcode == 3: // frame
		f.send(r.u32(), 0, argU(100)) // callback done
	case id == surface && opcode == 6: // commit
		f.mu.Lock()
		f.commits++
		first := f.commits == 1
		attached := append([]uint32(nil), f.attached...)
		f.mu.Unlock()
		if first {
			// toplevel configure 800x600, then xdg_surface configure
			states := make([]byte, 4)
			binary.LittleEndian.PutUint32(states, 4) // activated
			f.send(toplevel, 0, argI(800), argI(600), wlArg{kind: 'a', b: states})
			f.send(xdgSurf, 0, argU(1))
		}
		for _, bufID := range attached {
			f.send(bufID, 0) // wl_buffer.release
		}
	case id == ids["wl_data_device_manager"] && opcode == 0: // create_data_source
		f.mu.Lock()
		f.selection = r.u32()
		f.mu.Unlock()
	case id == offerID && (opcode == 1 || opcode == 0): // offer.receive
		f.mu.Lock()
		var fd int = -1
		if len(f.fds) > 0 {
			fd = f.fds[len(f.fds)-1]
			f.fds = f.fds[:len(f.fds)-1]
		}
		f.mu.Unlock()
		if fd >= 0 {
			_, _ = syscall.Write(fd, []byte("pasted text"))
			_ = syscall.Close(fd)
		}
	case id == selection && opcode == 0: // source offer(mime)
		f.mu.Lock()
		f.clipMime = append(f.clipMime, r.str())
		f.mu.Unlock()
	}
}

func TestWaylandBackendAgainstFakeCompositor(t *testing.T) {
	dir := t.TempDir()
	sockPath := filepath.Join(dir, "wayland-test")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	fake := &fakeCompositor{t: t, ids: map[string]uint32{}}
	go func() {
		conn, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		fake.mu.Lock()
		fake.conn = conn
		fake.mu.Unlock()
		fake.serve(conn)
	}()

	t.Setenv("TERRAT_BACKEND", "wayland")
	t.Setenv("WAYLAND_DISPLAY", sockPath)
	win, err := NewWindow("Terrat test", 800, 600, "", nil)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	defer win.Close()

	events := win.Events()
	nextEvent := func(want string) Event {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-events:
				switch want {
				case "configure":
					if _, ok := ev.(ConfigureNotifyEvent); ok {
						return ev
					}
				case "key":
					if _, ok := ev.(KeyPressEvent); ok {
						return ev
					}
				case "button":
					if _, ok := ev.(ButtonPressEvent); ok {
						return ev
					}
				case "paste":
					if _, ok := ev.(PasteNotifyEvent); ok {
						return ev
					}
				case "close":
					if _, ok := ev.(CloseRequestEvent); ok {
						return ev
					}
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s event", want)
			}
		}
	}

	cfg := nextEvent("configure").(ConfigureNotifyEvent)
	if cfg.Width != 800 || cfg.Height != 600 {
		t.Fatalf("configure = %dx%d, want 800x600", cfg.Width, cfg.Height)
	}

	// Blit a full frame; the fake compositor releases the buffer and
	// completes the frame callback, so a second Blit must also go out.
	pixels := make([]byte, 800*600*4)
	for i := range pixels {
		pixels[i] = 0xff
	}
	win.Blit(pixels, 800, 600)
	win.Blit(pixels, 800, 600)
	deadline := time.Now().Add(3 * time.Second)
	for {
		fake.mu.Lock()
		commits, attached := fake.commits, len(fake.attached)
		fake.mu.Unlock()
		if commits >= 3 && attached >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("commits=%d attached=%d, want >=3 commits and >=2 attaches", commits, attached)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Keyboard: evdev 30 is AC01 = 'a' in the sample keymap.
	fake.mu.Lock()
	kb, ptr, top := fake.keyboard, fake.pointer, fake.toplevel
	fake.mu.Unlock()
	if kb == 0 || ptr == 0 || top == 0 {
		t.Fatalf("seat objects missing: keyboard=%d pointer=%d toplevel=%d", kb, ptr, top)
	}
	fake.send(kb, 3, argU(20), argU(0), argU(30), argU(1)) // key press 'a'
	key := nextEvent("key").(KeyPressEvent)
	if string(key.Bytes) != "a" || key.Type != KeyPress || key.Text != "a" ||
		key.Rune != 'a' || key.ShiftedRune != 'A' || key.BaseRune != 'a' {
		t.Fatalf("key press = %+v, want 'a' press with alternates", key)
	}
	fake.send(kb, 3, argU(21), argU(0), argU(30), argU(0)) // release
	rel := nextEvent("key").(KeyPressEvent)
	if rel.Type != KeyRelease || rel.KeySym != 'a' || rel.Bytes != nil ||
		rel.Action != ActionNone || rel.Text != "" || rel.PressState != key.State {
		t.Fatalf("key release = %+v, want release mirroring the press", rel)
	}

	// Pointer button BTN_LEFT and a wheel notch via axis_value120.
	fake.send(ptr, 3, argU(22), argU(0), argU(0x110), argU(1))
	btn := nextEvent("button").(ButtonPressEvent)
	if btn.Detail != 1 {
		t.Fatalf("button detail = %d, want 1", btn.Detail)
	}
	fake.send(ptr, 3, argU(23), argU(0), argU(0x110), argU(0))
	fake.send(ptr, 9, argU(0), argI(120)) // axis_value120 vertical +120
	wheel := nextEvent("button").(ButtonPressEvent)
	if wheel.Detail != 5 {
		t.Fatalf("wheel detail = %d, want 5 (scroll down)", wheel.Detail)
	}

	// Clipboard ownership: SetClipboard must create a source offering text.
	win.SetClipboard("hello")
	deadline = time.Now().Add(3 * time.Second)
	for {
		fake.mu.Lock()
		mimes := append([]string(nil), fake.clipMime...)
		fake.mu.Unlock()
		if len(mimes) > 0 {
			if mimes[0] != "text/plain;charset=utf-8" {
				t.Fatalf("clipboard mime = %q", mimes[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("SetClipboard created no data source offer")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Paste: compositor offers a selection, client receives over a pipe.
	fake.mu.Lock()
	dataDev := fake.dataDev
	fake.offerID = 0xff000001
	fake.mu.Unlock()
	fake.send(dataDev, 0, argU(0xff000001))                    // data_offer
	fake.send(0xff000001, 0, argS("text/plain;charset=utf-8")) // offer mime
	fake.send(dataDev, 5, argU(0xff000001))                    // selection
	// Give the client a moment to record the offer before Paste.
	time.Sleep(50 * time.Millisecond)
	win.Paste()
	paste := nextEvent("paste").(PasteNotifyEvent)
	if paste.Text != "pasted text" {
		t.Fatalf("paste text = %q", paste.Text)
	}

	// Close request from the compositor.
	fake.send(top, 1)
	nextEvent("close")
}

func TestBackendChoice(t *testing.T) {
	t.Setenv("TERRAT_BACKEND", "x11")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if name, forced := backendChoice(); name != "x11" || !forced {
		t.Fatalf("forced x11: got %s forced=%v", name, forced)
	}
	t.Setenv("TERRAT_BACKEND", "")
	if name, forced := backendChoice(); name != "wayland" || forced {
		t.Fatalf("auto wayland: got %s forced=%v", name, forced)
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	if name, _ := backendChoice(); name != "x11" {
		t.Fatalf("auto x11: got %s", name)
	}
}
