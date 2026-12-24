//go:build linux

package platform

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// This file parses the xkb keymap text a Wayland compositor sends in the
// wl_keyboard.keymap event (format xkb_v1) without linking libxkbcommon.
//
// Only the subset real compositors (mutter, KWin, wlroots) emit is handled:
// xkb_keycodes, xkb_types, the interpret rules of xkb_compatibility that
// bind virtual modifiers, and xkb_symbols with groups, levels and
// modifier_map statements. Geometry and key actions are skipped.
//
// Known limitations:
//   - Dead keys are reported as their keysym (e.g. dead_acute) with
//     KeyResult.Dead set; composing them with the next key is the caller's
//     job.
//   - Compose sequences, key repeat and LED state are not handled here.
//   - Exotic key types fall back to level 1 when no map entry matches.

// Modifiers is a mask of the eight real xkb modifiers, in the same bit
// order wl_keyboard.modifiers reports and X11 uses for its state field, so
// the existing ModShift/ModLock/ModCtrl/ModAlt constants apply directly.
type Modifiers uint32

const (
	ModMod2 Modifiers = 1 << 4 // usually NumLock
	ModMod3 Modifiers = 1 << 5
	ModMod4 Modifiers = 1 << 6 // usually Super
	ModMod5 Modifiers = 1 << 7 // usually LevelThree (AltGr)
	// The semantic ModSuper/ModNumLock bits of keys_common.go have
	// these same values, which is where they normally live; event
	// State is normalized through Keymap.NormalizeState regardless.
)

// Has reports whether all bits in m are set.
func (mods Modifiers) Has(m Modifiers) bool { return mods&m == m }

// ModifierState mirrors a wl_keyboard.modifiers event: the three modifier
// masks plus the active layout group (0-based).
type ModifierState struct {
	Depressed Modifiers
	Latched   Modifiers
	Locked    Modifiers
	Group     int
}

// Effective returns the combined modifier mask used for level selection.
func (s ModifierState) Effective() Modifiers {
	return s.Depressed | s.Latched | s.Locked
}

// KeyResult is the outcome of translating one key press.
type KeyResult struct {
	Keysym     string // xkb keysym name, e.g. "a", "exclam", "Return", "U0636"
	KeysymCode uint32 // numeric X11/xkb keysym value, 0 if unknown
	Rune       rune   // decoded character, 0 if the key produces no text
	Group      int    // group the symbol came from (0-based)
	Level      int    // level within the group (0-based)
	Dead       bool   // true for dead keys; Rune is 0
	// Alternate-key data for the kitty protocol: the unshifted and
	// shifted runes in the active group and the unshifted rune in
	// group 1 (the base layout). Zero where a level has no text
	// symbol.
	UnshiftedRune rune
	ShiftedRune   rune
	BaseRune      rune
}

// Keymap is a parsed xkb keymap. It is safe for concurrent reads.
type Keymap struct {
	keycodes   map[string]uint32 // key name -> xkb keycode (evdev + 8)
	aliases    map[string]string // alias name -> real key name
	keysByCode map[uint32]*keyDef
	types      map[string]*keyType
	groupNames []string
	// virtual modifier name -> real modifier bit, derived from
	// xkb_compatibility interpret rules plus modifier_map statements,
	// with conventional fallbacks.
	virtualMods map[string]Modifiers
	// resolvedVirtual marks virtual modifiers the keymap itself
	// pinned down, as opposed to conventional fallbacks; a resolved
	// binding wins a dedupe conflict against a fallback.
	resolvedVirtual map[string]bool
}

type keyDef struct {
	name   string
	groups [][]string // per group: keysym names by level
	types  []string   // per group: explicit type name, may be ""
}

type keyType struct {
	name      string
	modifiers []string       // modifier names that affect the level
	levelFor  map[string]int // canonical modifier-name set -> level (0-based)
}

// Groups returns the layout group names, e.g. ["English (US)", "Persian"].
func (k *Keymap) Groups() []string {
	out := make([]string, len(k.groupNames))
	copy(out, k.groupNames)
	return out
}

// Lookup translates a Wayland key event. evdevCode is the code from
// wl_keyboard.key (the xkb keycode minus 8); state is the latest
// wl_keyboard.modifiers state. ok is false when the key is unmapped or
// produces NoSymbol at the selected group/level.
func (k *Keymap) Lookup(evdevCode uint32, state ModifierState) (KeyResult, bool) {
	def := k.keysByCode[evdevCode+8]
	if def == nil || len(def.groups) == 0 {
		return KeyResult{}, false
	}
	group := state.Group
	if group < 0 || group >= len(def.groups) || len(def.groups[group]) == 0 {
		group = 0
	}
	syms := def.groups[group]
	if len(syms) == 0 {
		return KeyResult{}, false
	}
	level := k.selectLevel(def, group, syms, state.Effective())
	// Walk down from the selected level until a real symbol appears;
	// compositors pad missing levels with NoSymbol.
	for level > 0 && isNoSymbol(syms[level]) {
		level--
	}
	name := syms[level]
	if isNoSymbol(name) {
		return KeyResult{}, false
	}
	res := KeyResult{Keysym: name, Group: group, Level: level}
	res.KeysymCode = KeysymNameToCode(name)
	res.Dead = strings.HasPrefix(name, "dead_")
	if !res.Dead {
		res.Rune, _ = KeysymCodeToRune(res.KeysymCode, name)
	}
	runeAt := func(syms []string, level int) rune {
		if level >= len(syms) || isNoSymbol(syms[level]) ||
			strings.HasPrefix(syms[level], "dead_") {
			return 0
		}
		r, _ := KeysymCodeToRune(KeysymNameToCode(syms[level]), syms[level])
		return r
	}
	res.UnshiftedRune = runeAt(syms, 0)
	res.ShiftedRune = runeAt(syms, 1)
	if len(def.groups[0]) > 0 {
		res.BaseRune = runeAt(def.groups[0], 0)
	}
	if res.UnshiftedRune == 0 && group != 0 && len(def.groups[0]) > 0 {
		// No symbol in this group; the alternates follow the
		// base layout the key falls back to.
		res.UnshiftedRune = res.BaseRune
		res.ShiftedRune = runeAt(def.groups[0], 1)
	}
	return res, true
}

// NormalizeState converts a raw wl_keyboard modifier mask into the
// semantic Mod* bits of keys_common.go, resolving Super/Hyper/Meta/
// NumLock/LevelThree/LevelFive through the keymap's virtual
// modifiers. When several virtual modifiers share one real bit
// (Hyper on Super's Mod4, Meta on Alt's Mod1), only one is
// reported: a binding the keymap itself resolved beats a
// conventional fallback, and otherwise Super, Hyper, Meta, NumLock,
// LevelThree, LevelFive win in that order.
func (k *Keymap) NormalizeState(raw Modifiers) uint16 {
	type candidate struct {
		name     string
		semantic uint16
	}
	candidates := []candidate{
		{"Super", ModSuper},
		{"Hyper", ModHyper},
		{"Meta", ModMeta},
		{"NumLock", ModNumLock},
		{"LevelThree", ModLevelThree},
		{"LevelFive", ModLevelFive},
	}
	var mappings []modMapping
	// Resolved bindings first, then fallbacks, each in priority
	// order; normalizeModState keeps the first claim on a raw bit.
	for _, resolved := range []bool{true, false} {
		for _, c := range candidates {
			if k.resolvedVirtual[c.name] != resolved {
				continue
			}
			if bit, ok := k.virtualMods[c.name]; ok {
				mappings = append(mappings, modMapping{uint16(bit), c.semantic})
			}
		}
	}
	return normalizeModState(uint16(raw), mappings)
}

// LookupSimple is Lookup for group 0 with a plain modifier mask.
// It returns the keysym name and decoded rune (0 for non-text keys).
func (k *Keymap) LookupSimple(evdevCode uint32, mods Modifiers) (string, rune, bool) {
	res, ok := k.Lookup(evdevCode, ModifierState{Depressed: mods})
	return res.Keysym, res.Rune, ok
}

func isNoSymbol(name string) bool {
	return name == "" || name == "NoSymbol" || name == "VoidSymbol"
}

// selectLevel applies the key's type: the modifiers named by the type are
// masked out of the effective state and matched against the type's map
// entries. Unmatched combinations yield level 0, matching xkb semantics.
func (k *Keymap) selectLevel(def *keyDef, group int, syms []string, mods Modifiers) int {
	if len(syms) <= 1 {
		return 0
	}
	typ := k.typeFor(def, group, syms)
	if typ == nil {
		// No type information at all: Shift picks level 2.
		if mods.Has(ModShift) {
			return 1
		}
		return 0
	}
	var active []string
	for _, name := range typ.modifiers {
		if bit, ok := k.modifierBit(name); ok && mods.Has(bit) {
			active = append(active, name)
		}
	}
	level, ok := typ.levelFor[canonicalModSet(active)]
	if !ok {
		return 0
	}
	if level >= len(syms) {
		level = len(syms) - 1
	}
	return level
}

func (k *Keymap) typeFor(def *keyDef, group int, syms []string) *keyType {
	typeName := ""
	if group < len(def.types) {
		typeName = def.types[group]
	}
	if typeName == "" && len(def.types) > 0 {
		// A type stated without a group qualifier applies to all groups.
		typeName = def.types[0]
	}
	if typeName != "" {
		if typ := k.types[typeName]; typ != nil {
			return typ
		}
		if typ := builtinTypes[typeName]; typ != nil {
			return typ
		}
	}
	// Infer the conventional type from the symbol list, as xkb does when a
	// key carries no explicit type.
	name := ""
	switch {
	case len(syms) == 2:
		if isAlphabeticPair(syms[0], syms[1]) {
			name = "ALPHABETIC"
		} else {
			name = "TWO_LEVEL"
		}
	case len(syms) == 3, len(syms) == 4:
		if isAlphabeticPair(syms[0], syms[1]) {
			name = "FOUR_LEVEL_ALPHABETIC"
		} else {
			name = "FOUR_LEVEL"
		}
	case len(syms) > 4:
		name = "EIGHT_LEVEL"
	}
	if typ := k.types[name]; typ != nil {
		return typ
	}
	return builtinTypes[name]
}

func isAlphabeticPair(a, b string) bool {
	ra, oka := KeysymCodeToRune(KeysymNameToCode(a), a)
	rb, okb := KeysymCodeToRune(KeysymNameToCode(b), b)
	return oka && okb && unicode.IsLetter(ra) && unicode.IsLetter(rb) &&
		unicode.ToLower(ra) == unicode.ToLower(rb) && ra != rb
}

// modifierBit resolves a modifier name (real or virtual) to its real bit.
func (k *Keymap) modifierBit(name string) (Modifiers, bool) {
	switch name {
	case "Shift":
		return ModShift, true
	case "Lock":
		return ModLock, true
	case "Control":
		return ModCtrl, true
	case "Mod1":
		return ModAlt, true
	case "Mod2":
		return ModMod2, true
	case "Mod3":
		return ModMod3, true
	case "Mod4":
		return ModMod4, true
	case "Mod5":
		return ModMod5, true
	}
	bit, ok := k.virtualMods[name]
	return bit, ok
}

// conventional virtual-modifier bindings, used when the keymap itself does
// not pin them down through interpret rules and modifier_map.
var defaultVirtualMods = map[string]Modifiers{
	"Alt":        ModAlt,
	"Meta":       ModAlt,
	"Super":      ModMod4,
	"Hyper":      ModMod4,
	"NumLock":    ModMod2,
	"LevelThree": ModMod5,
	"LevelFive":  ModMod3,
	"ScrollLock": ModMod3,
}

