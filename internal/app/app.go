package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/Kouroxsh/Terrat/assets"
	"github.com/Kouroxsh/Terrat/internal/autosuggest"
	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/diagnostics"
	"github.com/Kouroxsh/Terrat/internal/paste"
	"github.com/Kouroxsh/Terrat/internal/platform"
	"github.com/Kouroxsh/Terrat/internal/pty"
	"github.com/Kouroxsh/Terrat/internal/render"
	"github.com/Kouroxsh/Terrat/internal/terminal"
	"github.com/Kouroxsh/Terrat/internal/welcome"
)

const (
	AppName = "TerraTerminal"
)

type App struct {
	review       *review
	pendingPaste string
	pasteHost    string

	config *config.Config
	// reloader watches the config file for external edits; bindings is
	// the resolved keybinding set currently in force. Both are set by
	// NewApp; a nil reloader (tests) means saves go straight to disk.
	reloader *config.Reloader
	bindings *config.Bindings
	// consumedPress records, by physical key (event Detail), how a key
	// press was consumed, so its repeat and release are handled to
	// match: a consumed press never reaches the PTY in any phase.
	consumedPress map[uint8]consumedKey
	// windowFocused mirrors the window's focus for the canvas cursor
	// and DEC 1004 focus reporting. Windows start focused.
	windowFocused bool
	// syncPresentPending is set while a frame is held back by
	// synchronized output (DEC 2026); the event loop presents it when
	// the frame ends or ages out.
	syncPresentPending bool
	win                *platform.Window
	canvas             *render.Canvas
	fontEngine         *render.FontEngine
	activeTheme        *terminal.Theme
	systemIsDark       bool

	tabs         []*Tab
	activeTabIdx int
	paneByID     map[int]*Pane
	paneTab      map[*Pane]*Tab
	// rects and gaps are the layout of the active tab.
	rects map[*Pane]Rect
	gaps  []Rect

	activeTermPtr atomic.Pointer[terminal.Terminal]
	nextPaneID    int
	nextTabID     int
	customCmd     []string

	currentTitle  string
	displayScale  float64
	currentWidth  uint16
	currentHeight uint16
	charW         int
	charH         int
	// gridStartX/Y and paneCols/Rows describe the focused pane's grid.
	gridStartX int
	gridStartY int
	paneCols   int
	paneRows   int

	redrawCh         chan struct{}
	tabExitNotifyCh  chan int
	ptyDataNotifyCh  chan int
	tabTitleNotifyCh chan tabTitleMsg

	isSearchOpen    bool
	searchQuery     string
	searchMatches   []render.SearchMatch
	activeSearchIdx int

	isPrefOpen   bool
	prefIndex    int
	savedThemeID string

	hoveredURL *render.URLRange
	// hoveredLink is the OSC 8 hyperlink under the pointer, if any.
	hoveredLink *terminal.Hyperlink
	// mouseBtnHeld/mouseHeldBtn track a button reported to a pane
	// under mouse tracking, for DEC 1002/1003 motion reports.
	mouseBtnHeld bool
	mouseHeldBtn int

	// hudNotice is shown in the header instead of the size for a few seconds.
	hudNotice      string
	hudNoticeUntil time.Time

	isSelecting         bool
	isDraggingScrollbar bool
	dragScrollDelta     int
	lastDragCol         int

	lastClickTime       time.Time
	lastClickX          int
	lastClickY          int
	clickCount          int
	lastHeaderClickTime time.Time
	lastHeaderClickX    int
	lastHeaderClickY    int

	currentInputBuffer string
	activeGhostText    string
	ghostEscapesSpace  bool
	activeDiag         *render.DiagnosticInfo
	suggestEngine      *autosuggest.Engine

	ctx    context.Context
	cancel context.CancelFunc

	closeOnce sync.Once
	exitCode  int

	// welcome is the first-run experience; while it is set it owns the
	// window and the input.
	welcome        *welcome.Welcome
	welcomeSnap    []byte
	welcomeOpacity float64
}

