//go:build linux

package platform

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jezek/xgb/xproto"
)

// Kitty keyboard protocol, encoding side only.
//
// The application requests progressive enhancements with CSI > flags u /
// CSI = flags;mode u; the terminal then reports key events as
//
//	CSI unicode-key-code[:shifted-key[:base-layout-key]]
//	    ; modifiers[:event-type] [; text-as-codepoints] u
//
// plus the legacy-shaped CSI 1;modifiers [ABCDEFHPQS] and
// CSI number;modifiers ~ forms for arrows, Home/End, Insert/Delete,
// PageUp/PageDown and F1-F12. This file is a pure encoder: it owns no
// mode stack, no PTY and no key state. The caller tracks the flags the
// application pushed (per screen), intercepts terminal shortcuts first,
// and feeds every remaining key event through EncodeKittyKey.
//
// Spec decisions made here, where the protocol leaves room:
//
//   - Report-event-types (2) implies disambiguation: release/repeat of
//     Esc, ctrl+key and friends can only be reported as escape codes, so
//     those keys are escape-encoded whenever flag 2 is on. Report-
//     alternates (4) and report-text (16) alone change nothing about
//     which keys become escape codes; text is only reported together
//     with report-all-keys (8), as the spec requires.
//   - Enter, Tab and Backspace keep their legacy bytes while unmodified
//     (so a shell prompt stays usable after a crashed program), but any
//     modifier, or report-all-keys, turns them into CSI u. Their
//     release is reported only when the press was escape-encoded.
//   - Caps/Num Lock modifier bits are reported only with
//     report-all-keys; otherwise they are stripped, keeping text keys
//     usable by legacy programs.
//   - Modifier and lock keys themselves are reported only with
//     report-all-keys.
//   - Keypad keys that produce text (KP_0..KP_9, KP_Add, ...) stay text
//     under disambiguation and only become their dedicated codes with
//     modifiers or report-all-keys. Non-text keypad keys (KP_Home and
//     friends, KP_Enter) get dedicated codes under disambiguation.
//   - With no flags at all, keys the legacy encoding cannot represent
//     (super/hyper/meta combinations, ctrl+shift+key, F13-F35, media
//     keys, Print/Pause) are still sent as CSI u, per the legacy
//     section of the spec; everything else returns ok=false so the
//     existing legacy translation (cursor-key mode, dead-key compose,
//     Alt prefixes) runs unchanged.

// KittyFlags is the progressive-enhancement bitmask an application
// requests. The values are the wire values from the spec.
type KittyFlags uint32

const (
	KittyDisambiguate     KittyFlags = 1 << 0 // Esc / ctrl / alt combos as CSI u
	KittyReportEvents     KittyFlags = 1 << 1 // press / repeat / release
	KittyReportAlternates KittyFlags = 1 << 2 // shifted and base-layout keys
	KittyReportAllKeys    KittyFlags = 1 << 3 // every key as an escape code
	KittyReportText       KittyFlags = 1 << 4 // associated text code points
)

// KittySupportedFlags is every flag this encoder implements. A query
// reply (CSI ? flags u) must only report flags in this mask; the
// serial-reporting flag (32) is not implemented.
const KittySupportedFlags = KittyDisambiguate | KittyReportEvents |
	KittyReportAlternates | KittyReportAllKeys | KittyReportText

// Supported returns f with unsupported bits cleared, for query replies
// and for storing what an application asked for.
func (f KittyFlags) Supported() KittyFlags { return f & KittySupportedFlags }

// KittyModifiers is the modifier bitmask of a key event, in wire bit
// order. The encoded modifiers parameter is 1 + this mask.
type KittyModifiers uint32

const (
	KittyModShift    KittyModifiers = 1 << 0
	KittyModAlt      KittyModifiers = 1 << 1
	KittyModCtrl     KittyModifiers = 1 << 2
	KittyModSuper    KittyModifiers = 1 << 3
	KittyModHyper    KittyModifiers = 1 << 4
	KittyModMeta     KittyModifiers = 1 << 5
	KittyModCapsLock KittyModifiers = 1 << 6
	KittyModNumLock  KittyModifiers = 1 << 7
)