// builtinTypes mirrors the standard xkb_types definitions so level
// selection still works if a compositor trims the types section.
var builtinTypes = map[string]*keyType{
	"ONE_LEVEL":  makeType("ONE_LEVEL", nil, nil),
	"TWO_LEVEL":  makeType("TWO_LEVEL", []string{"Shift"}, map[string]int{"Shift": 1}),
	"ALPHABETIC": makeType("ALPHABETIC", []string{"Shift", "Lock"}, map[string]int{"Shift": 1, "Lock": 1, "Lock+Shift": 0}),
	"KEYPAD":     makeType("KEYPAD", []string{"Shift", "NumLock"}, map[string]int{"Shift": 1, "NumLock": 1, "NumLock+Shift": 0}),
	"FOUR_LEVEL": makeType("FOUR_LEVEL", []string{"Shift", "LevelThree"}, map[string]int{"Shift": 1, "LevelThree": 2, "LevelThree+Shift": 3}),
	"FOUR_LEVEL_ALPHABETIC": makeType("FOUR_LEVEL_ALPHABETIC", []string{"Shift", "Lock", "LevelThree"}, map[string]int{
		"Shift": 1, "Lock": 1, "LevelThree": 2, "Lock+Shift": 0,
		"LevelThree+Shift": 3, "LevelThree+Lock": 3, "LevelThree+Lock+Shift": 2,
	}),
	"EIGHT_LEVEL": makeType("EIGHT_LEVEL", []string{"Shift", "LevelThree", "LevelFive"}, map[string]int{
		"Shift": 1, "LevelThree": 2, "LevelThree+Shift": 3,
		"LevelFive": 4, "LevelFive+Shift": 5, "LevelFive+LevelThree": 6,
		"LevelFive+LevelThree+Shift": 7,
	}),
}

func makeType(name string, mods []string, levels map[string]int) *keyType {
	canonical := make(map[string]int, len(levels))
	for set, level := range levels {
		canonical[canonicalModSet(strings.Split(set, "+"))] = level
	}
	return &keyType{name: name, modifiers: mods, levelFor: canonical}
}

// canonicalModSet renders a set of modifier names in a stable order so it
// can key a type's level map regardless of source ordering.
func canonicalModSet(names []string) string {
	if len(names) == 0 {
		return ""
	}
	order := map[string]int{
		"Shift": 0, "Lock": 1, "Control": 2, "Mod1": 3, "Mod2": 4,
		"Mod3": 5, "Mod4": 6, "Mod5": 7, "Alt": 8, "Meta": 9,
		"Super": 10, "Hyper": 11, "NumLock": 12, "LevelThree": 13,
		"LevelFive": 14, "ScrollLock": 15,
	}
	sorted := append([]string(nil), names...)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && order[sorted[j]] < order[sorted[j-1]]; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	return strings.Join(sorted, "+")
}

// ---------------------------------------------------------------------------
// Tokenizer
// ---------------------------------------------------------------------------

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokIdent
	tokString
	tokKeyName // <AD01>
	tokNumber
	tokPunct // single byte: {}[]()=;,:+-
)

type token struct {
	kind tokenKind
	text string
}

func tokenize(src string) []token {
	var toks []token
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i += 2
		case c == '"':
			j := i + 1
			var sb strings.Builder
			for j < len(src) && src[j] != '"' {
				if src[j] == '\\' && j+1 < len(src) {
					j++
				}
				sb.WriteByte(src[j])
				j++
			}
			toks = append(toks, token{tokString, sb.String()})
			i = j + 1
		case c == '<':
			j := strings.IndexByte(src[i:], '>')
			if j < 0 {
				i = len(src)
				break
			}
			toks = append(toks, token{tokKeyName, src[i+1 : i+j]})
			i += j + 1
		case strings.ContainsRune("{}[]()=;,:+-", rune(c)):
			toks = append(toks, token{tokPunct, string(c)})
			i++
		default:
			j := i
			for j < len(src) {
				d := src[j]
				if d == ' ' || d == '\t' || d == '\r' || d == '\n' ||
					strings.ContainsRune("{}[]()=;,:+\"<>", rune(d)) {
					break
				}
				// '-' is part of identifiers/numbers only when not a
				// standalone operator; keymap text rarely needs it, but
				// names like "level_name" use '_' and numbers may be
				// negative in geometry sections we skip.
				j++
			}
			if j == i {
				i++
				continue
			}
			text := src[i:j]
			kind := tokIdent
			if _, err := strconv.ParseInt(text, 0, 64); err == nil {
				kind = tokNumber
			}
			toks = append(toks, token{kind, text})
			i = j
		}
	}
	return toks
}

// ---------------------------------------------------------------------------
// Parser
// ---------------------------------------------------------------------------

type parser struct {
	toks []token
	pos  int
	km   *Keymap
	// keysym name -> virtual modifier names from interpret rules
	interpret map[string][]string
	// real modifier name -> key names from modifier_map
	modifierMap map[string][]string
}

func (p *parser) peek() token {
	if p.pos >= len(p.toks) {
		return token{tokEOF, ""}
	}
	return p.toks[p.pos]
}

func (p *parser) next() token {
	t := p.peek()
	p.pos++
	return t
}

func (p *parser) acceptPunct(s string) bool {
	if t := p.peek(); t.kind == tokPunct && t.text == s {
		p.pos++
		return true
	}
	return false
}

// skipBlock consumes a balanced { ... } block; the opening brace must be
// the next token. Returns false if there is no block.
func (p *parser) skipBlock() bool {
	if !p.acceptPunct("{") {
		return false
	}
	depth := 1
	for depth > 0 {
		t := p.next()
		if t.kind == tokEOF {
			return false
		}
		if t.kind == tokPunct && t.text == "{" {
			depth++
		}
		if t.kind == tokPunct && t.text == "}" {
			depth--
		}
	}
	return true
}

// skipStatement consumes tokens up to and including the next ';' at brace
// depth zero, or a whole balanced block followed by an optional ';'.
func (p *parser) skipStatement() {
	for {
		t := p.peek()
		switch {
		case t.kind == tokEOF:
			return
		case t.kind == tokPunct && t.text == "{":
			p.skipBlock()
			p.acceptPunct(";")
			return
		case t.kind == tokPunct && t.text == ";":
			p.pos++
			return
		case t.kind == tokPunct && t.text == "}":
			return
		default:
			p.pos++
		}
	}
}

// ParseKeymap parses xkb keymap text as sent by a Wayland compositor.
// It is tolerant of sections and statements it does not need.
func ParseKeymap(text string) (*Keymap, error) {
	km := &Keymap{
		keycodes:        map[string]uint32{},
		aliases:         map[string]string{},
		keysByCode:      map[uint32]*keyDef{},
		types:           map[string]*keyType{},
		virtualMods:     map[string]Modifiers{},
		resolvedVirtual: map[string]bool{},
	}
	for name, bit := range defaultVirtualMods {
		km.virtualMods[name] = bit
	}
	p := &parser{
		toks:        tokenize(text),
		km:          km,
		interpret:   map[string][]string{},
		modifierMap: map[string][]string{},
	}
	// Optional outer wrapper: xkb_keymap { ... };
	for {
		t := p.peek()
		if t.kind == tokEOF {
			break
		}
		if t.kind == tokIdent {
			switch t.text {
			case "xkb_keymap":
				p.next()
				p.maybeName()
				p.acceptPunct("{")
				continue
			case "xkb_keycodes":
				p.next()
				p.maybeName()
				p.parseKeycodes()
				continue
			case "xkb_types":
				p.next()
				p.maybeName()
				p.parseTypes()
				continue
			case "xkb_compatibility":
				p.next()
				p.maybeName()
				p.parseCompat()
				continue
			case "xkb_symbols":
				p.next()
				p.maybeName()
				p.parseSymbols()
				continue
			}
		}
		if t.kind == tokPunct && t.text == "}" {
			p.next()
			p.acceptPunct(";")
			continue
		}
		p.skipStatement()
	}
	if len(km.keysByCode) == 0 && len(km.keycodes) == 0 {
		return nil, fmt.Errorf("wayland keymap: no keys found")
	}
	p.resolveVirtualMods()
	return km, nil
}

// maybeName consumes an optional quoted section name.
func (p *parser) maybeName() {
	if p.peek().kind == tokString {
		p.next()
	}
}

func (p *parser) parseKeycodes() {
	if !p.acceptPunct("{") {
		return
	}
	for {
		t := p.peek()
		if t.kind == tokEOF || (t.kind == tokPunct && t.text == "}") {
			p.next()
			p.acceptPunct(";")
			return
		}
		switch {
		case t.kind == tokKeyName:
			name := p.next().text
			if p.acceptPunct("=") {
				if n := p.next(); n.kind == tokNumber {
					if v, err := strconv.ParseUint(n.text, 0, 32); err == nil {
						p.km.keycodes[name] = uint32(v)
					}
				}
			}
			p.acceptPunct(";")
		case t.kind == tokIdent && t.text == "alias":
			p.next()
			alias := p.next()
			if p.acceptPunct("=") {
				target := p.next()
				if alias.kind == tokKeyName && target.kind == tokKeyName {
					p.km.aliases[alias.text] = target.text
				}
			}
			p.acceptPunct(";")
		default:
			p.skipStatement()
		}
	}
}

func (p *parser) parseTypes() {
	if !p.acceptPunct("{") {
		return
	}
	for {
		t := p.peek()
		if t.kind == tokEOF || (t.kind == tokPunct && t.text == "}") {
			p.next()
			p.acceptPunct(";")
			return
		}
		if t.kind == tokIdent && t.text == "type" {
			p.next()
			nameTok := p.next()
			typ := makeType(nameTok.text, nil, nil)
			if p.acceptPunct("{") {
				p.parseTypeBody(typ)
			}
			p.acceptPunct(";")
			if nameTok.text != "" {
				p.km.types[nameTok.text] = typ
			}
			continue
		}
		p.skipStatement()
	}
}

func (p *parser) parseTypeBody(typ *keyType) {
	for {
		t := p.peek()
		if t.kind == tokEOF || (t.kind == tokPunct && t.text == "}") {
			p.next()
			return
		}
		if t.kind != tokIdent {
			p.skipStatement()
			continue
		}
		switch t.text {
		case "modifiers":
			p.next()
			p.acceptPunct("=")
			typ.modifiers = p.parseModList()
			p.acceptPunct(";")
		case "map":
			p.next()
			mods := p.parseBracketModList()
			if p.acceptPunct("=") {
				lvl := p.next() // LevelN
				if n, ok := parseLevelName(lvl.text); ok && len(mods) > 0 {
					typ.levelFor[canonicalModSet(mods)] = n
				}
			}
			p.acceptPunct(";")
		default:
			p.skipStatement()
		}
	}
}

// parseModList parses "Shift+Lock", "none", or a single name.
func (p *parser) parseModList() []string {
	var mods []string
	for {
		t := p.next()
		if t.kind == tokIdent && t.text != "none" {
			mods = append(mods, t.text)
		}
		if !p.acceptPunct("+") {
			return mods
		}
	}
}

// parseBracketModList parses "[Shift+Lock]".
func (p *parser) parseBracketModList() []string {
	if !p.acceptPunct("[") {
		return nil
	}
	var mods []string
	for {
		t := p.next()
		if t.kind == tokEOF || (t.kind == tokPunct && t.text == "]") {
			return mods
		}
		if t.kind == tokIdent {
			mods = append(mods, t.text)
		}
	}
}

func parseLevelName(s string) (int, bool) {
	if !strings.HasPrefix(s, "Level") {
		return 0, false
	}
	n, err := strconv.Atoi(s[len("Level"):])
	if err != nil || n < 1 {
		return 0, false
	}
	return n - 1, true
}

// parseCompat extracts interpret rules that bind a keysym to virtual
// modifiers, e.g. interpret ISO_Level3_Shift+AnyOfOrNone(all) {
// action = SetMods(modifiers=LevelThree, clearLocks); };
func (p *parser) parseCompat() {
	if !p.acceptPunct("{") {
		return
	}
	for {
		t := p.peek()
		if t.kind == tokEOF || (t.kind == tokPunct && t.text == "}") {
			p.next()
			p.acceptPunct(";")
			return
		}
		if t.kind == tokIdent && t.text == "interpret" {
			p.next()
			keysym := p.next().text
			// Skip any "+AnyOf(...)" condition up to the body.
			for {
				u := p.peek()
				if u.kind == tokEOF || (u.kind == tokPunct && (u.text == "{" || u.text == ";")) {
					break
				}
				p.next()
			}
			if p.acceptPunct("{") {
				mods := p.scanInterpretBody()
				if keysym != "" && len(mods) > 0 {
					p.interpret[keysym] = append(p.interpret[keysym], mods...)
				}
			}
			p.acceptPunct(";")
			continue
		}
		p.skipStatement()
	}
}

