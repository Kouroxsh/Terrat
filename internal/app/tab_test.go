package app

import (
	"testing"

	"github.com/Kouroxsh/Terrat/internal/platform"
)

func TestBreakPaneToTabKeepsShell(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	second := a.splitOrFail(t, SplitVertical)

	if !a.breakPaneToTab(second) {
		t.Fatal("break refused")
	}
	if len(a.tabs) != 2 || a.activeTabIdx != 1 || a.activePane() != second {
		t.Fatalf("tabs %d active %d", len(a.tabs), a.activeTabIdx)
	}
	if a.paneTab[second] != a.tabs[1] || a.paneTab[first] != a.tabs[0] {
		t.Fatal("pane registry not updated")
	}
	if len(a.tabs[0].panes()) != 1 || a.tabs[0].focused != first {
		t.Fatal("source tab not left with the first pane focused")
	}
	if _, ok := a.paneByID[second.ID]; !ok {
		t.Fatal("broken-out pane was closed instead of moved")
	}
	// A lone pane cannot break out.
	if a.breakPaneToTab(second) {
		t.Fatal("breaking a tab's only pane should fail")
	}
	if len(a.tabs) != 2 {
		t.Fatal("failed break changed the tab list")
	}
}

func TestJoinTabAsPaneKeepsEveryPane(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	if err := a.openTab("", "sleep", "60"); err != nil {
		t.Fatal(err)
	}
	joined := a.activePane()
	joinedSecond := a.splitOrFail(t, SplitHorizontal)
	a.switchTab(0)

	if !a.joinTabAsPane(1, SplitVertical) {
		t.Fatal("join refused")
	}
	if len(a.tabs) != 1 {
		t.Fatalf("tabs %d, want 1", len(a.tabs))
	}
	panes := a.tabs[0].panes()
	if len(panes) != 3 || panes[0] != first || panes[1] != joined || panes[2] != joinedSecond {
		t.Fatalf("panes after join: %v", paneIDs(panes))
	}
	for _, p := range panes {
		if a.paneTab[p] != a.tabs[0] {
			t.Fatalf("pane %d still registered to the joined tab", p.ID)
		}
	}
	if a.activePane() != joinedSecond {
		t.Fatal("the joined tab's focused pane should take the keyboard")
	}
	if a.joinTabAsPane(0, SplitVertical) {
		t.Fatal("a tab cannot join itself")
	}
}

func TestMovePaneToTab(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	second := a.splitOrFail(t, SplitVertical)
	if err := a.openTab("", "sleep", "60"); err != nil {
		t.Fatal(err)
	}
	other := a.activePane()
	a.switchTab(0)

	if !a.movePaneToTab(second, 1, SplitHorizontal, false) {
		t.Fatal("move refused")
	}
	if len(a.tabs) != 2 || len(a.tabs[0].panes()) != 1 || len(a.tabs[1].panes()) != 2 {
		t.Fatalf("tab shapes wrong: %d tabs", len(a.tabs))
	}
	if a.activeTabIdx != 1 || a.activePane() != second || a.paneTab[second] != a.tabs[1] {
		t.Fatal("moved pane should be focused in its new tab")
	}
	if a.tabs[0].focused != first || a.tabs[1].panes()[0] != other {
		t.Fatal("other panes disturbed")
	}

	// Moving a tab's only pane removes the empty tab.
	if !a.movePaneToTab(first, 1, SplitVertical, true) {
		t.Fatal("move of only pane refused")
	}
	if len(a.tabs) != 1 || len(a.tabs[0].panes()) != 3 {
		t.Fatalf("tabs %d panes %d", len(a.tabs), len(a.tabs[0].panes()))
	}
	panes := a.tabs[0].panes()
	if panes[1] != first || panes[2] != second {
		t.Fatalf("before=true should put the pane before its split partner: %v", paneIDs(panes))
	}
}

func TestMoveTabReordersAndKeepsActive(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	for i := 0; i < 2; i++ {
		if err := a.openTab("", "sleep", "60"); err != nil {
			t.Fatal(err)
		}
	}
	ids := []int{a.tabs[0].ID, a.tabs[1].ID, a.tabs[2].ID}
	a.switchTab(1)
	if !a.moveTab(0, 2) {
		t.Fatal("moveTab refused")
	}
	if a.tabs[0].ID != ids[1] || a.tabs[1].ID != ids[2] || a.tabs[2].ID != ids[0] {
		t.Fatalf("order %d %d %d", a.tabs[0].ID, a.tabs[1].ID, a.tabs[2].ID)
	}
	if a.activeTabIdx != 0 {
		t.Fatalf("active index %d, want 0 (same tab)", a.activeTabIdx)
	}
	if !a.moveActiveTab(1) || a.activeTabIdx != 1 || a.tabs[1].ID != ids[1] {
		t.Fatal("moveActiveTab did not carry the active tab right")
	}
	if a.moveTab(1, 1) || a.moveTab(-1, 0) || a.moveTab(0, 3) {
		t.Fatal("out-of-range moves should fail")
	}
	a.switchTab(2)
	if a.moveActiveTab(1) {
		t.Fatal("the last tab cannot move right")
	}
}

