package app

import (
	"testing"

	"github.com/Kouroxsh/Terrat/internal/platform"
)

func TestTabDropIndex(t *testing.T) {
	spans := []tabSpan{
		{id: 1, startX: 0, endX: 100},
		{id: 2, startX: 100, endX: 200},
		{id: 3, startX: 200, endX: 300},
	}
	cases := []struct {
		dragged, x, want int
	}{
		{1, 10, 0},   // still over itself
		{1, 160, 1},  // past tab 2's middle
		{1, 260, 2},  // past tab 3's middle: last
		{3, 10, 0},   // dragged to the front
		{3, 140, 1},  // between 1 and 2
		{2, 290, 2},  // middle tab to the end
		{2, -50, 0},  // off the left edge
		{2, 1000, 2}, // off the right edge
	}
	for _, tc := range cases {
		if got := tabDropIndex(spans, tc.dragged, tc.x); got != tc.want {
			t.Errorf("tabDropIndex(drag %d to %d) = %d, want %d", tc.dragged, tc.x, got, tc.want)
		}
	}
}

func TestDividerDragResizesSplit(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	second := a.splitOrFail(t, SplitVertical)
	gapX := a.rects[first].X + a.rects[first].W + paneGap/2
	gapY := a.rects[first].Y + 40

	if a.paneOpsMousePress(a.rects[first].X+10, gapY, 0) {
		t.Fatal("a plain press inside a pane is selection, not a drag")
	}
	if !a.paneOpsMousePress(gapX, gapY, 0) {
		t.Fatal("press in the divider gap should start a resize")
	}
	if !a.paneOpsDragActive() {
		t.Fatal("divider drag not active")
	}
	before := a.rects[first].W
	if !a.paneOpsMouseMotion(gapX+10*a.charW, gapY, platform.ButtonMask1) {
		t.Fatal("motion during divider drag not consumed")
	}
	if a.rects[first].W <= before || a.rects[second].W >= a.rects[first].W {
		t.Fatalf("divider drag did not widen the first pane: %d vs %d",
			a.rects[first].W, a.rects[second].W)
	}
	if a.activeTab().root.ratio <= 0.5 {
		t.Fatalf("ratio %v, want over half", a.activeTab().root.ratio)
	}
	if !a.paneOpsMouseRelease(gapX+10*a.charW, gapY) || a.paneOpsDragActive() {
		t.Fatal("release should end the drag")
	}
	if a.paneOpsMouseMotion(gapX, gapY, platform.ButtonMask1) {
		t.Fatal("motion with no drag should not be consumed")
	}
	// The cursor over the gap is a resize cursor.
	if cur, ok := a.dividerCursorAt(a.rects[first].X+a.rects[first].W+paneGap/2, gapY); !ok || cur != platform.CursorResizeLeft {
		t.Fatalf("divider cursor = %v, %v", cur, ok)
	}
}

func TestTabDragReordersAndClickSwitches(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	for i := 0; i < 2; i++ {
		if err := a.openTab("", "sleep", "60"); err != nil {
			t.Fatal(err)
		}
	}
	a.switchTab(0)
	a.composeScreen(false) // lays out the tab bar hit boxes
	spans := a.tabSpans()
	if len(spans) != 3 {
		t.Fatalf("tab spans %d, want 3", len(spans))
	}
	firstID := a.tabs[0].ID

	// Press on the first tab and drag it past the last tab's middle.
	startX := (spans[0].startX + spans[0].closeX) / 2
	endX := (spans[2].startX+spans[2].endX)/2 + 5
	if !a.paneOpsMousePress(startX, 10, 0) {
		t.Fatal("press on a tab should start a possible drag")
	}
	if !a.paneOpsMouseMotion(endX, 10, platform.ButtonMask1) {
		t.Fatal("tab drag motion not consumed")
	}
	if a.tabs[2].ID != firstID {
		t.Fatalf("dragged tab ended at index %d, want last", a.tabIndexByID(firstID))
	}
	if !a.paneOpsMouseRelease(endX, 10) {
		t.Fatal("release not consumed")
	}
	if a.activeTab().ID != firstID {
		t.Fatal("the dragged tab was active and should stay active")
	}

	// A press and release without moving is a click: it switches tabs.
	a.composeScreen(false)
	spans = a.tabSpans()
	other := spans[0]
	clickX := (other.startX + other.closeX) / 2
	if !a.paneOpsMousePress(clickX, 10, 0) || !a.paneOpsMouseRelease(clickX, 10) {
		t.Fatal("tab click not consumed")
	}
	if a.activeTab().ID != other.id {
		t.Fatal("tab click did not switch")
	}

	// The close cross and empty header are not drag starts.
	a.composeScreen(false)
	spans = a.tabSpans()
	if a.paneOpsMousePress(spans[0].closeX+1, 10, 0) {
		t.Fatal("press on the close cross belongs to the existing handler")
	}
	if a.paneOpsMousePress(1100, 10, 0) {
		t.Fatal("press on empty header belongs to window dragging")
	}
}

