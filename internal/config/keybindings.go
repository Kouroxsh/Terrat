package config

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Keybindings in config.json map an action name to a chord, e.g.
//
//	"keybindings": {"new_tab": "ctrl+alt+t", "search": "none"}
//
// An override replaces every default chord for that action. Several chords
// may be given separated by ';'. "none" (or "") unbinds the action. Actions
// not mentioned keep their defaults, so a chord taken by an unmoved default
// is a conflict: move or unbind that action too.
//
// Chords are "modifier+...+key". Modifiers: ctrl (control), alt (meta),
// shift, super (win, cmd, mod4). Keys: a single character, or a named key
// (tab, enter, escape, space, backspace, delete, insert, home, end,
// pageup, pagedown, left, right, up, down, f1-f24, kp_0-kp_9, kp_enter,
// kp_add, ...). Punctuation may be written as a symbol or a name: comma,
// period, slash, backslash, semicolon, apostrophe, grave, bracketleft,
// bracketright, minus, equal, plus, underscore.
//
// Shifted symbols are the same chord as shift+base key on a US layout:
// "ctrl++", "ctrl+shift+=" and "ctrl+shift+plus" are one chord, as are
// "ctrl+<" and "ctrl+shift+comma". Uppercase letters imply shift.

// Chord is one normalized key combination. Key is a lowercase single
// character for printable keys or a named key such as "tab" or "pageup".
type Chord struct {
	Ctrl  bool
	Alt   bool
	Shift bool
	Super bool
	Key   string
}

// shiftedSymbols maps a shifted US-layout symbol to its base key.
var shiftedSymbols = map[rune]rune{
	'!': '1', '@': '2', '#': '3', '$': '4', '%': '5',
	'^': '6', '&': '7', '*': '8', '(': '9', ')': '0',
	'_': '-', '+': '=', '{': '[', '}': ']', '|': '\\',
	':': ';', '"': '\'', '<': ',', '>': '.', '?': '/', '~': '`',
}

var namedKeys = func() map[string]string {
	m := map[string]string{}
	for _, name := range []string{
		"tab", "enter", "escape", "space", "backspace", "delete", "insert",
		"home", "end", "pageup", "pagedown", "left", "right", "up", "down",
		"kp_tab", "kp_enter", "kp_insert", "kp_delete", "kp_add",
		"kp_subtract", "kp_multiply", "kp_divide", "kp_decimal",
	} {
		m[name] = name
	}
	for i := 0; i <= 9; i++ {
		name := fmt.Sprintf("kp_%d", i)
		m[name] = name
	}
	for i := 1; i <= 24; i++ {
		name := fmt.Sprintf("f%d", i)
		m[name] = name
	}
	// Aliases.
	for alias, name := range map[string]string{
		"return": "enter", "esc": "escape", "del": "delete", "ins": "insert",
		"pgup": "pageup", "pgdn": "pagedown", "pgdown": "pagedown",
		"arrowleft": "left", "arrowright": "right",
		"arrowup": "up", "arrowdown": "down",
		"comma": ",", "period": ".", "dot": ".", "slash": "/",
		"backslash": "\\", "semicolon": ";", "apostrophe": "'",
		"quote": "'", "grave": "`", "backtick": "`",
		"bracketleft": "[", "bracketright": "]",
		"minus": "-", "equal": "=", "equals": "=",
		"plus": "+", "underscore": "_",
	} {
		m[alias] = name
	}
	return m
}()

// Normalized folds uppercase letters and shifted symbols into shift+base,
// so equivalent spellings and equivalent key events compare equal.
func (c Chord) Normalized() Chord {
	r, size := utf8.DecodeRuneInString(c.Key)
	if size == len(c.Key) && size > 0 {
		if base, ok := shiftedSymbols[r]; ok {
			c.Key = string(base)
			c.Shift = true
		} else if unicode.IsUpper(r) {
			c.Key = string(unicode.ToLower(r))
			c.Shift = true
		}
	}
	return c
}

// String returns the canonical spelling, e.g. "ctrl+shift+t" or
// "ctrl+comma". It round-trips through ParseChord.
func (c Chord) String() string {
	c = c.Normalized()
	var parts []string
	if c.Ctrl {
		parts = append(parts, "ctrl")
	}
	if c.Alt {
		parts = append(parts, "alt")
	}
	if c.Shift {
		parts = append(parts, "shift")
	}
	if c.Super {
		parts = append(parts, "super")
	}
	key := c.Key
	switch key {
	case ",":
		key = "comma"
	case ";":
		key = "semicolon"
	case "\\":
		key = "backslash"
	case "`":
		key = "grave"
	case "'":
		key = "apostrophe"
	}
	parts = append(parts, key)
	return strings.Join(parts, "+")
}