func TestReopenClosedTabRestoresTreeAndCwd(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	dir := t.TempDir()
	if err := a.openTab(dir, "sleep", "60"); err != nil {
		t.Fatal(err)
	}
	second := a.splitOrFail(t, SplitVertical)
	_ = second
	a.activeTab().root.ratio = 0.3
	closedIdx := a.activeTabIdx
	closed := a.activeTab()

	a.recordClosedTab(closed, closedIdx)
	a.recordClosedTab(closed, closedIdx) // second close path: no duplicate
	if got := len(a.ops().closed); got != 1 {
		t.Fatalf("closed stack %d, want 1", got)
	}
	a.closeTab(closedIdx)
	if len(a.tabs) != 1 {
		t.Fatalf("tabs %d after close", len(a.tabs))
	}

	if !a.reopenClosedTab() {
		t.Fatal("reopen refused")
	}
	if len(a.tabs) != 2 || a.activeTabIdx != closedIdx {
		t.Fatalf("tabs %d active %d, want reopened at %d", len(a.tabs), a.activeTabIdx, closedIdx)
	}
	tab := a.activeTab()
	if len(tab.panes()) != 2 {
		t.Fatalf("reopened panes %d, want 2", len(tab.panes()))
	}
	if tab.root.dir != SplitVertical || tab.root.ratio != 0.3 {
		t.Fatalf("reopened split %v ratio %v", tab.root.dir, tab.root.ratio)
	}
	// The first pane was sleeping in dir; it comes back as a shell there.
	// sleep is not a shell, so it is not restarted.
	p := tab.panes()[0]
	if cwd := p.PTY.GetCwd(); cwd != dir {
		t.Fatalf("reopened cwd %q, want %q", cwd, dir)
	}
	if !knownShells[p.PTY.ShellName()] {
		t.Fatalf("reopened shell %q, want a real shell", p.PTY.ShellName())
	}
	if a.reopenClosedTab() {
		t.Fatal("reopening with an empty stack should fail")
	}
}

func TestClosedStackIsBounded(t *testing.T) {
	a := &App{}
	for i := 1; i <= maxClosedTabs+5; i++ {
		a.recordClosedTab(newTab(i, &Pane{ID: i}), 0)
	}
	closed := a.ops().closed
	if len(closed) != maxClosedTabs {
		t.Fatalf("stack %d, want %d", len(closed), maxClosedTabs)
	}
	if closed[0].tabID != 6 || closed[len(closed)-1].tabID != maxClosedTabs+5 {
		t.Fatal("oldest entries should be dropped first")
	}
	a.releasePaneOps()
	if len(a.ops().closed) != 0 {
		t.Fatal("releasePaneOps should forget the stack")
	}
	a.releasePaneOps()
}

func TestReopenCmd(t *testing.T) {
	cases := []struct {
		shell, def string
		want       string
	}{
		{"bash", "/bin/bash", ""},        // default shell: configured args apply
		{"zsh", "/bin/bash", "zsh"},      // a different known shell restarts
		{"fish", "/usr/bin/fish", ""},    // default, however it is spelled
		{"sleep", "/bin/bash", ""},       // not a shell: never restarted
		{"vim", "/bin/bash", ""},         // ditto
		{"", "/bin/bash", ""},            // unknown
		{"/bin/zsh", "/bin/bash", "zsh"}, // paths reduce to the name
	}
	for _, tc := range cases {
		cmd := reopenCmd(tc.shell, tc.def)
		got := ""
		if len(cmd) > 0 {
			got = cmd[0]
		}
		if got != tc.want {
			t.Errorf("reopenCmd(%q, %q) = %q, want %q", tc.shell, tc.def, got, tc.want)
		}
	}
}

