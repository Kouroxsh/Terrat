package app

import "math"

// SplitDir says how a split node divides its area.
type SplitDir int

const (
	// SplitVertical puts the two children side by side (a vertical divider).
	SplitVertical SplitDir = iota
	// SplitHorizontal stacks the two children (a horizontal divider).
	SplitHorizontal
)

// FocusDir is a direction for moving focus between panes.
type FocusDir int

const (
	FocusLeft FocusDir = iota
	FocusRight
	FocusUp
	FocusDown
)

const (
	// paneGap is the space in pixels between two panes; the divider line is
	// drawn in its middle.
	paneGap = 16
	// minPaneCols and minPaneRows are the smallest pane a split may produce.
	minPaneCols = 10
	minPaneRows = 3
)

// Rect is a rectangle in window pixels.
type Rect struct{ X, Y, W, H int }

func (r Rect) contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// node is one node of a tab's layout tree: a leaf holding a pane, or a split
// with exactly two children.
type node struct {
	pane *Pane
	dir  SplitDir
	// ratio is the share of the split area (minus the gap) given to the
	// first child. Zero means an even split; layout clamps it so both
	// children keep their minimum size whenever the area allows.
	ratio         float64
	first, second *node
	parent        *node
}

// leaves returns the leaf nodes of the subtree in layout order.
func (n *node) leaves() []*node {
	var out []*node
	var walk func(*node)
	walk = func(n *node) {
		if n == nil {
			return
		}
		if n.pane != nil {
			out = append(out, n)
			return
		}
		walk(n.first)
		walk(n.second)
	}
	walk(n)
	return out
}

func (n *node) firstLeaf() *node {
	for n.pane == nil {
		n = n.first
	}
	return n
}

func (n *node) lastLeaf() *node {
	for n.pane == nil {
		n = n.second
	}
	return n
}

// Tab is one tab of the window: a tree of panes and the pane that has focus.
type Tab struct {
	ID      int
	root    *node
	focused *Pane
	// zoomed, when set, is the one pane shown at the full tab size. The
	// tree underneath is untouched, so unzooming restores every split.
	// It is the focused pane: anything that moves focus elsewhere, splits
	// or restructures the tree clears it.
	zoomed  *Pane
	HasBell bool
}

func newTab(id int, p *Pane) *Tab {
	return &Tab{ID: id, root: &node{pane: p}, focused: p}
}

// Title is the title of the focused pane.
func (t *Tab) Title() string {
	if t.focused == nil {
		return ""
	}
	if t.focused.remote.dest != "" {
		return t.focused.remote.label
	}
	return t.focused.Title
}

// panes returns the tab's panes in layout order (left/top first).
func (t *Tab) panes() []*Pane {
	var out []*Pane
	var walk func(n *node)
	walk = func(n *node) {
		if n == nil {
			return
		}
		if n.pane != nil {
			out = append(out, n.pane)
			return
		}
		walk(n.first)
		walk(n.second)
	}
	walk(t.root)
	return out
}

func (t *Tab) leafOf(p *Pane) *node {
	var found *node
	var walk func(n *node)
	walk = func(n *node) {
		if n == nil || found != nil {
			return
		}
		if n.pane == p {
			found = n
			return
		}
		walk(n.first)
		walk(n.second)
	}
	walk(t.root)
	return found
}

// split puts newPane next to the focused pane, in the second (right or
// bottom) half, and focuses it.
func (t *Tab) split(dir SplitDir, newPane *Pane) bool {
	if !t.splitAt(t.focused, dir, newPane, false) {
		return false
	}
	t.focused = newPane
	return true
}

// splitAt puts p beside target: before it (left or top) or after it. It
// refuses a pane that is already in the tree, so a pane can never end up
// in two places at once.
func (t *Tab) splitAt(target *Pane, dir SplitDir, p *Pane, before bool) bool {
	leaf := t.leafOf(target)
	if leaf == nil || p == nil || t.leafOf(p) != nil {
		return false
	}
	old := &node{pane: leaf.pane, parent: leaf}
	added := &node{pane: p, parent: leaf}
	leaf.pane = nil
	leaf.dir = dir
	leaf.ratio = 0
	if before {
		leaf.first, leaf.second = added, old
	} else {
		leaf.first, leaf.second = old, added
	}
	t.zoomed = nil
	return true
}

