package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Kouroxsh/Terrat/internal/pty"
)

// Pane and tab management beyond opening and closing: breaking a pane out
// to its own tab, joining a tab back in as a pane, moving panes and tabs
// around, zooming, swapping, rotating, equalising, and reopening a closed
// tab. The tree work lives in layout.go; this file keeps the App's tab
// list, pane registry and focus in step with it.
//
// The extra state these need (the closed-tab stack, an in-progress drag)
// has no field on App, so it sits in a side table keyed by the App. There
// is one App per process, so the table holds one entry; releasePaneOps
// drops it when the App closes.

// paneOps is the management state that belongs to the whole window.
type paneOps struct {
	closed []closedTab
	drag   dragState
}

var paneOpsByApp sync.Map // *App -> *paneOps

func (a *App) ops() *paneOps {
	ops, _ := paneOpsByApp.LoadOrStore(a, &paneOps{})
	return ops.(*paneOps)
}

// releasePaneOps forgets the App's management state. Call it from Close.
func (a *App) releasePaneOps() {
	paneOpsByApp.Delete(a)
}

// tabIndexOf is tabIndexByID for a tab pointer.
func (a *App) tabIndexOf(t *Tab) int {
	for i, tab := range a.tabs {
		if tab == t {
			return i
		}
	}
	return -1
}

// dropTabFromList takes t out of the tab list without closing its panes,
// keeping the active index on the same tab where it can.
func (a *App) dropTabFromList(t *Tab) {
	idx := a.tabIndexOf(t)
	if idx < 0 {
		return
	}
	active := a.activeTab()
	copy(a.tabs[idx:], a.tabs[idx+1:])
	a.tabs[len(a.tabs)-1] = nil
	a.tabs = a.tabs[:len(a.tabs)-1]
	if active != nil && active != t {
		a.activeTabIdx = a.tabIndexOf(active)
	} else if a.activeTabIdx >= len(a.tabs) {
		a.activeTabIdx = len(a.tabs) - 1
	}
	if a.activeTabIdx < 0 {
		a.activeTabIdx = 0
	}
}

// insertTab puts t at idx, clamped to the list, and returns where it landed.
func (a *App) insertTab(idx int, t *Tab) int {
	idx = min(max(idx, 0), len(a.tabs))
	a.tabs = append(a.tabs, nil)
	copy(a.tabs[idx+1:], a.tabs[idx:])
	a.tabs[idx] = t
	return idx
}

// moveTab reorders the tab list. The active tab stays active, wherever it
// ends up.
func (a *App) moveTab(from, to int) bool {
	if from < 0 || from >= len(a.tabs) || to < 0 || to >= len(a.tabs) || from == to {
		return false
	}
	active := a.activeTab()
	t := a.tabs[from]
	copy(a.tabs[from:], a.tabs[from+1:])
	copy(a.tabs[to+1:], a.tabs[to:])
	a.tabs[to] = t
	a.activeTabIdx = a.tabIndexOf(active)
	a.triggerRedraw()
	return true
}

// moveActiveTab shifts the active tab one place left or right.
func (a *App) moveActiveTab(delta int) bool {
	return a.moveTab(a.activeTabIdx, a.activeTabIdx+delta)
}

// breakPaneToTab moves p out of its tab into a new tab right after it, and
// switches there. The shell keeps running; nothing is restarted. A tab's
// only pane has nowhere to break out from.
func (a *App) breakPaneToTab(p *Pane) bool {
	src := a.paneTab[p]
	if src == nil || len(src.panes()) < 2 {
		return false
	}
	srcIdx := a.tabIndexOf(src)
	if !src.detach(p) {
		return false
	}
	t := newTab(a.nextTabID, p)
	a.nextTabID++
	a.paneTab[p] = t
	idx := a.insertTab(srcIdx+1, t)
	a.relayout()
	a.switchTab(idx)
	return true
}

// breakFocusedPaneToTab breaks the focused pane out to its own tab.
func (a *App) breakFocusedPaneToTab() bool {
	p := a.activePane()
	if p == nil {
		return false
	}
	if !a.breakPaneToTab(p) {
		a.showNotice("Only one pane in this tab")
		return false
	}
	return true
}

// joinTabAsPane grafts the tab at srcIdx beside the focused pane. Every
// pane of the joined tab survives, splits and all, and its focused pane
// takes the keyboard.
func (a *App) joinTabAsPane(srcIdx int, dir SplitDir) bool {
	dst := a.activeTab()
	if dst == nil || srcIdx < 0 || srcIdx >= len(a.tabs) || srcIdx == a.activeTabIdx {
		return false
	}
	src := a.tabs[srcIdx]
	if src.root == nil || dst.focused == nil {
		return false
	}
	rects, _ := layout(dst.root, a.contentRect(), a.charW, a.charH)
	if r, ok := rects[dst.focused]; ok && !canSplit(r, dir, a.charW, a.charH) {
		a.showNotice("Not enough room to join that tab")
		return false
	}
	panes := src.panes()
	focus := src.focused
	if !dst.graft(dir, src) {
		return false
	}
	for _, p := range panes {
		a.paneTab[p] = dst
	}
	a.dropTabFromList(src)
	a.relayout()
	a.focusPane(focus)
	return true
}

