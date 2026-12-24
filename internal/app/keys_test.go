package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/platform"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

func keyEvent(detail uint8, keysym uint32, state uint16, typ platform.KeyEventType) platform.KeyPressEvent {
	return platform.KeyPressEvent{Detail: detail, KeySym: keysym, State: state, PressState: state, Type: typ}
}

// A bound press runs its action and is consumed: its repeat re-fires
// the binding and its release never reaches the program.
func TestBoundKeyConsumedRepeatRelease(t *testing.T) {
	a := newHeadlessApp(t, 1050, 680)
	press := keyEvent(28, 't', ctrlShift, platform.KeyPress)
	press.Bytes = []byte{0x14}
	a.handleEvent(press, nil, nil)
	if len(a.tabs) != 2 {
		t.Fatalf("tabs = %d after new_tab press", len(a.tabs))
	}
	if c, ok := a.consumedPress[28]; !ok || c.action != "new_tab" {
		t.Fatalf("consumed = %+v, %v", c, ok)
	}
	repeat := press
	repeat.Type = platform.KeyRepeat
	a.handleEvent(repeat, nil, nil)
	if len(a.tabs) != 3 {
		t.Fatalf("tabs = %d after repeat, want re-fired binding", len(a.tabs))
	}
	release := press
	release.Type = platform.KeyRelease
	release.Bytes = nil
	a.handleEvent(release, nil, nil)
	if len(a.tabs) != 3 {
		t.Fatalf("release re-triggered the shortcut: tabs = %d", len(a.tabs))
	}
	if _, ok := a.consumedPress[28]; ok {
		t.Fatal("consumed entry survived release")
	}
}

// An unbound default chord reaches the program: with search unbound,
// Ctrl+Shift+F is not consumed and encodes for the PTY.
func TestUnboundChordReachesPTY(t *testing.T) {
	a := newHeadlessApp(t, 1050, 680)
	bindings, _, err := config.ResolveBindings(map[string]string{"search": "none"})
	if err != nil {
		t.Fatal(err)
	}
	a.setKeybindings(bindings)
	press := keyEvent(41, 'f', ctrlShift, platform.KeyPress)
	press.Bytes = []byte{0x06}
	press.Action = platform.ActionSearch // hint must be ignored
	a.handleEvent(press, nil, nil)
	if a.isSearchOpen {
		t.Fatal("unbound search chord opened search via the Action hint")
	}
	if _, ok := a.consumedPress[41]; ok {
		t.Fatal("unbound chord was consumed")
	}
	if got := encodeKeyForPTY(press, a.activePane()); len(got) == 0 {
		t.Fatal("unbound chord encodes to nothing")
	}
	// Bound again, the same chord is the shortcut.
	a.setKeybindings(nil)
	a.handleEvent(press, nil, nil)
	if !a.isSearchOpen {
		t.Fatal("bound search chord did not open search")
	}
}

// Scroll bindings are the program's on the alternate screen.
func TestScrollBindingAltScreenUnbound(t *testing.T) {
	a := newHeadlessApp(t, 1050, 680)
	p := a.activePane()
	press := keyEvent(112, 0xff55, platform.ModShift, platform.KeyPress) // Shift+PageUp
	press.Bytes = []byte("\x1b[5;2~")
	a.handleEvent(press, nil, nil)
	if _, ok := a.consumedPress[112]; !ok {
		t.Fatal("scroll_up press on main screen not consumed")
	}
	a.handleEvent(keyEvent(112, 0xff55, platform.ModShift, platform.KeyRelease), nil, nil)

	_, _ = p.Term.Write([]byte("\x1b[?1049h"))
	if !p.Term.IsAlt() {
		t.Fatal("alt screen not entered")
	}
	a.handleEvent(press, nil, nil)
	if _, ok := a.consumedPress[112]; ok {
		t.Fatal("scroll_up consumed on alt screen; chord belongs to the program")
	}
}