// graft hangs other's whole tree beside the focused pane, so joining a tab
// as a pane keeps every one of its panes and splits. Other is left empty.
func (t *Tab) graft(dir SplitDir, other *Tab) bool {
	leaf := t.leafOf(t.focused)
	if leaf == nil || other == nil || other == t || other.root == nil {
		return false
	}
	old := &node{pane: leaf.pane, parent: leaf}
	other.root.parent = leaf
	leaf.pane = nil
	leaf.dir = dir
	leaf.ratio = 0
	leaf.first, leaf.second = old, other.root
	other.root, other.focused, other.zoomed = nil, nil, nil
	t.zoomed = nil
	return true
}

// detach takes p out of the tree without closing it, for moving it to
// another tab or another split. It reports whether p was in the tab.
func (t *Tab) detach(p *Pane) bool {
	if t.leafOf(p) == nil {
		return false
	}
	t.remove(p)
	return true
}

// swapPanes exchanges the positions of two panes. Focus stays on the same
// pane, so the keyboard follows it to its new place.
func (t *Tab) swapPanes(p, q *Pane) bool {
	lp, lq := t.leafOf(p), t.leafOf(q)
	if lp == nil || lq == nil || lp == lq {
		return false
	}
	lp.pane, lq.pane = q, p
	return true
}

// rotatePanes moves every pane one place along the layout order, the last
// wrapping to the first (or the reverse). Focus stays on the same pane.
func (t *Tab) rotatePanes(forward bool) bool {
	leaves := t.root.leaves()
	if len(leaves) < 2 {
		return false
	}
	panes := make([]*Pane, len(leaves))
	for i, leaf := range leaves {
		panes[i] = leaf.pane
	}
	for i, leaf := range leaves {
		if forward {
			leaf.pane = panes[(i-1+len(panes))%len(panes)]
		} else {
			leaf.pane = panes[(i+1)%len(panes)]
		}
	}
	return true
}

// toggleSplitDir flips the split holding p between side-by-side and
// stacked, back to an even ratio.
func (t *Tab) toggleSplitDir(p *Pane) bool {
	leaf := t.leafOf(p)
	if leaf == nil || leaf.parent == nil {
		return false
	}
	if leaf.parent.dir == SplitVertical {
		leaf.parent.dir = SplitHorizontal
	} else {
		leaf.parent.dir = SplitVertical
	}
	leaf.parent.ratio = 0
	return true
}

// equalize gives every pane the same area as far as the tree allows: each
// split's ratio follows how many panes each side holds, so in a | (b / c)
// a takes a third of the width and b and c split the rest, rather than a
// taking half the tab and twice b's area.
func (t *Tab) equalize() {
	var walk func(n *node) int // leaves under n
	walk = func(n *node) int {
		if n == nil {
			return 0
		}
		if n.pane != nil {
			return 1
		}
		first := walk(n.first)
		second := walk(n.second)
		n.ratio = float64(first) / float64(first+second)
		return first + second
	}
	walk(t.root)
}

// toggleZoom shows the focused pane at the full tab size, or restores the
// splits. A lone pane has nothing to zoom over.
func (t *Tab) toggleZoom() bool {
	if t.zoomed != nil {
		t.zoomed = nil
		return true
	}
	if t.focused == nil || len(t.panes()) < 2 {
		return false
	}
	t.zoomed = t.focused
	return true
}

// visiblePanes is what the renderer should draw: the zoomed pane alone, or
// every pane.
func (t *Tab) visiblePanes() []*Pane {
	if t.zoomed != nil && t.leafOf(t.zoomed) != nil {
		return []*Pane{t.zoomed}
	}
	return t.panes()
}

// layoutIn lays the tab out in area, honouring a zoomed pane.
func (t *Tab) layoutIn(area Rect, charW, charH int) (map[*Pane]Rect, []Rect) {
	if t.zoomed != nil && t.leafOf(t.zoomed) != nil {
		return map[*Pane]Rect{t.zoomed: area}, nil
	}
	return layout(t.root, area, charW, charH)
}