// scanInterpretBody consumes an interpret body and returns the virtual
// modifier names named in SetMods/LockMods/LatchMods actions.
func (p *parser) scanInterpretBody() []string {
	var mods []string
	depth := 1
	prev := ""
	for depth > 0 {
		t := p.next()
		if t.kind == tokEOF {
			break
		}
		if t.kind == tokPunct && t.text == "{" {
			depth++
		}
		if t.kind == tokPunct && t.text == "}" {
			depth--
		}
		if prev == "modifiers" && t.kind == tokPunct && t.text == "=" {
			// Next ident(s) form the modifier list, ended by ',' or ')'.
			for {
				u := p.next()
				if u.kind == tokIdent {
					mods = append(mods, u.text)
					continue
				}
				if u.kind == tokPunct && u.text == "+" {
					continue
				}
				if u.kind == tokPunct && u.text == "}" {
					depth--
				}
				break
			}
			prev = ""
			continue
		}
		prev = t.text
	}
	return mods
}

func (p *parser) parseSymbols() {
	if !p.acceptPunct("{") {
		return
	}
	for {
		t := p.peek()
		if t.kind == tokEOF || (t.kind == tokPunct && t.text == "}") {
			p.next()
			p.acceptPunct(";")
			return
		}
		if t.kind != tokIdent {
			p.skipStatement()
			continue
		}
		switch t.text {
		case "key":
			p.next()
			nameTok := p.next()
			if nameTok.kind == tokKeyName && p.acceptPunct("{") {
				def := p.parseKeyBody(nameTok.text)
				p.registerKey(def)
			} else {
				p.skipStatement()
			}
			p.acceptPunct(";")
		case "modifier_map":
			p.next()
			modName := p.next().text
			if p.acceptPunct("{") {
				for {
					u := p.next()
					if u.kind == tokEOF || (u.kind == tokPunct && u.text == "}") {
						break
					}
					if u.kind == tokKeyName || u.kind == tokIdent {
						p.modifierMap[modName] = append(p.modifierMap[modName], u.text)
					}
				}
			}
			p.acceptPunct(";")
		case "name":
			p.next()
			group := p.parseBracketGroup()
			if p.acceptPunct("=") {
				if s := p.next(); s.kind == tokString && group >= 0 {
					for len(p.km.groupNames) <= group {
						p.km.groupNames = append(p.km.groupNames, "")
					}
					p.km.groupNames[group] = s.text
				}
			}
			p.acceptPunct(";")
		default:
			p.skipStatement()
		}
	}
}

func (p *parser) registerKey(def *keyDef) {
	name := def.name
	if target, ok := p.km.aliases[name]; ok {
		name = target
	}
	code, ok := p.km.keycodes[name]
	if !ok {
		return
	}
	if existing := p.km.keysByCode[code]; existing != nil {
		// Later definitions override the groups they specify.
		for g, syms := range def.groups {
			for len(existing.groups) <= g {
				existing.groups = append(existing.groups, nil)
				existing.types = append(existing.types, "")
			}
			if len(syms) > 0 {
				existing.groups[g] = syms
			}
			if g < len(def.types) && def.types[g] != "" {
				existing.types[g] = def.types[g]
			}
		}
		return
	}
	p.km.keysByCode[code] = def
}

// parseKeyBody parses the inside of key <NAME> { ... }; the opening brace
// is already consumed.
func (p *parser) parseKeyBody(name string) *keyDef {
	def := &keyDef{name: name}
	bareGroup := 0 // successive bare [...] lists are group 1, 2, ...
	ensureGroup := func(g int) {
		for len(def.groups) <= g {
			def.groups = append(def.groups, nil)
			def.types = append(def.types, "")
		}
	}
	for {
		t := p.peek()
		if t.kind == tokEOF || (t.kind == tokPunct && t.text == "}") {
			p.next()
			return def
		}
		switch {
		case t.kind == tokPunct && t.text == "[":
			// Bare symbol list: first is group 1, next group 2, ...
			syms := p.parseSymbolList()
			ensureGroup(bareGroup)
			def.groups[bareGroup] = syms
			bareGroup++
		case t.kind == tokIdent && t.text == "symbols":
			p.next()
			group := p.parseBracketGroup()
			if group < 0 {
				group = 0
			}
			if p.acceptPunct("=") {
				syms := p.parseSymbolList()
				ensureGroup(group)
				def.groups[group] = syms
			}
		case t.kind == tokIdent && t.text == "type":
			p.next()
			group := p.parseBracketGroup() // -1: applies to all groups
			if p.acceptPunct("=") {
				if s := p.next(); s.kind == tokString {
					if group < 0 {
						ensureGroup(0)
						p.applyTypeToAll(def, s.text)
					} else {
						ensureGroup(group)
						def.types[group] = s.text
					}
				}
			}
		default:
			// actions[...], virtualMods, etc.: skip one statement,
			// stopping at ',' or '}'.
			p.skipKeyStatement()
		}
		p.acceptPunct(",")
		p.acceptPunct(";")
	}
}

// applyTypeToAll records a type given without a group qualifier on every
// group parsed so far; groups parsed later inherit it through the
// def.types[0] fallback in typeFor.
func (p *parser) applyTypeToAll(def *keyDef, typeName string) {
	for g := range def.types {
		if def.types[g] == "" {
			def.types[g] = typeName
		}
	}
}

// skipKeyStatement skips tokens until ',' or '}' at bracket depth zero.
func (p *parser) skipKeyStatement() {
	depth := 0
	for {
		t := p.peek()
		if t.kind == tokEOF {
			return
		}
		if t.kind == tokPunct {
			switch t.text {
			case "[", "(", "{":
				depth++
			case "]", ")":
				depth--
			case "}":
				if depth == 0 {
					return
				}
				depth--
			case ",":
				if depth == 0 {
					return
				}
			}
		}
		p.next()
	}
}

// parseBracketGroup parses "[Group2]" and returns the 0-based index, or
// -1 when there is no bracket.
func (p *parser) parseBracketGroup() int {
	if !p.acceptPunct("[") {
		return -1
	}
	group := -1
	for {
		t := p.next()
		if t.kind == tokEOF || (t.kind == tokPunct && t.text == "]") {
			return group
		}
		if strings.HasPrefix(t.text, "Group") {
			if n, err := strconv.Atoi(t.text[len("Group"):]); err == nil && n >= 1 {
				group = n - 1
			}
		}
	}
}

// parseSymbolList parses "[ a, A, NoSymbol, U0636 ]".
func (p *parser) parseSymbolList() []string {
	if !p.acceptPunct("[") {
		return nil
	}
	var syms []string
	for {
		t := p.next()
		if t.kind == tokEOF || (t.kind == tokPunct && t.text == "]") {
			return syms
		}
		if t.kind == tokIdent || t.kind == tokNumber {
			syms = append(syms, t.text)
		}
	}
}

