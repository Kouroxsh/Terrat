//go:build linux

package platform

import "testing"

// Keysyms used below: letters/digits/punctuation are their ASCII code,
// Return 0xff0d, Tab 0xff09, BackSpace 0xff08, Escape 0xff1b,
// ISO_Left_Tab 0xfe20, Left 0xff51, Up 0xff52, Home 0xff50, End 0xff57,
// Page_Up 0xff55, Insert 0xff63, Delete 0xffff, F1 0xffbe, F3 0xffc0,
// F5 0xffc2, F12 0xffc9, F13 0xffca, F35 0xffe0, KP_7 0xffb7,
// KP_Add 0xffab, KP_Enter 0xff8d, KP_Home 0xff95, KP_Left 0xff96,
// Caps_Lock 0xffe5, Num_Lock 0xff7f, Print 0xff61, Pause 0xff13,
// Menu 0xff67, Shift_L 0xffe1, Control_L 0xffe3, Super_L 0xffeb,
// dead_acute 0xfe51, XF86AudioPlay 0x1008ff14, XF86AudioMute 0x1008ff12.

func kittyKey(keysym uint32, mods KittyModifiers) KittyKeyEvent {
	return KittyKeyEvent{Keysym: keysym, Modifiers: mods}
}

func kittyTyped(keysym uint32, mods KittyModifiers, typ KittyEventType) KittyKeyEvent {
	return KittyKeyEvent{Keysym: keysym, Modifiers: mods, Type: typ}
}