// ParseChord parses one chord such as "ctrl+shift+t" or "alt+1".
func ParseChord(s string) (Chord, error) {
	orig := s
	s = strings.TrimSpace(s)
	if s == "" {
		return Chord{}, fmt.Errorf("empty chord")
	}
	// A trailing "++" is the '+' key itself ("ctrl++"); fold it to the
	// named form so splitting on '+' stays unambiguous.
	if strings.HasSuffix(s, "++") {
		s = s[:len(s)-1] + "plus"
	}
	parts := strings.Split(s, "+")
	var c Chord
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return Chord{}, fmt.Errorf("chord %q: empty part", orig)
		}
		lower := strings.ToLower(part)
		isLast := i == len(parts)-1
		switch lower {
		case "ctrl", "control":
			if c.Ctrl {
				return Chord{}, fmt.Errorf("chord %q: duplicate ctrl", orig)
			}
			c.Ctrl = true
			continue
		case "alt", "meta":
			if c.Alt {
				return Chord{}, fmt.Errorf("chord %q: duplicate alt", orig)
			}
			c.Alt = true
			continue
		case "shift":
			if c.Shift {
				return Chord{}, fmt.Errorf("chord %q: duplicate shift", orig)
			}
			c.Shift = true
			continue
		case "super", "win", "cmd", "command", "mod4":
			if c.Super {
				return Chord{}, fmt.Errorf("chord %q: duplicate super", orig)
			}
			c.Super = true
			continue
		}
		if !isLast {
			return Chord{}, fmt.Errorf("chord %q: %q is not a modifier", orig, part)
		}
		if name, ok := namedKeys[lower]; ok {
			c.Key = name
		} else if utf8.RuneCountInString(part) == 1 {
			r, _ := utf8.DecodeRuneInString(part)
			if unicode.IsSpace(r) || unicode.IsControl(r) {
				return Chord{}, fmt.Errorf("chord %q: key %q is not printable; use a named key", orig, part)
			}
			c.Key = part
		} else {
			return Chord{}, fmt.Errorf("chord %q: unknown key %q", orig, part)
		}
	}
	if c.Key == "" {
		return Chord{}, fmt.Errorf("chord %q: no key, only modifiers", orig)
	}
	return c.Normalized(), nil
}

// IsUnbind reports whether a keybindings value unbinds its action.
func IsUnbind(value string) bool {
	v := strings.ToLower(strings.TrimSpace(value))
	return v == "" || v == "none"
}

// actionDefaults is the registry of bindable actions and the chords they
// have always had. Order is the order Actions reports.
var actionDefaults = []struct {
	name     string
	defaults []string
}{
	{"new_tab", []string{"ctrl+shift+t"}},
	{"close_pane", []string{"ctrl+shift+w"}},
	{"split_vertical", []string{"ctrl+shift+e"}},
	{"split_horizontal", []string{"ctrl+shift+o"}},
	{"focus_left", []string{"ctrl+shift+left"}},
	{"focus_right", []string{"ctrl+shift+right"}},
	{"focus_up", []string{"ctrl+shift+up"}},
	{"focus_down", []string{"ctrl+shift+down"}},
	{"next_tab", []string{"ctrl+tab", "ctrl+pagedown", "ctrl+shift+pagedown"}},
	{"prev_tab", []string{"ctrl+shift+tab", "ctrl+pageup", "ctrl+shift+pageup"}},
	{"switch_tab_1", []string{"alt+1"}},
	{"switch_tab_2", []string{"alt+2"}},
	{"switch_tab_3", []string{"alt+3"}},
	{"switch_tab_4", []string{"alt+4"}},
	{"switch_tab_5", []string{"alt+5"}},
	{"switch_tab_6", []string{"alt+6"}},
	{"switch_tab_7", []string{"alt+7"}},
	{"switch_tab_8", []string{"alt+8"}},
	{"switch_tab_9", []string{"alt+9"}},
	{"search", []string{"ctrl+shift+f"}},
	// ctrl+shift+comma is move_tab_left below, not preferences: the
	// platform layer used to decode ctrl+'<' as preferences, which
	// shadowed the pane-op chord. Preferences keeps ctrl+comma and
	// ctrl+shift+p.
	{"preferences", []string{"ctrl+comma", "ctrl+shift+p"}},
	{"copy", []string{"ctrl+shift+c"}},
	{"paste", []string{"ctrl+shift+v", "shift+insert"}},
	{"select_all", []string{"ctrl+shift+a"}},
	{"zoom_in", []string{"ctrl+equal", "ctrl+shift+equal"}},
	{"zoom_out", []string{"ctrl+minus", "ctrl+shift+minus"}},
	{"zoom_reset", []string{"ctrl+0"}},
	{"scroll_up", []string{"shift+pageup"}},
	{"scroll_down", []string{"shift+pagedown"}},
	{"scroll_top", []string{"shift+home"}},
	{"scroll_bottom", []string{"shift+end"}},
	{"toggle_diagnostics", []string{"ctrl+shift+d"}},
	{"rewind_toggle", []string{"ctrl+shift+delete"}},
	{"rewind_review", []string{"ctrl+shift+r"}},
	{"rewind_review_all", []string{"ctrl+shift+g"}},
	{"copy_last_output", []string{"ctrl+shift+y"}},
	// Pane and tab management. These were hardcoded chords in the app
	// layer; the defaults are exactly those chords.
	{"zoom_pane", []string{"ctrl+shift+z"}},
	{"reopen_tab", []string{"ctrl+shift+u"}},
	{"break_pane", []string{"ctrl+shift+b"}},
	{"join_tab", []string{"ctrl+shift+j"}},
	{"equalize_panes", []string{"ctrl+shift+l"}},
	{"flip_split", []string{"ctrl+shift+q"}},
	{"rotate_panes_forward", []string{"ctrl+shift+n"}},
	{"rotate_panes_backward", []string{"ctrl+shift+m"}},
	{"swap_pane_next", []string{"ctrl+shift+s"}},
	{"move_tab_left", []string{"ctrl+shift+comma"}},
	{"move_tab_right", []string{"ctrl+shift+period"}},
	{"resize_pane_left", []string{"ctrl+alt+left"}},
	{"resize_pane_right", []string{"ctrl+alt+right"}},
	{"resize_pane_up", []string{"ctrl+alt+up"}},
	{"resize_pane_down", []string{"ctrl+alt+down"}},
	{"swap_pane_left", []string{"ctrl+alt+shift+left"}},
	{"swap_pane_right", []string{"ctrl+alt+shift+right"}},
	{"swap_pane_up", []string{"ctrl+alt+shift+up"}},
	{"swap_pane_down", []string{"ctrl+alt+shift+down"}},
}