const kittyModAll = KittyModShift | KittyModAlt | KittyModCtrl |
	KittyModSuper | KittyModHyper | KittyModMeta |
	KittyModCapsLock | KittyModNumLock

const kittyModLocks = KittyModCapsLock | KittyModNumLock

// KittyEventType distinguishes press, repeat and release. The values
// are the wire values; the zero value is treated as a press so callers
// that only ever see presses can leave it unset.
type KittyEventType uint8

const (
	KittyPress   KittyEventType = 1
	KittyRepeat  KittyEventType = 2
	KittyRelease KittyEventType = 3
)

// KittyKeyEvent is one key event to encode, in the terms the existing
// backends already produce: an X11/xkb keysym (KeyPressEvent.KeySym on
// X11, KeyResult.KeysymCode on Wayland) plus modifiers.
//
// Rune, ShiftedRune, BaseRune and Text are optional refinements;
// both backends supply them on KeyPressEvent where the keymap has
// the data:
//
//   - Rune is the unshifted code point of the key. When zero it is
//     derived from Keysym, lower-casing letters and un-shifting ASCII
//     punctuation on a US layout; a backend that knows the real
//     unshifted symbol (keymap level 0) should pass it, especially on
//     non-US layouts where shift+7 is not '&'.
//   - ShiftedRune is the shifted code point, for alternate-key
//     reporting. Derived from Keysym/Rune when zero.
//   - BaseRune is the code point of the same physical key in the
//     standard PC-101 (US) layout, for alternate-key reporting. Only
//     a backend with physical-key information can supply it; zero
//     means unknown and the alternate is omitted.
//   - Text is the text the key produced, for associated-text
//     reporting. Derived from Keysym/Rune when empty. A pure text
//     event (IME/compose output with no key) is Keysym=0, Rune=0 and
//     Text set.
//
// Modifiers must describe the state including the effect of the event
// itself for modifier keys: pressing Left Control carries the ctrl
// bit, releasing it does not (unless the right one is still held).
// KeyPressEvent.State already has that adjustment applied, and
// KeyPressEvent.KittyEvent builds a KittyKeyEvent from it.
type KittyKeyEvent struct {
	Keysym      uint32
	Rune        rune
	ShiftedRune rune
	BaseRune    rune
	Text        string
	Modifiers   KittyModifiers
	Type        KittyEventType
}

// KittyModifiersFromState maps a KeyPressEvent State mask to kitty
// modifiers. State is semantic (see keys_common.go): the backends
// have already resolved Super/Hyper/Meta/NumLock from the keymap and
// deduped aliases, so this is a fixed bit translation. LevelThree
// and LevelFive are not kitty modifiers; they were consumed by level
// selection.
func KittyModifiersFromState(state uint16) KittyModifiers {
	var mods KittyModifiers
	if state&ModShift != 0 {
		mods |= KittyModShift
	}
	if state&ModLock != 0 {
		mods |= KittyModCapsLock
	}
	if state&ModCtrl != 0 {
		mods |= KittyModCtrl
	}
	if state&ModAlt != 0 {
		mods |= KittyModAlt
	}
	if state&ModNumLock != 0 {
		mods |= KittyModNumLock
	}
	if state&ModSuper != 0 {
		mods |= KittyModSuper
	}
	if state&ModHyper != 0 {
		mods |= KittyModHyper
	}
	if state&ModMeta != 0 {
		mods |= KittyModMeta
	}
	return mods
}

// KittyEvent converts a platform key event to the encoder's input.
// The app decides whether the event is a consumed shortcut first;
// everything else goes through EncodeKittyKey with the terminal's
// current flags, falling back to the event's legacy Bytes when the
// encoder returns ok=false (never on release: a release the encoder
// declines is dropped).
func (e KeyPressEvent) KittyEvent() KittyKeyEvent {
	typ := KittyEventType(e.Type)
	if typ == 0 {
		typ = KittyPress
	}
	return KittyKeyEvent{
		Keysym:      e.KeySym,
		Rune:        e.Rune,
		ShiftedRune: e.ShiftedRune,
		BaseRune:    e.BaseRune,
		Text:        e.Text,
		Modifiers:   KittyModifiersFromState(e.State),
		Type:        typ,
	}
}