func NewApp(cfg *config.Config, initialTitle string, customCmd []string) (*App, error) {
	fontEngine, err := render.NewFontEngine(cfg.FontSize)
	if err != nil {
		return nil, fmt.Errorf("initializing font engine: %w", err)
	}

	initCols := 120
	initRows := 32

	initWidth := uint16(render.PaddingLeft + (initCols * fontEngine.CharWidth()) + render.PaddingRight)
	initHeight := uint16(render.HeaderHeight + render.PaddingTop + (initRows * fontEngine.CharHeight()) + render.PaddingBottom)

	win, err := platform.NewWindow(initialTitle, initWidth, initHeight, "", assets.IconPNG)
	if err != nil {
		fontEngine.Close()
		return nil, fmt.Errorf("creating window: %w", err)
	}

	win.SetOpacity(cfg.Opacity)

	// On a scaled Wayland output the canvas is in physical pixels; scale
	// the font by the same factor so text keeps its logical size.
	displayScale := win.Scale()
	if displayScale <= 0 {
		displayScale = 1
	}
	if displayScale != 1 {
		_ = fontEngine.SetFontSize(cfg.FontSize * displayScale)
		initWidth = uint16(float64(initWidth)*displayScale + 0.5)
		initHeight = uint16(float64(initHeight)*displayScale + 0.5)
	}

	canvas := render.NewCanvas(fontEngine)
	canvas.Resize(int(initWidth), int(initHeight))

	systemIsDark, systemSchemeKnown := platform.DetectSystemColorScheme()
	if !systemSchemeKnown {
		fmt.Fprintln(os.Stderr, "terrat: could not detect system color scheme; assuming dark")
	}
	activeTheme := terminal.ResolveTheme(cfg.Theme, systemIsDark)

	ctx, cancel := context.WithCancel(context.Background())

	reloader, reloadErr := config.NewReloader(cfg)
	if reloadErr != nil {
		// The reloader still works, with default bindings; fixing the
		// file is picked up by Poll. Say why once, here.
		fmt.Fprintf(os.Stderr, "terrat: keybindings: %v (using defaults)\n", reloadErr)
	}

	app := &App{
		reloader:         reloader,
		windowFocused:    true,
		config:           cfg,
		win:              win,
		canvas:           canvas,
		fontEngine:       fontEngine,
		activeTheme:      activeTheme,
		systemIsDark:     systemIsDark,
		paneByID:         make(map[int]*Pane),
		paneTab:          make(map[*Pane]*Tab),
		nextPaneID:       1,
		nextTabID:        1,
		customCmd:        customCmd,
		currentTitle:     initialTitle,
		displayScale:     displayScale,
		currentWidth:     initWidth,
		currentHeight:    initHeight,
		charW:            fontEngine.CharWidth(),
		charH:            fontEngine.CharHeight(),
		gridStartX:       render.PaddingLeft,
		gridStartY:       render.HeaderHeight + render.PaddingTop,
		redrawCh:         make(chan struct{}, 1),
		tabExitNotifyCh:  make(chan int, 16),
		ptyDataNotifyCh:  make(chan int, 128),
		tabTitleNotifyCh: make(chan tabTitleMsg, 32),
		savedThemeID:     cfg.Theme,
		suggestEngine:    autosuggest.NewEngine(),
		ctx:              ctx,
		cancel:           cancel,
	}

	if reloader != nil {
		app.setKeybindings(reloader.Bindings())
	}
	restored, runInfo, _, sessionErr := app.sessionStartup()
	switch {
	case sessionErr != nil:
		fmt.Fprintf(os.Stderr, "terrat: session restore: %v\n", sessionErr)
		app.showNotice("Could not restore the saved session")
	case app.sessionSecondInstance():
		app.showNotice("Another Terrat window owns the saved session; not restoring")
	case restored && runInfo.Crashed:
		app.showNotice("Recovered the session from a crashed run")
	case restored:
		app.showNotice("Session restored")
	}
	if !restored {
		if err := app.openTab("", customCmd...); err != nil {
			app.Close()
			return nil, fmt.Errorf("starting shell PTY: %w", err)
		}
	}
	win.AppCursorFunc = app.isAppCursor
	win.AltScreenFunc = app.isAltScreen

	return app, nil
}

func (a *App) isAppCursor() bool {
	if t := a.activeTermPtr.Load(); t != nil {
		return t.AppCursor()
	}
	return false
}

func (a *App) isAltScreen() bool {
	if t := a.activeTermPtr.Load(); t != nil {
		return t.IsAlt()
	}
	return false
}

// saveConfig persists the current config. Saves go through the
// reloader so the app's own writes are not mistaken for external
// edits; without a reloader (tests) it writes directly.
func (a *App) saveConfig() error {
	if a.reloader != nil {
		return a.reloader.Save(a.config)
	}
	return config.Save(a.config)
}

func (a *App) reportTabError(err error) {
	fmt.Fprintf(os.Stderr, "terrat: failed to create tab: %v\n", err)
}

func (a *App) contentRect() Rect {
	x, y, w, h := a.canvas.ContentRect()
	return Rect{x, y, w, h}
}

// createPane starts a shell (or cmd) in a new pane of the given pixel size and
// registers it. The caller puts it in a tab.
func (a *App) createPane(r Rect, dir string, cmd ...string) (*Pane, error) {
	cols, rows := cellsOf(r, a.charW, a.charH)
	p, err := createPane(
		a.ctx,
		a.nextPaneID,
		dir,
		cols,
		rows,
		uint16(r.W),
		uint16(r.H),
		a.activeTheme,
		a.tabExitNotifyCh,
		a.ptyDataNotifyCh,
		a.tabTitleNotifyCh,
		cmd...,
	)
	if err != nil {
		return nil, err
	}
	p.Term.SetOutputTracking(a.config != nil && a.config.Rewind)
	a.nextPaneID++
	a.paneByID[p.ID] = p
	a.registerRewindPane(p)
	return p, nil
}

// openTab opens a new tab with one pane and switches to it.
func (a *App) openTab(dir string, cmd ...string) error {
	p, err := a.createPane(a.contentRect(), dir, cmd...)
	if err != nil {
		return err
	}
	t := newTab(a.nextTabID, p)
	a.nextTabID++
	a.paneTab[p] = t
	a.tabs = append(a.tabs, t)
	a.switchTab(len(a.tabs) - 1)
	return nil
}

func (a *App) activeTab() *Tab {
	if a.activeTabIdx < 0 || a.activeTabIdx >= len(a.tabs) {
		return nil
	}
	return a.tabs[a.activeTabIdx]
}