// joinPreviousTabAsPane joins the tab to the left, or the one to the right
// when there is none.
func (a *App) joinPreviousTabAsPane(dir SplitDir) bool {
	srcIdx := a.activeTabIdx - 1
	if srcIdx < 0 {
		srcIdx = a.activeTabIdx + 1
	}
	if srcIdx < 0 || srcIdx >= len(a.tabs) {
		a.showNotice("No other tab to join")
		return false
	}
	return a.joinTabAsPane(srcIdx, dir)
}

// movePaneToTab moves p into the tab at dstIdx, split beside that tab's
// focused pane, and switches there. If p was its tab's only pane, that tab
// goes away.
func (a *App) movePaneToTab(p *Pane, dstIdx int, dir SplitDir, before bool) bool {
	src := a.paneTab[p]
	if src == nil || dstIdx < 0 || dstIdx >= len(a.tabs) {
		return false
	}
	dst := a.tabs[dstIdx]
	if dst == src || dst.focused == nil {
		return false
	}
	// Room is judged on the destination's real splits, not a zoomed view.
	rects, _ := layout(dst.root, a.contentRect(), a.charW, a.charH)
	if r, ok := rects[dst.focused]; ok && !canSplit(r, dir, a.charW, a.charH) {
		a.showNotice("Not enough room in that tab")
		return false
	}
	if !src.detach(p) {
		return false
	}
	if src.root == nil {
		a.dropTabFromList(src)
	}
	if !dst.splitAt(dst.focused, dir, p, before) {
		// Unreachable while the checks above hold, but never lose a pane:
		// put it back as its own tab rather than dropping the shell.
		t := newTab(a.nextTabID, p)
		a.nextTabID++
		a.paneTab[p] = t
		a.insertTab(len(a.tabs), t)
		a.relayout()
		a.switchTab(len(a.tabs) - 1)
		return true
	}
	a.paneTab[p] = dst
	a.relayout()
	a.switchTab(a.tabIndexOf(dst))
	a.focusPane(p)
	return true
}

// movePane moves p beside target within their tab, the drop half of
// dragging a pane between splits.
func (a *App) movePane(p, target *Pane, dir SplitDir, before bool) bool {
	t := a.paneTab[p]
	if t == nil || t != a.paneTab[target] || p == target {
		return false
	}
	if !t.detach(p) {
		return false
	}
	if !t.splitAt(target, dir, p, before) {
		return false
	}
	a.relayout()
	if t == a.activeTab() {
		a.focusPane(p)
	} else {
		t.focused = p
		a.triggerRedraw()
	}
	return true
}

// togglePaneZoom zooms the focused pane to the full tab, or restores the
// splits. Hidden panes keep their size, so they are not resized twice.
func (a *App) togglePaneZoom() bool {
	t := a.activeTab()
	if t == nil || !t.toggleZoom() {
		a.showNotice("Only one pane in this tab")
		return false
	}
	a.relayout()
	a.triggerRedraw()
	return true
}

// equalizePanes makes every pane of the active tab the same size.
func (a *App) equalizePanes() bool {
	t := a.activeTab()
	if t == nil || len(t.panes()) < 2 {
		return false
	}
	t.equalize()
	a.relayout()
	a.triggerRedraw()
	return true
}

// swapFocused swaps the focused pane with its neighbour in dir; focus
// follows the pane.
func (a *App) swapFocused(dir FocusDir) bool {
	t := a.activeTab()
	p := a.activePane()
	if t == nil || p == nil {
		return false
	}
	n := neighbour(a.rects, p, dir)
	if n == nil || !t.swapPanes(p, n) {
		return false
	}
	a.relayout()
	a.syncActiveGeometry()
	a.triggerRedraw()
	return true
}

// swapFocusedWithNext swaps the focused pane with the next one in layout
// order, wrapping at the end.
func (a *App) swapFocusedWithNext() bool {
	t := a.activeTab()
	p := a.activePane()
	if t == nil || p == nil {
		return false
	}
	panes := t.panes()
	for i, pane := range panes {
		if pane == p {
			if !t.swapPanes(p, panes[(i+1)%len(panes)]) {
				return false
			}
			a.relayout()
			a.syncActiveGeometry()
			a.triggerRedraw()
			return true
		}
	}
	return false
}

// rotatePanes cycles the active tab's panes through their places.
func (a *App) rotatePanes(forward bool) bool {
	t := a.activeTab()
	if t == nil || !t.rotatePanes(forward) {
		return false
	}
	a.relayout()
	a.syncActiveGeometry()
	a.triggerRedraw()
	return true
}

// toggleFocusedSplit flips the focused pane's split between side-by-side
// and stacked.
func (a *App) toggleFocusedSplit() bool {
	t := a.activeTab()
	p := a.activePane()
	if t == nil || p == nil || !t.toggleSplitDir(p) {
		return false
	}
	a.relayout()
	a.triggerRedraw()
	return true
}

