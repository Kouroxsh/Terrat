package app

import (
	"math"
	"math/rand"
	"testing"
)

func TestLayoutRatioAndMinimumSize(t *testing.T) {
	a, b := tPane(1), tPane(2)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	area := Rect{0, 0, 816, 480} // 800px of panes, 100 columns

	tab.root.ratio = 0.25
	rects, _ := layout(tab.root, area, tCharW, tCharH)
	if rects[a].W != 200 || rects[b].W != 600 {
		t.Fatalf("ratio 0.25 gave %d/%d, want 200/600", rects[a].W, rects[b].W)
	}
	if rects[a].X+rects[a].W+paneGap != rects[b].X || rects[b].X+rects[b].W != area.W {
		t.Fatalf("panes do not tile: %+v %+v", rects[a], rects[b])
	}

	// Extreme ratios stop at the minimum pane size, not at zero.
	tab.root.ratio = 0.99
	rects, _ = layout(tab.root, area, tCharW, tCharH)
	if rects[b].W != minPaneCols*tCharW {
		t.Fatalf("second pane %dpx, want minimum %d", rects[b].W, minPaneCols*tCharW)
	}
	tab.root.ratio = 0.01
	rects, _ = layout(tab.root, area, tCharW, tCharH)
	if rects[a].W != minPaneCols*tCharW {
		t.Fatalf("first pane %dpx, want minimum %d", rects[a].W, minPaneCols*tCharW)
	}

	// A ratio that means nothing is an even split.
	for _, ratio := range []float64{0, -1, 1, 1.5, math.NaN()} {
		tab.root.ratio = ratio
		rects, _ = layout(tab.root, area, tCharW, tCharH)
		if rects[a].W != 400 || rects[b].W != 400 {
			t.Fatalf("ratio %v gave %d/%d, want even", ratio, rects[a].W, rects[b].W)
		}
	}
}

func TestLayoutTooSmallStillTiles(t *testing.T) {
	a, b, c := tPane(1), tPane(2), tPane(3)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	tab.split(SplitHorizontal, c)
	tab.root.ratio = 0.9
	area := Rect{5, 7, 90, 60}
	rects, _ := layout(tab.root, area, tCharW, tCharH)
	for p, r := range rects {
		if r.W < 0 || r.H < 0 || r.X < area.X || r.Y < area.Y ||
			r.X+r.W > area.X+area.W || r.Y+r.H > area.Y+area.H {
			t.Fatalf("pane %d rect %+v escapes %+v", p.ID, r, area)
		}
	}
}

func TestDividerAtAndDragRatio(t *testing.T) {
	a, b := tPane(1), tPane(2)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	area := Rect{0, 0, 816, 480}

	d := tab.dividerAt(area, tCharW, tCharH, 404, 100)
	if d == nil || d.node != tab.root {
		t.Fatalf("dividerAt in the gap = %v", d)
	}
	if tab.dividerAt(area, tCharW, tCharH, 100, 100) != nil {
		t.Fatal("dividerAt inside a pane should miss")
	}
	// Dragging the gap centre to x=208 leaves a 200px first pane.
	if ratio := dragRatio(*d, tCharW, tCharH, 208, 100); ratio != 0.25 {
		t.Fatalf("dragRatio = %v, want 0.25", ratio)
	}
	// Dragging past either edge stops at the minimum size.
	if ratio := dragRatio(*d, tCharW, tCharH, 10000, 100); ratio != float64(800-minPaneCols*tCharW)/800 {
		t.Fatalf("dragRatio past right edge = %v", ratio)
	}
	if ratio := dragRatio(*d, tCharW, tCharH, -100, 100); ratio != float64(minPaneCols*tCharW)/800 {
		t.Fatalf("dragRatio past left edge = %v", ratio)
	}
}

func TestResizePaneGrowsAndShrinks(t *testing.T) {
	a, b := tPane(1), tPane(2)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	area := Rect{0, 0, 816, 480} // 100 columns of panes

	// The right pane grows leftwards: the divider moves left.
	if !tab.resizePane(b, FocusRight, 10, area, tCharW, tCharH) {
		t.Fatal("resize b right refused")
	}
	rects, _ := layout(tab.root, area, tCharW, tCharH)
	if rects[b].W != 480 || rects[a].W != 320 {
		t.Fatalf("after growing b: %d/%d, want 320/480", rects[a].W, rects[b].W)
	}
	// The left pane shrinking moves the same divider the same way.
	if !tab.resizePane(a, FocusLeft, 10, area, tCharW, tCharH) {
		t.Fatal("resize a left refused")
	}
	rects, _ = layout(tab.root, area, tCharW, tCharH)
	if rects[a].W != 240 {
		t.Fatalf("after shrinking a: %d, want 240", rects[a].W)
	}
	// No horizontal split, so vertical resizes do nothing.
	if tab.resizePane(a, FocusDown, 1, area, tCharW, tCharH) {
		t.Fatal("resize down without a horizontal split should fail")
	}
	// Shrinking stops at the minimum and then reports no movement.
	for tab.resizePane(a, FocusLeft, 5, area, tCharW, tCharH) {
	}
	rects, _ = layout(tab.root, area, tCharW, tCharH)
	if rects[a].W != minPaneCols*tCharW {
		t.Fatalf("a shrank to %d, want minimum %d", rects[a].W, minPaneCols*tCharW)
	}
}