// remove takes p out of the tree. Its sibling takes the parent's place. If p
// had focus, focus moves to the sibling's pane nearest to where p was.
// It reports whether the tab is now empty.
func (t *Tab) remove(p *Pane) bool {
	leaf := t.leafOf(p)
	if leaf == nil {
		return t.root == nil
	}
	if t.zoomed == p {
		t.zoomed = nil
	}
	parent := leaf.parent
	if parent == nil {
		t.root = nil
		t.focused = nil
		return true
	}
	sibling := parent.first
	wasFirst := true
	if sibling == leaf {
		sibling = parent.second
	} else {
		wasFirst = false
	}

	// Replace parent by sibling in place, so the grandparent's links stay valid.
	parent.pane = sibling.pane
	parent.dir = sibling.dir
	parent.ratio = sibling.ratio
	parent.first = sibling.first
	parent.second = sibling.second
	if parent.first != nil {
		parent.first.parent = parent
	}
	if parent.second != nil {
		parent.second.parent = parent
	}

	if t.focused == p {
		if wasFirst {
			t.focused = parent.firstLeaf().pane
		} else {
			t.focused = parent.lastLeaf().pane
		}
	}
	return false
}

// divider is one split's gap, with the node that owns it and the area that
// node divides: everything a drag on the gap needs to move the split.
type divider struct {
	node *node
	gap  Rect
	area Rect
}

// splitFirst is the pixel size of a split's first child along its axis:
// ratio of the space left after the gap, snapped down to a whole cell and
// clamped so both children keep minCells whenever the area allows. The
// second child gets the rest, so the two always tile the area exactly.
func splitFirst(total, cell, minCells int, ratio float64) int {
	if cell <= 0 {
		cell = 1
	}
	avail := total - paneGap
	if avail <= 0 {
		return 0
	}
	if ratio <= 0 || ratio >= 1 || math.IsNaN(ratio) {
		ratio = 0.5
	}
	first := int(float64(avail)*ratio) / cell * cell
	if minPx := minCells * cell; avail >= 2*minPx {
		// The upper bound is snapped too, so first stays on a cell edge.
		first = min(max(first, minPx), (avail-minPx)/cell*cell)
	} else {
		first = min(max(first, 0), avail)
	}
	return first
}

// layout gives every pane of the tree its rectangle inside area, plus the
// gaps between panes (for drawing dividers). Splits fall on whole cells so
// the first child has no partial column or row.
func layout(root *node, area Rect, charW, charH int) (map[*Pane]Rect, []Rect) {
	rects, dividers := layoutTree(root, area, charW, charH)
	gaps := make([]Rect, len(dividers))
	for i, d := range dividers {
		gaps[i] = d.gap
	}
	return rects, gaps
}

// layoutTree is layout plus the divider behind each gap.
func layoutTree(root *node, area Rect, charW, charH int) (map[*Pane]Rect, []divider) {
	rects := make(map[*Pane]Rect)
	var dividers []divider
	if charW <= 0 {
		charW = 1
	}
	if charH <= 0 {
		charH = 1
	}
	var walk func(n *node, r Rect)
	walk = func(n *node, r Rect) {
		if n == nil {
			return
		}
		if n.pane != nil {
			rects[n.pane] = r
			return
		}
		if n.dir == SplitVertical {
			firstW := splitFirst(r.W, charW, minPaneCols, n.ratio)
			secondW := max(r.W-paneGap-firstW, 0)
			walk(n.first, Rect{r.X, r.Y, firstW, r.H})
			dividers = append(dividers, divider{n, Rect{r.X + firstW, r.Y, paneGap, r.H}, r})
			walk(n.second, Rect{r.X + firstW + paneGap, r.Y, secondW, r.H})
		} else {
			firstH := splitFirst(r.H, charH, minPaneRows, n.ratio)
			secondH := max(r.H-paneGap-firstH, 0)
			walk(n.first, Rect{r.X, r.Y, r.W, firstH})
			dividers = append(dividers, divider{n, Rect{r.X, r.Y + firstH, r.W, paneGap}, r})
			walk(n.second, Rect{r.X, r.Y + firstH + paneGap, r.W, secondH})
		}
	}
	walk(root, area)
	return rects, dividers
}