func (a *App) activePane() *Pane {
	if t := a.activeTab(); t != nil {
		return t.focused
	}
	return nil
}

// activeRect is the focused pane's grid in pixels.
func (a *App) activeRect() Rect {
	return Rect{a.gridStartX, a.gridStartY, a.paneCols * a.charW, a.paneRows * a.charH}
}

// relayout lays out every tab for the current window and font size, and
// resizes each pane whose cell size changed.
func (a *App) relayout() {
	area := a.contentRect()
	for _, t := range a.tabs {
		rects, gaps := a.paneLayout(t, area)
		for p, r := range rects {
			cols, rows := cellsOf(r, a.charW, a.charH)
			if cols != p.cols || rows != p.rows {
				p.Term.Resize(cols, rows)
				_ = p.PTY.Resize(uint16(cols), uint16(rows), uint16(r.W), uint16(r.H))
				p.cols, p.rows = cols, rows
			}
		}
		if t == a.activeTab() {
			a.rects, a.gaps = rects, gaps
		}
	}
	a.syncActiveGeometry()
}

func (a *App) syncActiveGeometry() {
	p := a.activePane()
	if p == nil {
		return
	}
	r, ok := a.rects[p]
	if !ok {
		return
	}
	a.gridStartX, a.gridStartY = r.X, r.Y
	a.paneCols, a.paneRows = cellsOf(r, a.charW, a.charH)
}

// paneView is where the renderer draws p. A lone pane keeps the classic
// full-window look; split panes get their scrollbar beside their own grid.
func (a *App) paneView(p *Pane, focused bool) render.PaneView {
	if len(a.rects) <= 1 && p.remote.dest == "" {
		v := a.canvas.FullPaneView()
		v.Focused = focused
		return v
	}
	r := a.rects[p]
	v := render.PaneView{X: r.X, Y: r.Y, W: r.W, H: r.H, Focused: focused, TrackY: r.Y, TrackH: r.H}
	area := a.contentRect()
	if r.X+r.W >= area.X+area.W {
		v.ScrollX = int(a.currentWidth) - 7
	} else {
		v.ScrollX = r.X + r.W + 1
	}
	return v
}

// paneHitAt returns the pane under a point, counting the strip to the right
// of each grid where its scrollbar is drawn.
func (a *App) paneHitAt(x, y int) *Pane {
	area := a.contentRect()
	for p, r := range a.rects {
		w := r.W + paneGap/2
		if r.X+r.W >= area.X+area.W {
			w = r.W + render.PaddingRight
		}
		if (Rect{r.X, r.Y, w, r.H}).contains(x, y) {
			return p
		}
	}
	return nil
}

// overScrollbar reports whether a point is on the focused pane's scrollbar.
func (a *App) overScrollbar(x, y int) bool {
	if len(a.rects) <= 1 {
		return x >= int(a.currentWidth)-16 && y >= render.HeaderHeight
	}
	p := a.activePane()
	if p == nil {
		return false
	}
	v := a.paneView(p, true)
	return x >= v.ScrollX-3 && x < v.ScrollX+8 && y >= v.TrackY && y < v.TrackY+v.TrackH
}

func (a *App) showNotice(msg string) {
	a.hudNotice = msg
	a.hudNoticeUntil = time.Now().Add(4 * time.Second)
	a.triggerRedraw()
}

func (a *App) triggerRedraw() {
	select {
	case a.redrawCh <- struct{}{}:
	default:
	}
}

func (a *App) tabIndexByID(id int) int {
	for i, t := range a.tabs {
		if t.ID == id {
			return i
		}
	}
	return -1
}

func (a *App) switchTab(idx int) {
	if idx < 0 || idx >= len(a.tabs) {
		return
	}
	a.activeTabIdx = idx
	t := a.tabs[idx]
	t.HasBell = false
	a.rects, a.gaps = a.paneLayout(t, a.contentRect())
	a.focusPane(t.focused)
}

// focusPane gives p the keyboard focus. Selection, typed-input tracking and
// search state belong to the focused pane, so they are reset.
func (a *App) focusPane(p *Pane) {
	t := a.paneTab[p]
	if t == nil {
		return
	}
	a.review = nil
	a.pendingPaste = ""
	// A pane hidden by another pane's zoom cannot take the keyboard:
	// focusing it ends the zoom so what is typed is what is seen.
	if t.zoomed != nil && t.zoomed != p {
		t.zoomed = nil
		if t == a.activeTab() {
			a.rects, a.gaps = a.paneLayout(t, a.contentRect())
		}
	}
	t.focused = p
	a.isSelecting = false
	a.isDraggingScrollbar = false
	a.dragScrollDelta = 0
	a.hoveredURL = nil
	a.hoveredLink = nil
	if a.canvas != nil {
		a.canvas.SetHoveredLink("", "")
	}
	a.activeTermPtr.Store(p.Term)
	a.syncActiveGeometry()
	title := p.Title
	if title == "" {
		title = "bash"
	}
	a.currentTitle = title
	if a.win != nil {
		a.win.SetTitle(AppName + " - " + title)
	}
	a.currentInputBuffer = ""
	a.activeDiag = nil
	a.updateGhostText()
	a.updateDiagnostics()
	if a.isSearchOpen {
		a.updateSearchMatches()
	}
	a.triggerRedraw()
}

