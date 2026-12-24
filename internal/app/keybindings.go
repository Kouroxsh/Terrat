package app

import (
	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/platform"
)

// Configurable keybindings: config.ResolveBindings turns the user's
// "keybindings" overrides over the defaults, lookupBinding matches a key
// event against the result, and platformActionFor maps the action name back
// to the platform.ActionType the event switch already handles.
//
// The rewind actions and the pane/tab management actions have no
// platform.ActionType; they were raw chord checks in events.go and the
// pane-op key handler and stay app-level. platformActionFor reports them
// as not-a-platform-action so the caller handles them by name: rewind by
// name in the event loop, pane ops through runPaneOpAction (which
// handlePaneOpsKey already calls).

// modSuper is the platform layer's semantic Super bit (X11/Wayland Mod4).
const modSuper = platform.ModSuper

var platformActionByName = map[string]platform.ActionType{
	"new_tab":            platform.ActionNewTab,
	"close_pane":         platform.ActionCloseTab,
	"split_vertical":     platform.ActionSplitVertical,
	"split_horizontal":   platform.ActionSplitHorizontal,
	"focus_left":         platform.ActionFocusLeft,
	"focus_right":        platform.ActionFocusRight,
	"focus_up":           platform.ActionFocusUp,
	"focus_down":         platform.ActionFocusDown,
	"next_tab":           platform.ActionNextTab,
	"prev_tab":           platform.ActionPrevTab,
	"switch_tab_1":       platform.ActionSwitchTab1,
	"switch_tab_2":       platform.ActionSwitchTab2,
	"switch_tab_3":       platform.ActionSwitchTab3,
	"switch_tab_4":       platform.ActionSwitchTab4,
	"switch_tab_5":       platform.ActionSwitchTab5,
	"switch_tab_6":       platform.ActionSwitchTab6,
	"switch_tab_7":       platform.ActionSwitchTab7,
	"switch_tab_8":       platform.ActionSwitchTab8,
	"switch_tab_9":       platform.ActionSwitchTab9,
	"search":             platform.ActionSearch,
	"preferences":        platform.ActionPreferences,
	"copy":               platform.ActionCopy,
	"paste":              platform.ActionPaste,
	"select_all":         platform.ActionSelectAll,
	"zoom_in":            platform.ActionZoomIn,
	"zoom_out":           platform.ActionZoomOut,
	"zoom_reset":         platform.ActionZoomReset,
	"scroll_up":          platform.ActionScrollUp,
	"scroll_down":        platform.ActionScrollDown,
	"scroll_top":         platform.ActionScrollTop,
	"scroll_bottom":      platform.ActionScrollBottom,
	"toggle_diagnostics": platform.ActionToggleDiagnostics,
}

// rawActions are bindable actions with no platform.ActionType.
var rawActions = map[string]bool{
	"rewind_toggle":     true,
	"rewind_review":     true,
	"rewind_review_all": true,
	"copy_last_output":  true,
	// Pane and tab management; runPaneOpAction executes these.
	"zoom_pane":             true,
	"reopen_tab":            true,
	"break_pane":            true,
	"join_tab":              true,
	"equalize_panes":        true,
	"flip_split":            true,
	"rotate_panes_forward":  true,
	"rotate_panes_backward": true,
	"swap_pane_next":        true,
	"move_tab_left":         true,
	"move_tab_right":        true,
	"resize_pane_left":      true,
	"resize_pane_right":     true,
	"resize_pane_up":        true,
	"resize_pane_down":      true,
	"swap_pane_left":        true,
	"swap_pane_right":       true,
	"swap_pane_up":          true,
	"swap_pane_down":        true,
}

// runPaneOpAction executes a pane/tab management action by its binding
// name. It reports whether name is one of those actions, so the caller
// can consume the key even when the operation itself has nothing to do
// (reopening with no closed tab, breaking out a lone pane): the chord
// was still the user's shortcut, not typing for the shell. Names that
// are not pane ops — platform actions, rewind actions, unknown names —
// report false and are left to their own handlers.
func (a *App) runPaneOpAction(name string) bool {
	switch name {
	case "zoom_pane":
		a.togglePaneZoom()
	case "reopen_tab":
		a.reopenClosedTab()
	case "break_pane":
		a.breakFocusedPaneToTab()
	case "join_tab":
		a.joinPreviousTabAsPane(SplitVertical)
	case "equalize_panes":
		a.equalizePanes()
	case "flip_split":
		a.toggleFocusedSplit()
	case "rotate_panes_forward":
		a.rotatePanes(true)
	case "rotate_panes_backward":
		a.rotatePanes(false)
	case "swap_pane_next":
		a.swapFocusedWithNext()
	case "move_tab_left":
		a.moveActiveTab(-1)
	case "move_tab_right":
		a.moveActiveTab(1)
	case "resize_pane_left":
		a.resizeFocusedPane(FocusLeft, 2)
	case "resize_pane_right":
		a.resizeFocusedPane(FocusRight, 2)
	case "resize_pane_up":
		a.resizeFocusedPane(FocusUp, 2)
	case "resize_pane_down":
		a.resizeFocusedPane(FocusDown, 2)
	case "swap_pane_left":
		a.swapFocused(FocusLeft)
	case "swap_pane_right":
		a.swapFocused(FocusRight)
	case "swap_pane_up":
		a.swapFocused(FocusUp)
	case "swap_pane_down":
		a.swapFocused(FocusDown)
	default:
		return false
	}
	return true
}

