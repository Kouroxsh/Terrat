package app

import (
	"github.com/Kouroxsh/Terrat/internal/platform"
	"github.com/Kouroxsh/Terrat/internal/render"
)

// Mouse drags for pane and tab management, plus the keys for the same
// operations. The event loop only has to offer each left-button press,
// motion and release to paneOpsMousePress/Motion/Release and each key to
// handlePaneOpsKey; a true result means the event was consumed.
//
// What starts a drag:
//   - a press in a pane divider gap resizes the split,
//   - a press on a tab reorders tabs once it moves, and still counts as a
//     click on that tab when it does not,
//   - Ctrl+Shift+press on a pane drags the pane: drop it on another pane's
//     edge to split there, on its middle to swap, on a tab to move it into
//     that tab, or on empty header to break it out to a new tab. Plain
//     drags keep belonging to text selection and mouse-reporting programs.

type dragKind int

const (
	dragNone dragKind = iota
	dragDivider
	dragTab
	dragPane
)

// dragThreshold is how far a tab or pane press must move before it is a
// drag rather than a click.
const dragThreshold = 6

type dragState struct {
	kind   dragKind
	active bool // past the threshold; dividers are active at once
	startX int
	startY int

	// Divider drag: the split being resized.
	divider divider

	// Tab drag: the tab being moved, by ID so reordering cannot lose it.
	tabID int

	// Pane drag: the pane, and what dropping here would do.
	pane       *Pane
	dropPane   *Pane
	dropDir    SplitDir
	dropBefore bool
	dropCenter bool
	dropTabIdx int // -1 for none
	dropBreak  bool
	dropDesc   string
}

func (d *dragState) reset() {
	*d = dragState{dropTabIdx: -1}
}

func (a *App) paneOpsDragActive() bool {
	return a.ops().drag.kind != dragNone
}

// cancelPaneOpsDrag abandons an in-progress drag. A divider keeps the size
// it was dragged to; a tab keeps its new place; a pane stays put.
func (a *App) cancelPaneOpsDrag() {
	a.ops().drag.reset()
	a.triggerRedraw()
}

// tabSpan is one tab's stretch of the header, for drag arithmetic.
type tabSpan struct {
	id        int
	startX    int
	endX      int
	closeX    int
	closeEndX int
}

func (a *App) tabSpans() []tabSpan {
	if a.canvas == nil {
		return nil
	}
	spans := make([]tabSpan, 0, len(a.canvas.TabHitBoxes))
	for _, hb := range a.canvas.TabHitBoxes {
		spans = append(spans, tabSpan{hb.ID, hb.StartX, hb.EndX, hb.CloseX, hb.CloseEndX})
	}
	return spans
}

func tabSpanAt(spans []tabSpan, x int) (tabSpan, bool) {
	for _, s := range spans {
		if x >= s.startX && x <= s.endX {
			return s, true
		}
	}
	return tabSpan{}, false
}

// tabDropIndex is where a tab dragged to x belongs: past every tab whose
// middle it has crossed. The dragged tab's own span is skipped, so the
// result is an index into the list with the tab taken out, which is also
// where moveTab should put it.
func tabDropIndex(spans []tabSpan, draggedID, x int) int {
	idx := 0
	for _, s := range spans {
		if s.id == draggedID {
			continue
		}
		if x > (s.startX+s.endX)/2 {
			idx++
		}
	}
	return idx
}

// dividerCursorAt is the resize cursor for a point over a divider gap.
func (a *App) dividerCursorAt(x, y int) (platform.CursorType, bool) {
	t := a.activeTab()
	if t == nil || y < render.HeaderHeight {
		return platform.CursorDefault, false
	}
	d := t.dividerAt(a.contentRect(), a.charW, a.charH, x, y)
	if d == nil {
		return platform.CursorDefault, false
	}
	if d.node.dir == SplitVertical {
		return platform.CursorResizeLeft, true
	}
	return platform.CursorResizeTop, true
}