// nodeAreas gives every split node the rectangle it divides.
func nodeAreas(root *node, area Rect, charW, charH int) map[*node]Rect {
	_, dividers := layoutTree(root, area, charW, charH)
	areas := make(map[*node]Rect, len(dividers))
	for _, d := range dividers {
		areas[d.node] = d.area
	}
	return areas
}

// dividerAt returns the divider whose gap holds the point, or nil. A zoomed
// tab has no dividers to grab.
func (t *Tab) dividerAt(area Rect, charW, charH, x, y int) *divider {
	if t.zoomed != nil {
		return nil
	}
	_, dividers := layoutTree(t.root, area, charW, charH)
	for i := range dividers {
		if dividers[i].gap.contains(x, y) {
			return &dividers[i]
		}
	}
	return nil
}

// dragRatio is the ratio a divider dragged to (x, y) should take: the
// pointer sits in the middle of the gap, the first child ends a whole
// number of cells in, and neither child goes under its minimum size when
// the area allows.
func dragRatio(d divider, charW, charH, x, y int) float64 {
	var total, cell, minCells, want int
	if d.node.dir == SplitVertical {
		total, cell, minCells = d.area.W, charW, minPaneCols
		want = x - d.area.X - paneGap/2
	} else {
		total, cell, minCells = d.area.H, charH, minPaneRows
		want = y - d.area.Y - paneGap/2
	}
	avail := total - paneGap
	if avail <= 0 || cell <= 0 {
		return d.node.ratio
	}
	first := want / cell * cell
	if want < 0 {
		first = 0
	}
	if minPx := minCells * cell; avail >= 2*minPx {
		first = min(max(first, minPx), (avail-minPx)/cell*cell)
	} else {
		first = min(max(first, min(cell, avail)), max(avail-cell, 0))
	}
	return float64(first) / float64(avail)
}

// resizePane grows or shrinks p by cells along one axis, moving the nearest
// split on that axis. Right and Down grow the pane, Left and Up shrink it,
// whichever side of the split it sits on. It reports whether the split
// actually moved; a pane already at its minimum or maximum stays put.
func (t *Tab) resizePane(p *Pane, dir FocusDir, cells int, area Rect, charW, charH int) bool {
	leaf := t.leafOf(p)
	if leaf == nil || cells <= 0 || t.zoomed != nil {
		return false
	}
	wantVertical := dir == FocusLeft || dir == FocusRight
	grow := dir == FocusRight || dir == FocusDown
	areas := nodeAreas(t.root, area, charW, charH)
	for n := leaf.parent; n != nil; n = n.parent {
		if (n.dir == SplitVertical) != wantVertical {
			continue
		}
		r := areas[n]
		total, cell, minCells := r.W, charW, minPaneCols
		if !wantVertical {
			total, cell, minCells = r.H, charH, minPaneRows
		}
		avail := total - paneGap
		if avail <= 0 || cell <= 0 {
			return false
		}
		// Work from the size on screen, not the stored ratio: the two
		// differ whenever the minimum size clamped the split.
		first := splitFirst(total, cell, minCells, n.ratio)
		delta := cells * cell
		if !grow {
			delta = -delta
		}
		if !inFirstSubtree(leaf, n) {
			delta = -delta
		}
		next := first + delta
		if minPx := minCells * cell; avail >= 2*minPx {
			next = min(max(next, minPx), (avail-minPx)/cell*cell)
		} else {
			next = min(max(next, min(cell, avail)), max(avail-cell, 0))
		}
		if next == first {
			return false
		}
		n.ratio = float64(next) / float64(avail)
		return true
	}
	return false
}

// inFirstSubtree reports whether leaf sits under ancestor's first child.
func inFirstSubtree(leaf, ancestor *node) bool {
	for n := leaf; n != nil && n.parent != nil; n = n.parent {
		if n.parent == ancestor {
			return ancestor.first == n
		}
	}
	return false
}

