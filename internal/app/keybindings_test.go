package app

import (
	"testing"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/platform"
)

const (
	ctrlShift = platform.ModCtrl | platform.ModShift
	ctrl      = platform.ModCtrl
	alt       = platform.ModAlt
	shift     = platform.ModShift
)

func TestLookupBindingDefaults(t *testing.T) {
	bindings := config.DefaultBindings()
	tests := []struct {
		keysym uint32
		state  uint16
		want   string
	}{
		{'t', ctrlShift, "new_tab"},
		{'T', ctrlShift, "new_tab"},
		{'w', ctrlShift, "close_pane"},
		{'e', ctrlShift, "split_vertical"},
		{'o', ctrlShift, "split_horizontal"},
		{0xff51, ctrlShift, "focus_left"},
		{0xff96, ctrlShift, "focus_left"}, // keypad left
		{0xff53, ctrlShift, "focus_right"},
		{0xff52, ctrlShift, "focus_up"},
		{0xff54, ctrlShift, "focus_down"},
		{0xff09, ctrl, "next_tab"},
		{0xff56, ctrl, "next_tab"},
		{0xff56, ctrlShift, "next_tab"},
		{0xff09, ctrlShift, "prev_tab"},
		{0xfe20, ctrlShift, "prev_tab"}, // ISO_Left_Tab
		{0xff55, ctrl, "prev_tab"},
		{0xff55, ctrlShift, "prev_tab"},
		{'1', alt, "switch_tab_1"},
		{'9', alt, "switch_tab_9"},
		{'f', ctrlShift, "search"},
		{',', ctrl, "preferences"},
		{'p', ctrlShift, "preferences"},
		{'c', ctrlShift, "copy"},
		{'v', ctrlShift, "paste"},
		{0xff63, shift, "paste"},
		{'a', ctrlShift, "select_all"},
		{'=', ctrl, "zoom_in"},
		{'=', ctrlShift, "zoom_in"},
		{'+', ctrlShift, "zoom_in"},
		{'+', ctrl, "zoom_in"},
		{'-', ctrl, "zoom_out"},
		{'_', ctrlShift, "zoom_out"},
		{'0', ctrl, "zoom_reset"},
		{0xff55, shift, "scroll_up"},
		{0xff9a, shift, "scroll_up"},
		{0xff56, shift, "scroll_down"},
		{0xff50, shift, "scroll_top"},
		{0xff57, shift, "scroll_bottom"},
		{'d', ctrlShift, "toggle_diagnostics"},
		{0xffff, ctrlShift, "rewind_toggle"},
		{'r', ctrlShift, "rewind_review"},
		{'g', ctrlShift, "rewind_review_all"},
		{'y', ctrlShift, "copy_last_output"},
		// Pane/tab management, at the chords they had when hardcoded.
		{'z', ctrlShift, "zoom_pane"},
		{'Z', ctrlShift, "zoom_pane"},
		{'u', ctrlShift, "reopen_tab"},
		{'b', ctrlShift, "break_pane"},
		{'j', ctrlShift, "join_tab"},
		{'l', ctrlShift, "equalize_panes"},
		{'q', ctrlShift, "flip_split"},
		{'n', ctrlShift, "rotate_panes_forward"},
		{'m', ctrlShift, "rotate_panes_backward"},
		{'s', ctrlShift, "swap_pane_next"},
		{',', ctrlShift, "move_tab_left"},
		{'<', ctrlShift, "move_tab_left"},
		{'.', ctrlShift, "move_tab_right"},
		{'>', ctrlShift, "move_tab_right"},
		{0xff51, ctrl | alt, "resize_pane_left"},
		{0xff53, ctrl | alt, "resize_pane_right"},
		{0xff52, ctrl | alt, "resize_pane_up"},
		{0xff54, ctrl | alt, "resize_pane_down"},
		{0xff96, ctrl | alt, "resize_pane_left"}, // keypad left
		{0xff51, ctrlShift | alt, "swap_pane_left"},
		{0xff53, ctrlShift | alt, "swap_pane_right"},
		{0xff52, ctrlShift | alt, "swap_pane_up"},
		{0xff54, ctrlShift | alt, "swap_pane_down"},
		// Caps lock in the state mask does not break a match.
		{'t', ctrlShift | platform.ModLock, "new_tab"},
	}
	for _, tc := range tests {
		got, ok := lookupBinding(bindings, tc.keysym, tc.state)
		if !ok || got != tc.want {
			t.Errorf("lookupBinding(%#x, %#x) = %q,%v; want %s", tc.keysym, tc.state, got, ok, tc.want)
		}
	}
}