// EncodeKittyKey encodes one key event under the enhancement flags the
// application requested.
//
// ok=true means the returned bytes are the complete PTY output for the
// event; empty bytes with ok=true mean the event is deliberately not
// reported (a release without report-events, a modifier key without
// report-all-keys) and must not fall through to legacy encoding, which
// would re-send the press. ok=false means this encoder does not handle
// the event (plain text, legacy functional keys, dead keys, unknown
// keysyms) and the caller should use its legacy translation; for a
// release, ok=false must be treated as "drop", never as legacy bytes.
func EncodeKittyKey(ev KittyKeyEvent, flags KittyFlags) ([]byte, bool) {
	typ := ev.Type
	if typ == 0 {
		typ = KittyPress
	}
	if typ > KittyRelease {
		return nil, false
	}
	flags = flags.Supported()
	if typ == KittyRelease && flags&KittyReportEvents == 0 {
		return nil, true
	}

	// Pure text event: no key, only produced text.
	if ev.Keysym == 0 && ev.Rune == 0 {
		if ev.Text == "" {
			return nil, false
		}
		if flags&(KittyReportAllKeys|KittyReportText) == KittyReportAllKeys|KittyReportText {
			res := kittyResolved{kind: kittyKindText, final: 'u'}
			return res.format(ev, flags, ev.Modifiers&kittyModAll, typ), true
		}
		if typ == KittyRelease {
			return nil, true
		}
		return []byte(ev.Text), true
	}

	res, ok := resolveKittyKey(ev)
	if !ok {
		if typ == KittyRelease {
			return nil, true
		}
		return nil, false
	}

	mods := ev.Modifiers & kittyModAll
	if res.forceShift {
		mods |= KittyModShift
	}
	nonLock := mods &^ kittyModLocks
	all := flags&KittyReportAllKeys != 0
	disambiguate := flags&(KittyDisambiguate|KittyReportEvents|KittyReportAllKeys) != 0
	encMods := mods
	if !all {
		encMods &^= kittyModLocks
	}
	encode := func() ([]byte, bool) {
		return res.format(ev, flags, encMods, typ), true
	}

	switch res.kind {
	case kittyKindModifier, kittyKindLock:
		if !all {
			return nil, true
		}
		return encode()

	case kittyKindEnterTabBackspace:
		if all || (disambiguate && nonLock != 0) || kittyLegacyUnencodable(nonLock) {
			return encode()
		}
		if typ == KittyRelease {
			return nil, true
		}
		return nil, false

	case kittyKindEscape:
		if disambiguate || kittyLegacyUnencodable(nonLock) {
			return encode()
		}
		if typ == KittyRelease {
			return nil, true
		}
		return nil, false

	case kittyKindFunctional:
		// Arrows/Home/End/F1-F12 and friends. With modifiers the CSI
		// form is unambiguous in every mode; without, the legacy path
		// owns cursor-key mode (SS3) unless disambiguation is on.
		if disambiguate || nonLock != 0 || res.noLegacy {
			return encode()
		}
		return nil, false

	case kittyKindPrivateUse:
		// F13-F35, media, Print/Pause/Menu: no legacy form in this
		// terminal (Menu's legacy CSI 29 ~ is not emitted today), so
		// these are CSI u whenever the encoder sees them at all,
		// except a plain Menu press, which falls back.
		if disambiguate || res.noLegacy || kittyLegacyUnencodable(nonLock) {
			return encode()
		}
		if typ == KittyRelease {
			return nil, true
		}
		return nil, false

	case kittyKindKeypadFunc:
		if disambiguate || kittyLegacyUnencodable(nonLock) {
			return encode()
		}
		if typ == KittyRelease {
			return nil, true
		}
		if nonLock != 0 && res.legacyFinal != 0 {
			// Legacy mode reports keypad navigation as the equivalent
			// non-keypad key, modifiers included.
			legacy := res
			legacy.code, legacy.final = res.legacyCode, res.legacyFinal
			return legacy.format(ev, flags, encMods, typ), true
		}
		return nil, false

	case kittyKindKeypadText:
		if all || (disambiguate && nonLock != 0) || kittyLegacyUnencodable(nonLock) {
			return encode()
		}
		if typ == KittyRelease {
			return nil, true
		}
		return nil, false

	default: // kittyKindText
		if all {
			return encode()
		}
		if disambiguate && nonLock&(KittyModCtrl|KittyModAlt|KittyModSuper|KittyModHyper|KittyModMeta) != 0 {
			return encode()
		}
		if typ == KittyRelease {
			return nil, true
		}
		if kittyLegacyUnencodable(nonLock) ||
			(nonLock&KittyModCtrl != 0 && res.codeRune > 0x7f) {
			// The legacy ctrl mapping only covers ASCII keys.
			return encode()
		}
		return nil, false
	}
}

