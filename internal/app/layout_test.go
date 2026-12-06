package app

import "testing"

const (
	tCharW = 8
	tCharH = 16
)

func tPane(id int) *Pane { return &Pane{ID: id, Title: "p"} }

func TestLayoutSinglePaneFillsArea(t *testing.T) {
	p := tPane(1)
	tab := newTab(1, p)
	area := Rect{16, 46, 800, 480}
	rects, gaps := layout(tab.root, area, tCharW, tCharH)
	if rects[p] != area || len(gaps) != 0 {
		t.Fatalf("got %+v gaps %v", rects[p], gaps)
	}
}

func TestLayoutVerticalSplitTilesArea(t *testing.T) {
	a, b := tPane(1), tPane(2)
	tab := newTab(1, a)
	if !tab.split(SplitVertical, b) {
		t.Fatal("split failed")
	}
	if tab.focused != b {
		t.Fatal("new pane should get focus")
	}
	area := Rect{16, 46, 805, 480}
	rects, gaps := layout(tab.root, area, tCharW, tCharH)
	ra, rb := rects[a], rects[b]
	if ra.W%tCharW != 0 {
		t.Fatalf("first pane width %d not on a cell boundary", ra.W)
	}
	if ra.X != area.X || ra.X+ra.W+paneGap != rb.X || rb.X+rb.W != area.X+area.W {
		t.Fatalf("panes do not tile: %+v %+v", ra, rb)
	}
	if ra.H != area.H || rb.H != area.H || ra.Y != area.Y || rb.Y != area.Y {
		t.Fatalf("heights wrong: %+v %+v", ra, rb)
	}
	if len(gaps) != 1 || gaps[0] != (Rect{ra.X + ra.W, area.Y, paneGap, area.H}) {
		t.Fatalf("gap wrong: %v", gaps)
	}
}

func TestLayoutHorizontalSplitTilesArea(t *testing.T) {
	a, b := tPane(1), tPane(2)
	tab := newTab(1, a)
	tab.split(SplitHorizontal, b)
	area := Rect{0, 0, 640, 487}
	rects, _ := layout(tab.root, area, tCharW, tCharH)
	ra, rb := rects[a], rects[b]
	if ra.H%tCharH != 0 || ra.Y+ra.H+paneGap != rb.Y || rb.Y+rb.H != area.H {
		t.Fatalf("panes do not tile: %+v %+v", ra, rb)
	}
	if ra.W != area.W || rb.W != area.W {
		t.Fatalf("widths wrong: %+v %+v", ra, rb)
	}
}

func TestCanSplitRespectsMinimumSize(t *testing.T) {
	// 2*10 cols + gap fits, 2*10 cols does not.
	ok := Rect{0, 0, 2*minPaneCols*tCharW + paneGap, 10 * tCharH}
	tooNarrow := Rect{0, 0, 2 * minPaneCols * tCharW, 10 * tCharH}
	if !canSplit(ok, SplitVertical, tCharW, tCharH) {
		t.Fatal("expected vertical split to fit")
	}
	if canSplit(tooNarrow, SplitVertical, tCharW, tCharH) {
		t.Fatal("expected vertical split to be refused")
	}
	short := Rect{0, 0, 400, 2*minPaneRows*tCharH + paneGap - 1}
	if canSplit(short, SplitHorizontal, tCharW, tCharH) {
		t.Fatal("expected horizontal split to be refused")
	}
	if !canSplit(Rect{0, 0, 400, 2*minPaneRows*tCharH + paneGap}, SplitHorizontal, tCharW, tCharH) {
		t.Fatal("expected horizontal split to fit")
	}
}

func TestRemovePromotesSiblingAndMovesFocus(t *testing.T) {
	a, b, c := tPane(1), tPane(2), tPane(3)
	tab := newTab(1, a)
	tab.split(SplitVertical, b) // a | b, focus b
	tab.split(SplitHorizontal, c)

	// a | (b / c), focus c. Close c: focus goes to b, tree is a | b.
	if empty := tab.remove(c); empty {
		t.Fatal("tab should not be empty")
	}
	if tab.focused != b {
		t.Fatalf("focus = %v, want b", tab.focused.ID)
	}
	if got := tab.panes(); len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("panes = %v", got)
	}
	if tab.root.dir != SplitVertical || tab.root.second.pane != b || tab.root.second.parent != tab.root {
		t.Fatal("tree not restored to a | b")
	}

	// Close a (left, first child): b becomes root leaf.
	tab.focused = a
	tab.remove(a)
	if tab.focused != b || tab.root.pane != b || tab.root.parent != nil {
		t.Fatal("expected b as single root pane with focus")
	}
	if empty := tab.remove(b); !empty || tab.root != nil || tab.focused != nil {
		t.Fatal("expected empty tab")
	}
}

