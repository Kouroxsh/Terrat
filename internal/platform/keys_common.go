package platform

// Modifier bits in the State field of key and mouse events.
//
// State is a semantic mask, not a raw X11 mask: both backends resolve
// their display server's modifier mapping (X11 modifier map, Wayland
// keymap virtual modifiers) into these bits, so the same physical
// modifier means the same bit on either backend. In particular Super
// is always ModSuper (1<<6, where the app's keybinding lookup already
// expects it) even on the rare keymap that puts Super on another Mod
// bit, and Hyper/Meta get their own bits (13/14) instead of aliasing
// Super/Alt. The XKB group bits that raw X11 puts in 13/14 are not
// carried in State; the keysym is already resolved for the group.
//
// When one raw modifier bit serves two virtual modifiers (the usual
// case: Hyper shares Super's Mod4, Meta shares Alt's Mod1), only the
// first of Super, Hyper, Meta, NumLock, LevelThree, LevelFive in
// that priority order is reported; a keymap that genuinely maps
// Hyper or Meta to its own bit reports it distinctly.
const (
	ModShift      = 1 << 0
	ModLock       = 1 << 1 // Caps Lock
	ModCtrl       = 1 << 2
	ModAlt        = 1 << 3
	ModNumLock    = 1 << 4
	ModLevelFive  = 1 << 5
	ModSuper      = 1 << 6
	ModLevelThree = 1 << 7 // AltGr; consumed by level selection
	ButtonMask1   = 1 << 8
	// Bits 9-12 are mouse buttons 2-5, as in X11.
	ModHyper = 1 << 13
	ModMeta  = 1 << 14
	// Bit 15 is reserved.
)

// modChordMask is every modifier bit that can take part in a shortcut
// chord or a kitty modifier report, locks and level shifts excluded.
const modChordMask = ModShift | ModCtrl | ModAlt | ModSuper | ModHyper | ModMeta

type ActionType int

const (
	ActionNone ActionType = iota
	ActionScrollUp
	ActionScrollDown
	ActionScrollTop
	ActionScrollBottom
	ActionCopy
	ActionPaste
	ActionSelectAll
	ActionPreferences
	ActionZoomIn
	ActionZoomOut
	ActionZoomReset
	ActionNewTab
	ActionCloseTab
	ActionNextTab
	ActionPrevTab
	ActionSearch
	ActionSwitchTab1
	ActionSwitchTab2
	ActionSwitchTab3
	ActionSwitchTab4
	ActionSwitchTab5
	ActionSwitchTab6
	ActionSwitchTab7
	ActionSwitchTab8
	ActionSwitchTab9
	ActionToggleDiagnostics
	ActionSplitVertical
	ActionSplitHorizontal
	ActionFocusLeft
	ActionFocusRight
	ActionFocusUp
	ActionFocusDown
)
