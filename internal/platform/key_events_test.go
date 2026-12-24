//go:build linux

package platform

import (
	"testing"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// The platform reports raw key info plus a default-action hint; the
// legacy bytes are present even for default chords so the app can
// send an unbound chord to the program.
func TestTranslateKeysymBytesAlongsideAction(t *testing.T) {
	kh := &KeyHandler{}
	cases := []struct {
		name      string
		keysym    xproto.Keysym
		state     uint16
		altScreen bool
		wantBytes string
		wantAct   ActionType
	}{
		{"ctrl+shift+f", 'F', ModCtrl | ModShift, false, "\x06", ActionSearch},
		{"ctrl+shift+c", 'C', ModCtrl | ModShift, false, "\x03", ActionCopy},
		{"alt+1", '1', ModAlt, false, "\x1b1", ActionSwitchTab1},
		{"shift+pageup", 0xff55, ModShift, false, "\x1b[5;2~", ActionScrollUp},
		{"shift+pageup alt screen", 0xff55, ModShift, true, "\x1b[5;2~", ActionNone},
		{"shift+insert", 0xff63, ModShift, false, "\x1b[2;2~", ActionPaste},
		{"ctrl+tab", 0xff09, ModCtrl, false, "\t", ActionNextTab},
		{"ctrl+shift+tab", 0xfe20, ModCtrl | ModShift, false, "\x1b[Z", ActionPrevTab},
		{"ctrl+equal", '=', ModCtrl, false, "=", ActionZoomIn},
		{"ctrl+comma", ',', ModCtrl, false, ",", ActionPreferences},
		// Modifier sets must match the default chord exactly.
		{"ctrl+alt+shift+t", 'T', ModCtrl | ModAlt | ModShift, false, "\x1b\x14", ActionNone},
		{"super+ctrl+shift+t", 'T', ModSuper | ModCtrl | ModShift, false, "", ActionNone},
		{"super+a", 'a', ModSuper, false, "", ActionNone},
		{"hyper+a", 'a', ModHyper, false, "", ActionNone},
		{"meta+a", 'a', ModMeta, false, "", ActionNone},
		{"ctrl+shift+comma", '<', ModCtrl | ModShift, false, "<", ActionNone},
		{"ctrl+right", 0xff53, ModCtrl, false, "\x1b[1;5C", ActionNone},
		{"ctrl+shift+right", 0xff53, ModCtrl | ModShift, false, "\x1b[1;6C", ActionFocusRight},
		{"alt+shift+1", '!', ModAlt | ModShift, false, "\x1b!", ActionNone},
	}
	for _, c := range cases {
		b, act := kh.translateKeysym(c.keysym, c.state, false, c.altScreen)
		if string(b) != c.wantBytes || act != c.wantAct {
			t.Errorf("%s: got bytes %q action %v, want %q %v",
				c.name, b, act, c.wantBytes, c.wantAct)
		}
	}
}

func TestNormalizeStateX11(t *testing.T) {
	kh := &KeyHandler{
		numLockMask: 1 << 4, // Mod2
		superMask:   1 << 6, // Mod4, hyper shares it
		hyperMask:   1 << 6,
		metaMask:    1 << 3, // Mod1, alt shares it
		level3Mask:  1 << 7, // Mod5
	}
	if got := kh.NormalizeState(1 << 6); got != ModSuper {
		t.Errorf("Mod4 = %#x, want ModSuper only", got)
	}
	if got := kh.NormalizeState(ModAlt); got != ModAlt {
		t.Errorf("Mod1 = %#x, want ModAlt only (meta deduped)", got)
	}
	if got := kh.NormalizeState(1<<4 | 1<<7 | 1<<13 | ButtonMask1); got != ModNumLock|ModLevelThree|ButtonMask1 {
		t.Errorf("numlock/level3/group/button = %#x", got)
	}
	// A keymap with hyper and meta on their own bits reports them.
	kh.hyperMask = 1 << 5
	kh.metaMask = 1 << 7
	kh.level3Mask = 0
	if got := kh.NormalizeState(1<<5 | 1<<7); got != ModHyper|ModMeta {
		t.Errorf("distinct hyper/meta = %#x, want %#x", got, ModHyper|ModMeta)
	}
}

func TestNormalizeStateWayland(t *testing.T) {
	km := parseSample(t)
	if got := km.NormalizeState(ModMod4); got != ModSuper {
		t.Errorf("Mod4 = %#x, want ModSuper only (hyper fallback deduped)", got)
	}
	if got := km.NormalizeState(ModAlt); got != ModAlt {
		t.Errorf("Mod1 = %#x, want ModAlt only (meta fallback deduped)", got)
	}
	if got := km.NormalizeState(ModMod2 | ModMod5); got != ModNumLock|ModLevelThree {
		t.Errorf("Mod2|Mod5 = %#x, want numlock|levelthree", got)
	}
}

func TestNormalizeStateWaylandResolvedBeatsFallback(t *testing.T) {
	// Hyper genuinely mapped to Mod3 must win over the LevelFive
	// conventional fallback for Mod3.
	const keymap = `
xkb_keymap {
xkb_keycodes { <AC01> = 38; <HYPE> = 200; };
xkb_compatibility {
	interpret Hyper_L+AnyOfOrNone(all) {
		action = SetMods(modifiers=Hyper, clearLocks);
	};
};
xkb_symbols {
	key <AC01> { [ a, A ] };
	key <HYPE> { [ Hyper_L ] };
	modifier_map Mod3 { <HYPE> };
};
};
`
	km, err := ParseKeymap(keymap)
	if err != nil {
		t.Fatalf("ParseKeymap: %v", err)
	}
	if got := km.NormalizeState(ModMod3); got != ModHyper {
		t.Errorf("Mod3 = %#x, want ModHyper", got)
	}
}

func TestWaylandAlternates(t *testing.T) {
	km := parseSample(t)
	res, ok := km.Lookup(evF, ModifierState{})
	if !ok || res.UnshiftedRune != 'f' || res.ShiftedRune != 'F' || res.BaseRune != 'f' {
		t.Fatalf("f alternates = %+v", res)
	}
	// Persian group: same physical key, base layout is group 1.
	res, ok = km.Lookup(evF, ModifierState{Group: 1})
	if !ok || res.UnshiftedRune != 'ب' || res.ShiftedRune != 'ً' || res.BaseRune != 'f' {
		t.Fatalf("persian f alternates = %+v", res)
	}
	res, ok = km.Lookup(evAE01, ModifierState{Group: 1})
	if !ok || res.UnshiftedRune != '۱' || res.ShiftedRune != '!' || res.BaseRune != '1' {
		t.Fatalf("persian 1 alternates = %+v", res)
	}
}

func TestX11Alternates(t *testing.T) {
	kh := &KeyHandler{
		minKeycode: 10, maxKeycode: 10, keysymsPerKeycode: 4,
		keysyms: []xproto.Keysym{'f', 'F', 0x01000628, 0x0100064b},
	}
	u, s, b := kh.alternates(10, 0)
	if u != 'f' || s != 'F' || b != 'f' {
		t.Fatalf("group1 alternates = %q %q %q", u, s, b)
	}
	u, s, b = kh.alternates(10, 1<<13) // group 2 in raw state bits
	if u != 'ب' || s != 'ً' || b != 'f' {
		t.Fatalf("group2 alternates = %q %q %q", u, s, b)
	}
}

func TestReleaseAndRepeatEvents(t *testing.T) {
	press := KeyPressEvent{
		Detail: 41, State: ModCtrl | ModShift, PressState: ModCtrl | ModShift,
		KeySym: 'F', Bytes: []byte{0x06}, Action: ActionSearch, Type: KeyPress,
		Rune: 'f', ShiftedRune: 'F', BaseRune: 'f',
	}
	// Ctrl let go before F: release state is shift, press state kept.
	rel := releaseEvent(press, ModShift, nil)
	if rel.Type != KeyRelease || rel.Bytes != nil || rel.Action != ActionNone ||
		rel.State != ModShift || rel.PressState != ModCtrl|ModShift || rel.KeySym != 'F' {
		t.Fatalf("release = %+v", rel)
	}

	shiftPress := KeyPressEvent{
		Detail: 50, State: ModShift | ModCtrl, PressState: ModShift | ModCtrl,
		KeySym: 0xffe1, Type: KeyPress,
	}
	rel = releaseEvent(shiftPress, ModShift|ModCtrl, nil)
	if rel.State != ModCtrl {
		t.Fatalf("shift release state = %#x, want ctrl only", rel.State)
	}
	otherShift := KeyPressEvent{Detail: 62, KeySym: 0xffe2}
	rel = releaseEvent(shiftPress, ModShift|ModCtrl, []KeyPressEvent{otherShift})
	if rel.State != ModShift|ModCtrl {
		t.Fatalf("shift release with other shift held = %#x", rel.State)
	}
	capsPress := KeyPressEvent{Detail: 66, State: ModLock, PressState: ModLock, KeySym: 0xffe5}
	if rel = releaseEvent(capsPress, ModLock, nil); rel.State != ModLock {
		t.Fatalf("caps release state = %#x, want lock kept", rel.State)
	}

	kh := &KeyHandler{}
	rep := kh.repeatEvent(press, ModCtrl|ModShift, false, false)
	if rep.Type != KeyRepeat || string(rep.Bytes) != "\x06" || rep.Action != ActionSearch {
		t.Fatalf("repeat = %+v", rep)
	}
	aPress := KeyPressEvent{
		Detail: 38, State: 0, PressState: 0, KeySym: 'a',
		Bytes: []byte("a"), Type: KeyPress, Text: "a", Rune: 'a',
	}
	rep = kh.repeatEvent(aPress, ModCtrl, false, false)
	if rep.Type != KeyRepeat || string(rep.Bytes) != "\x01" || rep.Text != "" {
		t.Fatalf("repeat with ctrl added = %+v", rep)
	}
}

func TestSynthesizedReleases(t *testing.T) {
	ctrl := KeyPressEvent{Detail: 37, State: ModCtrl, PressState: ModCtrl, KeySym: 0xffe3, Type: KeyPress}
	f := KeyPressEvent{Detail: 41, State: ModCtrl, PressState: ModCtrl, KeySym: 'f', Type: KeyPress}
	rels := synthesizedReleases([]KeyPressEvent{f, ctrl})
	if len(rels) != 2 || rels[0].Detail != 37 || rels[1].Detail != 41 {
		t.Fatalf("synthesized releases = %+v", rels)
	}
	for _, rel := range rels {
		if rel.Type != KeyRelease || rel.State&ModCtrl != 0 {
			t.Fatalf("synthesized release = %+v, want no ctrl bit", rel)
		}
	}
}

func TestKeyPressEventKittyEvent(t *testing.T) {
	ev := KeyPressEvent{
		State: ModSuper, PressState: ModSuper, KeySym: 'a', Type: KeyPress,
		Rune: 'a', ShiftedRune: 'A', BaseRune: 'a',
	}
	b, ok := EncodeKittyKey(ev.KittyEvent(), 0)
	if !ok || string(b) != "\x1b[97;9u" {
		t.Fatalf("super+a kitty = %q ok=%v, want CSI 97;9u", b, ok)
	}
	ev = KeyPressEvent{
		State: ModCtrl | ModShift, PressState: ModCtrl | ModShift,
		KeySym: 'F', Type: KeyRelease, Rune: 'f', ShiftedRune: 'F', BaseRune: 'f',
	}
	b, ok = EncodeKittyKey(ev.KittyEvent(), KittyDisambiguate|KittyReportEvents)
	if !ok || string(b) != "\x1b[102;6:3u" {
		t.Fatalf("ctrl+shift+f release kitty = %q ok=%v, want CSI 102;6:3u", b, ok)
	}
}

// --- backend-level key flow ---

func wlBody(opcode uint16, args ...wlArg) []byte {
	return encodeMessage(0, opcode, args...)[8:]
}

func TestWaylandKeyboardPressReleaseRepeatFocus(t *testing.T) {
	w := &waylandWindow{
		keymap:     parseSample(t),
		compose:    &KeyHandler{},
		pressed:    map[uint32]KeyPressEvent{},
		eventCh:    make(chan Event, 16),
		done:       make(chan struct{}),
		repeatRate: 25, repeatDelay: 400,
	}
	key := func(code, state uint32) []Event {
		return w.keyboardEventLocked(3, &wlReader{body: wlBody(3, argU(1), argU(0), argU(code), argU(state))}, &fdQueue{})
	}
	mods := func(depressed uint32) {
		w.keyboardEventLocked(4, &wlReader{body: wlBody(4, argU(1), argU(depressed), argU(0), argU(0), argU(0))}, &fdQueue{})
	}

	// Super+f: no legacy bytes, no default action, super bit set.
	mods(uint32(ModMod4))
	events := key(evF, 1)
	if len(events) != 1 {
		t.Fatalf("super+f events = %v", events)
	}
	press := events[0].(KeyPressEvent)
	if press.State != ModSuper || press.Bytes != nil || press.Action != ActionNone ||
		press.Type != KeyPress || press.Rune != 'f' {
		t.Fatalf("super+f press = %+v", press)
	}
	events = key(evF, 0)
	rel := events[0].(KeyPressEvent)
	if rel.Type != KeyRelease || rel.State != ModSuper || rel.PressState != ModSuper {
		t.Fatalf("super+f release = %+v", rel)
	}
	mods(0)

	// Repeat: press 'a', fire the repeat timer manually.
	events = key(evA, 1)
	if press = events[0].(KeyPressEvent); press.Text != "a" || press.Type != KeyPress {
		t.Fatalf("a press = %+v", press)
	}
	w.fireRepeat()
	rep := (<-w.eventCh).(KeyPressEvent)
	if rep.Type != KeyRepeat || string(rep.Bytes) != "a" || rep.Text != "a" {
		t.Fatalf("a repeat = %+v", rep)
	}

	// Leave with 'a' still held: release, then FocusOut.
	events = w.keyboardEventLocked(2, &wlReader{body: wlBody(2, argU(1), argU(0))}, &fdQueue{})
	if len(events) != 2 {
		t.Fatalf("leave events = %v", events)
	}
	if rel = events[0].(KeyPressEvent); rel.Type != KeyRelease || rel.KeySym != 'a' {
		t.Fatalf("leave release = %+v", rel)
	}
	if _, ok := events[1].(FocusOutEvent); !ok {
		t.Fatalf("leave second event = %T, want FocusOutEvent", events[1])
	}

	// Enter with 'a' held: FocusIn, then a synthesized press that a
	// later release matches.
	keys := make([]byte, 4)
	keys[0] = evA
	events = w.keyboardEventLocked(1, &wlReader{body: wlBody(1, argU(1), argU(0), wlArg{kind: 'a', b: keys})}, &fdQueue{})
	if len(events) != 2 {
		t.Fatalf("enter events = %v", events)
	}
	if _, ok := events[0].(FocusInEvent); !ok {
		t.Fatalf("enter first event = %T, want FocusInEvent", events[0])
	}
	if press = events[1].(KeyPressEvent); press.Type != KeyPress || press.KeySym != 'a' {
		t.Fatalf("enter press = %+v", press)
	}
	events = key(evA, 0)
	if rel = events[0].(KeyPressEvent); rel.Type != KeyRelease || rel.KeySym != 'a' {
		t.Fatalf("enter-held release = %+v", rel)
	}
}

func TestX11KeyboardPressReleaseRepeatFocus(t *testing.T) {
	kh := &KeyHandler{
		minKeycode: 10, maxKeycode: 11, keysymsPerKeycode: 1,
		keysyms: []xproto.Keysym{'f', 'a'},
	}
	w := &x11Window{
		keyHandler:  kh,
		pressedKeys: map[byte]KeyPressEvent{},
		eventCh:     make(chan Event, 16),
		done:        make(chan struct{}),
	}
	next := func() KeyPressEvent {
		t.Helper()
		ev, ok := (<-w.eventCh).(KeyPressEvent)
		if !ok {
			t.Fatal("expected key event")
		}
		return ev
	}

	// ctrl+shift+f press: action hint plus legacy byte.
	press := xproto.KeyPressEvent{Detail: 10, State: ModCtrl | ModShift, Time: 100}
	if w.sendKeyPress(press) {
		t.Fatal("sendKeyPress reported exit")
	}
	ev := next()
	if ev.Type != KeyPress || ev.Action != ActionSearch || string(ev.Bytes) != "\x06" ||
		ev.State != ModCtrl|ModShift || ev.PressState != ev.State {
		t.Fatalf("ctrl+shift+f press = %+v", ev)
	}

	// Autorepeat pair: release at t=200 with a matching press queued
	// becomes a repeat, and the key stays pressed.
	w.pendingEvents = []xgb.Event{xproto.KeyPressEvent{Detail: 10, State: ModCtrl | ModShift, Time: 200}}
	if w.sendKeyRelease(xproto.KeyReleaseEvent{Detail: 10, State: ModCtrl | ModShift, Time: 200}) {
		t.Fatal("sendKeyRelease reported exit")
	}
	ev = next()
	if ev.Type != KeyRepeat || ev.Action != ActionSearch {
		t.Fatalf("autorepeat pair = %+v, want repeat", ev)
	}
	if _, ok := w.pressedKeys[10]; !ok {
		t.Fatal("key dropped from pressed set after autorepeat pair")
	}

	// Real release, ctrl already let go.
	if w.sendKeyRelease(xproto.KeyReleaseEvent{Detail: 10, State: ModShift, Time: 300}) {
		t.Fatal("sendKeyRelease reported exit")
	}
	ev = next()
	if ev.Type != KeyRelease || ev.State != ModShift || ev.PressState != ModCtrl|ModShift ||
		ev.Bytes != nil || ev.Action != ActionNone {
		t.Fatalf("release = %+v", ev)
	}

	// Detectable autorepeat: a second press while held is a repeat.
	kh.detectableRepeat = true
	w.sendKeyPress(xproto.KeyPressEvent{Detail: 11, Time: 400})
	if ev = next(); ev.Type != KeyPress || ev.Text != "a" {
		t.Fatalf("a press = %+v", ev)
	}
	w.sendKeyPress(xproto.KeyPressEvent{Detail: 11, Time: 500})
	if ev = next(); ev.Type != KeyRepeat || string(ev.Bytes) != "a" {
		t.Fatalf("a detectable repeat = %+v", ev)
	}

	// Focus out with 'a' held: synthesized release, then FocusOut.
	if w.handleEvent(xproto.FocusOutEvent{}) {
		t.Fatal("handleEvent reported exit")
	}
	if ev = next(); ev.Type != KeyRelease || ev.KeySym != 'a' {
		t.Fatalf("focus-out release = %+v", ev)
	}
	if _, ok := (<-w.eventCh).(FocusOutEvent); !ok {
		t.Fatal("expected FocusOutEvent after synthesized release")
	}
	if len(w.pressedKeys) != 0 {
		t.Fatal("pressed set not cleared on focus out")
	}
}