func TestRemoveFocusPicksAdjacentLeaf(t *testing.T) {
	a, b, c := tPane(1), tPane(2), tPane(3)
	tab := newTab(1, a)
	tab.split(SplitVertical, b) // a | b
	tab.focused = a
	tab.split(SplitHorizontal, c) // (a / c) | b, focus c
	tab.focused = b
	tab.remove(b) // sibling (a / c) is to the left: its last leaf c is adjacent
	if tab.focused != c {
		t.Fatalf("focus = %d, want c", tab.focused.ID)
	}
}

func TestRemoveNonFocusedKeepsFocus(t *testing.T) {
	a, b := tPane(1), tPane(2)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	tab.remove(a)
	if tab.focused != b {
		t.Fatal("focus should stay on b")
	}
	if tab.remove(tPane(99)) {
		t.Fatal("removing an unknown pane should not empty the tab")
	}
}

func TestNeighbourGrid(t *testing.T) {
	// (a / c) | (b / d)
	a, b, c, d := tPane(1), tPane(2), tPane(3), tPane(4)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	tab.focused = a
	tab.split(SplitHorizontal, c)
	tab.focused = b
	tab.split(SplitHorizontal, d)
	rects, gaps := layout(tab.root, Rect{0, 0, 809, 649}, tCharW, tCharH)
	if len(gaps) != 3 {
		t.Fatalf("want 3 gaps, got %d", len(gaps))
	}

	cases := []struct {
		from *Pane
		dir  FocusDir
		want *Pane
	}{
		{a, FocusRight, b}, {a, FocusDown, c}, {a, FocusLeft, nil}, {a, FocusUp, nil},
		{d, FocusLeft, c}, {d, FocusUp, b}, {c, FocusRight, d}, {b, FocusDown, d},
	}
	for _, tc := range cases {
		if got := neighbour(rects, tc.from, tc.dir); got != tc.want {
			t.Errorf("neighbour(%d, %d) = %v, want %v", tc.from.ID, tc.dir, got, tc.want)
		}
	}
}

func TestNeighbourUnevenPrefersOverlap(t *testing.T) {
	// a | (b / c): from a going right, b (top) and c (bottom) overlap a
	// equally-ish; from c going left must reach a.
	a, b, c := tPane(1), tPane(2), tPane(3)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	tab.split(SplitHorizontal, c)
	rects, _ := layout(tab.root, Rect{0, 0, 809, 649}, tCharW, tCharH)
	if got := neighbour(rects, c, FocusLeft); got != a {
		t.Fatalf("c left = %v, want a", got)
	}
	if got := neighbour(rects, b, FocusLeft); got != a {
		t.Fatalf("b left = %v, want a", got)
	}
	if got := neighbour(rects, a, FocusRight); got != b && got != c {
		t.Fatalf("a right = %v", got)
	}
}

func TestPaneAt(t *testing.T) {
	a, b := tPane(1), tPane(2)
	tab := newTab(1, a)
	tab.split(SplitVertical, b)
	rects, gaps := layout(tab.root, Rect{0, 0, 809, 480}, tCharW, tCharH)
	if paneAt(rects, 1, 1) != a {
		t.Fatal("left point should be a")
	}
	if paneAt(rects, 808, 479) != b {
		t.Fatal("right point should be b")
	}
	if paneAt(rects, gaps[0].X+1, 10) != nil {
		t.Fatal("divider gap should hit no pane")
	}
}

func TestCellsOf(t *testing.T) {
	if c, r := cellsOf(Rect{0, 0, 85, 40}, tCharW, tCharH); c != 10 || r != 2 {
		t.Fatalf("got %dx%d", c, r)
	}
	if c, r := cellsOf(Rect{}, tCharW, tCharH); c != 1 || r != 1 {
		t.Fatalf("empty rect should give 1x1, got %dx%d", c, r)
	}
}