// kittyLegacyUnencodable reports modifier combinations the legacy
// encoding has no form for: super/hyper/meta with anything, and
// ctrl+shift (which legacy collapses into plain ctrl).
func kittyLegacyUnencodable(mods KittyModifiers) bool {
	if mods&(KittyModSuper|KittyModHyper|KittyModMeta) != 0 {
		return true
	}
	return mods&(KittyModCtrl|KittyModShift) == KittyModCtrl|KittyModShift
}

type kittyKeyKind int

const (
	kittyKindText              kittyKeyKind = iota
	kittyKindFunctional                     // CSI 1;mod [ABCDEFHPQS] or CSI n;mod ~
	kittyKindPrivateUse                     // CSI code;mod u with a PUA code
	kittyKindEnterTabBackspace              // codes 13, 9, 127
	kittyKindEscape                         // code 27
	kittyKindModifier                       // reported only with report-all-keys
	kittyKindLock                           // Caps/Scroll/Num Lock keys
	kittyKindKeypadText                     // KP_0..KP_9 and operators: produce text
	kittyKindKeypadFunc                     // KP_Home, KP_Enter, ...: no text
)

type kittyResolved struct {
	kind        kittyKeyKind
	code        uint32 // unicode key code, or the number before ~ / letter
	final       byte   // 'u', '~', or a letter such as 'A'
	codeRune    rune   // unshifted code point for text keys
	textRune    rune   // code point the keysym itself produces, if any
	forceShift  bool   // ISO_Left_Tab is Tab with shift by definition
	noLegacy    bool   // no legacy form exists; always escape-encode
	legacyCode  uint32 // keypad navigation's non-keypad equivalent
	legacyFinal byte
}

// format renders the escape code for a resolved key. Alternate keys
// and associated text are only ever attached to CSI u text keys.
func (res kittyResolved) format(ev KittyKeyEvent, flags KittyFlags, mods KittyModifiers, typ KittyEventType) []byte {
	var shiftedAlt, baseAlt rune
	var text []rune
	if res.final == 'u' && (res.kind == kittyKindText || res.kind == kittyKindKeypadText) {
		if flags&KittyReportAlternates != 0 {
			shiftedAlt, baseAlt = res.alternates(ev, mods)
		}
		if flags&(KittyReportAllKeys|KittyReportText) == KittyReportAllKeys|KittyReportText {
			text = res.associatedText(ev, mods)
		}
	}

	eventField := KittyEventType(0)
	if flags&KittyReportEvents != 0 && typ != KittyPress {
		eventField = typ
	}
	modsValue := 1 + uint32(mods)

	// Parameter-free forms: CSI A, CSI 3 ~, CSI 27 u.
	if modsValue == 1 && eventField == 0 && len(text) == 0 && shiftedAlt == 0 && baseAlt == 0 {
		if res.final != 'u' && res.code == 1 {
			return []byte{0x1b, '[', res.final}
		}
		return []byte("\x1b[" + strconv.FormatUint(uint64(res.code), 10) + string(res.final))
	}

	var b strings.Builder
	b.WriteString("\x1b[")
	b.WriteString(strconv.FormatUint(uint64(res.code), 10))
	if shiftedAlt != 0 || baseAlt != 0 {
		b.WriteByte(':')
		if shiftedAlt != 0 {
			b.WriteString(strconv.FormatInt(int64(shiftedAlt), 10))
		}
		if baseAlt != 0 {
			b.WriteByte(':')
			b.WriteString(strconv.FormatInt(int64(baseAlt), 10))
		}
	}
	if modsValue != 1 || eventField != 0 || len(text) > 0 {
		b.WriteByte(';')
		// With associated text but no modifiers or event type the
		// modifiers field stays empty: CSI 0;;229u in the spec.
		if modsValue != 1 || eventField != 0 {
			b.WriteString(strconv.FormatUint(uint64(modsValue), 10))
		}
		if eventField != 0 {
			b.WriteByte(':')
			b.WriteString(strconv.FormatUint(uint64(eventField), 10))
		}
	}
	if len(text) > 0 {
		b.WriteByte(';')
		for i, r := range text {
			if i > 0 {
				b.WriteByte(':')
			}
			b.WriteString(strconv.FormatInt(int64(r), 10))
		}
	}
	b.WriteByte(res.final)
	return []byte(b.String())
}