// resolveVirtualMods pins virtual modifiers (LevelThree, Super, NumLock,
// ...) to real modifier bits using modifier_map plus interpret rules:
// if modifier_map Mod5 contains a key whose keysym has an interpret rule
// naming LevelThree, then LevelThree == Mod5.
func (p *parser) resolveVirtualMods() {
	for realName, members := range p.modifierMap {
		bit, ok := p.km.modifierBit(realName)
		if !ok {
			continue
		}
		for _, member := range members {
			// Member may be a key name or a keysym name.
			keysyms := []string{member}
			name := member
			if target, ok := p.km.aliases[name]; ok {
				name = target
			}
			if code, ok := p.km.keycodes[name]; ok {
				if def := p.km.keysByCode[code]; def != nil &&
					len(def.groups) > 0 && len(def.groups[0]) > 0 {
					keysyms = append(keysyms, def.groups[0][0])
				}
			}
			for _, ks := range keysyms {
				for _, virt := range p.interpret[ks] {
					p.km.virtualMods[virt] = bit
					p.km.resolvedVirtual[virt] = true
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Keysym names and rune decoding
// ---------------------------------------------------------------------------

// KeysymNameToCode converts an xkb keysym name to its numeric value.
// Single printable characters and Uxxxx Unicode keysyms are handled
// directly; named keysyms use the table below. Unknown names yield 0.
func KeysymNameToCode(name string) uint32 {
	if len(name) == 1 {
		return uint32(name[0])
	}
	if len(name) >= 5 && name[0] == 'U' {
		if v, err := strconv.ParseUint(name[1:], 16, 32); err == nil {
			if v < 0x100 {
				return uint32(v)
			}
			return 0x01000000 | uint32(v)
		}
	}
	if strings.HasPrefix(name, "0x") {
		if v, err := strconv.ParseUint(name[2:], 16, 32); err == nil {
			return uint32(v)
		}
	}
	if code, ok := keysymNames[name]; ok {
		return code
	}
	return 0
}

// KeysymCodeToRune decodes a keysym to the character it produces, if any.
// The name is used as a fallback for Uxxxx keysyms whose code was not
// resolved. Function, modifier and navigation keys return ok=false.
func KeysymCodeToRune(code uint32, name string) (rune, bool) {
	if code == 0 && name != "" {
		code = KeysymNameToCode(name)
	}
	switch {
	case code >= 0x20 && code <= 0x7e:
		return rune(code), true
	case code >= 0xa0 && code <= 0xff:
		return rune(code), true
	case code&0xff000000 == 0x01000000:
		cp := rune(code & 0x00ffffff)
		if cp >= 0x20 && cp <= 0x10ffff {
			return cp, true
		}
	case code >= 0xffb0 && code <= 0xffb9: // KP_0..KP_9
		return rune('0' + code - 0xffb0), true
	}
	switch code {
	case 0xffaa:
		return '*', true
	case 0xffab:
		return '+', true
	case 0xffac:
		return ',', true
	case 0xffad:
		return '-', true
	case 0xffae:
		return '.', true
	case 0xffaf:
		return '/', true
	case 0xffbd:
		return '=', true
	case 0xff80: // KP_Space
		return ' ', true
	case 0xff89: // KP_Tab
		return '\t', true
	case 0xff8d: // KP_Enter
		return '\r', true
	case 0x05ac: // Arabic_comma
		return '\u060c', true
	case 0x05bb: // Arabic_semicolon
		return '\u061b', true
	case 0x05bf: // Arabic_question_mark
		return '\u061f', true
	}
	// Legacy X11 Arabic keysyms (0x05xx) sit at a fixed offset from the
	// corresponding U+06xx code points for letters and marks.
	if (code >= 0x05c1 && code <= 0x05da) || (code >= 0x05e0 && code <= 0x05f2) {
		return rune(code + 0x60), true
	}
	if r, ok := legacyKeysymRunes[code]; ok {
		return r, true
	}
	return 0, false
}

// legacyKeysymRunes maps legacy keysym values to Unicode code points,
// for keysyms whose value is not itself the code point.
var legacyKeysymRunes = map[uint32]rune{
	0x01a1: '\u0104', 0x01a2: '\u02d8', 0x01a3: '\u0141', 0x01a5: '\u013d', 0x01a6: '\u015a', 0x01a9: '\u0160',
	0x01aa: '\u015e', 0x01ab: '\u0164', 0x01ac: '\u0179', 0x01ae: '\u017d', 0x01af: '\u017b', 0x01b1: '\u0105',
	0x01b2: '\u02db', 0x01b3: '\u0142', 0x01b5: '\u013e', 0x01b6: '\u015b', 0x01b7: '\u02c7', 0x01b9: '\u0161',
	0x01ba: '\u015f', 0x01bb: '\u0165', 0x01bc: '\u017a', 0x01bd: '\u02dd', 0x01be: '\u017e', 0x01bf: '\u017c',
	0x01c0: '\u0154', 0x01c3: '\u0102', 0x01c5: '\u0139', 0x01c6: '\u0106', 0x01c8: '\u010c', 0x01ca: '\u0118',
	0x01cc: '\u011a', 0x01cf: '\u010e', 0x01d0: '\u0110', 0x01d1: '\u0143', 0x01d2: '\u0147', 0x01d5: '\u0150',
	0x01d8: '\u0158', 0x01d9: '\u016e', 0x01db: '\u0170', 0x01de: '\u0162', 0x01e0: '\u0155', 0x01e3: '\u0103',
	0x01e5: '\u013a', 0x01e6: '\u0107', 0x01e8: '\u010d', 0x01ea: '\u0119', 0x01ec: '\u011b', 0x01ef: '\u010f',
	0x01f0: '\u0111', 0x01f1: '\u0144', 0x01f2: '\u0148', 0x01f5: '\u0151', 0x01f8: '\u0159', 0x01f9: '\u016f',
	0x01fb: '\u0171', 0x01fe: '\u0163', 0x01ff: '\u02d9', 0x02a1: '\u0126', 0x02a6: '\u0124', 0x02a9: '\u0130',
	0x02ab: '\u011e', 0x02ac: '\u0134', 0x02b1: '\u0127', 0x02b6: '\u0125', 0x02b9: '\u0131', 0x02bb: '\u011f',
	0x02bc: '\u0135', 0x02c5: '\u010a', 0x02c6: '\u0108', 0x02d5: '\u0120', 0x02d8: '\u011c', 0x02dd: '\u016c',
	0x02de: '\u015c', 0x02e5: '\u010b', 0x02e6: '\u0109', 0x02f5: '\u0121', 0x02f8: '\u011d', 0x02fd: '\u016d',
	0x02fe: '\u015d', 0x03a2: '\u0138', 0x03a3: '\u0156', 0x03a5: '\u0128', 0x03a6: '\u013b', 0x03aa: '\u0112',
	0x03ab: '\u0122', 0x03ac: '\u0166', 0x03b3: '\u0157', 0x03b5: '\u0129', 0x03b6: '\u013c', 0x03ba: '\u0113',
	0x03bb: '\u0123', 0x03bc: '\u0167', 0x03bd: '\u014a', 0x03bf: '\u014b', 0x03c0: '\u0100', 0x03c7: '\u012e',
	0x03cc: '\u0116', 0x03cf: '\u012a', 0x03d1: '\u0145', 0x03d2: '\u014c', 0x03d3: '\u0136', 0x03d9: '\u0172',
	0x03dd: '\u0168', 0x03de: '\u016a', 0x03e0: '\u0101', 0x03e7: '\u012f', 0x03ec: '\u0117', 0x03ef: '\u012b',
	0x03f1: '\u0146', 0x03f2: '\u014d', 0x03f3: '\u0137', 0x03f9: '\u0173', 0x03fd: '\u0169', 0x03fe: '\u016b',
	0x047e: '\u203e', 0x04a1: '\u3002', 0x04a2: '\u300c', 0x04a3: '\u300d', 0x04a4: '\u3001', 0x04a5: '\u30fb',
	0x04a6: '\u30f2', 0x04a7: '\u30a1', 0x04a8: '\u30a3', 0x04a9: '\u30a5', 0x04aa: '\u30a7', 0x04ab: '\u30a9',
	0x04ac: '\u30e3', 0x04ad: '\u30e5', 0x04ae: '\u30e7', 0x04af: '\u30c3', 0x04b0: '\u30fc', 0x04b1: '\u30a2',
	0x04b2: '\u30a4', 0x04b3: '\u30a6', 0x04b4: '\u30a8', 0x04b5: '\u30aa', 0x04b6: '\u30ab', 0x04b7: '\u30ad',
	0x04b8: '\u30af', 0x04b9: '\u30b1', 0x04ba: '\u30b3', 0x04bb: '\u30b5', 0x04bc: '\u30b7', 0x04bd: '\u30b9',
	0x04be: '\u30bb', 0x04bf: '\u30bd', 0x04c0: '\u30bf', 0x04c1: '\u30c1', 0x04c2: '\u30c4', 0x04c3: '\u30c6',
	0x04c4: '\u30c8', 0x04c5: '\u30ca', 0x04c6: '\u30cb', 0x04c7: '\u30cc', 0x04c8: '\u30cd', 0x04c9: '\u30ce',
	0x04ca: '\u30cf', 0x04cb: '\u30d2', 0x04cc: '\u30d5', 0x04cd: '\u30d8', 0x04ce: '\u30db', 0x04cf: '\u30de',
	0x04d0: '\u30df', 0x04d1: '\u30e0', 0x04d2: '\u30e1', 0x04d3: '\u30e2', 0x04d4: '\u30e4', 0x04d5: '\u30e6',
	0x04d6: '\u30e8', 0x04d7: '\u30e9', 0x04d8: '\u30ea', 0x04d9: '\u30eb', 0x04da: '\u30ec', 0x04db: '\u30ed',
	0x04dc: '\u30ef', 0x04dd: '\u30f3', 0x04de: '\u309b', 0x04df: '\u309c', 0x05ac: '\u060c', 0x05bb: '\u061b',
	0x05bf: '\u061f', 0x05c1: '\u0621', 0x05c2: '\u0622', 0x05c3: '\u0623', 0x05c4: '\u0624', 0x05c5: '\u0625',
	0x05c6: '\u0626', 0x05c7: '\u0627', 0x05c8: '\u0628', 0x05c9: '\u0629', 0x05ca: '\u062a', 0x05cb: '\u062b',
	0x05cc: '\u062c', 0x05cd: '\u062d', 0x05ce: '\u062e', 0x05cf: '\u062f', 0x05d0: '\u0630', 0x05d1: '\u0631',
	0x05d2: '\u0632', 0x05d3: '\u0633', 0x05d4: '\u0634', 0x05d5: '\u0635', 0x05d6: '\u0636', 0x05d7: '\u0637',
	0x05d8: '\u0638', 0x05d9: '\u0639', 0x05da: '\u063a', 0x05e0: '\u0640', 0x05e1: '\u0641', 0x05e2: '\u0642',
	0x05e3: '\u0643', 0x05e4: '\u0644', 0x05e5: '\u0645', 0x05e6: '\u0646', 0x05e7: '\u0647', 0x05e8: '\u0648',
	0x05e9: '\u0649', 0x05ea: '\u064a', 0x05eb: '\u064b', 0x05ec: '\u064c', 0x05ed: '\u064d', 0x05ee: '\u064e',
	0x05ef: '\u064f', 0x05f0: '\u0650', 0x05f1: '\u0651', 0x05f2: '\u0652', 0x06a1: '\u0452', 0x06a2: '\u0453',
	0x06a3: '\u0451', 0x06a4: '\u0454', 0x06a5: '\u0455', 0x06a6: '\u0456', 0x06a7: '\u0457', 0x06a8: '\u0458',
	0x06a9: '\u0459', 0x06aa: '\u045a', 0x06ab: '\u045b', 0x06ac: '\u045c', 0x06ad: '\u0491', 0x06ae: '\u045e',
	0x06af: '\u045f', 0x06b0: '\u2116', 0x06b1: '\u0402', 0x06b2: '\u0403', 0x06b3: '\u0401', 0x06b4: '\u0404',
	0x06b5: '\u0405', 0x06b6: '\u0406', 0x06b7: '\u0407', 0x06b8: '\u0408', 0x06b9: '\u0409', 0x06ba: '\u040a',
	0x06bb: '\u040b', 0x06bc: '\u040c', 0x06bd: '\u0490', 0x06be: '\u040e', 0x06bf: '\u040f', 0x06c0: '\u044e',
	0x06c1: '\u0430', 0x06c2: '\u0431', 0x06c3: '\u0446', 0x06c4: '\u0434', 0x06c5: '\u0435', 0x06c6: '\u0444',
	0x06c7: '\u0433', 0x06c8: '\u0445', 0x06c9: '\u0438', 0x06ca: '\u0439', 0x06cb: '\u043a', 0x06cc: '\u043b',
	0x06cd: '\u043c', 0x06ce: '\u043d', 0x06cf: '\u043e', 0x06d0: '\u043f', 0x06d1: '\u044f', 0x06d2: '\u0440',
	0x06d3: '\u0441', 0x06d4: '\u0442', 0x06d5: '\u0443', 0x06d6: '\u0436', 0x06d7: '\u0432', 0x06d8: '\u044c',
	0x06d9: '\u044b', 0x06da: '\u0437', 0x06db: '\u0448', 0x06dc: '\u044d', 0x06dd: '\u0449', 0x06de: '\u0447',
	0x06df: '\u044a', 0x06e0: '\u042e', 0x06e1: '\u0410', 0x06e2: '\u0411', 0x06e3: '\u0426', 0x06e4: '\u0414',
	0x06e5: '\u0415', 0x06e6: '\u0424', 0x06e7: '\u0413', 0x06e8: '\u0425', 0x06e9: '\u0418', 0x06ea: '\u0419',
	0x06eb: '\u041a', 0x06ec: '\u041b', 0x06ed: '\u041c', 0x06ee: '\u041d', 0x06ef: '\u041e', 0x06f0: '\u041f',
	0x06f1: '\u042f', 0x06f2: '\u0420', 0x06f3: '\u0421', 0x06f4: '\u0422', 0x06f5: '\u0423', 0x06f6: '\u0416',
	0x06f7: '\u0412', 0x06f8: '\u042c', 0x06f9: '\u042b', 0x06fa: '\u0417', 0x06fb: '\u0428', 0x06fc: '\u042d',
	0x06fd: '\u0429', 0x06fe: '\u0427', 0x06ff: '\u042a', 0x07a1: '\u0386', 0x07a2: '\u0388', 0x07a3: '\u0389',
	0x07a4: '\u038a', 0x07a5: '\u03aa', 0x07a7: '\u038c', 0x07a8: '\u038e', 0x07a9: '\u03ab', 0x07ab: '\u038f',
	0x07ae: '\u0385', 0x07af: '\u2015', 0x07b1: '\u03ac', 0x07b2: '\u03ad', 0x07b3: '\u03ae', 0x07b4: '\u03af',
	0x07b5: '\u03ca', 0x07b6: '\u0390', 0x07b7: '\u03cc', 0x07b8: '\u03cd', 0x07b9: '\u03cb', 0x07ba: '\u03b0',
	0x07bb: '\u03ce', 0x07c1: '\u0391', 0x07c2: '\u0392', 0x07c3: '\u0393', 0x07c4: '\u0394', 0x07c5: '\u0395',
	0x07c6: '\u0396', 0x07c7: '\u0397', 0x07c8: '\u0398', 0x07c9: '\u0399', 0x07ca: '\u039a', 0x07cb: '\u039b',
	0x07cc: '\u039c', 0x07cd: '\u039d', 0x07ce: '\u039e', 0x07cf: '\u039f', 0x07d0: '\u03a0', 0x07d1: '\u03a1',
	0x07d2: '\u03a3', 0x07d4: '\u03a4', 0x07d5: '\u03a5', 0x07d6: '\u03a6', 0x07d7: '\u03a7', 0x07d8: '\u03a8',
	0x07d9: '\u03a9', 0x07e1: '\u03b1', 0x07e2: '\u03b2', 0x07e3: '\u03b3', 0x07e4: '\u03b4', 0x07e5: '\u03b5',
	0x07e6: '\u03b6', 0x07e7: '\u03b7', 0x07e8: '\u03b8', 0x07e9: '\u03b9', 0x07ea: '\u03ba', 0x07eb: '\u03bb',
	0x07ec: '\u03bc', 0x07ed: '\u03bd', 0x07ee: '\u03be', 0x07ef: '\u03bf', 0x07f0: '\u03c0', 0x07f1: '\u03c1',
	0x07f2: '\u03c3', 0x07f3: '\u03c2', 0x07f4: '\u03c4', 0x07f5: '\u03c5', 0x07f6: '\u03c6', 0x07f7: '\u03c7',
	0x07f8: '\u03c8', 0x07f9: '\u03c9', 0x08a1: '\u23b7', 0x08a4: '\u2320', 0x08a5: '\u2321', 0x08a7: '\u23a1',
	0x08a8: '\u23a3', 0x08a9: '\u23a4', 0x08aa: '\u23a6', 0x08ab: '\u239b', 0x08ac: '\u239d', 0x08ad: '\u239e',
	0x08ae: '\u23a0', 0x08af: '\u23a8', 0x08b0: '\u23ac', 0x08bc: '\u2264', 0x08bd: '\u2260', 0x08be: '\u2265',
	0x08bf: '\u222b', 0x08c0: '\u2234', 0x08c1: '\u221d', 0x08c2: '\u221e', 0x08c5: '\u2207', 0x08c8: '\u223c',
	0x08c9: '\u2243', 0x08cd: '\u21d4', 0x08ce: '\u21d2', 0x08cf: '\u2261', 0x08d6: '\u221a', 0x08da: '\u2282',
	0x08db: '\u2283', 0x08dc: '\u2229', 0x08dd: '\u222a', 0x08de: '\u2227', 0x08df: '\u2228', 0x08ef: '\u2202',
	0x08f6: '\u0192', 0x08fb: '\u2190', 0x08fc: '\u2191', 0x08fd: '\u2192', 0x08fe: '\u2193', 0x09e0: '\u25c6',
	0x09e1: '\u2592', 0x09e2: '\u2409', 0x09e3: '\u240c', 0x09e4: '\u240d', 0x09e5: '\u240a', 0x09e8: '\u2424',
	0x09e9: '\u240b', 0x09ea: '\u2518', 0x09eb: '\u2510', 0x09ec: '\u250c', 0x09ed: '\u2514', 0x09ee: '\u253c',
	0x09ef: '\u23ba', 0x09f0: '\u23bb', 0x09f1: '\u2500', 0x09f2: '\u23bc', 0x09f3: '\u23bd', 0x09f4: '\u251c',
	0x09f5: '\u2524', 0x09f6: '\u2534', 0x09f7: '\u252c', 0x09f8: '\u2502', 0x0aa1: '\u2003', 0x0aa2: '\u2002',
	0x0aa3: '\u2004', 0x0aa4: '\u2005', 0x0aa5: '\u2007', 0x0aa6: '\u2008', 0x0aa7: '\u2009', 0x0aa8: '\u200a',
	0x0aa9: '\u2014', 0x0aaa: '\u2013', 0x0aae: '\u2026', 0x0aaf: '\u2025', 0x0ab0: '\u2153', 0x0ab1: '\u2154',
	0x0ab2: '\u2155', 0x0ab3: '\u2156', 0x0ab4: '\u2157', 0x0ab5: '\u2158', 0x0ab6: '\u2159', 0x0ab7: '\u215a',
	0x0ab8: '\u2105', 0x0abb: '\u2012', 0x0ac3: '\u215b', 0x0ac4: '\u215c', 0x0ac5: '\u215d', 0x0ac6: '\u215e',
	0x0ac9: '\u2122', 0x0ad0: '\u2018', 0x0ad1: '\u2019', 0x0ad2: '\u201c', 0x0ad3: '\u201d', 0x0ad4: '\u211e',
	0x0ad5: '\u2030', 0x0ad6: '\u2032', 0x0ad7: '\u2033', 0x0ad9: '\u271d', 0x0aec: '\u2663', 0x0aed: '\u2666',
	0x0aee: '\u2665', 0x0af0: '\u2720', 0x0af1: '\u2020', 0x0af2: '\u2021', 0x0af3: '\u2713', 0x0af4: '\u2717',
	0x0af5: '\u266f', 0x0af6: '\u266d', 0x0af7: '\u2642', 0x0af8: '\u2640', 0x0af9: '\u260e', 0x0afa: '\u2315',
	0x0afb: '\u2117', 0x0afc: '\u2038', 0x0afd: '\u201a', 0x0afe: '\u201e', 0x0bc2: '\u22a4', 0x0bc4: '\u230a',
	0x0bca: '\u2218', 0x0bcc: '\u2395', 0x0bce: '\u22a5', 0x0bcf: '\u25cb', 0x0bd3: '\u2308', 0x0bdc: '\u22a3',
	0x0bfc: '\u22a2', 0x0cdf: '\u2017', 0x0ce0: '\u05d0', 0x0ce1: '\u05d1', 0x0ce2: '\u05d2', 0x0ce3: '\u05d3',
	0x0ce4: '\u05d4', 0x0ce5: '\u05d5', 0x0ce6: '\u05d6', 0x0ce7: '\u05d7', 0x0ce8: '\u05d8', 0x0ce9: '\u05d9',
	0x0cea: '\u05da', 0x0ceb: '\u05db', 0x0cec: '\u05dc', 0x0ced: '\u05dd', 0x0cee: '\u05de', 0x0cef: '\u05df',
	0x0cf0: '\u05e0', 0x0cf1: '\u05e1', 0x0cf2: '\u05e2', 0x0cf3: '\u05e3', 0x0cf4: '\u05e4', 0x0cf5: '\u05e5',
	0x0cf6: '\u05e6', 0x0cf7: '\u05e7', 0x0cf8: '\u05e8', 0x0cf9: '\u05e9', 0x0cfa: '\u05ea', 0x0da1: '\u0e01',
	0x0da2: '\u0e02', 0x0da3: '\u0e03', 0x0da4: '\u0e04', 0x0da5: '\u0e05', 0x0da6: '\u0e06', 0x0da7: '\u0e07',
	0x0da8: '\u0e08', 0x0da9: '\u0e09', 0x0daa: '\u0e0a', 0x0dab: '\u0e0b', 0x0dac: '\u0e0c', 0x0dad: '\u0e0d',
	0x0dae: '\u0e0e', 0x0daf: '\u0e0f', 0x0db0: '\u0e10', 0x0db1: '\u0e11', 0x0db2: '\u0e12', 0x0db3: '\u0e13',
	0x0db4: '\u0e14', 0x0db5: '\u0e15', 0x0db6: '\u0e16', 0x0db7: '\u0e17', 0x0db8: '\u0e18', 0x0db9: '\u0e19',
	0x0dba: '\u0e1a', 0x0dbb: '\u0e1b', 0x0dbc: '\u0e1c', 0x0dbd: '\u0e1d', 0x0dbe: '\u0e1e', 0x0dbf: '\u0e1f',
	0x0dc0: '\u0e20', 0x0dc1: '\u0e21', 0x0dc2: '\u0e22', 0x0dc3: '\u0e23', 0x0dc4: '\u0e24', 0x0dc5: '\u0e25',
	0x0dc6: '\u0e26', 0x0dc7: '\u0e27', 0x0dc8: '\u0e28', 0x0dc9: '\u0e29', 0x0dca: '\u0e2a', 0x0dcb: '\u0e2b',
	0x0dcc: '\u0e2c', 0x0dcd: '\u0e2d', 0x0dce: '\u0e2e', 0x0dcf: '\u0e2f', 0x0dd0: '\u0e30', 0x0dd1: '\u0e31',
	0x0dd2: '\u0e32', 0x0dd3: '\u0e33', 0x0dd4: '\u0e34', 0x0dd5: '\u0e35', 0x0dd6: '\u0e36', 0x0dd7: '\u0e37',
	0x0dd8: '\u0e38', 0x0dd9: '\u0e39', 0x0dda: '\u0e3a', 0x0ddf: '\u0e3f', 0x0de0: '\u0e40', 0x0de1: '\u0e41',
	0x0de2: '\u0e42', 0x0de3: '\u0e43', 0x0de4: '\u0e44', 0x0de5: '\u0e45', 0x0de6: '\u0e46', 0x0de7: '\u0e47',
	0x0de8: '\u0e48', 0x0de9: '\u0e49', 0x0dea: '\u0e4a', 0x0deb: '\u0e4b', 0x0dec: '\u0e4c', 0x0ded: '\u0e4d',
	0x0df0: '\u0e50', 0x0df1: '\u0e51', 0x0df2: '\u0e52', 0x0df3: '\u0e53', 0x0df4: '\u0e54', 0x0df5: '\u0e55',
	0x0df6: '\u0e56', 0x0df7: '\u0e57', 0x0df8: '\u0e58', 0x0df9: '\u0e59', 0x0ea1: '\u3131', 0x0ea2: '\u3132',
	0x0ea3: '\u3133', 0x0ea4: '\u3134', 0x0ea5: '\u3135', 0x0ea6: '\u3136', 0x0ea7: '\u3137', 0x0ea8: '\u3138',
	0x0ea9: '\u3139', 0x0eaa: '\u313a', 0x0eab: '\u313b', 0x0eac: '\u313c', 0x0ead: '\u313d', 0x0eae: '\u313e',
	0x0eaf: '\u313f', 0x0eb0: '\u3140', 0x0eb1: '\u3141', 0x0eb2: '\u3142', 0x0eb3: '\u3143', 0x0eb4: '\u3144',
	0x0eb5: '\u3145', 0x0eb6: '\u3146', 0x0eb7: '\u3147', 0x0eb8: '\u3148', 0x0eb9: '\u3149', 0x0eba: '\u314a',
	0x0ebb: '\u314b', 0x0ebc: '\u314c', 0x0ebd: '\u314d', 0x0ebe: '\u314e', 0x0ebf: '\u314f', 0x0ec0: '\u3150',
	0x0ec1: '\u3151', 0x0ec2: '\u3152', 0x0ec3: '\u3153', 0x0ec4: '\u3154', 0x0ec5: '\u3155', 0x0ec6: '\u3156',
	0x0ec7: '\u3157', 0x0ec8: '\u3158', 0x0ec9: '\u3159', 0x0eca: '\u315a', 0x0ecb: '\u315b', 0x0ecc: '\u315c',
	0x0ecd: '\u315d', 0x0ece: '\u315e', 0x0ecf: '\u315f', 0x0ed0: '\u3160', 0x0ed1: '\u3161', 0x0ed2: '\u3162',
	0x0ed3: '\u3163', 0x0ed4: '\u11a8', 0x0ed5: '\u11a9', 0x0ed6: '\u11aa', 0x0ed7: '\u11ab', 0x0ed8: '\u11ac',
	0x0ed9: '\u11ad', 0x0eda: '\u11ae', 0x0edb: '\u11af', 0x0edc: '\u11b0', 0x0edd: '\u11b1', 0x0ede: '\u11b2',
	0x0edf: '\u11b3', 0x0ee0: '\u11b4', 0x0ee1: '\u11b5', 0x0ee2: '\u11b6', 0x0ee3: '\u11b7', 0x0ee4: '\u11b8',
	0x0ee5: '\u11b9', 0x0ee6: '\u11ba', 0x0ee7: '\u11bb', 0x0ee8: '\u11bc', 0x0ee9: '\u11bd', 0x0eea: '\u11be',
	0x0eeb: '\u11bf', 0x0eec: '\u11c0', 0x0eed: '\u11c1', 0x0eee: '\u11c2', 0x0eef: '\u316d', 0x0ef0: '\u3171',
	0x0ef1: '\u3178', 0x0ef2: '\u317f', 0x0ef3: '\u3181', 0x0ef4: '\u3184', 0x0ef5: '\u3186', 0x0ef6: '\u318d',
	0x0ef7: '\u318e', 0x0ef8: '\u11eb', 0x0ef9: '\u11f0', 0x0efa: '\u11f9', 0x13bc: '\u0152', 0x13bd: '\u0153',
	0x13be: '\u0178',
}

// keysymNames maps xkb keysym names to numeric values for the keys a
// terminal can encounter: Latin-1, function/navigation/modifier keys,
// keypad, dead keys and Arabic-script keysyms.
var keysymNames = map[string]uint32{
	"0": 0x0030, "1": 0x0031, "2": 0x0032, "3": 0x0033,
	"3270_AltCursor": 0xfd10, "3270_Attn": 0xfd0e, "3270_BackTab": 0xfd05, "3270_ChangeScreen": 0xfd19,
	"3270_Copy": 0xfd15, "3270_CursorBlink": 0xfd0f, "3270_CursorSelect": 0xfd1c, "3270_DeleteWord": 0xfd1a,
	"3270_Duplicate": 0xfd01, "3270_Enter": 0xfd1e, "3270_EraseEOF": 0xfd06, "3270_EraseInput": 0xfd07,
	"3270_ExSelect": 0xfd1b, "3270_FieldMark": 0xfd02, "3270_Ident": 0xfd13, "3270_Jump": 0xfd12,
	"3270_KeyClick": 0xfd11, "3270_Left2": 0xfd04, "3270_PA1": 0xfd0a, "3270_PA2": 0xfd0b,
	"3270_PA3": 0xfd0c, "3270_Play": 0xfd16, "3270_PrintScreen": 0xfd1d, "3270_Quit": 0xfd09,
	"3270_Record": 0xfd18, "3270_Reset": 0xfd08, "3270_Right2": 0xfd03, "3270_Rule": 0xfd14,
	"3270_Setup": 0xfd17, "3270_Test": 0xfd0d, "4": 0x0034, "5": 0x0035,
	"6": 0x0036, "7": 0x0037, "8": 0x0038, "9": 0x0039,
	"A": 0x0041, "AE": 0x00c6, "Aacute": 0x00c1, "AccessX_Enable": 0xfe70,
	"AccessX_Feedback_Enable": 0xfe71, "Acircumflex": 0x00c2, "Adiaeresis": 0x00c4, "Agrave": 0x00c0,
	"Alt_L": 0xffe9, "Alt_R": 0xffea, "Arabic_0": 0x1000660, "Arabic_1": 0x1000661,
	"Arabic_2": 0x1000662, "Arabic_3": 0x1000663, "Arabic_4": 0x1000664, "Arabic_5": 0x1000665,
	"Arabic_6": 0x1000666, "Arabic_7": 0x1000667, "Arabic_8": 0x1000668, "Arabic_9": 0x1000669,
	"Arabic_ain": 0x05d9, "Arabic_alef": 0x05c7, "Arabic_alefmaksura": 0x05e9, "Arabic_beh": 0x05c8,
	"Arabic_comma": 0x05ac, "Arabic_dad": 0x05d6, "Arabic_dal": 0x05cf, "Arabic_damma": 0x05ef,
	"Arabic_dammatan": 0x05ec, "Arabic_ddal": 0x1000688, "Arabic_farsi_yeh": 0x10006cc, "Arabic_fatha": 0x05ee,
	"Arabic_fathatan": 0x05eb, "Arabic_feh": 0x05e1, "Arabic_fullstop": 0x10006d4, "Arabic_gaf": 0x10006af,
	"Arabic_ghain": 0x05da, "Arabic_ha": 0x05e7, "Arabic_hah": 0x05cd, "Arabic_hamza": 0x05c1,
	"Arabic_hamza_above": 0x1000654, "Arabic_hamza_below": 0x1000655, "Arabic_hamzaonalef": 0x05c3, "Arabic_hamzaonwaw": 0x05c4,
	"Arabic_hamzaonyeh": 0x05c6, "Arabic_hamzaunderalef": 0x05c5, "Arabic_heh": 0x05e7, "Arabic_heh_doachashmee": 0x10006be,
	"Arabic_heh_goal": 0x10006c1, "Arabic_jeem": 0x05cc, "Arabic_jeh": 0x1000698, "Arabic_kaf": 0x05e3,
	"Arabic_kasra": 0x05f0, "Arabic_kasratan": 0x05ed, "Arabic_keheh": 0x10006a9, "Arabic_khah": 0x05ce,
	"Arabic_lam": 0x05e4, "Arabic_madda_above": 0x1000653, "Arabic_maddaonalef": 0x05c2, "Arabic_meem": 0x05e5,
	"Arabic_noon": 0x05e6, "Arabic_noon_ghunna": 0x10006ba, "Arabic_peh": 0x100067e, "Arabic_percent": 0x100066a,
	"Arabic_qaf": 0x05e2, "Arabic_question_mark": 0x05bf, "Arabic_ra": 0x05d1, "Arabic_rreh": 0x1000691,
	"Arabic_sad": 0x05d5, "Arabic_seen": 0x05d3, "Arabic_semicolon": 0x05bb, "Arabic_shadda": 0x05f1,
	"Arabic_sheen": 0x05d4, "Arabic_sukun": 0x05f2, "Arabic_superscript_alef": 0x1000670, "Arabic_switch": 0xff7e,
	"Arabic_tah": 0x05d7, "Arabic_tatweel": 0x05e0, "Arabic_tcheh": 0x1000686, "Arabic_teh": 0x05ca,
	"Arabic_tehmarbuta": 0x05c9, "Arabic_thal": 0x05d0, "Arabic_theh": 0x05cb, "Arabic_tteh": 0x1000679,
	"Arabic_veh": 0x10006a4, "Arabic_waw": 0x05e8, "Arabic_yeh": 0x05ea, "Arabic_yeh_baree": 0x10006d2,
	"Arabic_zah": 0x05d8, "Arabic_zain": 0x05d2, "Aring": 0x00c5, "Atilde": 0x00c3,
	"AudibleBell_Enable": 0xfe7a, "B": 0x0042, "BackSpace": 0xff08, "Begin": 0xff58,
	"BounceKeys_Enable": 0xfe74, "Break": 0xff6b, "C": 0x0043, "CH": 0xfea2,
	"C_H": 0xfea5, "C_h": 0xfea4, "Cancel": 0xff69, "Caps_Lock": 0xffe5,
	"Ccedilla": 0x00c7, "Ch": 0xfea1, "Clear": 0xff0b, "Codeinput": 0xff37,
	"Control_L": 0xffe3, "Control_R": 0xffe4, "D": 0x0044, "Delete": 0xffff,
	"Down": 0xff54, "E": 0x0045, "ETH": 0x00d0, "Eacute": 0x00c9,
	"Ecircumflex": 0x00ca, "Ediaeresis": 0x00cb, "Egrave": 0x00c8, "Eisu_Shift": 0xff2f,
	"Eisu_toggle": 0xff30, "End": 0xff57, "Escape": 0xff1b, "Eth": 0x00d0,
	"EuroSign": 0x20ac, "Execute": 0xff62, "F": 0x0046, "F1": 0xffbe,
	"F10": 0xffc7, "F11": 0xffc8, "F12": 0xffc9, "F13": 0xffca,
	"F14": 0xffcb, "F15": 0xffcc, "F16": 0xffcd, "F17": 0xffce,
	"F18": 0xffcf, "F19": 0xffd0, "F2": 0xffbf, "F20": 0xffd1,
	"F21": 0xffd2, "F22": 0xffd3, "F23": 0xffd4, "F24": 0xffd5,
	"F25": 0xffd6, "F26": 0xffd7, "F27": 0xffd8, "F28": 0xffd9,
	"F29": 0xffda, "F3": 0xffc0, "F30": 0xffdb, "F31": 0xffdc,
	"F32": 0xffdd, "F33": 0xffde, "F34": 0xffdf, "F35": 0xffe0,
	"F4": 0xffc1, "F5": 0xffc2, "F6": 0xffc3, "F7": 0xffc4,
	"F8": 0xffc5, "F9": 0xffc6, "Find": 0xff68, "First_Virtual_Screen": 0xfed0,
	"G": 0x0047, "Greek_switch": 0xff7e, "H": 0x0048, "Hangul": 0xff31,
	"Hangul_A": 0x0ebf, "Hangul_AE": 0x0ec0, "Hangul_AraeA": 0x0ef6, "Hangul_AraeAE": 0x0ef7,
	"Hangul_Banja": 0xff39, "Hangul_Cieuc": 0x0eba, "Hangul_Codeinput": 0xff37, "Hangul_Dikeud": 0x0ea7,
	"Hangul_E": 0x0ec4, "Hangul_EO": 0x0ec3, "Hangul_EU": 0x0ed1, "Hangul_End": 0xff33,
	"Hangul_Hanja": 0xff34, "Hangul_Hieuh": 0x0ebe, "Hangul_I": 0x0ed3, "Hangul_Ieung": 0x0eb7,
	"Hangul_J_Cieuc": 0x0eea, "Hangul_J_Dikeud": 0x0eda, "Hangul_J_Hieuh": 0x0eee, "Hangul_J_Ieung": 0x0ee8,
	"Hangul_J_Jieuj": 0x0ee9, "Hangul_J_Khieuq": 0x0eeb, "Hangul_J_Kiyeog": 0x0ed4, "Hangul_J_KiyeogSios": 0x0ed6,
	"Hangul_J_KkogjiDalrinIeung": 0x0ef9, "Hangul_J_Mieum": 0x0ee3, "Hangul_J_Nieun": 0x0ed7, "Hangul_J_NieunHieuh": 0x0ed9,
	"Hangul_J_NieunJieuj": 0x0ed8, "Hangul_J_PanSios": 0x0ef8, "Hangul_J_Phieuf": 0x0eed, "Hangul_J_Pieub": 0x0ee4,
	"Hangul_J_PieubSios": 0x0ee5, "Hangul_J_Rieul": 0x0edb, "Hangul_J_RieulHieuh": 0x0ee2, "Hangul_J_RieulKiyeog": 0x0edc,
	"Hangul_J_RieulMieum": 0x0edd, "Hangul_J_RieulPhieuf": 0x0ee1, "Hangul_J_RieulPieub": 0x0ede, "Hangul_J_RieulSios": 0x0edf,
	"Hangul_J_RieulTieut": 0x0ee0, "Hangul_J_Sios": 0x0ee6, "Hangul_J_SsangKiyeog": 0x0ed5, "Hangul_J_SsangSios": 0x0ee7,
	"Hangul_J_Tieut": 0x0eec, "Hangul_J_YeorinHieuh": 0x0efa, "Hangul_Jamo": 0xff35, "Hangul_Jeonja": 0xff38,
	"Hangul_Jieuj": 0x0eb8, "Hangul_Khieuq": 0x0ebb, "Hangul_Kiyeog": 0x0ea1, "Hangul_KiyeogSios": 0x0ea3,
	"Hangul_KkogjiDalrinIeung": 0x0ef3, "Hangul_Mieum": 0x0eb1, "Hangul_MultipleCandidate": 0xff3d, "Hangul_Nieun": 0x0ea4,
	"Hangul_NieunHieuh": 0x0ea6, "Hangul_NieunJieuj": 0x0ea5, "Hangul_O": 0x0ec7, "Hangul_OE": 0x0eca,
	"Hangul_PanSios": 0x0ef2, "Hangul_Phieuf": 0x0ebd, "Hangul_Pieub": 0x0eb2, "Hangul_PieubSios": 0x0eb4,
	"Hangul_PostHanja": 0xff3b, "Hangul_PreHanja": 0xff3a, "Hangul_PreviousCandidate": 0xff3e, "Hangul_Rieul": 0x0ea9,
	"Hangul_RieulHieuh": 0x0eb0, "Hangul_RieulKiyeog": 0x0eaa, "Hangul_RieulMieum": 0x0eab, "Hangul_RieulPhieuf": 0x0eaf,
	"Hangul_RieulPieub": 0x0eac, "Hangul_RieulSios": 0x0ead, "Hangul_RieulTieut": 0x0eae, "Hangul_RieulYeorinHieuh": 0x0eef,
	"Hangul_Romaja": 0xff36, "Hangul_SingleCandidate": 0xff3c, "Hangul_Sios": 0x0eb5, "Hangul_Special": 0xff3f,
	"Hangul_SsangDikeud": 0x0ea8, "Hangul_SsangJieuj": 0x0eb9, "Hangul_SsangKiyeog": 0x0ea2, "Hangul_SsangPieub": 0x0eb3,
	"Hangul_SsangSios": 0x0eb6, "Hangul_Start": 0xff32, "Hangul_SunkyeongeumMieum": 0x0ef0, "Hangul_SunkyeongeumPhieuf": 0x0ef4,
	"Hangul_SunkyeongeumPieub": 0x0ef1, "Hangul_Tieut": 0x0ebc, "Hangul_U": 0x0ecc, "Hangul_WA": 0x0ec8,
	"Hangul_WAE": 0x0ec9, "Hangul_WE": 0x0ece, "Hangul_WEO": 0x0ecd, "Hangul_WI": 0x0ecf,
	"Hangul_YA": 0x0ec1, "Hangul_YAE": 0x0ec2, "Hangul_YE": 0x0ec6, "Hangul_YEO": 0x0ec5,
	"Hangul_YI": 0x0ed2, "Hangul_YO": 0x0ecb, "Hangul_YU": 0x0ed0, "Hangul_YeorinHieuh": 0x0ef5,
	"Hangul_switch": 0xff7e, "Hankaku": 0xff29, "Hebrew_switch": 0xff7e, "Help": 0xff6a,
	"Henkan": 0xff23, "Henkan_Mode": 0xff23, "Hiragana": 0xff25, "Hiragana_Katakana": 0xff27,
	"Home": 0xff50, "Hyper_L": 0xffed, "Hyper_R": 0xffee, "I": 0x0049,
	"ISO_Center_Object": 0xfe33, "ISO_Continuous_Underline": 0xfe30, "ISO_Discontinuous_Underline": 0xfe31, "ISO_Emphasize": 0xfe32,
	"ISO_Enter": 0xfe34, "ISO_Fast_Cursor_Down": 0xfe2f, "ISO_Fast_Cursor_Left": 0xfe2c, "ISO_Fast_Cursor_Right": 0xfe2d,
	"ISO_Fast_Cursor_Up": 0xfe2e, "ISO_First_Group": 0xfe0c, "ISO_First_Group_Lock": 0xfe0d, "ISO_Group_Latch": 0xfe06,
	"ISO_Group_Lock": 0xfe07, "ISO_Group_Shift": 0xff7e, "ISO_Last_Group": 0xfe0e, "ISO_Last_Group_Lock": 0xfe0f,
	"ISO_Left_Tab": 0xfe20, "ISO_Level2_Latch": 0xfe02, "ISO_Level3_Latch": 0xfe04, "ISO_Level3_Lock": 0xfe05,
	"ISO_Level3_Shift": 0xfe03, "ISO_Level5_Latch": 0xfe12, "ISO_Level5_Lock": 0xfe13, "ISO_Level5_Shift": 0xfe11,
	"ISO_Lock": 0xfe01, "ISO_Move_Line_Down": 0xfe22, "ISO_Move_Line_Up": 0xfe21, "ISO_Next_Group": 0xfe08,
	"ISO_Next_Group_Lock": 0xfe09, "ISO_Partial_Line_Down": 0xfe24, "ISO_Partial_Line_Up": 0xfe23, "ISO_Partial_Space_Left": 0xfe25,
	"ISO_Partial_Space_Right": 0xfe26, "ISO_Prev_Group": 0xfe0a, "ISO_Prev_Group_Lock": 0xfe0b, "ISO_Release_Both_Margins": 0xfe2b,
	"ISO_Release_Margin_Left": 0xfe29, "ISO_Release_Margin_Right": 0xfe2a, "ISO_Set_Margin_Left": 0xfe27, "ISO_Set_Margin_Right": 0xfe28,
	"Iacute": 0x00cd, "Icircumflex": 0x00ce, "Idiaeresis": 0x00cf, "Igrave": 0x00cc,
	"Insert": 0xff63, "J": 0x004a, "K": 0x004b, "KP_0": 0xffb0,
	"KP_1": 0xffb1, "KP_2": 0xffb2, "KP_3": 0xffb3, "KP_4": 0xffb4,
	"KP_5": 0xffb5, "KP_6": 0xffb6, "KP_7": 0xffb7, "KP_8": 0xffb8,
	"KP_9": 0xffb9, "KP_Add": 0xffab, "KP_Begin": 0xff9d, "KP_Decimal": 0xffae,
	"KP_Delete": 0xff9f, "KP_Divide": 0xffaf, "KP_Down": 0xff99, "KP_End": 0xff9c,
	"KP_Enter": 0xff8d, "KP_Equal": 0xffbd, "KP_F1": 0xff91, "KP_F2": 0xff92,
	"KP_F3": 0xff93, "KP_F4": 0xff94, "KP_Home": 0xff95, "KP_Insert": 0xff9e,
	"KP_Left": 0xff96, "KP_Multiply": 0xffaa, "KP_Next": 0xff9b, "KP_Page_Down": 0xff9b,
	"KP_Page_Up": 0xff9a, "KP_Prior": 0xff9a, "KP_Right": 0xff98, "KP_Separator": 0xffac,
	"KP_Space": 0xff80, "KP_Subtract": 0xffad, "KP_Tab": 0xff89, "KP_Up": 0xff97,
	"Kana_Lock": 0xff2d, "Kana_Shift": 0xff2e, "Kanji": 0xff21, "Kanji_Bangou": 0xff37,
	"Katakana": 0xff26, "Korean_Won": 0x0eff, "L": 0x004c, "L1": 0xffc8,
	"L10": 0xffd1, "L2": 0xffc9, "L3": 0xffca, "L4": 0xffcb,
	"L5": 0xffcc, "L6": 0xffcd, "L7": 0xffce, "L8": 0xffcf,
	"L9": 0xffd0, "Last_Virtual_Screen": 0xfed4, "Left": 0xff51, "Linefeed": 0xff0a,
	"M": 0x004d, "Mae_Koho": 0xff3e, "Massyo": 0xff2c, "Menu": 0xff67,
	"Meta_L": 0xffe7, "Meta_R": 0xffe8, "Mode_switch": 0xff7e, "MouseKeys_Accel_Enable": 0xfe77,
	"MouseKeys_Enable": 0xfe76, "Muhenkan": 0xff22, "Multi_key": 0xff20, "MultipleCandidate": 0xff3d,
	"N": 0x004e, "Next": 0xff56, "Next_Virtual_Screen": 0xfed2, "Ntilde": 0x00d1,
	"Num_Lock": 0xff7f, "O": 0x004f, "OE": 0x13bc, "Oacute": 0x00d3,
	"Ocircumflex": 0x00d4, "Odiaeresis": 0x00d6, "Ograve": 0x00d2, "Ooblique": 0x00d8,
	"Oslash": 0x00d8, "Otilde": 0x00d5, "Overlay1_Enable": 0xfe78, "Overlay2_Enable": 0xfe79,
	"P": 0x0050, "Page_Down": 0xff56, "Page_Up": 0xff55, "Pause": 0xff13,
	"Pointer_Accelerate": 0xfefa, "Pointer_Button1": 0xfee9, "Pointer_Button2": 0xfeea, "Pointer_Button3": 0xfeeb,
	"Pointer_Button4": 0xfeec, "Pointer_Button5": 0xfeed, "Pointer_Button_Dflt": 0xfee8, "Pointer_DblClick1": 0xfeef,
	"Pointer_DblClick2": 0xfef0, "Pointer_DblClick3": 0xfef1, "Pointer_DblClick4": 0xfef2, "Pointer_DblClick5": 0xfef3,
	"Pointer_DblClick_Dflt": 0xfeee, "Pointer_DfltBtnNext": 0xfefb, "Pointer_DfltBtnPrev": 0xfefc, "Pointer_Down": 0xfee3,
	"Pointer_DownLeft": 0xfee6, "Pointer_DownRight": 0xfee7, "Pointer_Drag1": 0xfef5, "Pointer_Drag2": 0xfef6,
	"Pointer_Drag3": 0xfef7, "Pointer_Drag4": 0xfef8, "Pointer_Drag5": 0xfefd, "Pointer_Drag_Dflt": 0xfef4,
	"Pointer_EnableKeys": 0xfef9, "Pointer_Left": 0xfee0, "Pointer_Right": 0xfee1, "Pointer_Up": 0xfee2,
	"Pointer_UpLeft": 0xfee4, "Pointer_UpRight": 0xfee5, "Prev_Virtual_Screen": 0xfed1, "PreviousCandidate": 0xff3e,
	"Print": 0xff61, "Prior": 0xff55, "Q": 0x0051, "R": 0x0052,
	"R1": 0xffd2, "R10": 0xffdb, "R11": 0xffdc, "R12": 0xffdd,
	"R13": 0xffde, "R14": 0xffdf, "R15": 0xffe0, "R2": 0xffd3,
	"R3": 0xffd4, "R4": 0xffd5, "R5": 0xffd6, "R6": 0xffd7,
	"R7": 0xffd8, "R8": 0xffd9, "R9": 0xffda, "Redo": 0xff66,
	"RepeatKeys_Enable": 0xfe72, "Return": 0xff0d, "Right": 0xff53, "Romaji": 0xff24,
	"S": 0x0053, "Scroll_Lock": 0xff14, "Select": 0xff60, "Shift_L": 0xffe1,
	"Shift_Lock": 0xffe6, "Shift_R": 0xffe2, "SingleCandidate": 0xff3c, "SlowKeys_Enable": 0xfe73,
	"StickyKeys_Enable": 0xfe75, "Super_L": 0xffeb, "Super_R": 0xffec, "Sys_Req": 0xff15,
	"T": 0x0054, "THORN": 0x00de, "Tab": 0xff09, "Terminate_Server": 0xfed5,
	"Thai_baht": 0x0ddf, "Thai_bobaimai": 0x0dba, "Thai_chochan": 0x0da8, "Thai_chochang": 0x0daa,
	"Thai_choching": 0x0da9, "Thai_chochoe": 0x0dac, "Thai_dochada": 0x0dae, "Thai_dodek": 0x0db4,
	"Thai_fofa": 0x0dbd, "Thai_fofan": 0x0dbf, "Thai_hohip": 0x0dcb, "Thai_honokhuk": 0x0dce,
	"Thai_khokhai": 0x0da2, "Thai_khokhon": 0x0da5, "Thai_khokhuat": 0x0da3, "Thai_khokhwai": 0x0da4,
	"Thai_khorakhang": 0x0da6, "Thai_kokai": 0x0da1, "Thai_lakkhangyao": 0x0de5, "Thai_lekchet": 0x0df7,
	"Thai_lekha": 0x0df5, "Thai_lekhok": 0x0df6, "Thai_lekkao": 0x0df9, "Thai_leknung": 0x0df1,
	"Thai_lekpaet": 0x0df8, "Thai_leksam": 0x0df3, "Thai_leksi": 0x0df4, "Thai_leksong": 0x0df2,
	"Thai_leksun": 0x0df0, "Thai_lochula": 0x0dcc, "Thai_loling": 0x0dc5, "Thai_lu": 0x0dc6,
	"Thai_maichattawa": 0x0deb, "Thai_maiek": 0x0de8, "Thai_maihanakat": 0x0dd1, "Thai_maihanakat_maitho": 0x0dde,
	"Thai_maitaikhu": 0x0de7, "Thai_maitho": 0x0de9, "Thai_maitri": 0x0dea, "Thai_maiyamok": 0x0de6,
	"Thai_moma": 0x0dc1, "Thai_ngongu": 0x0da7, "Thai_nikhahit": 0x0ded, "Thai_nonen": 0x0db3,
	"Thai_nonu": 0x0db9, "Thai_oang": 0x0dcd, "Thai_paiyannoi": 0x0dcf, "Thai_phinthu": 0x0dda,
	"Thai_phophan": 0x0dbe, "Thai_phophung": 0x0dbc, "Thai_phosamphao": 0x0dc0, "Thai_popla": 0x0dbb,
	"Thai_rorua": 0x0dc3, "Thai_ru": 0x0dc4, "Thai_saraa": 0x0dd0, "Thai_saraaa": 0x0dd2,
	"Thai_saraae": 0x0de1, "Thai_saraaimaimalai": 0x0de4, "Thai_saraaimaimuan": 0x0de3, "Thai_saraam": 0x0dd3,
	"Thai_sarae": 0x0de0, "Thai_sarai": 0x0dd4, "Thai_saraii": 0x0dd5, "Thai_sarao": 0x0de2,
	"Thai_sarau": 0x0dd8, "Thai_saraue": 0x0dd6, "Thai_sarauee": 0x0dd7, "Thai_sarauu": 0x0dd9,
	"Thai_sorusi": 0x0dc9, "Thai_sosala": 0x0dc8, "Thai_soso": 0x0dab, "Thai_sosua": 0x0dca,
	"Thai_thanthakhat": 0x0dec, "Thai_thonangmontho": 0x0db1, "Thai_thophuthao": 0x0db2, "Thai_thothahan": 0x0db7,
	"Thai_thothan": 0x0db0, "Thai_thothong": 0x0db8, "Thai_thothung": 0x0db6, "Thai_topatak": 0x0daf,
	"Thai_totao": 0x0db5, "Thai_wowaen": 0x0dc7, "Thai_yoyak": 0x0dc2, "Thai_yoying": 0x0dad,
	"Thorn": 0x00de, "Touroku": 0xff2b, "U": 0x0055, "Uacute": 0x00da,
	"Ucircumflex": 0x00db, "Udiaeresis": 0x00dc, "Ugrave": 0x00d9, "Undo": 0xff65,
	"Up": 0xff52, "V": 0x0056, "VoidSymbol": 0xffffff, "W": 0x0057,
	"X": 0x0058, "Y": 0x0059, "Yacute": 0x00dd, "Ydiaeresis": 0x13be,
	"Z": 0x005a, "Zen_Koho": 0xff3d, "Zenkaku": 0xff28, "Zenkaku_Hankaku": 0xff2a,
	"a": 0x0061, "aacute": 0x00e1, "acircumflex": 0x00e2, "acute": 0x00b4,
	"adiaeresis": 0x00e4, "ae": 0x00e6, "agrave": 0x00e0, "ampersand": 0x0026,
	"apostrophe": 0x0027, "aring": 0x00e5, "asciicircum": 0x005e, "asciitilde": 0x007e,
	"asterisk": 0x002a, "at": 0x0040, "atilde": 0x00e3, "b": 0x0062,
	"backslash": 0x005c, "ballotcross": 0x0af4, "bar": 0x007c, "braceleft": 0x007b,
	"braceright": 0x007d, "bracketleft": 0x005b, "bracketright": 0x005d, "braille_dot_1": 0xfff1,
	"braille_dot_10": 0xfffa, "braille_dot_2": 0xfff2, "braille_dot_3": 0xfff3, "braille_dot_4": 0xfff4,
	"braille_dot_5": 0xfff5, "braille_dot_6": 0xfff6, "braille_dot_7": 0xfff7, "braille_dot_8": 0xfff8,
	"braille_dot_9": 0xfff9, "brokenbar": 0x00a6, "c": 0x0063, "c_h": 0xfea3,
	"careof": 0x0ab8, "caret": 0x0afc, "ccedilla": 0x00e7, "cedilla": 0x00b8,
	"cent": 0x00a2, "ch": 0xfea0, "checkmark": 0x0af3, "circle": 0x0bcf,
	"club": 0x0aec, "colon": 0x003a, "comma": 0x002c, "copyright": 0x00a9,
	"currency": 0x00a4, "cursor": 0x0aff, "d": 0x0064, "dagger": 0x0af1,
	"dead_A": 0xfe81, "dead_E": 0xfe83, "dead_I": 0xfe85, "dead_O": 0xfe87,
	"dead_SCHWA": 0xfe8b, "dead_U": 0xfe89, "dead_a": 0xfe80, "dead_abovecomma": 0xfe64,
	"dead_abovedot": 0xfe56, "dead_abovereversedcomma": 0xfe65, "dead_abovering": 0xfe58, "dead_acute": 0xfe51,
	"dead_belowbreve": 0xfe6b, "dead_belowcircumflex": 0xfe69, "dead_belowcomma": 0xfe6e, "dead_belowdiaeresis": 0xfe6c,
	"dead_belowdot": 0xfe60, "dead_belowmacron": 0xfe68, "dead_belowring": 0xfe67, "dead_belowtilde": 0xfe6a,
	"dead_breve": 0xfe55, "dead_capital_schwa": 0xfe8b, "dead_caron": 0xfe5a, "dead_cedilla": 0xfe5b,
	"dead_circumflex": 0xfe52, "dead_currency": 0xfe6f, "dead_dasia": 0xfe65, "dead_diaeresis": 0xfe57,
	"dead_doubleacute": 0xfe59, "dead_doublegrave": 0xfe66, "dead_e": 0xfe82, "dead_grave": 0xfe50,
	"dead_greek": 0xfe8c, "dead_hook": 0xfe61, "dead_horn": 0xfe62, "dead_i": 0xfe84,
	"dead_invertedbreve": 0xfe6d, "dead_iota": 0xfe5d, "dead_macron": 0xfe54, "dead_o": 0xfe86,
	"dead_ogonek": 0xfe5c, "dead_perispomeni": 0xfe53, "dead_psili": 0xfe64, "dead_schwa": 0xfe8a,
	"dead_semivoiced_sound": 0xfe5f, "dead_small_schwa": 0xfe8a, "dead_stroke": 0xfe63, "dead_tilde": 0xfe53,
	"dead_u": 0xfe88, "dead_voiced_sound": 0xfe5e, "decimalpoint": 0x0abd, "degree": 0x00b0,
	"diaeresis": 0x00a8, "diamond": 0x0aed, "digitspace": 0x0aa5, "division": 0x00f7,
	"dollar": 0x0024, "doubbaselinedot": 0x0aaf, "doubledagger": 0x0af2, "doublelowquotemark": 0x0afe,
	"downcaret": 0x0ba8, "downshoe": 0x0bd6, "downstile": 0x0bc4, "downtack": 0x0bc2,
	"e": 0x0065, "eacute": 0x00e9, "ecircumflex": 0x00ea, "ediaeresis": 0x00eb,
	"egrave": 0x00e8, "ellipsis": 0x0aae, "em3space": 0x0aa3, "em4space": 0x0aa4,
	"emdash": 0x0aa9, "emfilledcircle": 0x0ade, "emfilledrect": 0x0adf, "emopencircle": 0x0ace,
	"emopenrectangle": 0x0acf, "emspace": 0x0aa1, "endash": 0x0aaa, "enfilledcircbullet": 0x0ae6,
	"enfilledsqbullet": 0x0ae7, "enopencircbullet": 0x0ae0, "enopensquarebullet": 0x0ae1, "enspace": 0x0aa2,
	"equal": 0x003d, "eth": 0x00f0, "exclam": 0x0021, "exclamdown": 0x00a1,
	"f": 0x0066, "femalesymbol": 0x0af8, "figdash": 0x0abb, "filledlefttribullet": 0x0adc,
	"filledrectbullet": 0x0adb, "filledrighttribullet": 0x0add, "filledtribulletdown": 0x0ae9, "filledtribulletup": 0x0ae8,
	"fiveeighths": 0x0ac5, "fivesixths": 0x0ab7, "fourfifths": 0x0ab5, "g": 0x0067,
	"grave": 0x0060, "greater": 0x003e, "guillemetleft": 0x00ab, "guillemetright": 0x00bb,
	"guillemotleft": 0x00ab, "guillemotright": 0x00bb, "h": 0x0068, "hairspace": 0x0aa8,
	"heart": 0x0aee, "hebrew_aleph": 0x0ce0, "hebrew_ayin": 0x0cf2, "hebrew_bet": 0x0ce1,
	"hebrew_beth": 0x0ce1, "hebrew_chet": 0x0ce7, "hebrew_dalet": 0x0ce3, "hebrew_daleth": 0x0ce3,
	"hebrew_doublelowline": 0x0cdf, "hebrew_finalkaph": 0x0cea, "hebrew_finalmem": 0x0ced, "hebrew_finalnun": 0x0cef,
	"hebrew_finalpe": 0x0cf3, "hebrew_finalzade": 0x0cf5, "hebrew_finalzadi": 0x0cf5, "hebrew_gimel": 0x0ce2,
	"hebrew_gimmel": 0x0ce2, "hebrew_he": 0x0ce4, "hebrew_het": 0x0ce7, "hebrew_kaph": 0x0ceb,
	"hebrew_kuf": 0x0cf7, "hebrew_lamed": 0x0cec, "hebrew_mem": 0x0cee, "hebrew_nun": 0x0cf0,
	"hebrew_pe": 0x0cf4, "hebrew_qoph": 0x0cf7, "hebrew_resh": 0x0cf8, "hebrew_samech": 0x0cf1,
	"hebrew_samekh": 0x0cf1, "hebrew_shin": 0x0cf9, "hebrew_taf": 0x0cfa, "hebrew_taw": 0x0cfa,
	"hebrew_tet": 0x0ce8, "hebrew_teth": 0x0ce8, "hebrew_waw": 0x0ce5, "hebrew_yod": 0x0ce9,
	"hebrew_zade": 0x0cf6, "hebrew_zadi": 0x0cf6, "hebrew_zain": 0x0ce6, "hebrew_zayin": 0x0ce6,
	"hexagram": 0x0ada, "hyphen": 0x00ad, "i": 0x0069, "iacute": 0x00ed,
	"icircumflex": 0x00ee, "idiaeresis": 0x00ef, "igrave": 0x00ec, "j": 0x006a,
	"jot": 0x0bca, "k": 0x006b, "kana_switch": 0xff7e, "l": 0x006c,
	"latincross": 0x0ad9, "leftanglebracket": 0x0abc, "leftcaret": 0x0ba3, "leftdoublequotemark": 0x0ad2,
	"leftopentriangle": 0x0acc, "leftpointer": 0x0aea, "leftshoe": 0x0bda, "leftsinglequotemark": 0x0ad0,
	"lefttack": 0x0bdc, "less": 0x003c, "m": 0x006d, "macron": 0x00af,
	"malesymbol": 0x0af7, "maltesecross": 0x0af0, "marker": 0x0abf, "masculine": 0x00ba,
	"minus": 0x002d, "minutes": 0x0ad6, "mu": 0x00b5, "multiply": 0x00d7,
	"musicalflat": 0x0af6, "musicalsharp": 0x0af5, "n": 0x006e, "nobreakspace": 0x00a0,
	"notsign": 0x00ac, "ntilde": 0x00f1, "numbersign": 0x0023, "o": 0x006f,
	"oacute": 0x00f3, "ocircumflex": 0x00f4, "odiaeresis": 0x00f6, "oe": 0x13bd,
	"ograve": 0x00f2, "oneeighth": 0x0ac3, "onefifth": 0x0ab2, "onehalf": 0x00bd,
	"onequarter": 0x00bc, "onesixth": 0x0ab6, "onesuperior": 0x00b9, "onethird": 0x0ab0,
	"ooblique": 0x00f8, "openrectbullet": 0x0ae2, "openstar": 0x0ae5, "opentribulletdown": 0x0ae4,
	"opentribulletup": 0x0ae3, "ordfeminine": 0x00aa, "ordmasculine": 0x00ba, "oslash": 0x00f8,
	"otilde": 0x00f5, "overbar": 0x0bc0, "p": 0x0070, "paragraph": 0x00b6,
	"parenleft": 0x0028, "parenright": 0x0029, "percent": 0x0025, "period": 0x002e,
	"periodcentered": 0x00b7, "permille": 0x0ad5, "phonographcopyright": 0x0afb, "plus": 0x002b,
	"plusminus": 0x00b1, "prescription": 0x0ad4, "punctspace": 0x0aa6, "q": 0x0071,
	"quad": 0x0bcc, "question": 0x003f, "questiondown": 0x00bf, "quotedbl": 0x0022,
	"quoteleft": 0x0060, "quoteright": 0x0027, "r": 0x0072, "registered": 0x00ae,
	"rightanglebracket": 0x0abe, "rightcaret": 0x0ba6, "rightdoublequotemark": 0x0ad3, "rightopentriangle": 0x0acd,
	"rightpointer": 0x0aeb, "rightshoe": 0x0bd8, "rightsinglequotemark": 0x0ad1, "righttack": 0x0bfc,
	"s": 0x0073, "script_switch": 0xff7e, "seconds": 0x0ad7, "section": 0x00a7,
	"semicolon": 0x003b, "seveneighths": 0x0ac6, "signaturemark": 0x0aca, "signifblank": 0x0aac,
	"singlelowquotemark": 0x0afd, "slash": 0x002f, "space": 0x0020, "ssharp": 0x00df,
	"sterling": 0x00a3, "t": 0x0074, "telephone": 0x0af9, "telephonerecorder": 0x0afa,
	"thinspace": 0x0aa7, "thorn": 0x00fe, "threeeighths": 0x0ac4, "threefifths": 0x0ab4,
	"threequarters": 0x00be, "threesuperior": 0x00b3, "trademark": 0x0ac9, "trademarkincircle": 0x0acb,
	"twofifths": 0x0ab3, "twosuperior": 0x00b2, "twothirds": 0x0ab1, "u": 0x0075,
	"uacute": 0x00fa, "ucircumflex": 0x00fb, "udiaeresis": 0x00fc, "ugrave": 0x00f9,
	"underbar": 0x0bc6, "underscore": 0x005f, "upcaret": 0x0ba9, "upshoe": 0x0bc3,
	"upstile": 0x0bd3, "uptack": 0x0bce, "v": 0x0076, "w": 0x0077,
	"x": 0x0078, "y": 0x0079, "yacute": 0x00fd, "ydiaeresis": 0x00ff,
	"yen": 0x00a5, "z": 0x007a,
}
