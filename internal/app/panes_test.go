package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Kouroxsh/Terrat/internal/autosuggest"
	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/render"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

// newHeadlessApp builds an App with a canvas but no window, running `sleep`
// in every pane.
func newHeadlessApp(t *testing.T, w, h int) *App {
	t.Helper()
	fe, err := render.NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	canvas := render.NewCanvas(fe)
	canvas.Resize(w, h)
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{
		config:           &config.Config{},
		canvas:           canvas,
		fontEngine:       fe,
		activeTheme:      terminal.ThemeTokyoNight,
		paneByID:         make(map[int]*Pane),
		paneTab:          make(map[*Pane]*Tab),
		nextPaneID:       1,
		nextTabID:        1,
		currentWidth:     uint16(w),
		currentHeight:    uint16(h),
		charW:            fe.CharWidth(),
		charH:            fe.CharHeight(),
		redrawCh:         make(chan struct{}, 1),
		tabExitNotifyCh:  make(chan int, 16),
		ptyDataNotifyCh:  make(chan int, 128),
		tabTitleNotifyCh: make(chan tabTitleMsg, 32),
		suggestEngine:    autosuggest.NewEngine(),
		ctx:              ctx,
		cancel:           cancel,
	}
	// Keep Rewind and session state inside the test's temp dir: the
	// wired capture/restore paths must never touch the real ones.
	a.rewindState().dirOverride = filepath.Join(t.TempDir(), "rewind")
	a.sessionState().pathOverride = filepath.Join(t.TempDir(), "session.json")
	a.sessionState().legacyOverride = filepath.Join(t.TempDir(), "layout.json")
	t.Cleanup(a.Close)
	if err := a.openTab("", "sleep", "60"); err != nil {
		t.Skipf("PTY start not supported here: %v", err)
	}
	return a
}

// splitOrFail splits the focused pane (starting the default shell) and
// returns the new pane.
func (a *App) splitOrFail(t *testing.T, dir SplitDir) *Pane {
	t.Helper()
	before := len(a.paneByID)
	a.splitFocused(dir)
	if len(a.paneByID) != before+1 {
		t.Fatalf("split did not add a pane")
	}
	return a.activePane()
}

func TestSplitResizesPanesAndFocusesNew(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	fullCols := first.cols

	second := a.splitOrFail(t, SplitVertical)
	if second == first {
		t.Fatal("focus should move to the new pane")
	}
	if a.activeTermPtr.Load() != second.Term {
		t.Fatal("active terminal pointer not updated")
	}
	if first.cols+second.cols >= fullCols || first.cols < fullCols/2-2 {
		t.Fatalf("unexpected widths: %d + %d (full %d)", first.cols, second.cols, fullCols)
	}
	if first.Term.Rows() != first.rows || second.Term.Rows() != second.rows {
		t.Fatal("terminal size out of sync with pane size")
	}
	if a.paneCols != second.cols || a.gridStartX != a.rects[second].X {
		t.Fatal("active geometry does not follow the focused pane")
	}

	a.moveFocus(FocusLeft)
	if a.activePane() != first {
		t.Fatal("focus left should reach the first pane")
	}
}

func TestClosingPanesRestoresSizeAndKeepsApp(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	fullCols, fullRows := first.cols, first.rows

	second := a.splitOrFail(t, SplitHorizontal)
	if first.rows >= fullRows {
		t.Fatal("first pane should have shrunk")
	}
	a.closePane(second)
	if len(a.tabs) != 1 || a.activePane() != first {
		t.Fatal("tab should remain with the first pane focused")
	}
	if first.cols != fullCols || first.rows != fullRows {
		t.Fatalf("first pane is %dx%d, want %dx%d", first.cols, first.rows, fullCols, fullRows)
	}
	if _, ok := a.paneByID[second.ID]; ok {
		t.Fatal("closed pane still registered")
	}
	// A late exit notification for the closed pane is ignored.
	a.closePane(second)
	if len(a.tabs) != 1 {
		t.Fatal("double close removed the tab")
	}
}

func TestSplitRefusedWhenTooSmall(t *testing.T) {
	a := newHeadlessApp(t, 200, 200)
	before := len(a.paneByID)
	a.splitFocused(SplitVertical)
	if len(a.paneByID) != before {
		t.Fatal("split should be refused in a tiny window")
	}
	if a.hudNotice == "" {
		t.Fatal("expected a notice explaining the refusal")
	}
}

func TestBackgroundTabPanesFollowWindowResize(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	bg := a.activePane()
	a.splitOrFail(t, SplitVertical)
	if err := a.openTab("", "sleep", "60"); err != nil {
		t.Fatal(err)
	}
	if a.activeTab().focused == bg {
		t.Fatal("new tab should be active")
	}
	oldRows := bg.rows
	a.currentWidth, a.currentHeight = 1200, 900
	a.canvas.Resize(1200, 900)
	a.relayout()
	if bg.rows <= oldRows || bg.Term.Rows() != bg.rows {
		t.Fatalf("background pane not resized: %d -> %d", oldRows, bg.rows)
	}
}

func TestExitInSplitPaneClosesIt(t *testing.T) {
	a := newHeadlessApp(t, 1200, 700)
	first := a.activePane()
	second := a.splitOrFail(t, SplitVertical)
	time.Sleep(300 * time.Millisecond)
	writePTY(second.PTY, []byte("exit\r"))
	select {
	case id := <-a.tabExitNotifyCh:
		if id != second.ID {
			t.Fatalf("exit notification for %d, want %d", id, second.ID)
		}
		a.closePane(a.paneByID[id])
	case <-time.After(5 * time.Second):
		t.Fatal("no exit notification after typing exit")
	}
	if len(a.paneByID) != 1 || a.activePane() != first {
		t.Fatal("expected only the first pane, focused")
	}
	if x, y, _ := first.Term.Cursor(); y >= first.rows || x >= first.cols {
		t.Fatalf("cursor (%d,%d) outside %dx%d", x, y, first.cols, first.rows)
	}
}