// alternates returns the shifted and base-layout key code points to
// report, zero for each that must be omitted. The shifted key is only
// reported while shift is held, and neither alternate is reported when
// it equals the key code itself.
func (res kittyResolved) alternates(ev KittyKeyEvent, mods KittyModifiers) (shifted, base rune) {
	if mods&KittyModShift != 0 && res.codeRune != 0 {
		shifted = ev.ShiftedRune
		if shifted == 0 && res.textRune != 0 && res.textRune != res.codeRune {
			shifted = res.textRune
		}
		if shifted == 0 {
			shifted = kittyShiftedRune(res.codeRune)
		}
		if shifted == res.codeRune || !kittyPrintable(shifted) {
			shifted = 0
		}
	}
	if ev.BaseRune != 0 && ev.BaseRune != res.codeRune && kittyPrintable(ev.BaseRune) {
		base = ev.BaseRune
	}
	return shifted, base
}

// associatedText returns the text code points to report. Explicit Text
// wins; otherwise the text is derived, but only for combinations that
// actually produce text (no ctrl/alt/super/hyper/meta). Control code
// points are never reported.
func (res kittyResolved) associatedText(ev KittyKeyEvent, mods KittyModifiers) []rune {
	if ev.Text != "" {
		var out []rune
		for _, r := range ev.Text {
			if kittyPrintable(r) {
				out = append(out, r)
			}
		}
		return out
	}
	if mods&(KittyModCtrl|KittyModAlt|KittyModSuper|KittyModHyper|KittyModMeta) != 0 {
		return nil
	}
	if res.kind == kittyKindKeypadText {
		if kittyPrintable(res.textRune) {
			return []rune{res.textRune}
		}
		return nil
	}
	if res.codeRune == 0 {
		return nil
	}
	shift := mods&KittyModShift != 0
	caps := mods&KittyModCapsLock != 0
	var r rune
	switch {
	case shift && caps && unicode.IsLetter(res.codeRune):
		r = unicode.ToLower(res.codeRune)
	case shift:
		r = ev.ShiftedRune
		if r == 0 && res.textRune != 0 && res.textRune != res.codeRune {
			r = res.textRune
		}
		if r == 0 {
			r = kittyShiftedRune(res.codeRune)
		}
	case caps && unicode.IsLetter(res.codeRune):
		r = unicode.ToUpper(res.codeRune)
	case res.textRune != 0:
		r = res.textRune
	default:
		r = res.codeRune
	}
	if !kittyPrintable(r) {
		return nil
	}
	return []rune{r}
}

func kittyPrintable(r rune) bool {
	return r >= 0x20 && r != 0x7f && !(r >= 0x80 && r <= 0x9f) && utf8.ValidRune(r)
}

// US-layout shift pairs, used only when the backend did not supply the
// unshifted/shifted symbol itself.
var kittyUSShifted = map[rune]rune{
	'`': '~', '1': '!', '2': '@', '3': '#', '4': '$', '5': '%',
	'6': '^', '7': '&', '8': '*', '9': '(', '0': ')', '-': '_',
	'=': '+', '[': '{', ']': '}', '\\': '|', ';': ':', '\'': '"',
	',': '<', '.': '>', '/': '?',
}

var kittyUSUnshifted = func() map[rune]rune {
	m := make(map[rune]rune, len(kittyUSShifted))
	for unshifted, shifted := range kittyUSShifted {
		m[shifted] = unshifted
	}
	return m
}()

func kittyShiftedRune(r rune) rune {
	if unicode.IsLetter(r) {
		return unicode.ToUpper(r)
	}
	if shifted, ok := kittyUSShifted[r]; ok {
		return shifted
	}
	return r
}