func (a *App) moveFocus(dir FocusDir) {
	p := a.activePane()
	if p == nil {
		return
	}
	if n := neighbour(a.rects, p, dir); n != nil {
		a.focusPane(n)
	}
}

// splitFocused opens a new pane beside the focused one, in the same
// working directory.
func (a *App) splitFocused(dir SplitDir) {
	t := a.activeTab()
	if t == nil || t.focused == nil {
		return
	}
	cur := t.focused
	if t.zoomed != nil {
		// Splitting ends the zoom: the new pane must be visible.
		t.zoomed = nil
		a.relayout()
	}
	r, ok := a.rects[cur]
	if !ok {
		return
	}
	if !canSplit(r, dir, a.charW, a.charH) {
		a.showNotice("Not enough room to split")
		return
	}
	// Lay out the split on its own to start the new shell at its final size.
	left, right := &Pane{}, &Pane{}
	trial, _ := layout(&node{dir: dir, first: &node{pane: left}, second: &node{pane: right}}, r, a.charW, a.charH)
	np, err := a.createPane(trial[right], cur.PTY.GetCwd())
	if err != nil {
		a.reportTabError(err)
		return
	}
	a.paneTab[np] = t
	t.split(dir, np)
	a.relayout()
	a.focusPane(np)
}

// closePane closes p and takes it out of its tab. A tab left without panes
// is closed; closing the last tab exits with p's exit code.
func (a *App) closePane(p *Pane) {
	t := a.paneTab[p]
	if t == nil {
		return
	}
	if len(t.panes()) == 1 {
		// Closing the last pane closes the tab; remember it for reopen.
		a.recordClosedTab(t, a.tabIndexOf(t))
	}
	a.forgetRewindPane(p)
	p.Close()
	delete(a.paneByID, p.ID)
	delete(a.paneTab, p)
	if empty := t.remove(p); empty {
		if idx := a.tabIndexByID(t.ID); idx >= 0 {
			a.removeTab(idx, p.ExitCode())
		}
		return
	}
	a.relayout()
	if t == a.activeTab() {
		a.focusPane(t.focused)
	} else {
		a.triggerRedraw()
	}
}

// closeTab closes every pane of the tab at idx.
func (a *App) closeTab(idx int) {
	if idx < 0 || idx >= len(a.tabs) {
		return
	}
	t := a.tabs[idx]
	a.recordClosedTab(t, idx)
	code := -1
	for _, p := range t.panes() {
		a.forgetRewindPane(p)
		p.Close()
		delete(a.paneByID, p.ID)
		delete(a.paneTab, p)
		if p == t.focused {
			code = p.ExitCode()
		}
	}
	a.removeTab(idx, code)
}

func (a *App) removeTab(idx int, exitCode int) {
	copy(a.tabs[idx:], a.tabs[idx+1:])
	a.tabs[len(a.tabs)-1] = nil
	a.tabs = a.tabs[:len(a.tabs)-1]
	if len(a.tabs) == 0 {
		if exitCode < 0 {
			exitCode = 0
		}
		a.exitCode = exitCode
		a.Close()
	}

	targetIdx := a.activeTabIdx
	if targetIdx >= len(a.tabs) {
		targetIdx = len(a.tabs) - 1
	} else if idx < targetIdx {
		targetIdx--
	}
	if targetIdx < 0 {
		targetIdx = 0
	}

	a.switchTab(targetIdx)
}

func (a *App) applyZoom(action platform.ActionType) {
	var changed bool
	switch action {
	case platform.ActionZoomIn:
		changed = a.fontEngine.ZoomIn()
	case platform.ActionZoomOut:
		changed = a.fontEngine.ZoomOut()
	case platform.ActionZoomReset:
		target := 13.0 * a.displayScale
		if a.fontEngine.FontSize() != target {
			changed = a.fontEngine.SetFontSize(target) == nil
		}
	}
	if !changed {
		return
	}

	a.charW = a.fontEngine.CharWidth()
	a.charH = a.fontEngine.CharHeight()

	a.canvas.Resize(int(a.currentWidth), int(a.currentHeight))
	a.relayout()

	a.config.FontSize = a.fontEngine.FontSize() / a.displayScale
	_ = a.saveConfig()

	if a.isSearchOpen {
		a.updateSearchMatches()
	}

	a.triggerRedraw()
}

func (a *App) isPasswordPrompt(term *terminal.Terminal) bool {
	if term == nil {
		return false
	}
	_, cy, _ := term.Cursor()
	rowStr := strings.ToLower(term.GetRowString(cy))
	lower := strings.TrimSpace(rowStr)
	if strings.Contains(lower, "[sudo]") {
		return true
	}
	if strings.HasSuffix(lower, ":") || strings.HasSuffix(lower, ": ") {
		if strings.Contains(lower, "password") || strings.Contains(lower, "passphrase") || strings.Contains(lower, "pin") {
			return true
		}
	}
	return false
}

// Ghost text is drawn separately from the terminal grid and cannot be shaped
// together with the typed Arabic prefix. Suppress it for Arabic-script input
// or suggestions; otherwise the user would see unshaped glyphs.
func visibleGhostText(input, suggestion string) string {
	for _, text := range []string{input, suggestion} {
		for _, r := range text {
			if unicode.Is(unicode.Arabic, r) || r == '\u200c' || r == '\u200d' {
				return ""
			}
		}
	}
	return suggestion
}