// Actions returns every bindable action name, in registry order.
func Actions() []string {
	names := make([]string, len(actionDefaults))
	for i, a := range actionDefaults {
		names[i] = a.name
	}
	return names
}

// Bindings is a resolved, conflict-free set of chords per action. It is
// immutable; resolving new overrides produces a new Bindings.
type Bindings struct {
	byAction map[string][]Chord
	byChord  map[Chord]string
}

// Chords returns the chords bound to action (nil if unbound or unknown).
func (b *Bindings) Chords(action string) []Chord {
	if b == nil {
		return nil
	}
	return append([]Chord(nil), b.byAction[action]...)
}

// ActionFor returns the action bound to chord, if any.
func (b *Bindings) ActionFor(chord Chord) (string, bool) {
	if b == nil {
		return "", false
	}
	action, ok := b.byChord[chord.Normalized()]
	return action, ok
}

// DefaultBindings resolves with no overrides.
func DefaultBindings() *Bindings {
	b, _, err := ResolveBindings(nil)
	if err != nil {
		panic("config: built-in keybinding defaults are invalid: " + err.Error())
	}
	return b
}

// ValidateKeybindings checks overrides without keeping the result. The
// warnings result is kept for callers that report it; nothing currently
// produces one.
func ValidateKeybindings(overrides map[string]string) (warnings []string, err error) {
	_, warnings, err = ResolveBindings(overrides)
	return warnings, err
}

// ResolveBindings applies overrides over the defaults. An override replaces
// all of an action's default chords; "none"/"" unbinds it. The result is
// rejected on an unknown action, an unparsable chord, or a chord claimed by
// two actions — including a default the user did not move.
func ResolveBindings(overrides map[string]string) (*Bindings, []string, error) {
	known := make(map[string]bool, len(actionDefaults))
	byAction := make(map[string][]Chord, len(actionDefaults))
	for _, a := range actionDefaults {
		known[a.name] = true
		for _, s := range a.defaults {
			chord, err := ParseChord(s)
			if err != nil {
				return nil, nil, fmt.Errorf("default binding for %s: %w", a.name, err)
			}
			byAction[a.name] = append(byAction[a.name], chord)
		}
	}

	// Sort override names so errors and warnings are deterministic.
	names := make([]string, 0, len(overrides))
	for name := range overrides {
		names = append(names, name)
	}
	sort.Strings(names)

	var warnings []string
	for _, name := range names {
		if !known[name] {
			return nil, nil, fmt.Errorf("keybindings: unknown action %q (known actions: %s)",
				name, strings.Join(Actions(), ", "))
		}
		value := overrides[name]
		if IsUnbind(value) {
			byAction[name] = nil
			continue
		}
		var chords []Chord
		seen := map[Chord]bool{}
		for _, item := range strings.Split(value, ";") {
			if IsUnbind(item) {
				return nil, nil, fmt.Errorf("keybindings: %s: %q cannot be combined with other chords", name, strings.TrimSpace(item))
			}
			chord, err := ParseChord(item)
			if err != nil {
				return nil, nil, fmt.Errorf("keybindings: %s: %w", name, err)
			}
			if !seen[chord] {
				seen[chord] = true
				chords = append(chords, chord)
			}
		}
		byAction[name] = chords
	}

	byChord := map[Chord]string{}
	for _, a := range actionDefaults {
		for _, chord := range byAction[a.name] {
			if other, taken := byChord[chord]; taken {
				return nil, nil, fmt.Errorf(
					"keybindings: %s is bound to both %s and %s; move or unbind one of them (\"%s\": \"none\")",
					chord, other, a.name, other)
			}
			byChord[chord] = a.name
		}
	}
	return &Bindings{byAction: byAction, byChord: byChord}, warnings, nil
}