// dropZone says what dropping a dragged pane at (x, y) on the pane occupying
// r means: the middle swaps the two panes, an edge splits r on that side.
func dropZone(r Rect, x, y int) (dir SplitDir, before, center bool) {
	if r.W <= 0 || r.H <= 0 {
		return SplitVertical, false, true
	}
	relX := float64(x-r.X) / float64(r.W)
	relY := float64(y-r.Y) / float64(r.H)
	relX = min(max(relX, 0), 1)
	relY = min(max(relY, 0), 1)
	// Nearest edge wins; only the middle half in both axes is the centre.
	switch {
	case relX <= 0.25 && relX <= relY && relX <= 1-relY:
		return SplitVertical, true, false
	case relX >= 0.75 && 1-relX <= relY && 1-relX <= 1-relY:
		return SplitVertical, false, false
	case relY <= 0.25:
		return SplitHorizontal, true, false
	case relY >= 0.75:
		return SplitHorizontal, false, false
	default:
		return SplitVertical, false, true
	}
}

// canSplit reports whether splitting r in dir leaves both halves at least
// minPaneCols x minPaneRows cells.
func canSplit(r Rect, dir SplitDir, charW, charH int) bool {
	if charW <= 0 || charH <= 0 {
		return false
	}
	if dir == SplitVertical {
		firstW := splitFirst(r.W, charW, minPaneCols, 0)
		return firstW/charW >= minPaneCols && (r.W-paneGap-firstW)/charW >= minPaneCols && r.H/charH >= minPaneRows
	}
	firstH := splitFirst(r.H, charH, minPaneRows, 0)
	return firstH/charH >= minPaneRows && (r.H-paneGap-firstH)/charH >= minPaneRows && r.W/charW >= minPaneCols
}

// cellsOf returns how many whole cells fit in r (at least 1x1).
func cellsOf(r Rect, charW, charH int) (cols, rows int) {
	if charW > 0 {
		cols = r.W / charW
	}
	if charH > 0 {
		rows = r.H / charH
	}
	return max(cols, 1), max(rows, 1)
}

// neighbour finds the pane next to from in direction dir: the nearest pane
// on that side that overlaps it, preferring the larger overlap and then the
// one closest to from's centre.
func neighbour(rects map[*Pane]Rect, from *Pane, dir FocusDir) *Pane {
	fr, ok := rects[from]
	if !ok {
		return nil
	}
	var best *Pane
	bestDist, bestOverlap, bestOff := 0, 0, 0
	for p, r := range rects {
		if p == from {
			continue
		}
		var dist, overlap, off int
		switch dir {
		case FocusLeft:
			dist = fr.X - (r.X + r.W)
		case FocusRight:
			dist = r.X - (fr.X + fr.W)
		case FocusUp:
			dist = fr.Y - (r.Y + r.H)
		case FocusDown:
			dist = r.Y - (fr.Y + fr.H)
		}
		if dist < 0 {
			continue
		}
		if dir == FocusLeft || dir == FocusRight {
			overlap = min(fr.Y+fr.H, r.Y+r.H) - max(fr.Y, r.Y)
			off = abs((r.Y + r.H/2) - (fr.Y + fr.H/2))
		} else {
			overlap = min(fr.X+fr.W, r.X+r.W) - max(fr.X, r.X)
			off = abs((r.X + r.W/2) - (fr.X + fr.W/2))
		}
		if overlap <= 0 {
			continue
		}
		better := best == nil ||
			dist < bestDist ||
			(dist == bestDist && overlap > bestOverlap) ||
			(dist == bestDist && overlap == bestOverlap && off < bestOff) ||
			(dist == bestDist && overlap == bestOverlap && off == bestOff && p.ID < best.ID)
		if better {
			best, bestDist, bestOverlap, bestOff = p, dist, overlap, off
		}
	}
	return best
}

// paneAt returns the pane whose rectangle holds the point, or nil.
func paneAt(rects map[*Pane]Rect, x, y int) *Pane {
	for p, r := range rects {
		if r.contains(x, y) {
			return p
		}
	}
	return nil
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