func TestLookupBindingNoMatch(t *testing.T) {
	bindings := config.DefaultBindings()
	tests := []struct {
		keysym uint32
		state  uint16
	}{
		{'t', ctrl},         // plain ctrl+t goes to the shell
		{'t', 0},            // typing
		{'1', alt | ctrl},   // alt+ctrl+1 is not switch_tab_1
		{'!', alt | shift},  // alt+shift+1 is not switch_tab_1
		{0xff09, shift},     // shift+tab: backtab for the shell
		{0xfe20, shift},     // ISO_Left_Tab alone
		{'0', ctrlShift},    // no ctrl+shift+0 default
		{0xffe1, ctrlShift}, // shift key itself
		{0xffe3, ctrl},      // ctrl key itself
		{0, ctrlShift},      // no keysym
		{0xffb1, alt},       // keypad 1 is kp_1, not 1
		{0xff63, 0},         // plain insert
		{'c', ctrl},         // ctrl+c is SIGINT, not copy
		{'z', ctrl},         // zoom_pane needs shift too
		{'z', ctrl | alt},   // and not alt instead
		{',', shift},        // move_tab_left needs ctrl too
		{0xff51, alt},       // resize needs ctrl too
		{0xff51, shift | alt},
	}
	for _, tc := range tests {
		if got, ok := lookupBinding(bindings, tc.keysym, tc.state); ok {
			t.Errorf("lookupBinding(%#x, %#x) = %q; want no match", tc.keysym, tc.state, got)
		}
	}
}