func TestResizePaneUsesNearestSplitOnAxis(t *testing.T) {
	// a | (b / c): resizing c downwards moves the b/c divider, not a's.
	a, b, c := tPane(1), tPane(2), tPane(3)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	tab.split(SplitHorizontal, c)
	area := Rect{0, 0, 816, 496}
	if !tab.resizePane(c, FocusDown, 2, area, tCharW, tCharH) {
		t.Fatal("resize c down refused")
	}
	rects, _ := layout(tab.root, area, tCharW, tCharH)
	if rects[a].W != 400 {
		t.Fatalf("a width changed to %d", rects[a].W)
	}
	if rects[c].H <= rects[b].H {
		t.Fatalf("c should be taller than b: %d vs %d", rects[c].H, rects[b].H)
	}
}

func TestEqualize(t *testing.T) {
	// a | (b / c): equal panes means a is one third of the width, not half.
	a, b, c := tPane(1), tPane(2), tPane(3)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	tab.split(SplitHorizontal, c)
	tab.root.ratio = 0.9
	tab.root.second.ratio = 0.9
	tab.equalize()
	if tab.root.ratio != 1.0/3.0 {
		t.Fatalf("root ratio %v, want 1/3", tab.root.ratio)
	}
	area := Rect{0, 0, 3*200 + paneGap, 2*160 + paneGap}
	rects, _ := layout(tab.root, area, tCharW, tCharH)
	if rects[a].W != 200 || rects[b].W != 400 || rects[b].H != 160 || rects[c].H != 160 {
		t.Fatalf("equalized rects: %+v %+v %+v", rects[a], rects[b], rects[c])
	}

	// A 2x2 grid equalizes back to even splits everywhere.
	d := tPane(4)
	tab.focused = a
	tab.split(SplitHorizontal, d) // (a / d) | (b / c)
	tab.root.ratio = 0.8
	tab.equalize()
	rects, _ = layout(tab.root, Rect{0, 0, 816, 496}, tCharW, tCharH)
	for p, r := range rects {
		if r.W != 400 || r.H != 240 {
			t.Fatalf("pane %d is %dx%d, want 400x240", p.ID, r.W, r.H)
		}
	}
}

func TestSwapRotateAndFlipSplit(t *testing.T) {
	a, b, c := tPane(1), tPane(2), tPane(3)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	tab.split(SplitHorizontal, c) // a | (b / c), focus c

	if !tab.swapPanes(a, c) {
		t.Fatal("swap refused")
	}
	if got := tab.panes(); got[0] != c || got[1] != b || got[2] != a {
		t.Fatalf("after swap: %v", paneIDs(got))
	}
	if tab.focused != c {
		t.Fatal("focus should follow the pane, not the place")
	}
	if tab.swapPanes(a, a) || tab.swapPanes(a, tPane(99)) {
		t.Fatal("swap with itself or a stranger should fail")
	}

	if !tab.rotatePanes(true) {
		t.Fatal("rotate refused")
	}
	if got := tab.panes(); got[0] != a || got[1] != c || got[2] != b {
		t.Fatalf("after rotate forward: %v", paneIDs(got))
	}
	tab.rotatePanes(false)
	if got := tab.panes(); got[0] != c || got[1] != b || got[2] != a {
		t.Fatalf("rotate back did not undo: %v", paneIDs(got))
	}

	// Flipping c's split (the root) stacks the tab.
	if !tab.toggleSplitDir(c) || tab.root.dir != SplitHorizontal {
		t.Fatal("toggleSplitDir did not flip the root")
	}
	tab.toggleSplitDir(c)
	if tab.root.dir != SplitVertical {
		t.Fatal("toggleSplitDir did not flip back")
	}
}

func paneIDs(panes []*Pane) []int {
	ids := make([]int, len(panes))
	for i, p := range panes {
		ids[i] = p.ID
	}
	return ids
}