// resolveKittyKey maps a keysym (and/or rune) to its kitty key code and
// form. ok=false for dead keys, unknown keysyms and keys with no kitty
// code; those stay with the legacy path.
func resolveKittyKey(ev KittyKeyEvent) (kittyResolved, bool) {
	ks := ev.Keysym
	shift := ev.Modifiers&KittyModShift != 0

	if ks != 0 {
		if isDeadKeysym(xproto.Keysym(ks)) {
			return kittyResolved{}, false
		}
		if res, ok := kittyFunctionalKeysym(ks); ok {
			// Keypad text keys still know the character they type.
			if res.kind == kittyKindKeypadText {
				if r, ok := KeysymToRune(xproto.Keysym(ks)); ok {
					res.textRune = r
				}
			}
			return res, true
		}
		// Function/modifier/private ranges with no kitty code, and
		// vendor keysyms other than the media keys handled above.
		if (ks >= 0xfd00 && ks <= 0xffff) || ks >= 0x10080000 {
			return kittyResolved{}, false
		}
	}

	// Text key: derive the unshifted code point.
	var original rune
	if ks != 0 {
		r, ok := KeysymToRune(xproto.Keysym(ks))
		if !ok {
			return kittyResolved{}, false
		}
		original = r
	}
	source := ev.Rune
	if source == 0 {
		source = original
	}
	if source == 0 || !utf8.ValidRune(source) {
		return kittyResolved{}, false
	}
	// A bare control rune names the corresponding functional key.
	if ks == 0 {
		switch source {
		case 0x1b:
			return kittyResolved{kind: kittyKindEscape, code: 27, final: 'u'}, true
		case '\r', '\n':
			return kittyResolved{kind: kittyKindEnterTabBackspace, code: 13, final: 'u'}, true
		case '\t':
			return kittyResolved{kind: kittyKindEnterTabBackspace, code: 9, final: 'u'}, true
		case 0x7f:
			return kittyResolved{kind: kittyKindEnterTabBackspace, code: 127, final: 'u'}, true
		}
	}
	if !kittyPrintable(source) {
		return kittyResolved{}, false
	}
	code := source
	if unicode.IsLetter(code) {
		code = unicode.ToLower(code)
	} else if shift {
		if unshifted, ok := kittyUSUnshifted[code]; ok {
			code = unshifted
		}
	}
	return kittyResolved{
		kind:     kittyKindText,
		code:     uint32(code),
		final:    'u',
		codeRune: code,
		textRune: original,
	}, true
}