// Modal keys never reach the program, and only toggle bindings get
// through a modal.
func TestModalKeyPrecedence(t *testing.T) {
	a := newHeadlessApp(t, 1050, 680)
	// Open search with its binding.
	a.handleEvent(keyEvent(41, 'f', ctrlShift, platform.KeyPress), nil, nil)
	if !a.isSearchOpen {
		t.Fatal("search did not open")
	}
	a.handleEvent(keyEvent(41, 'f', ctrlShift, platform.KeyRelease), nil, nil)
	// Typing goes to the query.
	press := keyEvent(53, 'x', 0, platform.KeyPress)
	press.Text = "x"
	press.Bytes = []byte("x")
	a.handleEvent(press, nil, nil)
	if a.searchQuery != "x" {
		t.Fatalf("search query = %q", a.searchQuery)
	}
	if c, ok := a.consumedPress[53]; !ok || !c.modal {
		t.Fatalf("modal key not recorded consumed: %+v", c)
	}
	a.handleEvent(keyEvent(53, 'x', 0, platform.KeyRelease), nil, nil)
	// A non-toggle binding does not fire through search.
	a.handleEvent(keyEvent(28, 't', ctrlShift, platform.KeyPress), nil, nil)
	if len(a.tabs) != 1 {
		t.Fatal("new_tab fired through the search modal")
	}
	a.handleEvent(keyEvent(28, 't', ctrlShift, platform.KeyRelease), nil, nil)
	// The search toggle closes it.
	a.handleEvent(keyEvent(41, 'f', ctrlShift, platform.KeyPress), nil, nil)
	if a.isSearchOpen {
		t.Fatal("search toggle did not close search")
	}
}

