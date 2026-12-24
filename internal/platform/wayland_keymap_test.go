//go:build linux

package platform

import "testing"

// Trimmed but realistic keymap in the shape libxkbcommon emits for a
// us+ir (Persian) setup: keycodes are xkb codes (evdev + 8), group 2
// carries Persian letters as Uxxxx keysyms.
const sampleKeymap = `
xkb_keymap {
xkb_keycodes "(unnamed)" {
	minimum = 8;
	maximum = 708;
	<ESC> = 9;
	<AE01> = 10;
	<AE02> = 11;
	<AE03> = 12;
	<BKSP> = 22;
	<TAB> = 23;
	<AD01> = 24;
	<AD02> = 25;
	<AD03> = 26;
	<AD04> = 27;
	<AD05> = 28;
	<AD06> = 29;
	<AD07> = 30;
	<AD08> = 31;
	<AD09> = 32;
	<AD10> = 33;
	<RTRN> = 36;
	<LCTL> = 37;
	<AC01> = 38;
	<AC02> = 39;
	<AC03> = 40;
	<AC04> = 41;
	<AC05> = 42;
	<AC06> = 43;
	<AC07> = 44;
	<AC08> = 45;
	<AC09> = 46;
	<AC10> = 47;
	<AC11> = 48;
	<TLDE> = 49;
	<LFSH> = 50;
	<AB01> = 52;
	<AB02> = 53;
	<AB03> = 54;
	<AB04> = 55;
	<AB05> = 56;
	<AB06> = 57;
	<AB07> = 58;
	<AB08> = 59;
	<AB09> = 60;
	<AB10> = 61;
	<RTSH> = 62;
	<LALT> = 64;
	<SPCE> = 65;
	<CAPS> = 66;
	<FK01> = 67;
	<FK02> = 68;
	<FK05> = 71;
	<FK12> = 78;
	<NMLK> = 77;
	<KP7> = 79;
	<KP8> = 80;
	<KP9> = 81;
	<KP4> = 83;
	<KP5> = 84;
	<KP6> = 85;
	<KP1> = 87;
	<KP2> = 88;
	<KP3> = 89;
	<KP0> = 90;
	<RCTL> = 105;
	<RALT> = 108;
	<HOME> = 110;
	<UP> = 111;
	<PGUP> = 112;
	<LEFT> = 113;
	<RGHT> = 114;
	<END> = 115;
	<DOWN> = 116;
	<PGDN> = 117;
	<INS> = 118;
	<DELE> = 119;
	<LWIN> = 133;
	<RWIN> = 134;
	<LVL3> = 92;
	alias <ALGR> = <RALT>;
};
xkb_types "(unnamed)" {
	virtual_modifiers NumLock,Alt,LevelThree,Super,LevelFive,Meta,Hyper,ScrollLock;
	type "ONE_LEVEL" {
		modifiers = none;
		level_name[Level1] = "Any";
	};
	type "TWO_LEVEL" {
		modifiers = Shift;
		map[Shift] = Level2;
		level_name[Level1] = "Base";
		level_name[Level2] = "Shift";
	};
	type "ALPHABETIC" {
		modifiers = Shift+Lock;
		map[Shift] = Level2;
		map[Lock] = Level2;
		map[Shift+Lock] = Level1;
		level_name[Level1] = "Base";
		level_name[Level2] = "Caps";
	};
	type "KEYPAD" {
		modifiers = Shift+NumLock;
		map[Shift] = Level2;
		map[NumLock] = Level2;
		map[Shift+NumLock] = Level1;
		level_name[Level1] = "Base";
		level_name[Level2] = "Number";
	};
	type "FOUR_LEVEL" {
		modifiers = Shift+LevelThree;
		map[Shift] = Level2;
		map[LevelThree] = Level3;
		map[Shift+LevelThree] = Level4;
		level_name[Level1] = "Base";
		level_name[Level2] = "Shift";
		level_name[Level3] = "Alt Base";
		level_name[Level4] = "Shift Alt";
	};
	type "FOUR_LEVEL_ALPHABETIC" {
		modifiers = Shift+Lock+LevelThree;
		map[Shift] = Level2;
		map[Lock] = Level2;
		map[LevelThree] = Level3;
		map[Shift+Lock] = Level1;
		map[Shift+LevelThree] = Level4;
		map[Lock+LevelThree] = Level4;
		map[Shift+Lock+LevelThree] = Level3;
		level_name[Level1] = "Base";
		level_name[Level2] = "Caps";
		level_name[Level3] = "Alt Base";
		level_name[Level4] = "Shift Alt";
	};
};
xkb_compatibility "(unnamed)" {
	interpret Shift_L+AnyOfOrNone(all) {
		action = SetMods(modifiers=Shift, clearLocks);
	};
	interpret Caps_Lock+AnyOfOrNone(all) {
		action = LockMods(modifiers=Lock);
	};
	interpret Control_L+AnyOfOrNone(all) {
		action = SetMods(modifiers=Control, clearLocks);
	};
	interpret Alt_L+AnyOfOrNone(all) {
		action = SetMods(modifiers=Alt, clearLocks);
	};
	interpret Super_L+AnyOfOrNone(all) {
		action = SetMods(modifiers=Super, clearLocks);
	};
	interpret ISO_Level3_Shift+AnyOfOrNone(all) {
		action = SetMods(modifiers=LevelThree, clearLocks);
	};
	interpret Num_Lock+AnyOfOrNone(all) {
		action = LockMods(modifiers=NumLock);
	};
};
xkb_symbols "(unnamed)" {
	name[Group1] = "English (US)";
	name[Group2] = "Persian";
	key <ESC>  { [ Escape ] };
	key <AE01> { type = "FOUR_LEVEL", symbols[Group1] = [ 1, exclam, onesuperior, exclamdown ],
	                                  symbols[Group2] = [ U06F1, U0021, NoSymbol, NoSymbol ] };
	key <AE02> { [ 2, at ], [ U06F2, U066B ] };
	key <AE03> { [ 3, numbersign ], [ U06F3, U066C ] };
	key <BKSP> { [ BackSpace, BackSpace ] };
	key <TAB>  { [ Tab, ISO_Left_Tab ] };
	key <AD01> { type = "FOUR_LEVEL_ALPHABETIC",
	             symbols[Group1] = [ q, Q, adiaeresis, Adiaeresis ],
	             symbols[Group2] = [ U0636, U064E, NoSymbol, NoSymbol ] };
	key <AD02> { [ w, W ], [ U0635, U064F ] };
	key <AD03> { [ e, E ], [ U062B, U0650 ] };
	key <AD04> { [ r, R ], [ U0642, U064B ] };
	key <AD05> { [ t, T ], [ U0641, U064C ] };
	key <AD06> { [ y, Y ], [ U063A, U064D ] };
	key <AD07> { [ u, U ], [ U0639, U0651 ] };
	key <AD08> { [ i, I ], [ U0647, U0652 ] };
	key <AD09> { [ o, O ], [ U062E, U200C ] };
	key <AD10> { [ p, P ], [ U062D, U200D ] };
	key <RTRN> { [ Return ] };
	key <LCTL> { [ Control_L ] };
	key <AC01> { [ a, A ], [ U0634, U064E ] };
	key <AC02> { [ s, S ], [ U0633, U064F ] };
	key <AC03> { [ d, D ], [ U06CC, U0650 ] };
	key <AC04> { [ f, F ], [ U0628, U064B ] };
	key <AC05> { [ g, G ], [ U0644, U064C ] };
	key <AC06> { [ h, H ], [ U0627, U0622 ] };
	key <AC07> { [ j, J ], [ U062A, U0640 ] };
	key <AC08> { [ k, K ], [ U0646, U00AB ] };
	key <AC09> { [ l, L ], [ U0645, U00BB ] };
	key <AC10> { [ semicolon, colon ], [ U06A9, U003A ] };
	key <AC11> { [ apostrophe, quotedbl ], [ U06AF, U0022 ] };
	key <TLDE> { [ grave, asciitilde ], [ U200D, U00F7 ] };
	key <LFSH> { [ Shift_L ] };
	key <AB01> { [ z, Z ], [ U0638, U064E ] };
	key <AB02> { [ x, X ], [ U0637, U064F ] };
	key <AB03> { [ c, C ], [ U0632, U0650 ] };
	key <AB04> { [ v, V ], [ U0631, U064B ] };
	key <AB05> { [ b, B ], [ U0630, U064C ] };
	key <AB06> { [ n, N ], [ U062F, U064D ] };
	key <AB07> { [ m, M ], [ U067E, U0651 ] };
	key <AB08> { [ comma, less ], [ U0648, U060C ] };
	key <AB09> { [ period, greater ], [ U002E, U003E ] };
	key <AB10> { [ slash, question ], [ U002F, U061F ] };
	key <RTSH> { [ Shift_R ] };
	key <LALT> { [ Alt_L, Meta_L ] };
	key <SPCE> { [ space ] };
	key <CAPS> { [ Caps_Lock ] };
	key <FK01> { [ F1, F1, F1, F1, F1, F1 ] };
	key <FK02> { [ F2 ] };
	key <FK05> { [ F5 ] };
	key <FK12> { [ F12 ] };
	key <NMLK> { [ Num_Lock ] };
	key <KP7>  { type = "KEYPAD", [ KP_Home, KP_7 ] };
	key <KP8>  { type = "KEYPAD", [ KP_Up, KP_8 ] };
	key <KP9>  { type = "KEYPAD", [ KP_Prior, KP_9 ] };
	key <KP4>  { type = "KEYPAD", [ KP_Left, KP_4 ] };
	key <KP5>  { type = "KEYPAD", [ KP_Begin, KP_5 ] };
	key <KP6>  { type = "KEYPAD", [ KP_Right, KP_6 ] };
	key <KP1>  { type = "KEYPAD", [ KP_End, KP_1 ] };
	key <KP2>  { type = "KEYPAD", [ KP_Down, KP_2 ] };
	key <KP3>  { type = "KEYPAD", [ KP_Next, KP_3 ] };
	key <KP0>  { type = "KEYPAD", [ KP_Insert, KP_0 ] };
	key <RCTL> { [ Control_R ] };
	key <RALT> { type = "ONE_LEVEL", symbols[Group1] = [ ISO_Level3_Shift ] };
	key <HOME> { [ Home ] };
	key <UP>   { [ Up ] };
	key <PGUP> { [ Prior ] };
	key <LEFT> { [ Left ] };
	key <RGHT> { [ Right ] };
	key <END>  { [ End ] };
	key <DOWN> { [ Down ] };
	key <PGDN> { [ Next ] };
	key <INS>  { [ Insert ] };
	key <DELE> { [ Delete ] };
	key <LWIN> { [ Super_L ] };
	key <RWIN> { [ Super_R ] };
	key <LVL3> { [ ISO_Level3_Shift ] };
	modifier_map Shift { <LFSH>, <RTSH> };
	modifier_map Lock { <CAPS> };
	modifier_map Control { <LCTL>, <RCTL> };
	modifier_map Mod1 { <LALT> };
	modifier_map Mod2 { <NMLK> };
	modifier_map Mod4 { <LWIN>, <RWIN> };
	modifier_map Mod5 { <RALT>, <LVL3> };
};
};
`