// paneOpsMousePress offers a left-button press to the drag machinery.
func (a *App) paneOpsMousePress(x, y int, state uint16) bool {
	drag := &a.ops().drag
	if drag.kind != dragNone {
		return true
	}
	if y < render.HeaderHeight {
		span, ok := tabSpanAt(a.tabSpans(), x)
		if !ok || (x >= span.closeX && x <= span.closeEndX) {
			return false // new-tab button, close cross, window drag: not ours
		}
		drag.reset()
		drag.kind, drag.tabID = dragTab, span.id
		drag.startX, drag.startY = x, y
		return true
	}
	t := a.activeTab()
	if t == nil {
		return false
	}
	if d := t.dividerAt(a.contentRect(), a.charW, a.charH, x, y); d != nil {
		drag.reset()
		drag.kind, drag.active, drag.divider = dragDivider, true, *d
		drag.startX, drag.startY = x, y
		return true
	}
	if state&(platform.ModCtrl|platform.ModShift|platform.ModAlt) == platform.ModCtrl|platform.ModShift {
		if p := paneAt(a.rects, x, y); p != nil && (len(t.panes()) > 1 || len(a.tabs) > 1) {
			drag.reset()
			drag.kind, drag.pane = dragPane, p
			drag.startX, drag.startY = x, y
			return true
		}
	}
	return false
}

// paneOpsMouseMotion offers pointer motion while a drag may be running.
// Motion with the button already up means the release happened outside the
// window: the drag is abandoned rather than following the pointer around.
func (a *App) paneOpsMouseMotion(x, y int, state uint16) bool {
	drag := &a.ops().drag
	if drag.kind != dragNone && state&platform.ButtonMask1 == 0 {
		drag.reset()
		return false
	}
	switch drag.kind {
	case dragNone:
		return false
	case dragDivider:
		ratio := dragRatio(drag.divider, a.charW, a.charH, x, y)
		if ratio != drag.divider.node.ratio {
			drag.divider.node.ratio = ratio
			a.relayout()
			a.triggerRedraw()
		}
		return true
	case dragTab:
		if !drag.active && !pastThreshold(drag, x, y) {
			return true
		}
		drag.active = true
		cur := a.tabIndexByID(drag.tabID)
		if cur < 0 {
			drag.reset()
			return true
		}
		// Live reorder: the tab bar itself is the feedback. The hit boxes
		// catch up on the next frame, and the midpoint rule is stable
		// under that, so the tab does not jitter.
		if want := tabDropIndex(a.tabSpans(), drag.tabID, x); want != cur {
			a.moveTab(cur, want)
		}
		return true
	case dragPane:
		if !drag.active && !pastThreshold(drag, x, y) {
			return true
		}
		drag.active = true
		a.updatePaneDrop(x, y)
		return true
	}
	return false
}

func pastThreshold(drag *dragState, x, y int) bool {
	return abs(x-drag.startX) > dragThreshold || abs(y-drag.startY) > dragThreshold
}

// updatePaneDrop works out what releasing at (x, y) would do, and says so
// in the header: there is no drag ghost, so the notice is the feedback.
func (a *App) updatePaneDrop(x, y int) {
	drag := &a.ops().drag
	drag.dropPane, drag.dropBreak, drag.dropTabIdx = nil, false, -1
	desc := ""
	src := a.paneTab[drag.pane]
	if y < render.HeaderHeight {
		if span, ok := tabSpanAt(a.tabSpans(), x); ok {
			if idx := a.tabIndexByID(span.id); idx >= 0 && a.tabs[idx] != src {
				drag.dropTabIdx = idx
				desc = "Drop: move pane into that tab"
			}
		} else if src != nil && len(src.panes()) > 1 {
			drag.dropBreak = true
			desc = "Drop: break pane out to a new tab"
		}
	} else if target := paneAt(a.rects, x, y); target != nil && target != drag.pane {
		drag.dropPane = target
		drag.dropDir, drag.dropBefore, drag.dropCenter = dropZone(a.rects[target], x, y)
		switch {
		case drag.dropCenter:
			desc = "Drop: swap panes"
		case drag.dropDir == SplitVertical && drag.dropBefore:
			desc = "Drop: split to the left"
		case drag.dropDir == SplitVertical:
			desc = "Drop: split to the right"
		case drag.dropBefore:
			desc = "Drop: split above"
		default:
			desc = "Drop: split below"
		}
	}
	if desc != drag.dropDesc {
		drag.dropDesc = desc
		if desc != "" {
			a.showNotice(desc)
		} else {
			a.triggerRedraw()
		}
	}
}