func (a *App) updateGhostText() {
	a.ghostEscapesSpace = false
	curTab := a.activePane()
	if curTab == nil {
		a.activeGhostText = ""
		return
	}
	if !a.config.GhostText || curTab.Term.IsAlt() || a.isSearchOpen || a.isPrefOpen {
		a.activeGhostText = ""
		return
	}
	if !curTab.PTY.IsForegroundShell() || a.isPasswordPrompt(curTab.Term) {
		a.activeGhostText = ""
		return
	}
	trimmed := strings.TrimLeft(a.currentInputBuffer, " ")
	if len(trimmed) >= 1 {
		suggestion, escapes := a.suggestEngine.SuggestEx(trimmed, curTab.PTY.GetCwd())
		a.activeGhostText = visibleGhostText(trimmed, suggestion)
		a.ghostEscapesSpace = escapes && a.activeGhostText != ""
	} else {
		a.activeGhostText = ""
	}
}

func (a *App) updateDiagnostics() {
	curTab := a.activePane()
	if curTab == nil {
		a.activeDiag = nil
		return
	}
	if !a.config.Diagnostics || curTab.Term.IsAlt() || a.isSearchOpen || a.isPrefOpen {
		a.activeDiag = nil
		return
	}
	if !curTab.PTY.IsForegroundShell() || a.isPasswordPrompt(curTab.Term) {
		a.activeDiag = nil
		return
	}
	trimmed := strings.TrimLeft(a.currentInputBuffer, " ")
	diag := diagnostics.Analyze(trimmed)
	if diag != nil {
		a.activeDiag = &render.DiagnosticInfo{
			IsError:    diag.Severity == diagnostics.SeverityError,
			Message:    diag.Message,
			Suggestion: diag.Suggestion,
			QuickFix:   diag.QuickFix,
		}
	} else {
		a.activeDiag = nil
	}
}

func (a *App) updateSearchMatches() {
	p := a.activePane()
	if p == nil {
		a.searchMatches = nil
		return
	}
	a.searchMatches = findSearchMatches(p.Term, a.searchQuery)
	a.activeSearchIdx = 0
}

func (a *App) scrollToActiveMatch() {
	if len(a.searchMatches) == 0 || a.activeSearchIdx < 0 || a.activeSearchIdx >= len(a.searchMatches) {
		return
	}
	p := a.activePane()
	if p == nil {
		return
	}
	term := p.Term
	if term.IsAlt() {
		return
	}
	absRow := a.searchMatches[a.activeSearchIdx].Row
	sbLen := term.ScrollbackLen()
	rows := term.Rows()
	if rows <= 0 {
		return
	}
	top := sbLen - term.ScrollOff()
	if absRow < top {
		term.SetScrollOff(sbLen - absRow)
	} else if absRow >= top+rows {
		term.SetScrollOff(sbLen - (absRow - rows + 1))
	}
}

// syncOutputTimeout bounds how long synchronized output (DEC 2026)
// may hold a frame back before it is presented anyway, so a program
// that starts a frame and dies cannot freeze the window.
const syncOutputTimeout = 150 * time.Millisecond

func (a *App) renderScreen(cursorBlink bool) {
	if a.welcome != nil && a.win != nil {
		a.renderWelcome()
		return
	}
	// While any visible pane is mid-frame under synchronized output,
	// keep showing the last complete frame. The event loop presents
	// the held frame when the mode clears or the timeout passes (see
	// presentSyncFrame); composing into the canvas is deferred too, so
	// the pixels Blit would show stay the last complete frame.
	if a.syncOutputHeld() {
		a.syncPresentPending = true
		return
	}
	a.syncPresentPending = false
	if a.composeScreen(cursorBlink) && a.win != nil {
		a.win.Blit(a.canvas.Pixels, a.currentWidth, a.currentHeight)
	}
}

// syncOutputHeld reports whether a visible pane of the active tab is
// holding a synchronized-output frame that has not aged out yet.
func (a *App) syncOutputHeld() bool {
	t := a.activeTab()
	if t == nil || a.review != nil {
		return false
	}
	for _, p := range t.visiblePanes() {
		if p.Term.SynchronizedOutput() && !p.Term.SynchronizedOutputExpired(syncOutputTimeout) {
			return true
		}
	}
	return false
}

// presentSyncFrame presents a frame held back by synchronized output
// once no visible pane is holding it any more, or it has aged out.
// The event loop calls it on a short ticker while a frame is pending.
func (a *App) presentSyncFrame(cursorBlink bool) {
	if !a.syncPresentPending {
		return
	}
	if a.syncOutputHeld() {
		return
	}
	a.renderScreen(cursorBlink)
}