// evdev codes (xkb keycode - 8)
const (
	evEsc   = 1
	evAE01  = 2
	evTab   = 15
	evQ     = 16
	evW     = 17
	evE     = 18
	evR     = 19
	evT     = 20
	evY     = 21
	evU     = 22
	evI     = 23
	evO     = 24
	evP     = 25
	evEnter = 28
	evA     = 30
	evS     = 31
	evD     = 32
	evF     = 33
	evG     = 34
	evH     = 35
	evJ     = 36
	evK     = 37
	evL     = 38
	evSemi  = 39
	evZ     = 44
	evX     = 45
	evC     = 46
	evV     = 47
	evB     = 48
	evN     = 49
	evM     = 50
	evSpace = 57
	evF1    = 59
	evF5    = 63
	evF12   = 70
	evKP7   = 71
	evKP0   = 82
	evHome  = 102
	evUp    = 103
	evPgUp  = 104
	evLeft  = 105
	evRight = 106
	evEnd   = 107
	evDown  = 108
	evPgDn  = 109
	evIns   = 110
	evDel   = 111
)

func parseSample(t *testing.T) *Keymap {
	t.Helper()
	km, err := ParseKeymap(sampleKeymap)
	if err != nil {
		t.Fatalf("ParseKeymap: %v", err)
	}
	return km
}