func TestZoom(t *testing.T) {
	a, b := tPane(1), tPane(2)
	tab := newTab(1, a)
	if tab.toggleZoom() {
		t.Fatal("a lone pane cannot zoom")
	}
	tab.split(SplitVertical, b) // focus b
	area := Rect{16, 46, 816, 480}
	if !tab.toggleZoom() || tab.zoomed != b {
		t.Fatal("zoom did not take the focused pane")
	}
	rects, gaps := tab.layoutIn(area, tCharW, tCharH)
	if len(rects) != 1 || rects[b] != area || gaps != nil {
		t.Fatalf("zoomed layout: %v gaps %v", rects, gaps)
	}
	if got := tab.visiblePanes(); len(got) != 1 || got[0] != b {
		t.Fatalf("visible panes while zoomed: %v", paneIDs(got))
	}
	if tab.dividerAt(area, tCharW, tCharH, 420, 100) != nil {
		t.Fatal("a zoomed tab has no divider to grab")
	}
	if tab.resizePane(b, FocusRight, 1, area, tCharW, tCharH) {
		t.Fatal("a zoomed pane cannot be resized")
	}
	if !tab.toggleZoom() || tab.zoomed != nil {
		t.Fatal("unzoom failed")
	}

	// Splitting and closing the zoomed pane both clear the zoom; closing
	// another pane keeps it.
	tab.toggleZoom()
	c := tPane(3)
	tab.split(SplitHorizontal, c)
	if tab.zoomed != nil {
		t.Fatal("split should clear zoom")
	}
	tab.focused = b
	tab.toggleZoom()
	tab.remove(c)
	if tab.zoomed != b {
		t.Fatal("closing another pane should keep the zoom")
	}
	tab.remove(b)
	if tab.zoomed != nil || tab.focused != a {
		t.Fatal("closing the zoomed pane should clear zoom and refocus")
	}
}

func TestSplitAtBeforeAndDuplicates(t *testing.T) {
	a, b, c := tPane(1), tPane(2), tPane(3)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	if !tab.splitAt(a, SplitHorizontal, c, true) {
		t.Fatal("splitAt before refused")
	}
	if got := tab.panes(); got[0] != c || got[1] != a || got[2] != b {
		t.Fatalf("panes: %v, want [3 1 2]", paneIDs(got))
	}
	if tab.splitAt(a, SplitVertical, b, false) {
		t.Fatal("a pane already in the tree must not be split in again")
	}
	if tab.splitAt(tPane(99), SplitVertical, tPane(4), false) {
		t.Fatal("splitAt a stranger should fail")
	}
	if len(tab.panes()) != 3 {
		t.Fatal("failed splits changed the tree")
	}
}

func TestGraftAndDetachKeepEveryPane(t *testing.T) {
	a, b := tPane(1), tPane(2)
	dst := newTab(1, a)
	c, d := tPane(3), tPane(4)
	src := newTab(2, c)
	src.split(SplitHorizontal, d)
	src.root.ratio = 0.3

	if !dst.graft(SplitVertical, src) {
		t.Fatal("graft refused")
	}
	if got := dst.panes(); len(got) != 3 || got[0] != a || got[1] != c || got[2] != d {
		t.Fatalf("grafted panes: %v", paneIDs(got))
	}
	if src.root != nil || src.focused != nil {
		t.Fatal("joined tab should be left empty")
	}
	if dst.root.second.ratio != 0.3 {
		t.Fatal("graft lost the joined tab's split ratio")
	}
	if dst.graft(SplitVertical, dst) {
		t.Fatal("a tab cannot graft itself")
	}

	if !dst.detach(c) || len(dst.panes()) != 2 {
		t.Fatal("detach failed")
	}
	if dst.detach(c) {
		t.Fatal("detaching twice should fail")
	}
	_ = b
}

func TestDropZone(t *testing.T) {
	r := Rect{100, 100, 400, 400}
	cases := []struct {
		x, y   int
		dir    SplitDir
		before bool
		center bool
	}{
		{300, 300, SplitVertical, false, true},
		{110, 300, SplitVertical, true, false},
		{490, 300, SplitVertical, false, false},
		{300, 110, SplitHorizontal, true, false},
		{300, 490, SplitHorizontal, false, false},
		{110, 110, SplitVertical, true, false},   // corner: nearest edge
		{150, 105, SplitHorizontal, true, false}, // corner the other way
	}
	for _, tc := range cases {
		dir, before, center := dropZone(r, tc.x, tc.y)
		if dir != tc.dir || before != tc.before || center != tc.center {
			t.Errorf("dropZone(%d,%d) = %v,%v,%v want %v,%v,%v",
				tc.x, tc.y, dir, before, center, tc.dir, tc.before, tc.center)
		}
	}
}