// paneOpsMouseRelease finishes a drag, applying the drop.
func (a *App) paneOpsMouseRelease(x, y int) bool {
	drag := &a.ops().drag
	kind, active := drag.kind, drag.active
	switch kind {
	case dragNone:
		return false
	case dragDivider:
		drag.reset()
		_, _ = a.sessionSaveNow()
		return true
	case dragTab:
		tabID := drag.tabID
		drag.reset()
		if !active {
			// It was a click, not a drag: switch as the header always did.
			if idx := a.tabIndexByID(tabID); idx >= 0 && idx != a.activeTabIdx {
				a.switchTab(idx)
			}
		}
		return true
	case dragPane:
		pane := drag.pane
		if !active {
			drag.reset()
			if pane != a.activePane() && a.paneTab[pane] == a.activeTab() {
				a.focusPane(pane)
			}
			return true
		}
		// Recompute at the release point: the pointer may have moved
		// since the last motion event.
		a.updatePaneDrop(x, y)
		dropPane, dropDir, dropBefore, dropCenter := drag.dropPane, drag.dropDir, drag.dropBefore, drag.dropCenter
		dropTabIdx, dropBreak := drag.dropTabIdx, drag.dropBreak
		if a.hudNotice == drag.dropDesc {
			a.hudNotice = ""
		}
		drag.reset()
		switch {
		case dropTabIdx >= 0:
			a.movePaneToTab(pane, dropTabIdx, SplitVertical, false)
		case dropBreak:
			a.breakPaneToTab(pane)
		case dropPane != nil && dropCenter:
			if t := a.paneTab[pane]; t != nil && t.swapPanes(pane, dropPane) {
				a.relayout()
				a.focusPane(pane)
			}
		case dropPane != nil:
			a.movePane(pane, dropPane, dropDir, dropBefore)
		}
		a.triggerRedraw()
		return true
	}
	return false
}

// handlePaneOpsKey runs the pane and tab management keys. It reports
// whether the key was one of them, so the caller can stop there. The
// chords are the bindable pane-op actions (zoom_pane, break_pane, ...)
// resolved through the App's keybindings, so a rebound or unbound action
// follows the user's config; the defaults are:
//
//	Ctrl+Shift+Z zoom pane        Ctrl+Shift+U reopen closed tab
//	Ctrl+Shift+B break pane out   Ctrl+Shift+J join previous tab as pane
//	Ctrl+Shift+L equalize panes   Ctrl+Shift+Q flip split direction
//	Ctrl+Shift+N/M rotate panes   Ctrl+Shift+S swap with next pane
//	Ctrl+Shift+,/. move tab       Ctrl+Alt+arrows resize pane
//	Ctrl+Shift+Alt+arrows swap pane with neighbour
//
// A chord bound to any other action is not consumed here; it falls
// through to that action's handler. Escape cancels a drag and is not
// bindable.
func (a *App) handlePaneOpsKey(keysym uint32, state uint16) bool {
	if keysym == 0xff1b && a.paneOpsDragActive() { // Escape
		a.cancelPaneOpsDrag()
		return true
	}
	name, ok := lookupBinding(a.keybindings(), keysym, state)
	if !ok {
		return false
	}
	return a.runPaneOpAction(name)
}