func TestPaneDragSwapAndSplit(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	second := a.splitOrFail(t, SplitVertical)
	ctrlShift := uint16(platform.ModCtrl | platform.ModShift)
	centre := func(p *Pane) (int, int) {
		r := a.rects[p]
		return r.X + r.W/2, r.Y + r.H/2
	}

	// Drag the first pane onto the middle of the second: they swap.
	x, y := centre(first)
	if !a.paneOpsMousePress(x, y, ctrlShift) {
		t.Fatal("Ctrl+Shift+press on a pane should start a pane drag")
	}
	x, y = centre(second)
	a.paneOpsMouseMotion(x, y, platform.ButtonMask1)
	if a.hudNotice == "" {
		t.Fatal("pane drag should say what dropping would do")
	}
	a.paneOpsMouseRelease(x, y)
	if got := a.activeTab().panes(); got[0] != second || got[1] != first {
		t.Fatalf("after swap drop: %v", paneIDs(got))
	}
	if a.activePane() != first {
		t.Fatal("focus should follow the dragged pane")
	}

	// Drag it onto the bottom edge of the other pane: it splits below.
	x, y = centre(first)
	a.paneOpsMousePress(x, y, ctrlShift)
	r := a.rects[second]
	a.paneOpsMouseMotion(r.X+r.W/2, r.Y+r.H-5, platform.ButtonMask1)
	a.paneOpsMouseRelease(r.X+r.W/2, r.Y+r.H-5)
	if got := a.activeTab().panes(); len(got) != 2 || got[0] != second || got[1] != first {
		t.Fatalf("after split drop: %v", paneIDs(got))
	}
	if a.activeTab().root.dir != SplitHorizontal {
		t.Fatal("dropping on the bottom edge should stack the panes")
	}

	// A Ctrl+Shift+click that does not move just focuses the pane.
	x, y = centre(second)
	a.paneOpsMousePress(x, y, ctrlShift)
	a.paneOpsMouseRelease(x, y)
	if a.activePane() != second {
		t.Fatal("click should focus the pane")
	}
	if len(a.activeTab().panes()) != 2 {
		t.Fatal("click changed the tree")
	}
}

func TestPaneDragToTabAndBreakOut(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	second := a.splitOrFail(t, SplitVertical)
	if err := a.openTab("", "sleep", "60"); err != nil {
		t.Fatal(err)
	}
	other := a.activePane()
	a.switchTab(0)
	a.composeScreen(false)
	spans := a.tabSpans()
	ctrlShift := uint16(platform.ModCtrl | platform.ModShift)

	// Drag the second pane onto the other tab in the header.
	r := a.rects[second]
	a.paneOpsMousePress(r.X+r.W/2, r.Y+r.H/2, ctrlShift)
	dropX := (spans[1].startX + spans[1].endX) / 2
	a.paneOpsMouseMotion(dropX, 10, platform.ButtonMask1)
	a.paneOpsMouseRelease(dropX, 10)
	if len(a.tabs) != 2 || len(a.tabs[0].panes()) != 1 || len(a.tabs[1].panes()) != 2 {
		t.Fatal("pane was not moved into the other tab")
	}
	if a.activeTabIdx != 1 || a.activePane() != second || a.paneTab[second] != a.tabs[1] {
		t.Fatal("moved pane should be focused in its new tab")
	}
	if a.tabs[0].focused != first || a.tabs[1].panes()[0] != other {
		t.Fatal("other panes disturbed")
	}

	// Drag it onto empty header: it breaks out to a new tab.
	a.composeScreen(false)
	r = a.rects[second]
	a.paneOpsMousePress(r.X+r.W/2, r.Y+r.H/2, ctrlShift)
	a.paneOpsMouseMotion(1100, 10, platform.ButtonMask1)
	a.paneOpsMouseRelease(1100, 10)
	if len(a.tabs) != 3 || a.activePane() != second || len(a.activeTab().panes()) != 1 {
		t.Fatalf("break-out drop failed: %d tabs", len(a.tabs))
	}

	// Escape cancels a drag without moving anything.
	a.switchTab(0)
	a.splitOrFail(t, SplitVertical)
	p := a.activePane()
	r = a.rects[p]
	a.paneOpsMousePress(r.X+r.W/2, r.Y+r.H/2, ctrlShift)
	a.paneOpsMouseMotion(1100, 10, platform.ButtonMask1)
	if !a.handlePaneOpsKey(0xff1b, 0) || a.paneOpsDragActive() {
		t.Fatal("Escape should cancel the drag")
	}
	if a.paneOpsMouseRelease(1100, 10) {
		t.Fatal("release after cancel should not be consumed")
	}
	if len(a.tabs) != 3 {
		t.Fatal("cancelled drag changed the tabs")
	}
}