func TestZoomEqualizeSwapRotateWrappers(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	if a.togglePaneZoom() {
		t.Fatal("zoom with one pane should fail")
	}
	first := a.activePane()
	second := a.splitOrFail(t, SplitVertical)

	if !a.togglePaneZoom() || a.activeTab().zoomed != second {
		t.Fatal("zoom wrapper failed")
	}
	if got := a.activeTab().visiblePanes(); len(got) != 1 || got[0] != second {
		t.Fatal("visible panes while zoomed wrong")
	}
	if !a.togglePaneZoom() || a.activeTab().zoomed != nil {
		t.Fatal("unzoom wrapper failed")
	}

	// Resize, then equalize back.
	if !a.resizeFocusedPane(FocusRight, 10) {
		t.Fatal("resize wrapper refused")
	}
	if a.rects[second].W <= a.rects[first].W {
		t.Fatal("focused pane did not grow")
	}
	if !a.equalizePanes() {
		t.Fatal("equalize wrapper refused")
	}
	if diff := a.rects[first].W - a.rects[second].W; diff > a.charW || diff < -a.charW {
		t.Fatalf("equalized widths %d and %d", a.rects[first].W, a.rects[second].W)
	}

	if !a.swapFocused(FocusLeft) {
		t.Fatal("swap wrapper refused")
	}
	if a.activeTab().panes()[0] != second || a.activePane() != second {
		t.Fatal("swap should move the focused pane left, keeping focus")
	}
	if a.gridStartX != a.rects[second].X {
		t.Fatal("active geometry did not follow the swapped pane")
	}
	if !a.rotatePanes(true) || a.activeTab().panes()[0] != first {
		t.Fatal("rotate wrapper failed")
	}
	if !a.toggleFocusedSplit() || a.activeTab().root.dir != SplitHorizontal {
		t.Fatal("toggle split wrapper failed")
	}
}

func TestPaneOpsKeys(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	a.splitOrFail(t, SplitVertical)
	ctrlShift := uint16(platform.ModCtrl | platform.ModShift)

	if a.handlePaneOpsKey('z', 0) {
		t.Fatal("plain z is typing, not a management key")
	}
	if a.handlePaneOpsKey('e', ctrlShift) {
		t.Fatal("Ctrl+Shift+E already means split; not ours")
	}
	if !a.handlePaneOpsKey('z', ctrlShift) || a.activeTab().zoomed == nil {
		t.Fatal("Ctrl+Shift+Z should zoom")
	}
	if !a.handlePaneOpsKey('Z', ctrlShift) || a.activeTab().zoomed != nil {
		t.Fatal("Ctrl+Shift+Z should unzoom")
	}
	if !a.handlePaneOpsKey('b', ctrlShift) || len(a.tabs) != 2 {
		t.Fatal("Ctrl+Shift+B should break the pane out")
	}
	if !a.handlePaneOpsKey('j', ctrlShift) || len(a.tabs) != 1 || len(a.activeTab().panes()) != 2 {
		t.Fatal("Ctrl+Shift+J should join the previous tab back")
	}
	// Resize and swap arrows.
	before := a.rects[a.activePane()].W
	if !a.handlePaneOpsKey(0xff53, platform.ModCtrl|platform.ModAlt) {
		t.Fatal("Ctrl+Alt+Right should resize")
	}
	if a.rects[a.activePane()].W <= before {
		t.Fatal("pane did not grow")
	}
	focused := a.activePane()
	if !a.handlePaneOpsKey(0xff51, ctrlShift|platform.ModAlt) {
		t.Fatal("Ctrl+Shift+Alt+Left should swap")
	}
	if a.activeTab().panes()[0] != focused {
		t.Fatal("swap arrow did not move the focused pane")
	}
	// Reopen with nothing closed is consumed but does nothing.
	if !a.handlePaneOpsKey('u', ctrlShift) {
		t.Fatal("Ctrl+Shift+U should be consumed")
	}
	// Tab move keys.
	if err := a.openTab("", "sleep", "60"); err != nil {
		t.Fatal(err)
	}
	activeID := a.activeTab().ID
	if !a.handlePaneOpsKey('<', ctrlShift) || a.activeTabIdx != 0 || a.activeTab().ID != activeID {
		t.Fatal("Ctrl+Shift+, should move the active tab left")
	}
}

func TestKnownCwdSurvivesShellExit(t *testing.T) {
	p := &Pane{lastCwd: "/tmp"}
	if p.knownCwd() != "/tmp" {
		t.Fatal("knownCwd should fall back to the last seen directory")
	}
	p.noteCwd("")
	if p.knownCwd() != "/tmp" {
		t.Fatal("an empty sighting must not forget the directory")
	}
	p.noteCwd("/var")
	if p.knownCwd() != "/var" {
		t.Fatal("noteCwd did not update")
	}
}