// composeScreen draws the terminal into the canvas without showing it. It
// reports false when there is nothing to draw.
func (a *App) composeScreen(cursorBlink bool) bool {
	t := a.activeTab()
	if t == nil || t.focused == nil {
		return false
	}
	tabInfos := make([]render.TabInfo, len(a.tabs))
	for i, tab := range a.tabs {
		tabInfos[i] = render.TabInfo{
			ID:      tab.ID,
			Title:   tab.Title(),
			Active:  i == a.activeTabIdx,
			HasBell: tab.HasBell,
		}
	}

	focused := t.focused
	activeTerm := focused.Term
	th := activeTerm.Theme()
	hud := fmt.Sprintf("%dx%d", a.paneCols, a.paneRows)

	if a.hudNotice != "" {
		if time.Now().Before(a.hudNoticeUntil) {
			hud = a.hudNotice
			if len([]rune(hud)) > 60 {
				hud = string([]rune(hud)[:57]) + "..."
			}
		} else {
			a.hudNotice = ""
		}
	}

	a.canvas.RenderChrome(th, hud, tabInfos)
	if a.review != nil {
		a.renderReview()
		return true
	}
	panes := t.visiblePanes()
	for _, p := range panes {
		if p != focused {
			a.canvas.RenderPane(p.Term, a.paneView(p, false), cursorBlink, nil, 0, nil, "", nil)
		}
	}
	focusedView := a.paneView(focused, true)
	if len(panes) > 1 {
		gaps := make([]render.PaneView, len(a.gaps))
		for i, g := range a.gaps {
			gaps[i] = render.PaneView{X: g.X, Y: g.Y, W: g.W, H: g.H}
		}
		a.canvas.RenderDividers(th, gaps, focusedView)
	}
	a.canvas.RenderPane(activeTerm, focusedView, cursorBlink, a.searchMatches, a.activeSearchIdx, a.hoveredURL, a.activeGhostText, a.activeDiag)
	for _, pane := range panes {
		a.paintRemote(pane)
	}
	a.canvas.RenderBorder(th)
	if a.pendingPaste != "" {
		a.canvas.HostBadge(4, render.HeaderHeight, int(a.currentWidth)-8, a.charH+6, "Paste multiple lines? Enter confirms, Esc cancels    "+a.pasteHost, 0xffbc56)
		return true
	}

	if a.isSearchOpen {
		matchCount := 0
		if len(a.searchMatches) > 0 {
			matchCount = a.activeSearchIdx + 1
		}
		a.canvas.RenderSearchBar(th, a.searchQuery, matchCount, len(a.searchMatches))
	}

	if a.isPrefOpen {
		a.canvas.RenderPreferencesModal(th, a.prefIndex, getSettingsItems(a.config, a.isSearchOpen), a.savedThemeID)
	}
	return true
}

func writePTY(p *pty.TerminalPTY, data []byte) {
	if _, err := p.Write(data); err != nil && !errors.Is(err, os.ErrClosed) {
		fmt.Fprintf(os.Stderr, "terrat: failed to write to PTY: %v\n", err)
	}
}

func (a *App) doWritePastedText(text string) {
	p := a.activePane()
	if p == nil {
		return
	}

	text = strings.ReplaceAll(text, "\x1b[200~", "")
	text = strings.ReplaceAll(text, "\x1b[201~", "")
	text = strings.ReplaceAll(text, "\u009b200~", "")
	text = strings.ReplaceAll(text, "\u009b201~", "")
	activeTerm := p.Term
	activePTY := p.PTY
	var toSend []byte
	if a.config.BracketedPaste && activeTerm.BracketedPaste() {
		toSend = []byte("\x1b[200~" + text + "\x1b[201~")
	} else {
		toSend = []byte(text)
	}
	writePTY(activePTY, toSend)
	activeTerm.ResetScroll()
	a.triggerRedraw()
}

func (a *App) handlePastedData(pastedBytes []byte) {
	p := a.activePane()
	if len(pastedBytes) == 0 || p == nil {
		return
	}
	raw := string(pastedBytes)
	var text string

	if a.config.SanitizePaste {
		res := paste.Sanitize(raw)
		text = res.Sanitized

		if len(res.Warnings) > 0 {
			a.hudNotice = strings.Join(res.Warnings, "; ")
			a.hudNoticeUntil = time.Now().Add(4 * time.Second)
		}
	} else {
		text = raw
	}

	if text == "" {
		return
	}

	if a.config.ConfirmProdPaste && strings.ContainsAny(text, "\r\n") {
		dest := p.PTY.ForegroundSSH()
		if p.remote.prod && dest != p.remote.dest {
			a.showNotice("SSH target changed. Paste cancelled")
			return
		}
		if classifySSH(dest, a.config.SSHHosts).prod {
			a.pendingPaste = text
			a.pasteHost = dest
			a.triggerRedraw()
			return
		}
	}
	activeTerm := p.Term
	activePTY := p.PTY
	if !activePTY.IsForegroundShell() || a.isPasswordPrompt(activeTerm) || strings.Contains(text, "\n") {
		a.currentInputBuffer = ""
	} else {
		a.currentInputBuffer += text
	}
	a.updateGhostText()
	a.updateDiagnostics()

	a.doWritePastedText(text)
}