func TestEncodeKittyKey(t *testing.T) {
	const (
		dis  = KittyDisambiguate
		evts = KittyReportEvents
		alt  = KittyReportAlternates
		all  = KittyReportAllKeys
		txt  = KittyReportText
	)
	shift, ctrl, altM := KittyModShift, KittyModCtrl, KittyModAlt
	super, hyper, meta := KittyModSuper, KittyModHyper, KittyModMeta
	caps, num := KittyModCapsLock, KittyModNumLock

	tests := []struct {
		name  string
		ev    KittyKeyEvent
		flags KittyFlags
		want  string
		ok    bool
	}{
		// Legacy mode: everything legacy-encodable falls back.
		{"legacy plain a", kittyKey('a', 0), 0, "", false},
		{"legacy ctrl+a", kittyKey('a', ctrl), 0, "", false},
		{"legacy ctrl+i is tab byte", kittyKey('i', ctrl), 0, "", false},
		{"legacy tab", kittyKey(0xff09, 0), 0, "", false},
		{"legacy shift+tab", kittyKey(0xfe20, shift), 0, "", false},
		{"legacy enter", kittyKey(0xff0d, 0), 0, "", false},
		{"legacy esc", kittyKey(0xff1b, 0), 0, "", false},
		{"legacy alt+a", kittyKey('a', altM), 0, "", false},
		{"legacy shift+alt+a", kittyKey('A', shift|altM), 0, "", false},
		{"legacy ctrl+alt+a", kittyKey('a', ctrl|altM), 0, "", false},
		{"legacy up", kittyKey(0xff52, 0), 0, "", false},
		{"legacy f1", kittyKey(0xffbe, 0), 0, "", false},
		{"legacy kp7", kittyKey(0xffb7, num), 0, "", false},
		{"legacy kp enter", kittyKey(0xff8d, 0), 0, "", false},
		{"legacy menu", kittyKey(0xff67, 0), 0, "", false},
		{"legacy release suppressed", kittyTyped('a', 0, KittyRelease), 0, "", true},
		{"legacy modifier suppressed", kittyKey(0xffe1, shift), 0, "", true},
		{"legacy caps lock suppressed", kittyKey(0xffe5, caps), 0, "", true},

		// Legacy mode, combinations legacy cannot represent: CSI u.
		{"legacy ctrl+shift+i", kittyKey('I', ctrl|shift), 0, "\x1b[105;6u", true},
		{"legacy ctrl+shift+3", kittyKey('#', ctrl|shift), 0, "\x1b[51;6u", true},
		{"legacy ctrl+shift+semicolon", kittyKey(':', ctrl|shift), 0, "\x1b[59;6u", true},
		{"legacy super+a", kittyKey('a', super), 0, "\x1b[97;9u", true},
		{"legacy hyper+a", kittyKey('a', hyper), 0, "\x1b[97;17u", true},
		{"legacy meta+a", kittyKey('a', meta), 0, "\x1b[97;33u", true},
		{"legacy f13", kittyKey(0xffca, 0), 0, "\x1b[57376u", true},
		{"legacy f35", kittyKey(0xffe0, 0), 0, "\x1b[57398u", true},
		{"legacy print", kittyKey(0xff61, 0), 0, "\x1b[57361u", true},
		{"legacy pause", kittyKey(0xff13, 0), 0, "\x1b[57362u", true},
		{"legacy media play", kittyKey(0x1008ff14, 0), 0, "\x1b[57428u", true},
		{"legacy media mute", kittyKey(0x1008ff12, 0), 0, "\x1b[57440u", true},
		{"legacy ctrl+left keeps modifiers", kittyKey(0xff51, ctrl), 0, "\x1b[1;5D", true},
		{"legacy shift+up", kittyKey(0xff52, shift), 0, "\x1b[1;2A", true},
		{"legacy ctrl+kp left as left", kittyKey(0xff96, ctrl), 0, "\x1b[1;5D", true},

		// Disambiguate.
		{"dis ctrl+a", kittyKey('a', ctrl), dis, "\x1b[97;5u", true},
		{"dis ctrl+i distinct from tab", kittyKey('i', ctrl), dis, "\x1b[105;5u", true},
		{"dis tab stays legacy", kittyKey(0xff09, 0), dis, "", false},
		{"dis ctrl+tab", kittyKey(0xff09, ctrl), dis, "\x1b[9;5u", true},
		{"dis shift+tab", kittyKey(0xfe20, shift), dis, "\x1b[9;2u", true},
		{"dis ctrl+shift+tab", kittyKey(0xff09, ctrl|shift), dis, "\x1b[9;6u", true},
		{"dis ctrl+m distinct from enter", kittyKey('m', ctrl), dis, "\x1b[109;5u", true},
		{"dis enter stays legacy", kittyKey(0xff0d, 0), dis, "", false},
		{"dis ctrl+enter", kittyKey(0xff0d, ctrl), dis, "\x1b[13;5u", true},
		{"dis shift+enter", kittyKey(0xff0d, shift), dis, "\x1b[13;2u", true},
		{"dis alt+enter", kittyKey(0xff0d, altM), dis, "\x1b[13;3u", true},
		{"dis backspace stays legacy", kittyKey(0xff08, 0), dis, "", false},
		{"dis ctrl+backspace", kittyKey(0xff08, ctrl), dis, "\x1b[127;5u", true},
		{"dis esc", kittyKey(0xff1b, 0), dis, "\x1b[27u", true},
		{"dis ctrl+[ distinct from esc", kittyKey('[', ctrl), dis, "\x1b[91;5u", true},
		{"dis alt+[", kittyKey('[', altM), dis, "\x1b[91;3u", true},
		{"dis alt+a", kittyKey('a', altM), dis, "\x1b[97;3u", true},
		{"dis shift+alt+a", kittyKey('A', shift|altM), dis, "\x1b[97;4u", true},
		{"dis ctrl+alt+a", kittyKey('a', ctrl|altM), dis, "\x1b[97;7u", true},
		{"dis shift+ctrl+alt+a", kittyKey('A', shift|ctrl|altM), dis, "\x1b[97;8u", true},
		{"dis super+shift+a", kittyKey('A', super|shift), dis, "\x1b[97;10u", true},
		{"dis plain a is text", kittyKey('a', 0), dis, "", false},
		{"dis shift+a is text", kittyKey('A', shift), dis, "", false},
		{"dis ctrl+space", kittyKey(' ', ctrl), dis, "\x1b[32;5u", true},
		{"dis caps stripped from ctrl+a", kittyKey('a', ctrl|caps), dis, "\x1b[97;5u", true},
		{"dis num stripped from ctrl+a", kittyKey('a', ctrl|num), dis, "\x1b[97;5u", true},
		{"dis up", kittyKey(0xff52, 0), dis, "\x1b[A", true},
		{"dis ctrl+left", kittyKey(0xff51, ctrl), dis, "\x1b[1;5D", true},
		{"dis home", kittyKey(0xff50, 0), dis, "\x1b[H", true},
		{"dis shift+end", kittyKey(0xff57, shift), dis, "\x1b[1;2F", true},
		{"dis insert", kittyKey(0xff63, 0), dis, "\x1b[2~", true},
		{"dis delete", kittyKey(0xffff, 0), dis, "\x1b[3~", true},
		{"dis ctrl+delete", kittyKey(0xffff, ctrl), dis, "\x1b[3;5~", true},
		{"dis page up", kittyKey(0xff55, 0), dis, "\x1b[5~", true},
		{"dis f1", kittyKey(0xffbe, 0), dis, "\x1b[P", true},
		{"dis shift+f1", kittyKey(0xffbe, shift), dis, "\x1b[1;2P", true},
		{"dis f3 is tilde form", kittyKey(0xffc0, 0), dis, "\x1b[13~", true},
		{"dis ctrl+f3", kittyKey(0xffc0, ctrl), dis, "\x1b[13;5~", true},
		{"dis f5", kittyKey(0xffc2, 0), dis, "\x1b[15~", true},
		{"dis f12", kittyKey(0xffc9, 0), dis, "\x1b[24~", true},
		{"dis menu", kittyKey(0xff67, 0), dis, "\x1b[57363u", true},
		{"dis kp7 is text", kittyKey(0xffb7, num), dis, "", false},
		{"dis ctrl+kp7", kittyKey(0xffb7, ctrl|num), dis, "\x1b[57406;5u", true},
		{"dis kp add is text", kittyKey(0xffab, 0), dis, "", false},
		{"dis alt+kp add", kittyKey(0xffab, altM), dis, "\x1b[57413;3u", true},
		{"dis kp enter", kittyKey(0xff8d, 0), dis, "\x1b[57414u", true},
		{"dis kp home", kittyKey(0xff95, 0), dis, "\x1b[57423u", true},
		{"dis ctrl+kp left", kittyKey(0xff96, ctrl), dis, "\x1b[57417;5u", true},
		{"dis modifier still suppressed", kittyKey(0xffe3, ctrl), dis, "", true},
		{"dis non-ascii ctrl", KittyKeyEvent{Keysym: 0x01000441, Modifiers: ctrl}, dis, "\x1b[1089;5u", true},

		// Report event types (implies disambiguation).
		{"events ctrl+a press", kittyTyped('a', ctrl, KittyPress), evts, "\x1b[97;5u", true},
		{"events ctrl+a repeat", kittyTyped('a', ctrl, KittyRepeat), evts, "\x1b[97;5:2u", true},
		{"events ctrl+a release", kittyTyped('a', ctrl, KittyRelease), evts, "\x1b[97;5:3u", true},
		{"events esc release", kittyTyped(0xff1b, 0, KittyRelease), evts, "\x1b[27;1:3u", true},
		{"events up release", kittyTyped(0xff52, 0, KittyRelease), evts, "\x1b[1;1:3A", true},
		{"events delete release", kittyTyped(0xffff, 0, KittyRelease), evts, "\x1b[3;1:3~", true},
		{"events ctrl+left repeat", kittyTyped(0xff51, ctrl, KittyRepeat), evts, "\x1b[1;5:2D", true},
		{"events plain a repeat is text", kittyTyped('a', 0, KittyRepeat), evts, "", false},
		{"events plain a release suppressed", kittyTyped('a', 0, KittyRelease), evts, "", true},
		{"events enter release suppressed", kittyTyped(0xff0d, 0, KittyRelease), evts, "", true},
		{"events ctrl+enter release", kittyTyped(0xff0d, ctrl, KittyRelease), evts, "\x1b[13;5:3u", true},
		{"events kp7 release suppressed", kittyTyped(0xffb7, num, KittyRelease), evts, "", true},
		{"no events repeat is press", kittyTyped('a', ctrl, KittyRepeat), dis, "\x1b[97;5u", true},
		{"no events release suppressed", kittyTyped('a', ctrl, KittyRelease), dis, "", true},

		// Report alternate keys (pure enhancement of escape forms).
		{"alt ctrl+shift+a", kittyKey('A', ctrl|shift), dis | alt, "\x1b[97:65;6u", true},
		{"alt ctrl+shift+1", kittyKey('!', ctrl|shift), dis | alt, "\x1b[49:33;6u", true},
		{"alt ctrl+a no shifted without shift", kittyKey('a', ctrl), dis | alt, "\x1b[97;5u", true},
		{"alt base layout only", KittyKeyEvent{Keysym: 0x01000441, BaseRune: 'c', Modifiers: ctrl}, dis | alt, "\x1b[1089::99;5u", true},
		{"alt shifted and base", KittyKeyEvent{Keysym: 0x01000421, BaseRune: 'c', Modifiers: ctrl | shift}, dis | alt, "\x1b[1089:1057:99;6u", true},
		{"alt base equals key omitted", KittyKeyEvent{Keysym: 'a', BaseRune: 'a', Modifiers: ctrl}, dis | alt, "\x1b[97;5u", true},
		{"alt alone plain a is text", kittyKey('a', 0), alt, "", false},
		{"alt alone ctrl+shift+a", kittyKey('A', ctrl|shift), alt, "\x1b[97:65;6u", true},
		{"alt explicit shifted rune", KittyKeyEvent{Keysym: '7', Rune: '7', ShiftedRune: '/', Modifiers: ctrl | shift}, dis | alt, "\x1b[55:47;6u", true},

		// Report all keys as escape codes.
		{"all plain a", kittyKey('a', 0), all, "\x1b[97u", true},
		{"all shift+a", kittyKey('A', shift), all, "\x1b[97;2u", true},
		{"all enter", kittyKey(0xff0d, 0), all, "\x1b[13u", true},
		{"all tab", kittyKey(0xff09, 0), all, "\x1b[9u", true},
		{"all backspace", kittyKey(0xff08, 0), all, "\x1b[127u", true},
		{"all space", kittyKey(' ', 0), all, "\x1b[32u", true},
		{"all kp7", kittyKey(0xffb7, num), all, "\x1b[57406;129u", true},
		{"all caps lock bit on a", kittyKey('A', caps), all, "\x1b[97;65u", true},
		{"all left shift press", kittyKey(0xffe1, shift), all, "\x1b[57441;2u", true},
		{"all left ctrl press", kittyKey(0xffe3, ctrl), all, "\x1b[57442;5u", true},
		{"all super press", kittyKey(0xffeb, super), all, "\x1b[57444;9u", true},
		{"all caps lock press on", kittyKey(0xffe5, caps), all, "\x1b[57358;65u", true},
		{"all num lock press on", kittyKey(0xff7f, num), all, "\x1b[57360;129u", true},
		{"all+events a release", kittyTyped('a', 0, KittyRelease), all | evts, "\x1b[97;1:3u", true},
		{"all+events enter release", kittyTyped(0xff0d, 0, KittyRelease), all | evts, "\x1b[13;1:3u", true},
		{"all+events shift release", kittyTyped(0xffe1, 0, KittyRelease), all | evts, "\x1b[57441;1:3u", true},
		{"all+events ctrl release shift held", kittyTyped(0xffe3, shift, KittyRelease), all | evts, "\x1b[57442;2:3u", true},
		{"all every modifier", kittyKey('a', shift|altM|ctrl|super|hyper|meta|caps|num), all, "\x1b[97;256u", true},

		// Report associated text (only with report-all-keys).
		{"text shift+a", kittyKey('A', shift), all | txt, "\x1b[97;2;65u", true},
		{"text plain a", kittyKey('a', 0), all | txt, "\x1b[97;;97u", true},
		{"text caps a", kittyKey('A', caps), all | txt, "\x1b[97;65;65u", true},
		{"text ctrl+a has no text", kittyKey('a', ctrl), all | txt, "\x1b[97;5u", true},
		{"text explicit multi codepoint", KittyKeyEvent{Keysym: 'e', Text: "e\u0301"}, all | txt, "\x1b[101;;101:769u", true},
		{"text pure text event", KittyKeyEvent{Text: "\u00e5"}, all | txt, "\x1b[0;;229u", true},
		{"text pure text without flags is text", KittyKeyEvent{Text: "\u00e5"}, 0, "\u00e5", true},
		{"text without all is ignored", kittyKey('A', shift), dis | txt, "", false},
		{"text kp7", kittyKey(0xffb7, num), all | txt, "\x1b[57406;129;55u", true},
		{"text enter has no text", kittyKey(0xff0d, 0), all | txt, "\x1b[13u", true},
		{"text space", kittyKey(' ', 0), all | txt, "\x1b[32;;32u", true},
		{"text control codepoints stripped", KittyKeyEvent{Keysym: 'a', Text: "a\r"}, all | txt, "\x1b[97;;97u", true},
		{"text altgr style explicit", KittyKeyEvent{Keysym: 0x20ac, Rune: 'e', Text: "\u20ac"}, all | txt, "\x1b[101;;8364u", true},

		// Rune-only events and unhandled keys.
		{"rune only ctrl+a", KittyKeyEvent{Rune: 'a', Modifiers: ctrl}, dis, "\x1b[97;5u", true},
		{"rune only esc", KittyKeyEvent{Rune: 0x1b}, dis, "\x1b[27u", true},
		{"rune only enter all", KittyKeyEvent{Rune: '\r'}, all, "\x1b[13u", true},
		{"dead key falls back", kittyKey(0xfe51, 0), all, "", false},
		{"unknown keysym falls back", kittyKey(0xff6a, 0), all, "", false}, // Help: no kitty code
		{"empty event falls back", KittyKeyEvent{}, all, "", false},
		{"invalid event type", KittyKeyEvent{Keysym: 'a', Type: KittyEventType(9)}, all, "", false},
		{"unknown flag bits ignored", kittyKey('a', ctrl), dis | KittyFlags(32), "\x1b[97;5u", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := EncodeKittyKey(tc.ev, tc.flags)
			if ok != tc.ok {
				t.Fatalf("EncodeKittyKey(%+v, %d) ok = %v, want %v (bytes %q)", tc.ev, tc.flags, ok, tc.ok, got)
			}
			if string(got) != tc.want {
				t.Errorf("EncodeKittyKey(%+v, %d) = %q, want %q", tc.ev, tc.flags, got, tc.want)
			}
		})
	}
}