func TestLookupBindingReboundAndUnbound(t *testing.T) {
	bindings, _, err := config.ResolveBindings(map[string]string{
		"new_tab": "ctrl+alt+t",
		"search":  "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := lookupBinding(bindings, 't', ctrl|alt); !ok || got != "new_tab" {
		t.Fatalf("rebound new_tab = %q,%v", got, ok)
	}
	if _, ok := lookupBinding(bindings, 't', ctrlShift); ok {
		t.Fatal("old new_tab chord still matches")
	}
	if _, ok := lookupBinding(bindings, 'f', ctrlShift); ok {
		t.Fatal("unbound search still matches")
	}
}

func TestLookupBindingSuper(t *testing.T) {
	bindings, warnings, err := config.ResolveBindings(map[string]string{"new_tab": "super+t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if got, ok := lookupBinding(bindings, 't', modSuper); !ok || got != "new_tab" {
		t.Fatalf("super+t = %q,%v", got, ok)
	}
	if _, ok := lookupBinding(bindings, 't', 0); ok {
		t.Fatal("plain t matched a super chord")
	}
}

func TestActionMappingCoversRegistry(t *testing.T) {
	for _, name := range config.Actions() {
		action, isPlatform := platformActionFor(name)
		if rawActions[name] {
			if isPlatform {
				t.Errorf("%s is raw but maps to platform action %d", name, action)
			}
			continue
		}
		if !isPlatform || action == platform.ActionNone {
			t.Errorf("%s has no platform action mapping", name)
			continue
		}
		if back, ok := actionNameForPlatform(action); !ok || back != name {
			t.Errorf("actionNameForPlatform(%d) = %q,%v; want %s", action, back, ok, name)
		}
	}
	if _, ok := platformActionFor("no_such_action"); ok {
		t.Fatal("unknown action mapped")
	}
	if _, ok := actionNameForPlatform(platform.ActionNone); ok {
		t.Fatal("ActionNone mapped to a name")
	}
	// Spot-check the names that differ from their platform action.
	if action, _ := platformActionFor("close_pane"); action != platform.ActionCloseTab {
		t.Fatalf("close_pane = %d, want ActionCloseTab", action)
	}
}

// paneOpNames is every bindable pane/tab management action.
var paneOpNames = []string{
	"zoom_pane", "reopen_tab", "break_pane", "join_tab", "equalize_panes",
	"flip_split", "rotate_panes_forward", "rotate_panes_backward",
	"swap_pane_next", "move_tab_left", "move_tab_right",
	"resize_pane_left", "resize_pane_right", "resize_pane_up",
	"resize_pane_down", "swap_pane_left", "swap_pane_right",
	"swap_pane_up", "swap_pane_down",
}

func TestRunPaneOpActionCoversRegistry(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	// One pane, one tab, nothing closed: most operations have nothing
	// to do, but every pane-op name is still handled (consumed).
	for _, name := range paneOpNames {
		if !a.runPaneOpAction(name) {
			t.Errorf("runPaneOpAction(%q) = false, want handled", name)
		}
		if !rawActions[name] {
			t.Errorf("%s missing from rawActions", name)
		}
	}
	for _, name := range []string{"new_tab", "rewind_review", "copy_last_output", "no_such_action", ""} {
		if a.runPaneOpAction(name) {
			t.Errorf("runPaneOpAction(%q) = true, want not a pane op", name)
		}
	}
}

func TestRunPaneOpActionExecutes(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	second := a.splitOrFail(t, SplitVertical)

	if !a.runPaneOpAction("zoom_pane") || a.activeTab().zoomed != second {
		t.Fatal("zoom_pane should zoom the focused pane")
	}
	if !a.runPaneOpAction("zoom_pane") || a.activeTab().zoomed != nil {
		t.Fatal("zoom_pane should unzoom")
	}

	// Resize the focused (right) pane wider, then back, then equalize.
	before := a.rects[second].W
	a.runPaneOpAction("resize_pane_right")
	if a.rects[second].W <= before {
		t.Fatal("resize_pane_right did not grow the pane")
	}
	grown := a.rects[second].W
	a.runPaneOpAction("resize_pane_left")
	if a.rects[second].W >= grown {
		t.Fatal("resize_pane_left did not shrink the pane")
	}
	a.runPaneOpAction("resize_pane_right")
	a.runPaneOpAction("equalize_panes")
	if ratio := a.activeTab().root.ratio; ratio != 0.5 {
		t.Fatalf("equalize_panes left ratio %v, want 0.5", ratio)
	}

	// Swap with the left neighbour, swap-next back, rotate both ways.
	a.runPaneOpAction("swap_pane_left")
	if panes := a.activeTab().panes(); panes[0] != second || panes[1] != first {
		t.Fatal("swap_pane_left did not move the focused pane left")
	}
	a.runPaneOpAction("swap_pane_next")
	if panes := a.activeTab().panes(); panes[0] != first || panes[1] != second {
		t.Fatal("swap_pane_next did not swap back")
	}
	a.runPaneOpAction("rotate_panes_forward")
	if panes := a.activeTab().panes(); panes[0] != second {
		t.Fatal("rotate_panes_forward did not cycle the panes")
	}
	a.runPaneOpAction("rotate_panes_backward")
	if panes := a.activeTab().panes(); panes[0] != first {
		t.Fatal("rotate_panes_backward did not cycle back")
	}

	// Flip to stacked, resize and swap vertically, flip back.
	a.runPaneOpAction("flip_split")
	if a.activeTab().root.dir != SplitHorizontal {
		t.Fatal("flip_split did not stack the panes")
	}
	focused := a.activePane()
	height := a.rects[focused].H
	a.runPaneOpAction("resize_pane_down")
	if a.rects[focused].H <= height {
		t.Fatal("resize_pane_down did not grow the pane")
	}
	grownH := a.rects[focused].H
	a.runPaneOpAction("resize_pane_up")
	if a.rects[focused].H >= grownH {
		t.Fatal("resize_pane_up did not shrink the pane")
	}
	beforeSwap := a.activeTab().panes()[0]
	a.runPaneOpAction("swap_pane_up")
	if a.activeTab().panes()[0] == beforeSwap {
		t.Fatal("swap_pane_up did not move the focused pane up")
	}
	a.runPaneOpAction("swap_pane_down")
	if a.activeTab().panes()[0] != beforeSwap {
		t.Fatal("swap_pane_down did not move it back")
	}
	a.runPaneOpAction("flip_split")
	if a.activeTab().root.dir != SplitVertical {
		t.Fatal("flip_split did not restore side-by-side")
	}
	// Horizontal swaps on the restored split.
	a.runPaneOpAction("swap_pane_right")
	if a.activeTab().panes()[1] != a.activePane() {
		t.Fatal("swap_pane_right did not move the focused pane right")
	}

	// Break out, move the tab, join back, reopen a recorded tab.
	a.runPaneOpAction("break_pane")
	if len(a.tabs) != 2 || a.activeTabIdx != 1 {
		t.Fatalf("break_pane: tabs %d active %d", len(a.tabs), a.activeTabIdx)
	}
	activeID := a.activeTab().ID
	a.runPaneOpAction("move_tab_left")
	if a.activeTabIdx != 0 || a.activeTab().ID != activeID {
		t.Fatal("move_tab_left did not move the active tab")
	}
	a.runPaneOpAction("move_tab_right")
	if a.activeTabIdx != 1 || a.activeTab().ID != activeID {
		t.Fatal("move_tab_right did not move it back")
	}
	a.runPaneOpAction("join_tab")
	if len(a.tabs) != 1 || len(a.activeTab().panes()) != 2 {
		t.Fatal("join_tab did not join the previous tab as a pane")
	}
	a.recordClosedTab(a.activeTab(), 1)
	a.runPaneOpAction("reopen_tab")
	if len(a.tabs) != 2 {
		t.Fatal("reopen_tab did not reopen the recorded tab")
	}
}

func TestHandlePaneOpsKeyUsesBindings(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	a.splitOrFail(t, SplitVertical)
	t.Cleanup(a.releaseKeybindings)

	// Defaults until bindings are installed.
	if !a.handlePaneOpsKey('z', ctrlShift) || a.activeTab().zoomed == nil {
		t.Fatal("default zoom_pane chord should zoom")
	}
	a.handlePaneOpsKey('z', ctrlShift)

	bindings, _, err := config.ResolveBindings(map[string]string{
		"zoom_pane":     "ctrl+alt+z",
		"move_tab_left": "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.setKeybindings(bindings)

	if a.handlePaneOpsKey('z', ctrlShift) {
		t.Fatal("old zoom_pane chord still consumed after rebind")
	}
	if !a.handlePaneOpsKey('z', ctrl|alt) || a.activeTab().zoomed == nil {
		t.Fatal("rebound zoom_pane chord should zoom")
	}
	a.handlePaneOpsKey('z', ctrl|alt)
	if a.handlePaneOpsKey('<', ctrlShift) {
		t.Fatal("unbound move_tab_left chord still consumed")
	}
	// A chord bound to a non-pane-op action is not ours to consume.
	if a.handlePaneOpsKey('e', ctrlShift) {
		t.Fatal("split_vertical chord consumed by pane ops")
	}
	if a.handlePaneOpsKey('r', ctrlShift) {
		t.Fatal("rewind_review chord consumed by pane ops")
	}
	// Clearing bindings restores the defaults.
	a.setKeybindings(nil)
	if !a.handlePaneOpsKey('z', ctrlShift) || a.activeTab().zoomed == nil {
		t.Fatal("clearing bindings should restore default chords")
	}
}