func (a *App) updateScrollbar(eventY int) {
	p := a.activePane()
	if p == nil {
		return
	}
	activeTerm := p.Term
	maxScroll := activeTerm.ScrollbackLen()
	if maxScroll <= 0 {
		return
	}
	v := a.paneView(p, true)
	trackY := v.TrackY
	trackH := v.TrackH
	if trackH <= 24 {
		return
	}
	totalLines := maxScroll + a.paneRows
	thumbH := (a.paneRows * trackH) / totalLines
	if thumbH < 20 {
		thumbH = 20
	}
	if thumbH > trackH {
		thumbH = trackH
	}
	availH := trackH - thumbH
	if availH <= 0 {
		return
	}
	clickY := eventY - trackY - (thumbH / 2)
	if clickY < 0 {
		clickY = 0
	}
	if clickY > availH {
		clickY = availH
	}
	progress := float64(clickY) / float64(availH)
	targetOff := int(float64(maxScroll)*(1.0-progress) + 0.5)
	activeTerm.SetScrollOff(targetOff)
	a.triggerRedraw()
}

// pollConfigReload adopts an external config edit, if the file
// changed since the last poll. A bad edit keeps the last good config
// and is reported once, by the reloader.
func (a *App) pollConfigReload() {
	if a.reloader == nil {
		return
	}
	changed, err := a.reloader.Poll()
	if err != nil {
		a.showNotice("Config reload: " + err.Error())
		return
	}
	if !changed {
		return
	}
	a.applyReloadedConfig(a.reloader.Config(), a.reloader.Bindings())
	a.showNotice("Config reloaded")
}

// applyReloadedConfig swaps in a freshly loaded config and bindings
// and reapplies everything the running window shows: theme, opacity,
// font size, Rewind, diagnostics and ghost text, and the session
// opt-ins. Shell choice applies to new panes only.
func (a *App) applyReloadedConfig(cfg *config.Config, bindings *config.Bindings) {
	old := a.config
	a.config = cfg
	a.setKeybindings(bindings)
	if cfg.Theme != old.Theme {
		a.savedThemeID = cfg.Theme
		a.activeTheme = terminal.ResolveTheme(cfg.Theme, a.systemIsDark)
		for _, p := range a.paneByID {
			p.Term.SetTheme(a.activeTheme)
		}
	}
	if cfg.Opacity != old.Opacity && a.win != nil {
		a.win.SetOpacity(cfg.Opacity)
	}
	if cfg.FontSize != old.FontSize {
		if err := a.fontEngine.SetFontSize(cfg.FontSize * a.displayScale); err == nil {
			a.charW = a.fontEngine.CharWidth()
			a.charH = a.fontEngine.CharHeight()
			a.canvas.Resize(int(a.currentWidth), int(a.currentHeight))
			a.relayout()
		}
	}
	if cfg.Rewind != old.Rewind {
		a.setRewind(cfg.Rewind)
	}
	if cfg.Diagnostics != old.Diagnostics {
		if !cfg.Diagnostics {
			a.activeDiag = nil
		} else {
			a.updateDiagnostics()
		}
	}
	if cfg.GhostText != old.GhostText {
		if !cfg.GhostText {
			a.activeGhostText = ""
		} else {
			a.updateGhostText()
		}
	}
	if cfg.RestoreLayout != old.RestoreLayout {
		if err := a.sessionEnabledChanged(cfg.RestoreLayout); err != nil {
			a.showNotice("Session save failed: " + err.Error())
		}
	}
	a.triggerRedraw()
}

// drainClipboardRequests applies queued OSC 52 requests from a pane.
// A set request puts its text on the window clipboard (the primary
// selection is left alone; OSC 52 selections other than "c" are
// treated the same, as the window has one clipboard to offer).
// A query is deliberately never answered: replying would hand the
// clipboard to whatever program asked, and the window offers no
// synchronous clipboard read to answer with anyway. Programs that
// need the clipboard can ask the user to paste.
func (a *App) drainClipboardRequests(p *Pane) {
	if p == nil || p.Term == nil || a.win == nil {
		return
	}
	for _, req := range p.Term.DrainClipboardRequests() {
		if req.Query {
			continue
		}
		a.win.SetClipboard(req.Data)
	}
}

func (a *App) ExitCode() int {
	return a.exitCode
}