func TestKittyModifiersFromState(t *testing.T) {
	// State is semantic: backends already resolved the keymap.
	state := uint16(ModShift | ModLock | ModCtrl | ModAlt | ModNumLock | ModSuper)
	got := KittyModifiersFromState(state)
	want := KittyModShift | KittyModCapsLock | KittyModCtrl | KittyModAlt |
		KittyModNumLock | KittyModSuper
	if got != want {
		t.Errorf("KittyModifiersFromState = %b, want %b", got, want)
	}
	if got := KittyModifiersFromState(ModLevelThree | ModLevelFive | ButtonMask1); got != 0 {
		t.Errorf("level shifts/buttons gave %b, want 0", got)
	}
	if got := KittyModifiersFromState(ModHyper | ModMeta); got != KittyModHyper|KittyModMeta {
		t.Errorf("hyper/meta gave %b, want %b", got, KittyModHyper|KittyModMeta)
	}
}

func TestKittyFlagsSupported(t *testing.T) {
	if got := KittyFlags(0xff).Supported(); got != KittySupportedFlags {
		t.Errorf("Supported(0xff) = %d, want %d", got, KittySupportedFlags)
	}
	if KittySupportedFlags != 31 {
		t.Errorf("KittySupportedFlags = %d, want 31", KittySupportedFlags)
	}
}