// resizeFocusedPane grows or shrinks the focused pane by cells: Right and
// Down grow it, Left and Up shrink it.
func (a *App) resizeFocusedPane(dir FocusDir, cells int) bool {
	t := a.activeTab()
	p := a.activePane()
	if t == nil || p == nil {
		return false
	}
	if !t.resizePane(p, dir, cells, a.contentRect(), a.charW, a.charH) {
		return false
	}
	a.relayout()
	a.triggerRedraw()
	return true
}

// closedNode is one node of a closed tab's tree, kept so the tab can be
// reopened where it was: each leaf remembers its working directory and
// shell. Like a saved layout it holds no command, environment or output,
// and it never leaves memory.
type closedNode struct {
	dir, shell string
	split      SplitDir
	ratio      float64
	focus      bool
	a, b       *closedNode
}

type closedTab struct {
	root  *closedNode
	index int
	tabID int
}

// maxClosedTabs bounds the reopen stack.
const maxClosedTabs = 20

func snapshotClosed(n *node, focus *Pane) *closedNode {
	if n == nil {
		return nil
	}
	if n.pane != nil {
		c := &closedNode{focus: n.pane == focus, dir: n.pane.knownCwd()}
		if n.pane.PTY != nil {
			c.shell = n.pane.PTY.ShellName()
		}
		return c
	}
	return &closedNode{
		split: n.dir,
		ratio: n.ratio,
		a:     snapshotClosed(n.first, focus),
		b:     snapshotClosed(n.second, focus),
	}
}

// recordClosedTab remembers t so it can be reopened. Call it before the
// tab's panes are closed, while their working directories still exist.
// Recording the same tab twice in a row is a no-op, so both close paths
// (closing a tab, closing its last pane) can call it safely.
func (a *App) recordClosedTab(t *Tab, idx int) {
	if t == nil || t.root == nil {
		return
	}
	ops := a.ops()
	if n := len(ops.closed); n > 0 && ops.closed[n-1].tabID == t.ID {
		return
	}
	ops.closed = append(ops.closed, closedTab{root: snapshotClosed(t.root, t.focused), index: idx, tabID: t.ID})
	if len(ops.closed) > maxClosedTabs {
		ops.closed = append([]closedTab(nil), ops.closed[len(ops.closed)-maxClosedTabs:]...)
	}
}

// knownShells are the shells a reopened pane may restart by name. Anything
// else that was running (an editor, a build, sleep) is not restarted: the
// pane comes back as a plain shell in the same directory.
var knownShells = map[string]bool{
	"bash": true, "zsh": true, "fish": true, "sh": true, "dash": true,
	"ksh": true, "mksh": true, "tcsh": true, "csh": true, "nu": true,
	"elvish": true, "xonsh": true, "pwsh": true, "powershell": true,
}

// reopenCmd is the command a reopened pane should run: nothing for the
// default shell, so its configured arguments apply, and the shell's own
// name when the pane was running a different known shell.
func reopenCmd(shell, defaultShell string) []string {
	name := strings.ToLower(filepath.Base(strings.TrimSpace(shell)))
	if name == "" || name == "." || !knownShells[name] {
		return nil
	}
	if name == pty.ExtractShellName(defaultShell) {
		return nil
	}
	return []string{name}
}

// reopenClosedTab brings back the most recently closed tab at its old
// place in the tab bar, with its splits, ratios, working directories and
// shells. The shells are new; whatever was running in them is gone.
func (a *App) reopenClosedTab() bool {
	ops := a.ops()
	if len(ops.closed) == 0 {
		a.showNotice("No closed tab to reopen")
		return false
	}
	closed := ops.closed[len(ops.closed)-1]

	t := &Tab{ID: a.nextTabID}
	a.nextTabID++
	defaultShell := ""
	if parts := pty.ResolveUnixShell(pty.GetDefaultShell()); len(parts) > 0 {
		defaultShell = parts[0]
	}
	var created []*Pane
	var build func(*closedNode, *node) (*node, error)
	build = func(c *closedNode, parent *node) (*node, error) {
		n := &node{parent: parent, dir: c.split, ratio: c.ratio}
		if c.a == nil {
			cmd := reopenCmd(c.shell, defaultShell)
			if len(cmd) > 0 {
				if _, err := exec.LookPath(cmd[0]); err != nil {
					cmd = nil
				}
			}
			p, err := a.createPane(a.contentRect(), c.dir, cmd...)
			if err != nil {
				return nil, err
			}
			created = append(created, p)
			a.paneTab[p] = t
			n.pane = p
			if t.focused == nil || c.focus {
				t.focused = p
			}
			return n, nil
		}
		var err error
		if n.first, err = build(c.a, n); err != nil {
			return nil, err
		}
		n.second, err = build(c.b, n)
		return n, err
	}
	root, err := build(closed.root, nil)
	if err != nil {
		for _, p := range created {
			p.Close()
			delete(a.paneTab, p)
			delete(a.paneByID, p.ID)
		}
		a.showNotice("Couldn't reopen that tab")
		return false
	}
	ops.closed = ops.closed[:len(ops.closed)-1]
	t.root = root
	idx := a.insertTab(closed.index, t)
	a.relayout()
	a.switchTab(idx)
	return true
}