// checkTree asserts the layout invariants every operation must keep: parent
// links agree, no pane appears twice, focus and zoom point at real panes,
// and the layout stays inside its area without overlaps.
func checkTree(t *testing.T, tab *Tab, area Rect) {
	t.Helper()
	seen := make(map[*Pane]bool)
	var walk func(n, parent *node)
	walk = func(n, parent *node) {
		if n == nil {
			t.Fatal("nil node in tree")
		}
		if n.parent != parent {
			t.Fatal("parent link disagrees")
		}
		if n.pane != nil {
			if n.first != nil || n.second != nil {
				t.Fatal("leaf with children")
			}
			if seen[n.pane] {
				t.Fatalf("pane %d appears twice", n.pane.ID)
			}
			seen[n.pane] = true
			return
		}
		if n.first == nil || n.second == nil {
			t.Fatal("split without two children")
		}
		if n.ratio < 0 || n.ratio >= 1 || math.IsNaN(n.ratio) {
			t.Fatalf("ratio %v out of range", n.ratio)
		}
		walk(n.first, n)
		walk(n.second, n)
	}
	if tab.root != nil {
		walk(tab.root, nil)
	}
	if tab.focused != nil && !seen[tab.focused] {
		t.Fatal("focused pane is not in the tree")
	}
	if tab.zoomed != nil && !seen[tab.zoomed] {
		t.Fatal("zoomed pane is not in the tree")
	}
	rects, _ := layout(tab.root, area, tCharW, tCharH)
	if len(rects) != len(seen) {
		t.Fatalf("layout has %d panes, tree has %d", len(rects), len(seen))
	}
	for p, r := range rects {
		if r.W <= 0 || r.H <= 0 || r.X < area.X || r.Y < area.Y ||
			r.X+r.W > area.X+area.W || r.Y+r.H > area.Y+area.H {
			t.Fatalf("pane %d rect %+v escapes %+v", p.ID, r, area)
		}
		for q, s := range rects {
			if q == p {
				continue
			}
			if r.X < s.X+s.W && s.X < r.X+r.W && r.Y < s.Y+s.H && s.Y < r.Y+r.H {
				t.Fatalf("panes %d and %d overlap: %+v %+v", p.ID, q.ID, r, s)
			}
		}
	}
}

// TestTreeOperationsKeepInvariants drives a seeded random mix of every tree
// operation and checks no pane is ever lost, duplicated or misplaced.
func TestTreeOperationsKeepInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	area := Rect{0, 0, 1600, 1000}
	nextID := 1
	first := tPane(nextID)
	nextID++
	tab := newTab(1, first)
	live := map[*Pane]bool{first: true}

	for step := 0; step < 600; step++ {
		panes := tab.panes()
		switch rng.Intn(9) {
		case 0: // split
			if len(panes) >= 8 {
				continue
			}
			tab.focused = panes[rng.Intn(len(panes))]
			p := tPane(nextID)
			nextID++
			if tab.split(SplitDir(rng.Intn(2)), p) {
				live[p] = true
			}
		case 1: // close
			if len(panes) <= 1 {
				continue
			}
			p := panes[rng.Intn(len(panes))]
			tab.remove(p)
			delete(live, p)
		case 2: // swap
			tab.swapPanes(panes[rng.Intn(len(panes))], panes[rng.Intn(len(panes))])
		case 3: // rotate
			tab.rotatePanes(rng.Intn(2) == 0)
		case 4: // equalize
			tab.equalize()
		case 5: // resize
			tab.resizePane(panes[rng.Intn(len(panes))], FocusDir(rng.Intn(4)), 1+rng.Intn(5), area, tCharW, tCharH)
		case 6: // flip a split
			tab.toggleSplitDir(panes[rng.Intn(len(panes))])
		case 7: // move a pane beside another
			if len(panes) <= 1 {
				continue
			}
			p := panes[rng.Intn(len(panes))]
			target := panes[rng.Intn(len(panes))]
			if p == target {
				continue
			}
			if tab.detach(p) && !tab.splitAt(target, SplitDir(rng.Intn(2)), p, rng.Intn(2) == 0) {
				t.Fatalf("step %d: detached pane %d could not be put back", step, p.ID)
			}
			tab.focused = p
		case 8: // zoom toggle
			tab.focused = panes[rng.Intn(len(panes))]
			tab.toggleZoom()
		}
		if got := tab.panes(); len(got) != len(live) {
			t.Fatalf("step %d: tree has %d panes, want %d", step, len(got), len(live))
		}
		for _, p := range tab.panes() {
			if !live[p] {
				t.Fatalf("step %d: pane %d in tree but not live", step, p.ID)
			}
		}
		checkTree(t, tab, area)
	}
}