// Kitty encoding: press and release are reported under report-events,
// and a consumed shortcut's release is not.
func TestKittyPressReleaseToPTY(t *testing.T) {
	a := newHeadlessApp(t, 1050, 680)
	out := filepath.Join(t.TempDir(), "keys")
	if err := a.openTab("", "/bin/sh", "-c", "stty raw -echo; cat > "+out); err != nil {
		t.Fatal(err)
	}
	p := a.activePane()
	_, _ = p.Term.Write([]byte("\x1b[>3u")) // disambiguate + report events
	if p.Term.KittyKeyboardFlags() != 3 {
		t.Fatalf("kitty flags = %d", p.Term.KittyKeyboardFlags())
	}
	press := keyEvent(38, 'a', platform.ModCtrl, platform.KeyPress)
	press.Bytes = []byte{0x01}
	press.Rune = 'a'
	a.handleEvent(press, nil, nil)
	release := keyEvent(38, 'a', platform.ModCtrl, platform.KeyRelease)
	release.Rune = 'a'
	a.handleEvent(release, nil, nil)

	deadline := time.Now().Add(3 * time.Second)
	var data []byte
	for time.Now().Before(deadline) {
		data, _ = os.ReadFile(out)
		if strings.Contains(string(data), ":3") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if string(data) != "\x1b[97;5u\x1b[97;5:3u" {
		t.Fatalf("pty received %q, want kitty press and release", data)
	}
}

func TestMouseEncodingLevels(t *testing.T) {
	term := terminal.New(80, 24)
	if _, ok := encodeMouseEvent(term, 0, true, 10, 5, 0); ok {
		t.Fatal("mouse reported with tracking off")
	}
	_, _ = term.Write([]byte("\x1b[?1000h\x1b[?1006h"))
	got, ok := encodeMouseEvent(term, 0, true, 10, 5, platform.ModCtrl)
	if !ok || string(got) != "\x1b[<16;10;5M" {
		t.Fatalf("SGR press = %q, %v", got, ok)
	}
	got, ok = encodeMouseEvent(term, 0, false, 10, 5, 0)
	if !ok || string(got) != "\x1b[<0;10;5m" {
		t.Fatalf("SGR release = %q, %v", got, ok)
	}
	if _, ok := encodeMouseEvent(term, 32, true, 10, 5, 0); ok {
		t.Fatal("motion reported at DEC 1000")
	}
	_, _ = term.Write([]byte("\x1b[?1002h"))
	if _, ok := encodeMouseEvent(term, 35, true, 10, 5, 0); ok {
		t.Fatal("buttonless motion reported at DEC 1002")
	}
	got, ok = encodeMouseEvent(term, 32, true, 10, 5, 0)
	if !ok || string(got) != "\x1b[<32;10;5M" {
		t.Fatalf("1002 motion = %q, %v", got, ok)
	}
	_, _ = term.Write([]byte("\x1b[?1003h"))
	got, ok = encodeMouseEvent(term, 35, true, 10, 5, 0)
	if !ok || string(got) != "\x1b[<35;10;5M" {
		t.Fatalf("1003 motion = %q, %v", got, ok)
	}
	// URXVT takes over when SGR is off.
	_, _ = term.Write([]byte("\x1b[?1006l\x1b[?1015h"))
	got, ok = encodeMouseEvent(term, 0, true, 10, 5, 0)
	if !ok || string(got) != "\x1b[32;10;5M" {
		t.Fatalf("URXVT press = %q, %v", got, ok)
	}
	got, ok = encodeMouseEvent(term, 0, false, 10, 5, 0)
	if !ok || string(got) != "\x1b[35;10;5M" {
		t.Fatalf("URXVT release = %q, %v", got, ok)
	}
	// Legacy: no releases, no coordinates past 223.
	_, _ = term.Write([]byte("\x1b[?1015l"))
	got, ok = encodeMouseEvent(term, 64, true, 10, 5, 0)
	if !ok || string(got) != "\x1b[M\x60\x2a\x25" {
		t.Fatalf("legacy wheel = %q, %v", got, ok)
	}
	if _, ok := encodeMouseEvent(term, 0, false, 10, 5, 0); ok {
		t.Fatal("legacy release reported")
	}
	if _, ok := encodeMouseEvent(term, 0, true, 300, 5, 0); ok {
		t.Fatal("legacy coordinate past 223 reported")
	}
}

func TestSyncOutputHoldsFrame(t *testing.T) {
	a := newHeadlessApp(t, 1050, 680)
	p := a.activePane()
	_, _ = p.Term.Write([]byte("\x1b[?2026h"))
	if !a.syncOutputHeld() {
		t.Fatal("frame not held under synchronized output")
	}
	a.renderScreen(true)
	if !a.syncPresentPending {
		t.Fatal("held frame not marked pending")
	}
	a.presentSyncFrame(true)
	if !a.syncPresentPending {
		t.Fatal("held frame presented early")
	}
	_, _ = p.Term.Write([]byte("\x1b[?2026l"))
	a.presentSyncFrame(true)
	if a.syncPresentPending {
		t.Fatal("frame still pending after synchronized output ended")
	}
}

func TestApplyReloadedConfig(t *testing.T) {
	a := newHeadlessApp(t, 1050, 680)
	a.config = config.DefaultConfig()
	cfg := config.DefaultConfig()
	cfg.Theme = "tokyo-night"
	cfg.FontSize = 15
	cfg.Rewind = true
	cfg.Keybindings = map[string]string{"new_tab": "ctrl+alt+t"}
	bindings, _, err := config.ResolveBindings(cfg.Keybindings)
	if err != nil {
		t.Fatal(err)
	}
	a.applyReloadedConfig(cfg, bindings)
	if a.config != cfg || a.bindings != bindings {
		t.Fatal("config/bindings not swapped")
	}
	if a.activeTheme.ID != "tokyo-night" {
		t.Fatalf("theme = %s", a.activeTheme.ID)
	}
	if !a.config.Rewind {
		t.Fatal("rewind not applied")
	}
	if name, ok := lookupBinding(a.keybindings(), 't', platform.ModCtrl|platform.ModAlt); !ok || name != "new_tab" {
		t.Fatalf("reloaded binding = %q, %v", name, ok)
	}
}

func TestRewindRetentionFromConfig(t *testing.T) {
	a := &App{config: &config.Config{RewindMaxEntries: 10, RewindMaxAgeDays: 2}}
	cfg := a.rewindRetention()
	if cfg.MaxEntries != 10 || cfg.MaxAge != 48*time.Hour || cfg.MaxBytes != 64<<20 {
		t.Fatalf("retention = %+v", cfg)
	}
}

func TestZoomFocusGuardAndReopen(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	second := a.splitOrFail(t, SplitVertical)
	// Zoom the second pane: only it is laid out and drawn.
	a.handleEvent(keyEvent(52, 'z', ctrlShift, platform.KeyPress), nil, nil)
	if len(a.rects) != 1 {
		t.Fatalf("rects = %d while zoomed", len(a.rects))
	}
	if got := a.activeTab().visiblePanes(); len(got) != 1 || got[0] != second {
		t.Fatalf("visible panes = %v", got)
	}
	// Focusing the hidden pane ends the zoom.
	a.focusPane(first)
	if a.activeTab().zoomed != nil || len(a.rects) != 2 {
		t.Fatal("focus on hidden pane did not end zoom")
	}
	// Closing the tab records it; the reopen binding brings it back.
	a.closeTab(0)
	if len(a.tabs) != 0 {
		// Last tab closing exits the app; reopen is for the
		// multi-tab case, covered below by a fresh app.
		t.Fatalf("tabs = %d", len(a.tabs))
	}
}

func TestReopenClosedTabBinding(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	if err := a.openTab("", "sleep", "60"); err != nil {
		t.Fatal(err)
	}
	a.closeTab(1)
	if len(a.tabs) != 1 {
		t.Fatalf("tabs = %d after close", len(a.tabs))
	}
	a.handleEvent(keyEvent(30, 'u', ctrlShift, platform.KeyPress), nil, nil)
	if len(a.tabs) != 2 {
		t.Fatalf("tabs = %d after reopen binding", len(a.tabs))
	}
}

// Stored review: global search, bookmark, export, delete, clear.
func TestStoredReviewUI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	a := newHeadlessApp(t, 1200, 700)
	a.config = config.DefaultConfig()
	a.setRewind(true)
	p := a.activePane()
	feed := func(cmd, out string) {
		feedRewindPane(p, []byte("\x1b]133;A\x07$ "+cmd+"\x1b]133;B\x07\x1b]133;C\x07"+out+"\x1b]133;D;0\x07"))
	}
	feed("make build", "build ok")
	feed("make test", "tests failed E42")
	entries, ok := a.rewindStoredEntries(0)
	if !ok || len(entries) != 2 {
		t.Fatalf("stored entries = %d, %v", len(entries), ok)
	}
	a.openStoredReview(entries)
	if a.review == nil || !a.review.stored || len(a.review.frames) != 2 {
		t.Fatal("stored review did not open")
	}
	key := func(k uint32, text string) {
		e := keyEvent(0, k, 0, platform.KeyPress)
		e.Text = text
		e.Bytes = []byte(text)
		a.handleEvent(e, nil, nil)
	}
	// Bookmark the newest entry.
	key('b', "b")
	if !a.review.bookmarked[a.review.index] {
		t.Fatal("bookmark not set")
	}
	// Global search for E42 narrows to one entry.
	key('/', "/")
	for _, r := range "E42" {
		key(uint32(r), string(r))
	}
	key(0xff0d, "")
	if len(a.review.frames) != 1 || !strings.Contains(a.review.frames[0].text, "E42") {
		t.Fatalf("search frames = %+v", a.review.frames)
	}
	// Export it.
	key('e', "e")
	if !strings.Contains(a.review.notice, "Exported to") {
		t.Fatalf("export notice = %q", a.review.notice)
	}
	// Delete it; the bookmarked build entry remains stored.
	key(0xffff, "")
	if a.review != nil {
		t.Fatal("review should close when its last shown entry is deleted")
	}
	entries, ok = a.rewindStoredEntries(0)
	if !ok || len(entries) != 1 {
		t.Fatalf("entries after delete = %d, %v", len(entries), ok)
	}
	// Clear all needs a confirming second Shift+Delete.
	a.openStoredReview(entries)
	shiftDel := keyEvent(0, 0xffff, platform.ModShift, platform.KeyPress)
	a.handleEvent(shiftDel, nil, nil)
	if a.review == nil || !a.review.confirmClear {
		t.Fatal("clear-all did not ask for confirmation")
	}
	a.handleEvent(shiftDel, nil, nil)
	if a.review != nil {
		t.Fatal("review still open after clear-all")
	}
	if _, ok := a.rewindStoredEntries(0); ok {
		t.Fatal("stored entries survived clear-all")
	}
}