func TestKeymapGroups(t *testing.T) {
	km := parseSample(t)
	groups := km.Groups()
	if len(groups) != 2 || groups[0] != "English (US)" || groups[1] != "Persian" {
		t.Fatalf("Groups() = %q", groups)
	}
}

func TestKeymapUSLettersAndShift(t *testing.T) {
	km := parseSample(t)
	cases := []struct {
		code uint32
		mods Modifiers
		want rune
	}{
		{evQ, 0, 'q'}, {evQ, ModShift, 'Q'},
		{evW, 0, 'w'}, {evE, ModShift, 'E'}, {evR, 0, 'r'},
		{evT, 0, 't'}, {evY, ModShift, 'Y'}, {evU, 0, 'u'},
		{evI, 0, 'i'}, {evO, ModShift, 'O'}, {evP, 0, 'p'},
		{evA, 0, 'a'}, {evS, ModShift, 'S'}, {evD, 0, 'd'},
		{evF, 0, 'f'}, {evG, ModShift, 'G'}, {evH, 0, 'h'},
		{evJ, 0, 'j'}, {evK, ModShift, 'K'}, {evL, 0, 'l'},
		{evZ, 0, 'z'}, {evX, ModShift, 'X'}, {evC, 0, 'c'},
		{evV, 0, 'v'}, {evB, ModShift, 'B'}, {evN, 0, 'n'},
		{evM, 0, 'm'}, {evSpace, 0, ' '},
		{evAE01, 0, '1'}, {evAE01, ModShift, '!'},
		{evSemi, 0, ';'}, {evSemi, ModShift, ':'},
	}
	for _, tc := range cases {
		_, r, ok := km.LookupSimple(tc.code, tc.mods)
		if !ok || r != tc.want {
			t.Errorf("LookupSimple(%d, %d) rune = %q ok=%v, want %q", tc.code, tc.mods, r, ok, tc.want)
		}
	}
}

