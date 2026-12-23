package app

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
	pane          *Pane
	dir           SplitDir
	first, second *node
	parent        *node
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
	leaf := t.leafOf(t.focused)
	if leaf == nil {
		return false
	}
	old := &node{pane: leaf.pane, parent: leaf}
	added := &node{pane: newPane, parent: leaf}
	leaf.pane = nil
	leaf.dir = dir
	leaf.first = old
	leaf.second = added
	t.focused = newPane
	return true
}

// remove takes p out of the tree. Its sibling takes the parent's place. If p
// had focus, focus moves to the sibling's pane nearest to where p was.
// It reports whether the tab is now empty.
func (t *Tab) remove(p *Pane) bool {
	leaf := t.leafOf(p)
	if leaf == nil {
		return t.root == nil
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

// layout gives every pane of the tree its rectangle inside area, plus the
// gaps between panes (for drawing dividers). Splits fall on whole cells so
// the first child has no partial column or row.
func layout(root *node, area Rect, charW, charH int) (map[*Pane]Rect, []Rect) {
	rects := make(map[*Pane]Rect)
	var gaps []Rect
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
			firstW := ((r.W - paneGap) / 2 / charW) * charW
			if firstW < 0 {
				firstW = 0
			}
			secondW := r.W - paneGap - firstW
			if secondW < 0 {
				secondW = 0
			}
			walk(n.first, Rect{r.X, r.Y, firstW, r.H})
			gaps = append(gaps, Rect{r.X + firstW, r.Y, paneGap, r.H})
			walk(n.second, Rect{r.X + firstW + paneGap, r.Y, secondW, r.H})
		} else {
			firstH := ((r.H - paneGap) / 2 / charH) * charH
			if firstH < 0 {
				firstH = 0
			}
			secondH := r.H - paneGap - firstH
			if secondH < 0 {
				secondH = 0
			}
			walk(n.first, Rect{r.X, r.Y, r.W, firstH})
			gaps = append(gaps, Rect{r.X, r.Y + firstH, r.W, paneGap})
			walk(n.second, Rect{r.X, r.Y + firstH + paneGap, r.W, secondH})
		}
	}
	walk(root, area)
	return rects, gaps
}

// canSplit reports whether splitting r in dir leaves both halves at least
// minPaneCols x minPaneRows cells.
func canSplit(r Rect, dir SplitDir, charW, charH int) bool {
	if charW <= 0 || charH <= 0 {
		return false
	}
	if dir == SplitVertical {
		firstW := ((r.W - paneGap) / 2 / charW) * charW
		secondW := r.W - paneGap - firstW
		return firstW/charW >= minPaneCols && secondW/charW >= minPaneCols && r.H/charH >= minPaneRows
	}
	firstH := ((r.H - paneGap) / 2 / charH) * charH
	secondH := r.H - paneGap - firstH
	return firstH/charH >= minPaneRows && secondH/charH >= minPaneRows && r.W/charW >= minPaneCols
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