// kittyFunctionalKeysym maps non-text keysyms to kitty codes. The
// numbers are the spec's functional key table; F13-F35, keypad,
// media, lock and modifier keys live in the Unicode Private Use Area.
func kittyFunctionalKeysym(ks uint32) (kittyResolved, bool) {
	// F1-F35 are sequential keysyms from 0xffbe.
	if ks >= 0xffbe && ks <= 0xffe0 {
		n := ks - 0xffbe + 1
		switch n {
		case 1:
			return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'P'}, true
		case 2:
			return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'Q'}, true
		case 3:
			// CSI 13 ~, never CSI R: that is the cursor position report.
			return kittyResolved{kind: kittyKindFunctional, code: 13, final: '~'}, true
		case 4:
			return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'S'}, true
		case 5, 6, 7, 8, 9, 10, 11, 12:
			codes := [...]uint32{15, 17, 18, 19, 20, 21, 23, 24}
			return kittyResolved{kind: kittyKindFunctional, code: codes[n-5], final: '~'}, true
		default:
			return kittyResolved{kind: kittyKindPrivateUse, code: 57376 + n - 13, final: 'u', noLegacy: true}, true
		}
	}
	// Keypad digits KP_0..KP_9.
	if ks >= 0xffb0 && ks <= 0xffb9 {
		digit := rune('0' + ks - 0xffb0)
		return kittyResolved{
			kind: kittyKindKeypadText, code: 57399 + ks - 0xffb0,
			final: 'u', codeRune: digit, textRune: digit,
		}, true
	}

	switch ks {
	case 0xff1b: // Escape
		return kittyResolved{kind: kittyKindEscape, code: 27, final: 'u'}, true
	case 0xff0d: // Return
		return kittyResolved{kind: kittyKindEnterTabBackspace, code: 13, final: 'u'}, true
	case 0xff09, 0xff89: // Tab, KP_Tab (no dedicated keypad code)
		return kittyResolved{kind: kittyKindEnterTabBackspace, code: 9, final: 'u'}, true
	case 0xfe20: // ISO_Left_Tab is shift+Tab
		return kittyResolved{kind: kittyKindEnterTabBackspace, code: 9, final: 'u', forceShift: true}, true
	case 0xff08: // BackSpace
		return kittyResolved{kind: kittyKindEnterTabBackspace, code: 127, final: 'u'}, true

	case 0xff51: // Left
		return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'D'}, true
	case 0xff53: // Right
		return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'C'}, true
	case 0xff52: // Up
		return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'A'}, true
	case 0xff54: // Down
		return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'B'}, true
	case 0xff50: // Home
		return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'H'}, true
	case 0xff57: // End
		return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'F'}, true
	case 0xff58, 0xff9d: // Begin, KP_Begin
		return kittyResolved{kind: kittyKindFunctional, code: 1, final: 'E'}, true
	case 0xff55: // Page_Up
		return kittyResolved{kind: kittyKindFunctional, code: 5, final: '~'}, true
	case 0xff56: // Page_Down
		return kittyResolved{kind: kittyKindFunctional, code: 6, final: '~'}, true
	case 0xff63: // Insert
		return kittyResolved{kind: kittyKindFunctional, code: 2, final: '~'}, true
	case 0xffff: // Delete
		return kittyResolved{kind: kittyKindFunctional, code: 3, final: '~'}, true
	case 0xff91, 0xff92, 0xff93, 0xff94: // KP_F1..KP_F4: no kitty code, use F1..F4
		res, _ := kittyFunctionalKeysym(0xffbe + ks - 0xff91)
		res.noLegacy = true
		return res, true

	case 0xffe5: // Caps_Lock
		return kittyResolved{kind: kittyKindLock, code: 57358, final: 'u'}, true
	case 0xff14: // Scroll_Lock
		return kittyResolved{kind: kittyKindLock, code: 57359, final: 'u'}, true
	case 0xff7f: // Num_Lock
		return kittyResolved{kind: kittyKindLock, code: 57360, final: 'u'}, true
	case 0xff61, 0xff15: // Print, Sys_Req
		return kittyResolved{kind: kittyKindPrivateUse, code: 57361, final: 'u', noLegacy: true}, true
	case 0xff13, 0xff6b: // Pause, Break
		return kittyResolved{kind: kittyKindPrivateUse, code: 57362, final: 'u', noLegacy: true}, true
	case 0xff67: // Menu
		return kittyResolved{kind: kittyKindPrivateUse, code: 57363, final: 'u'}, true

	// Keypad operators: text-producing, dedicated codes with
	// modifiers or report-all-keys.
	case 0xffae: // KP_Decimal
		return kittyKeypadText(57409, '.'), true
	case 0xffaf: // KP_Divide
		return kittyKeypadText(57410, '/'), true
	case 0xffaa: // KP_Multiply
		return kittyKeypadText(57411, '*'), true
	case 0xffad: // KP_Subtract
		return kittyKeypadText(57412, '-'), true
	case 0xffab: // KP_Add
		return kittyKeypadText(57413, '+'), true
	case 0xffbd: // KP_Equal
		return kittyKeypadText(57415, '='), true
	case 0xffac: // KP_Separator
		return kittyKeypadText(57416, ','), true
	case 0xff80: // KP_Space: no dedicated code, it is Space
		return kittyResolved{kind: kittyKindText, code: ' ', final: 'u', codeRune: ' ', textRune: ' '}, true

	// Keypad navigation and Enter: dedicated codes under
	// disambiguation, the equivalent non-keypad key in legacy mode.
	case 0xff8d: // KP_Enter
		return kittyResolved{kind: kittyKindKeypadFunc, code: 57414, final: 'u'}, true
	case 0xff96: // KP_Left
		return kittyKeypadFunc(57417, 1, 'D'), true
	case 0xff98: // KP_Right
		return kittyKeypadFunc(57418, 1, 'C'), true
	case 0xff97: // KP_Up
		return kittyKeypadFunc(57419, 1, 'A'), true
	case 0xff99: // KP_Down
		return kittyKeypadFunc(57420, 1, 'B'), true
	case 0xff9a: // KP_Page_Up
		return kittyKeypadFunc(57421, 5, '~'), true
	case 0xff9b: // KP_Page_Down
		return kittyKeypadFunc(57422, 6, '~'), true
	case 0xff95: // KP_Home
		return kittyKeypadFunc(57423, 1, 'H'), true
	case 0xff9c: // KP_End
		return kittyKeypadFunc(57424, 1, 'F'), true
	case 0xff9e: // KP_Insert
		return kittyKeypadFunc(57425, 2, '~'), true
	case 0xff9f: // KP_Delete
		return kittyKeypadFunc(57426, 3, '~'), true

	// Modifier keys, left then right, plus the ISO level shifts.
	// Mode_switch is how AltGr usually arrives on X11.
	case 0xffe1:
		return kittyModifierKey(57441), true // Shift_L
	case 0xffe3:
		return kittyModifierKey(57442), true // Control_L
	case 0xffe9:
		return kittyModifierKey(57443), true // Alt_L
	case 0xffeb:
		return kittyModifierKey(57444), true // Super_L
	case 0xffed:
		return kittyModifierKey(57445), true // Hyper_L
	case 0xffe7:
		return kittyModifierKey(57446), true // Meta_L
	case 0xffe2:
		return kittyModifierKey(57447), true // Shift_R
	case 0xffe4:
		return kittyModifierKey(57448), true // Control_R
	case 0xffea:
		return kittyModifierKey(57449), true // Alt_R
	case 0xffec:
		return kittyModifierKey(57450), true // Super_R
	case 0xffee:
		return kittyModifierKey(57451), true // Hyper_R
	case 0xffe8:
		return kittyModifierKey(57452), true // Meta_R
	case 0xfe03, 0xff7e:
		return kittyModifierKey(57453), true // ISO_Level3_Shift, Mode_switch
	case 0xfe11:
		return kittyModifierKey(57454), true // ISO_Level5_Shift

	// Media keys arrive as XF86 vendor keysyms. There is no common
	// keysym for play/pause toggle, reverse or fast-forward, so
	// those kitty codes (57430, 57431, 57433) are unreachable here.
	case 0x1008ff14: // XF86AudioPlay
		return kittyMediaKey(57428), true
	case 0x1008ff31: // XF86AudioPause
		return kittyMediaKey(57429), true
	case 0x1008ff15: // XF86AudioStop
		return kittyMediaKey(57432), true
	case 0x1008ff3e: // XF86AudioRewind
		return kittyMediaKey(57434), true
	case 0x1008ff17: // XF86AudioNext
		return kittyMediaKey(57435), true
	case 0x1008ff16: // XF86AudioPrev
		return kittyMediaKey(57436), true
	case 0x1008ff1c: // XF86AudioRecord
		return kittyMediaKey(57437), true
	case 0x1008ff11: // XF86AudioLowerVolume
		return kittyMediaKey(57438), true
	case 0x1008ff13: // XF86AudioRaiseVolume
		return kittyMediaKey(57439), true
	case 0x1008ff12: // XF86AudioMute
		return kittyMediaKey(57440), true
	}
	return kittyResolved{}, false
}

func kittyKeypadText(code uint32, r rune) kittyResolved {
	return kittyResolved{kind: kittyKindKeypadText, code: code, final: 'u', codeRune: r, textRune: r}
}

func kittyKeypadFunc(code, legacyCode uint32, legacyFinal byte) kittyResolved {
	return kittyResolved{
		kind: kittyKindKeypadFunc, code: code, final: 'u',
		legacyCode: legacyCode, legacyFinal: legacyFinal,
	}
}

func kittyModifierKey(code uint32) kittyResolved {
	return kittyResolved{kind: kittyKindModifier, code: code, final: 'u'}
}

func kittyMediaKey(code uint32) kittyResolved {
	return kittyResolved{kind: kittyKindPrivateUse, code: code, final: 'u', noLegacy: true}
}