func TestKeymapCapsLock(t *testing.T) {
	km := parseSample(t)
	// Caps Lock upper-cases letters but not digits.
	if _, r, _ := km.LookupSimple(evA, ModLock); r != 'A' {
		t.Errorf("caps+a = %q, want A", r)
	}
	if _, r, _ := km.LookupSimple(evA, ModLock|ModShift); r != 'a' {
		t.Errorf("caps+shift+a = %q, want a", r)
	}
	if _, r, _ := km.LookupSimple(evAE01, ModLock); r != '1' {
		t.Errorf("caps+1 = %q, want 1", r)
	}
}

func TestKeymapPersianGroup(t *testing.T) {
	km := parseSample(t)
	cases := []struct {
		code uint32
		want rune
	}{
		{evQ, 'ض'}, {evW, 'ص'}, {evE, 'ث'}, {evR, 'ق'}, {evT, 'ف'},
		{evY, 'غ'}, {evU, 'ع'}, {evI, 'ه'}, {evO, 'خ'}, {evP, 'ح'},
		{evA, 'ش'}, {evS, 'س'}, {evD, 'ی'}, {evF, 'ب'}, {evG, 'ل'},
		{evH, 'ا'}, {evJ, 'ت'}, {evK, 'ن'}, {evL, 'م'}, {evSemi, 'ک'},
		{evZ, 'ظ'}, {evX, 'ط'}, {evC, 'ز'}, {evV, 'ر'}, {evB, 'ذ'},
		{evN, 'د'}, {evM, 'پ'}, {evAE01, '۱'},
	}
	for _, tc := range cases {
		res, ok := km.Lookup(tc.code, ModifierState{Group: 1})
		if !ok || res.Rune != tc.want || res.Group != 1 {
			t.Errorf("group1 Lookup(%d) = %q group %d ok=%v, want %q", tc.code, res.Rune, res.Group, ok, tc.want)
		}
	}
	// Shifted Persian level and ZWNJ on Shift+O.
	res, ok := km.Lookup(evO, ModifierState{Depressed: ModShift, Group: 1})
	if !ok || res.Rune != '\u200c' {
		t.Errorf("shift+O group1 = %U ok=%v, want ZWNJ", res.Rune, ok)
	}
}