func (a *App) Close() {
	a.closeOnce.Do(func() {
		// Final session save and clean-exit mark while the panes are
		// still alive; their working directories feed the snapshot.
		if err := a.sessionShutdown(); err != nil {
			fmt.Fprintf(os.Stderr, "terrat: session save: %v\n", err)
		}
		a.releaseSessionWire()
		a.releaseRewindWire()
		a.releasePaneOps()
		a.releaseKeybindings()
		if a.cancel != nil {
			a.cancel()
		}
		var panes []*Pane
		for _, t := range a.tabs {
			panes = append(panes, t.panes()...)
		}
		for _, p := range panes {
			p.Close()
		}

		done := make(chan struct{})
		go func() {
			for _, p := range panes {
				<-p.Done()
			}
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		if a.win != nil {
			a.win.Close()
		}
		if a.fontEngine != nil {
			a.fontEngine.Close()
		}
	})
}

func (a *App) Run() error {
	cursorTicker := time.NewTicker(500 * time.Millisecond)
	defer cursorTicker.Stop()
	cursorBlink := true
	sample := time.NewTicker(80 * time.Millisecond)
	defer sample.Stop()
	save := time.NewTicker(3 * time.Second)
	defer save.Stop()
	// Config hot reload: Poll only stats the file until it changes.
	configPoll := time.NewTicker(500 * time.Millisecond)
	defer configPoll.Stop()
	// Presents frames held by synchronized output once they end or
	// age out; idle-cheap because presentSyncFrame checks a flag.
	syncPresent := time.NewTicker(16 * time.Millisecond)
	defer syncPresent.Stop()
	a.refreshHosts()

	var autoScrollTicker *time.Ticker
	defer func() {
		if autoScrollTicker != nil {
			autoScrollTicker.Stop()
		}
	}()

	a.renderScreen(cursorBlink)

	xEventCh := a.win.Events()
	var pendingEvent platform.Event

	// the welcome animates on its own frame clock
	var welcomeTicker *time.Ticker
	defer func() {
		if welcomeTicker != nil {
			welcomeTicker.Stop()
		}
	}()

	for {
		var ev platform.Event
		var ok bool

		var welcomeCh <-chan time.Time
		if a.welcome != nil {
			if welcomeTicker == nil {
				welcomeTicker = time.NewTicker(time.Second / 60)
			}
			welcomeCh = welcomeTicker.C
		} else if welcomeTicker != nil {
			welcomeTicker.Stop()
			welcomeTicker = nil
		}

		if pendingEvent != nil {
			ev = pendingEvent
			pendingEvent = nil
			ok = true
		} else {
			var autoScrollCh <-chan time.Time
			if a.isSelecting && a.dragScrollDelta != 0 {
				if autoScrollTicker == nil {
					autoScrollTicker = time.NewTicker(40 * time.Millisecond)
				}
				autoScrollCh = autoScrollTicker.C
			} else if autoScrollTicker != nil {
				autoScrollTicker.Stop()
				autoScrollTicker = nil
			}

			select {
			case <-a.ctx.Done():
				a.Close()
				return nil

			case paneID := <-a.tabExitNotifyCh:
				if p := a.paneByID[paneID]; p != nil {
					a.closePane(p)
				}
				continue

			case paneID := <-a.ptyDataNotifyCh:
				activeUpdated := false
				redrawNeeded := false
				note := func(id int) {
					p := a.paneByID[id]
					if p == nil {
						return
					}
					a.capture(p, time.Now(), false)
					a.drainClipboardRequests(p)
					t := a.paneTab[p]
					if t == a.activeTab() {
						redrawNeeded = true
						if p == t.focused {
							activeUpdated = true
						}
					} else if t != nil && !t.HasBell {
						t.HasBell = true
						redrawNeeded = true
					}
				}
				note(paneID)
				draining := true
				for drained := 0; draining && drained < cap(a.ptyDataNotifyCh); drained++ {
					select {
					case nextID := <-a.ptyDataNotifyCh:
						note(nextID)
					default:
						draining = false
					}
				}
				if activeUpdated && a.isSearchOpen {
					a.updateSearchMatches()
				}
				if redrawNeeded {
					a.triggerRedraw()
				}
				continue

			case tm := <-a.tabTitleNotifyCh:
				if p := a.paneByID[tm.paneID]; p != nil {
					p.Title = tm.title
					if t := a.paneTab[p]; t != nil && t.focused == p {
						if t == a.activeTab() {
							a.currentTitle = tm.title
							a.win.SetTitle(AppName + " - " + tm.title)
						}
						a.triggerRedraw()
					}
				}
				continue

			case <-welcomeCh:
				if a.welcome != nil && a.welcome.Animating() {
					a.renderWelcome()
				}
				continue

			case now := <-sample.C:
				for _, p := range a.paneByID {
					if p.history.dirty {
						a.capture(p, now, false)
					}
					a.captureRewindScreen(p, now, false)
					a.drainClipboardRequests(p)
				}
				continue
			case now := <-save.C:
				a.sessionTick(now)
				if err := a.sessionTakeError(); err != nil {
					a.showNotice("Session save failed: " + err.Error())
				}
				if err := a.rewindTakeError(); err != nil {
					a.showNotice("Rewind capture failed: " + err.Error())
				}
				continue
			case <-configPoll.C:
				a.pollConfigReload()
				continue
			case <-syncPresent.C:
				a.presentSyncFrame(cursorBlink)
				continue
			case <-cursorTicker.C:
				a.refreshHosts()
				cursorBlink = !cursorBlink
				a.canvas.SetBlinkPhase(cursorBlink)
				a.triggerRedraw()
				continue

			case <-a.redrawCh:
				drainChannel(a.redrawCh)
				a.renderScreen(cursorBlink)
				continue

			case <-autoScrollCh:
				if p := a.activePane(); a.isSelecting && a.dragScrollDelta != 0 && p != nil {
					activeTerm := p.Term
					activeTerm.ScrollKeepSelection(a.dragScrollDelta)
					if a.dragScrollDelta > 0 {
						activeTerm.UpdateSelection(a.lastDragCol, 0)
					} else {
						activeTerm.UpdateSelection(a.lastDragCol, a.paneRows-1)
					}
					a.triggerRedraw()
				}
				continue

			case ev, ok = <-xEventCh:
				if !ok {
					a.Close()
					return nil
				}
			}
		}

		if shouldExit := a.handleEvent(ev, &pendingEvent, xEventCh); shouldExit {
			// Close here, not only via main's defer: main exits with
			// os.Exit, which does not run deferred calls, and the
			// session's clean-exit mark must land.
			a.Close()
			return nil
		}

		runtime.Gosched()
	}
}