var defaultBindings = config.DefaultBindings()

// setKeybindings installs the resolved bindings for this App. Call it
// with the config reloader's Bindings at startup and after each reload.
func (a *App) setKeybindings(bindings *config.Bindings) {
	a.bindings = bindings
}

// keybindings returns the App's resolved bindings, or the defaults
// until setKeybindings is called (startup and every config reload).
func (a *App) keybindings() *config.Bindings {
	if a.bindings != nil {
		return a.bindings
	}
	return defaultBindings
}

// releaseKeybindings forgets the App's bindings. Call it from Close,
// beside releasePaneOps.
func (a *App) releaseKeybindings() {
	a.bindings = nil
}

// platformActionFor maps a binding action name to its platform action.
// ok is false for the raw rewind actions and for unknown names.
func platformActionFor(name string) (platform.ActionType, bool) {
	action, ok := platformActionByName[name]
	return action, ok
}

// actionNameForPlatform is the reverse mapping, for translating a
// platform-decoded action back to its binding name.
func actionNameForPlatform(action platform.ActionType) (string, bool) {
	for name, candidate := range platformActionByName {
		if candidate == action {
			return name, true
		}
	}
	return "", false
}

// namedKeysyms maps special keysyms to config key names. Keypad navigation
// keys share the main key's name where the platform layer already treats
// them alike (focus and scroll); other keypad keys keep kp_ names so
// binding e.g. alt+1 does not silently claim alt+kp_1.
var namedKeysyms = map[uint32]string{
	0xff09: "tab",
	0xfe20: "tab", // ISO_Left_Tab; shift is implied below
	0xff0d: "enter",
	0xff1b: "escape",
	0xff08: "backspace",
	0xffff: "delete",
	0xff63: "insert",
	0xff50: "home", 0xff95: "home",
	0xff57: "end", 0xff9c: "end",
	0xff55: "pageup", 0xff9a: "pageup",
	0xff56: "pagedown", 0xff9b: "pagedown",
	0xff51: "left", 0xff96: "left",
	0xff53: "right", 0xff98: "right",
	0xff52: "up", 0xff97: "up",
	0xff54: "down", 0xff99: "down",
	0xff89: "kp_tab",
	0xff8d: "kp_enter",
	0xff9e: "kp_insert",
	0xff9f: "kp_delete",
	0xffab: "kp_add",
	0xffad: "kp_subtract",
	0xffaa: "kp_multiply",
	0xffaf: "kp_divide",
	0xffae: "kp_decimal",
	0xffac: "kp_decimal", // keypad comma on some layouts
}

// chordForEvent converts a key event's keysym and modifier state to a
// normalized config chord. ok is false for modifier keys themselves and
// keysyms with no key name. Caps lock, num lock, and button state in the
// mask are ignored; shifted symbols and uppercase letters fold into
// shift+base via Chord.Normalized, so ctrl+'+' and ctrl+shift+'=' are the
// same chord here just as they are in the config file.
func chordForEvent(keysym uint32, state uint16) (config.Chord, bool) {
	if keysym == 0 || (keysym >= 0xffe1 && keysym <= 0xffee) {
		return config.Chord{}, false
	}
	chord := config.Chord{
		Ctrl:  state&platform.ModCtrl != 0,
		Alt:   state&platform.ModAlt != 0,
		Shift: state&platform.ModShift != 0,
		Super: state&modSuper != 0,
	}
	if name, ok := namedKeysyms[keysym]; ok {
		chord.Key = name
		if keysym == 0xfe20 {
			chord.Shift = true
		}
		return chord, true
	}
	if keysym >= 0xffb0 && keysym <= 0xffb9 {
		chord.Key = "kp_" + string(rune('0'+keysym-0xffb0))
		return chord, true
	}
	if keysym >= 0xffbe && keysym <= 0xffd5 {
		// F1 is 0xffbe; the range runs past F24 into keypad/function
		// keysyms, of which only F1-F24 have config names.
		if n := keysym - 0xffbe + 1; n <= 24 {
			chord.Key = "f" + itoa(int(n))
			return chord, true
		}
		return config.Chord{}, false
	}
	if r, ok := keysymRune(keysym); ok {
		if r == ' ' {
			chord.Key = "space"
			return chord, true
		}
		chord.Key = string(r)
		return chord.Normalized(), true
	}
	return config.Chord{}, false
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

// keysymRune returns the rune for printable keysyms: Latin-1 directly, and
// the Unicode keysym encoding 0x01000000|codepoint.
func keysymRune(keysym uint32) (rune, bool) {
	if keysym >= 0x20 && keysym <= 0x7e || keysym >= 0xa0 && keysym <= 0xff {
		return rune(keysym), true
	}
	if keysym&0xff000000 == 0x01000000 {
		if cp := keysym & 0x00ffffff; cp >= 0x20 && cp <= 0x10ffff {
			return rune(cp), true
		}
	}
	return 0, false
}

// lookupBinding matches a key event against resolved bindings and returns
// the action name. No match means the event is not a bound shortcut and
// should fall through to normal handling (bytes to the PTY, modal keys).
func lookupBinding(bindings *config.Bindings, keysym uint32, state uint16) (string, bool) {
	chord, ok := chordForEvent(keysym, state)
	if !ok {
		return "", false
	}
	return bindings.ActionFor(chord)
}