func TestKeymapCtrlCombos(t *testing.T) {
	km := parseSample(t)
	// Ctrl must not change the selected symbol; the caller turns
	// Ctrl+letter into a control byte.
	for _, tc := range []struct {
		code uint32
		want string
	}{
		{evC, "c"}, {evA, "a"}, {evZ, "z"}, {evEnter, "Return"},
	} {
		res, ok := km.Lookup(tc.code, ModifierState{Depressed: ModCtrl})
		if !ok || res.Keysym != tc.want {
			t.Errorf("ctrl Lookup(%d) keysym = %q ok=%v, want %q", tc.code, res.Keysym, ok, tc.want)
		}
	}
	res, _ := km.Lookup(evC, ModifierState{Depressed: ModCtrl | ModShift})
	if res.Keysym != "C" {
		t.Errorf("ctrl+shift+c keysym = %q, want C", res.Keysym)
	}
}

func TestKeymapFunctionAndNavKeys(t *testing.T) {
	km := parseSample(t)
	cases := []struct {
		code   uint32
		want   string
		code32 uint32
	}{
		{evEsc, "Escape", 0xff1b},
		{evTab, "Tab", 0xff09},
		{evEnter, "Return", 0xff0d},
		{evF1, "F1", 0xffbe},
		{evF5, "F5", 0xffc2},
		{evF12, "F12", 0xffc9},
		{evHome, "Home", 0xff50},
		{evUp, "Up", 0xff52},
		{evPgUp, "Prior", 0xff55},
		{evLeft, "Left", 0xff51},
		{evRight, "Right", 0xff53},
		{evEnd, "End", 0xff57},
		{evDown, "Down", 0xff54},
		{evPgDn, "Next", 0xff56},
		{evIns, "Insert", 0xff63},
		{evDel, "Delete", 0xffff},
	}
	for _, tc := range cases {
		res, ok := km.Lookup(tc.code, ModifierState{})
		if !ok || res.Keysym != tc.want || res.KeysymCode != tc.code32 {
			t.Errorf("Lookup(%d) = %q/0x%x ok=%v, want %q/0x%x",
				tc.code, res.Keysym, res.KeysymCode, ok, tc.want, tc.code32)
		}
		if res.Rune != 0 {
			t.Errorf("Lookup(%d) rune = %q, want 0 for non-text key", tc.code, res.Rune)
		}
	}
	// Shift+Tab is ISO_Left_Tab.
	res, _ := km.Lookup(evTab, ModifierState{Depressed: ModShift})
	if res.Keysym != "ISO_Left_Tab" {
		t.Errorf("shift+tab = %q, want ISO_Left_Tab", res.Keysym)
	}
}

func TestKeymapLevelThree(t *testing.T) {
	km := parseSample(t)
	// AltGr (Mod5) selects level 3 of the FOUR_LEVEL AE01 key.
	res, ok := km.Lookup(evAE01, ModifierState{Depressed: ModMod5})
	if !ok || res.Rune != '¹' || res.Level != 2 {
		t.Errorf("altgr+1 = %q level %d ok=%v, want ¹ level 2", res.Rune, res.Level, ok)
	}
	res, _ = km.Lookup(evAE01, ModifierState{Depressed: ModMod5 | ModShift})
	if res.Rune != '¡' || res.Level != 3 {
		t.Errorf("altgr+shift+1 = %q level %d, want ¡ level 3", res.Rune, res.Level)
	}
	// FOUR_LEVEL_ALPHABETIC q key.
	res, _ = km.Lookup(evQ, ModifierState{Depressed: ModMod5})
	if res.Rune != 'ä' {
		t.Errorf("altgr+q = %q, want ä", res.Rune)
	}
}

func TestKeymapKeypadNumLock(t *testing.T) {
	km := parseSample(t)
	res, _ := km.Lookup(evKP7, ModifierState{})
	if res.Keysym != "KP_Home" {
		t.Errorf("kp7 numlock off = %q, want KP_Home", res.Keysym)
	}
	res, _ = km.Lookup(evKP7, ModifierState{Locked: ModMod2})
	if res.Keysym != "KP_7" || res.Rune != '7' {
		t.Errorf("kp7 numlock on = %q/%q, want KP_7/7", res.Keysym, res.Rune)
	}
	res, _ = km.Lookup(evKP7, ModifierState{Locked: ModMod2, Depressed: ModShift})
	if res.Keysym != "KP_Home" {
		t.Errorf("kp7 numlock+shift = %q, want KP_Home", res.Keysym)
	}
	res, _ = km.Lookup(evKP0, ModifierState{Locked: ModMod2})
	if res.Rune != '0' {
		t.Errorf("kp0 numlock on rune = %q, want 0", res.Rune)
	}
}

func TestKeymapUnmappedAndBadInput(t *testing.T) {
	km := parseSample(t)
	if _, ok := km.Lookup(999, ModifierState{}); ok {
		t.Error("unmapped code reported ok")
	}
	if _, err := ParseKeymap("not a keymap"); err == nil {
		t.Error("garbage input parsed without error")
	}
	if _, err := ParseKeymap(""); err == nil {
		t.Error("empty input parsed without error")
	}
}

func TestKeysymNameToCode(t *testing.T) {
	cases := map[string]uint32{
		"a": 0x61, "A": 0x41, "1": 0x31, "space": 0x20,
		"exclam": 0x21, "Return": 0xff0d, "U0636": 0x01000636,
		"U0021": 0x21, "dead_acute": 0xfe51, "ISO_Level3_Shift": 0xfe03,
		"Arabic_farsi_yeh": 0x010006cc, "NoSuchKeysym": 0,
	}
	for name, want := range cases {
		if got := KeysymNameToCode(name); got != want {
			t.Errorf("KeysymNameToCode(%q) = 0x%x, want 0x%x", name, got, want)
		}
	}
}

func TestBuiltinTypeFallback(t *testing.T) {
	// No xkb_types section: builtin ALPHABETIC/FOUR_LEVEL must apply.
	km, err := ParseKeymap(`
xkb_keymap {
xkb_keycodes { <AD01> = 24; <AE01> = 10; };
xkb_symbols {
	key <AD01> { [ q, Q ] };
	key <AE01> { type = "FOUR_LEVEL", symbols[Group1] = [ 1, exclam, onesuperior, exclamdown ] };
};
};`)
	if err != nil {
		t.Fatal(err)
	}
	if _, r, _ := km.LookupSimple(evQ, ModLock|ModShift); r != 'q' {
		t.Errorf("caps+shift+q (builtin) = %q, want q", r)
	}
	if _, r, _ := km.LookupSimple(evAE01, ModMod5|ModShift); r != '¡' {
		t.Errorf("altgr+shift+1 (builtin) = %q, want ¡", r)
	}
}
