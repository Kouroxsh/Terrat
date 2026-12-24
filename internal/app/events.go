package app

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Kouroxsh/Terrat/internal/platform"
	"github.com/Kouroxsh/Terrat/internal/render"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

func (a *App) toCellCoords(pixelX, pixelY int) (int, int) {
	return a.toCellCoordsIn(a.activeRect(), pixelX, pixelY)
}

// toCellCoordsIn maps a window pixel to a cell of the grid at r, clamped to it.
func (a *App) toCellCoordsIn(r Rect, pixelX, pixelY int) (int, int) {
	cols, rows := cellsOf(r, a.charW, a.charH)
	cx := (pixelX - r.X) / a.charW
	cy := (pixelY - r.Y) / a.charH
	if pixelX < r.X {
		cx = 0
	}
	if pixelY < r.Y {
		cy = 0
	}
	return min(cx, cols-1), min(cy, rows-1)
}

func (a *App) sendMouseEvent(btn int, press bool, pixelX, pixelY int, state uint16) bool {
	p := a.activePane()
	if p == nil {
		return false
	}
	return a.sendMouseEventTo(p, a.activeRect(), btn, press, pixelX, pixelY, state)
}

// sendMouseEventTo reports a mouse press, release or motion to p's
// program when it enabled mouse tracking. btn is the xterm button
// code without modifiers: 0/1/2 for left/middle/right, 64/65 for
// wheel up/down, 32+button for motion with a button held, 35 for
// motion with none. Motion is only reported at the DEC level the
// program asked for: 1000 press/release only, 1002 adds motion while
// a button is held, 1003 adds all motion. Encoding follows the
// program's choice: SGR (1006) first, then URXVT (1015), then the
// legacy X10 form, which cannot express releases or coordinates past
// 223 and so drops those.
func (a *App) sendMouseEventTo(p *Pane, r Rect, btn int, press bool, pixelX, pixelY int, state uint16) bool {
	cx, cy := a.toCellCoordsIn(r, pixelX, pixelY)
	data, ok := encodeMouseEvent(p.Term, btn, press, cx+1, cy+1, state)
	if !ok {
		return false
	}
	writePTY(p.PTY, data)
	return true
}

// encodeMouseEvent is the wire form of a mouse report at 1-based
// col/row, or ok=false when the program's DEC level or encoding
// cannot express it.
func encodeMouseEvent(term *terminal.Terminal, btn int, press bool, col, row int, state uint16) ([]byte, bool) {
	mode := term.MouseMode()
	if mode == terminal.MouseModeNone {
		return nil, false
	}
	isMotion := btn >= 32 && btn < 64
	if isMotion {
		switch mode {
		case terminal.MouseModeAnyEvent:
		case terminal.MouseModeButtonEvent:
			if btn == 35 {
				return nil, false // no button held: 1002 stays silent
			}
		default:
			return nil, false
		}
	}
	cb := btn
	if state&platform.ModShift != 0 {
		cb |= 4
	}
	if state&platform.ModAlt != 0 {
		cb |= 8
	}
	if state&platform.ModCtrl != 0 {
		cb |= 16
	}
	switch {
	case term.MouseSGR():
		terminator := 'M'
		if !press {
			terminator = 'm'
		}
		return []byte(fmt.Sprintf("\x1b[<%d;%d;%d%c", cb, col, row, terminator)), true
	case term.MouseURXVT():
		// CSI 32+button ; col ; row M. Releases use button code 3,
		// like the legacy form; there is no release terminator.
		if !press && !isMotion {
			cb = (cb &^ 3) | 3
		}
		return []byte(fmt.Sprintf("\x1b[%d;%d;%dM", cb+32, col, row)), true
	case press || isMotion:
		if col > 223 || row > 223 {
			return nil, false
		}
		return []byte{0x1b, '[', 'M', byte(cb + 32), byte(col + 32), byte(row + 32)}, true
	}
	return nil, false
}

// mouseMotionBtn is the button code for a motion report given the
// button currently held (-1 for none).
func mouseMotionBtn(held int) int {
	if held < 0 {
		return 35
	}
	return 32 + held
}

// toggleRewind flips the Rewind opt-in and persists it. Turning it
// off stops capture and clears this window's in-memory timelines, but
// deliberately does not delete stored entries: disabling is a pause,
// not an erase. Deletion is explicit, in the review UI.
func (a *App) toggleRewind() {
	a.setRewind(!a.config.Rewind)
	if err := a.saveConfig(); err != nil {
		a.setRewind(false)
		a.showNotice("Rewind off here. Could not save preference")
	} else if a.config.Rewind {
		a.showNotice("Rewind on: visible secrets can be captured")
	} else {
		a.showNotice("Rewind off; stored history kept (clear it in review)")
	}
}

func (a *App) executeSettingsAction(item render.PrefOption, isSecondaryAction bool) {
	switch item.ID {
	case "rewind":
		a.toggleRewind()
	case "layout":
		a.config.RestoreLayout = !a.config.RestoreLayout
		if err := a.sessionEnabledChanged(a.config.RestoreLayout); err != nil {
			a.showNotice("Session save failed: " + err.Error())
		}
		_ = a.saveConfig()
	case "confirm_prod":
		a.config.ConfirmProdPaste = !a.config.ConfirmProdPaste
		_ = a.saveConfig()
	case "diagnostics":
		a.config.Diagnostics = !a.config.Diagnostics
		_ = a.saveConfig()
		if !a.config.Diagnostics {
			a.activeDiag = nil
		} else {
			a.updateDiagnostics()
		}
	case "ghost_text":
		a.config.GhostText = !a.config.GhostText
		_ = a.saveConfig()
		if !a.config.GhostText {
			a.activeGhostText = ""
		} else {
			a.updateGhostText()
		}
	case "sanitize_paste":
		a.config.SanitizePaste = !a.config.SanitizePaste
		_ = a.saveConfig()
	case "search":
		a.isSearchOpen = !a.isSearchOpen
		if a.isSearchOpen {
			a.isPrefOpen = false
			a.updateSearchMatches()
			a.scrollToActiveMatch()
		}
	case "theme":
		themesList := []string{"terrat", "terrat-light", "tokyo-night", "catppuccin-mocha", "minecraft", "tokyo-day", "solarized-light", "auto"}
		curIdx := 0
		for i, thID := range themesList {
			if thID == a.config.Theme {
				curIdx = i
				break
			}
		}
		nextIdx := (curIdx + 1) % len(themesList)
		if isSecondaryAction {
			nextIdx = (curIdx - 1 + len(themesList)) % len(themesList)
		}
		a.config.Theme = themesList[nextIdx]
		a.savedThemeID = a.config.Theme
		_ = a.saveConfig()
		a.activeTheme = terminal.ResolveTheme(a.savedThemeID, a.systemIsDark)
		for _, p := range a.paneByID {
			p.Term.SetTheme(a.activeTheme)
		}
	case "font_size":
		if isSecondaryAction {
			a.applyZoom(platform.ActionZoomOut)
		} else {
			a.applyZoom(platform.ActionZoomIn)
		}
	case "opacity":
		opacities := []float64{1.0, 0.95, 0.90, 0.85, 0.80, 0.75}
		curIdx := 0
		for i, op := range opacities {
			diff := op - a.config.Opacity
			if diff < 0 {
				diff = -diff
			}
			if diff < 0.02 {
				curIdx = i
				break
			}
		}
		nextIdx := (curIdx + 1) % len(opacities)
		if isSecondaryAction {
			nextIdx = (curIdx - 1 + len(opacities)) % len(opacities)
		}
		a.config.Opacity = opacities[nextIdx]
		_ = a.saveConfig()
		a.win.SetOpacity(a.config.Opacity)
	}
	a.triggerRedraw()
}

// updateLinkHover tracks the OSC 8 hyperlink under the pointer, in
// whichever visible pane it is, and tells the canvas to underline it.
func (a *App) updateLinkHover(x, y int) {
	var link *terminal.Hyperlink
	if p := a.paneHitAt(x, y); p != nil {
		if r, ok := a.rects[p]; ok && r.contains(x, y) {
			cx, cy := a.toCellCoordsIn(r, x, y)
			if hl, found := p.Term.HyperlinkAt(cx, cy); found {
				link = &hl
			}
		}
	}
	same := (link == nil && a.hoveredLink == nil) ||
		(link != nil && a.hoveredLink != nil && *link == *a.hoveredLink)
	if same {
		return
	}
	a.hoveredLink = link
	if link != nil {
		a.canvas.SetHoveredLink(link.ID, link.URI)
	} else {
		a.canvas.SetHoveredLink("", "")
	}
	a.triggerRedraw()
}

// updateURLHover tracks a plain-text URL under the pointer in the
// focused pane, for Ctrl+click.
func (a *App) updateURLHover(x, y int) {
	activeTerm := a.activePane().Term
	cx, cy := a.toCellCoords(x, y)
	rowStr := activeTerm.GetViewportRowString(cy)
	var foundURL *render.URLRange
	for _, m := range urlRegex.FindAllStringIndex(rowStr, -1) {
		// Regex offsets are bytes; grid columns are runes.
		startCol := utf8.RuneCountInString(rowStr[:m[0]])
		endCol := utf8.RuneCountInString(rowStr[:m[1]])
		if cx >= startCol && cx < endCol {
			urlStr := strings.TrimRight(rowStr[m[0]:m[1]], ".,;:!?)'\"")
			foundURL = &render.URLRange{
				Row:      cy,
				StartCol: startCol,
				EndCol:   startCol + utf8.RuneCountInString(urlStr) - 1,
				URL:      urlStr,
			}
			break
		}
	}
	same := (foundURL == nil && a.hoveredURL == nil) ||
		(foundURL != nil && a.hoveredURL != nil &&
			foundURL.URL == a.hoveredURL.URL && foundURL.Row == a.hoveredURL.Row &&
			foundURL.StartCol == a.hoveredURL.StartCol)
	if same {
		return
	}
	a.hoveredURL = foundURL
	a.triggerRedraw()
}

// reportFocus sends DEC 1004 focus in/out to the focused pane's
// program, when it asked for focus reporting.
func (a *App) reportFocus(focused bool) {
	if p := a.activePane(); p != nil {
		if data := p.Term.FocusEvent(focused); len(data) > 0 {
			writePTY(p.PTY, data)
		}
	}
}

func (a *App) handleEvent(ev platform.Event, pendingEvent *platform.Event, xEventCh <-chan platform.Event) bool {
	if _, isClose := ev.(platform.CloseRequestEvent); isClose {
		// Run closes the app (session save, clean-exit mark) on exit.
		return true
	}
	if key, ok := ev.(platform.KeyPressEvent); ok {
		// The release guard comes first, before every modal: a release
		// is never a shortcut, never modal input and never legacy
		// bytes. It is reported to the program only when the press
		// was not consumed and the kitty flags ask for it.
		if key.Type == platform.KeyRelease {
			a.handleKeyRelease(key)
			return false
		}
		if a.welcome != nil {
			a.recordConsumed(key, consumedKey{modal: true})
			if handled, exit := a.handleWelcomeEvent(ev, pendingEvent, xEventCh); handled {
				return exit
			}
		}
		if a.activePane() == nil {
			return false
		}
		a.handleKeyEvent(key)
		return false
	}
	if a.welcome != nil {
		if handled, exit := a.handleWelcomeEvent(ev, pendingEvent, xEventCh); handled {
			return exit
		}
	}
	if a.activePane() == nil {
		return false
	}
	if a.review != nil && a.reviewEvent(ev) {
		return false
	}
	if a.pendingPaste != "" {
		switch ev.(type) {
		case platform.ButtonPressEvent:
			a.pendingPaste = ""
			a.triggerRedraw()
			return false
		case platform.FocusOutEvent:
			// Cancel the confirmation, but let focus handling run.
			a.pendingPaste = ""
		case platform.PasteNotifyEvent, platform.ButtonReleaseEvent, platform.MotionNotifyEvent:
			return false
		}
	}
	activeTerm := a.activePane().Term

	switch e := ev.(type) {
	case platform.MotionNotifyEvent:
		lastMotion := e
	drainMotion:
		for {
			select {
			case nextEv, ok := <-xEventCh:
				if !ok {
					return true
				}
				if m, isMotion := nextEv.(platform.MotionNotifyEvent); isMotion {
					lastMotion = m
					continue
				}
				*pendingEvent = nextEv
				break drainMotion
			default:
				break drainMotion
			}
		}
		e = lastMotion
		x, y := int(e.EventX), int(e.EventY)

		// Pane/tab drags (divider, tab reorder, Ctrl+Shift pane drag)
		// own motion while they run.
		if a.paneOpsMouseMotion(x, y, e.State) {
			return false
		}

		if a.isDraggingScrollbar {
			if e.State&platform.ButtonMask1 != 0 {
				a.updateScrollbar(y)
			}
			return false
		}

		if e.State&platform.ButtonMask1 != 0 && a.isSelecting {
			gridEndY := a.gridStartY + a.paneRows*a.charH
			cx, cy := a.toCellCoords(x, y)
			cx = a.canvas.LogicalColumnAt(x, cy, cx)
			a.lastDragCol = cx
			switch {
			case y < a.gridStartY:
				dist := min((a.gridStartY-y)/a.charH+1, 5)
				a.dragScrollDelta = dist
				activeTerm.ScrollKeepSelection(a.dragScrollDelta)
				activeTerm.UpdateSelection(cx, 0)
			case y >= gridEndY:
				dist := min((y-gridEndY)/a.charH+1, 5)
				a.dragScrollDelta = -dist
				activeTerm.ScrollKeepSelection(a.dragScrollDelta)
				activeTerm.UpdateSelection(cx, a.paneRows-1)
			default:
				a.dragScrollDelta = 0
				activeTerm.UpdateSelection(cx, cy)
			}
			a.triggerRedraw()
			return false
		}

		// Mouse reporting motion (DEC 1002/1003): the program under the
		// pointer gets it, unless Shift is held for selection. A held
		// button reported earlier keeps reporting even over another
		// pane, to the pane that took the press.
		if e.State&platform.ModShift == 0 {
			held := -1
			if a.mouseBtnHeld {
				held = a.mouseHeldBtn
			}
			if held >= 0 {
				if a.sendMouseEvent(mouseMotionBtn(held), true, x, y, e.State) {
					return false
				}
			} else if p := a.paneHitAt(x, y); p != nil {
				if a.sendMouseEventTo(p, a.rects[p], mouseMotionBtn(-1), true, x, y, e.State) {
					return false
				}
			}
		}

		// Hover: OSC 8 hyperlinks underline under the pointer; plain
		// URLs highlight only with Ctrl held (and not Ctrl+Shift,
		// which starts a pane drag). Ctrl+click opens either.
		isCtrl := e.State&platform.ModCtrl != 0
		isShift := e.State&platform.ModShift != 0
		a.updateLinkHover(x, y)
		if isCtrl && !isShift && a.activeRect().contains(x, y) {
			a.updateURLHover(x, y)
		} else if a.hoveredURL != nil {
			a.hoveredURL = nil
			a.triggerRedraw()
		}

		switch {
		case isCtrl && !isShift && (a.hoveredURL != nil || a.hoveredLink != nil):
			a.win.SetCursorType(platform.CursorPointer)
		default:
			if cursor, ok := a.dividerCursorAt(x, y); ok {
				a.win.SetCursorType(cursor)
				break
			}
			dir := platform.GetResizeDirection(x, y, int(a.currentWidth), int(a.currentHeight), 8)
			switch dir {
			case platform.ResizeTopLeft:
				a.win.SetCursorType(platform.CursorResizeTopLeft)
			case platform.ResizeTop:
				a.win.SetCursorType(platform.CursorResizeTop)
			case platform.ResizeTopRight:
				a.win.SetCursorType(platform.CursorResizeTopRight)
			case platform.ResizeRight:
				a.win.SetCursorType(platform.CursorResizeRight)
			case platform.ResizeBottomRight:
				a.win.SetCursorType(platform.CursorResizeBottomRight)
			case platform.ResizeBottom:
				a.win.SetCursorType(platform.CursorResizeBottom)
			case platform.ResizeBottomLeft:
				a.win.SetCursorType(platform.CursorResizeBottomLeft)
			case platform.ResizeLeft:
				a.win.SetCursorType(platform.CursorResizeLeft)
			default:
				if a.overScrollbar(x, y) && activeTerm.ScrollbackLen() > 0 {
					a.win.SetCursorType(platform.CursorDefault)
				} else if y < render.HeaderHeight {
					isPointer := x <= 65 ||
						(a.canvas.NewTabHitBox[1] > 0 && x >= a.canvas.NewTabHitBox[0] && x <= a.canvas.NewTabHitBox[1])
					for _, hb := range a.canvas.TabHitBoxes {
						if x >= hb.CloseX && x <= hb.CloseEndX {
							isPointer = true
							break
						}
					}
					if isPointer {
						a.win.SetCursorType(platform.CursorPointer)
					} else {
						a.win.SetCursorType(platform.CursorDefault)
					}
				} else {
					a.win.SetCursorType(platform.CursorText)
				}
			}
		}

	case platform.ButtonPressEvent:
		isCtrl := (e.State & platform.ModCtrl) != 0

		if isCtrl {
			switch e.Detail {
			case 4:
				a.applyZoom(platform.ActionZoomIn)
				return false
			case 5:
				a.applyZoom(platform.ActionZoomOut)
				return false
			}
		}

		switch e.Detail {
		case 1:
			// Ctrl+click opens a link; Ctrl+Shift+press is a pane
			// drag instead, so Shift excludes the click.
			if isCtrl && e.State&platform.ModShift == 0 {
				a.updateLinkHover(int(e.EventX), int(e.EventY))
				if a.hoveredLink != nil {
					openURL(a.hoveredLink.URI)
					return false
				}
				if a.activeRect().contains(int(e.EventX), int(e.EventY)) {
					a.updateURLHover(int(e.EventX), int(e.EventY))
				}
				if a.hoveredURL != nil {
					openURL(a.hoveredURL.URL)
					return false
				}
			}

			if a.isPrefOpen {
				items := getSettingsItems(a.config, a.isSearchOpen)
				modalX := a.canvas.PrefModalBox[0]
				modalY := a.canvas.PrefModalBox[1]
				modalW := a.canvas.PrefModalBox[2]
				modalH := a.canvas.PrefModalBox[3]
				rowH := a.canvas.PrefModalBox[4]
				headerH := render.PreferencesHeaderHeight
				if a.activeTheme.ID == "minecraft" {
					headerH = 40
				}

				px := int(e.EventX)
				py := int(e.EventY)

				if px >= modalX && px < modalX+modalW && py >= modalY && py < modalY+modalH {
					optStartY := modalY + headerH + 4
					if py >= optStartY && py < optStartY+a.canvas.PrefCount*rowH {
						clickedIdx := a.canvas.PrefStart + (py-optStartY)/rowH
						if clickedIdx >= 0 && clickedIdx < len(items) {
							a.prefIndex = clickedIdx
							a.executeSettingsAction(items[clickedIdx], false)
						}
					}
				} else {
					a.isPrefOpen = false
					a.triggerRedraw()
				}
				return false
			}

			// Divider, tab and Ctrl+Shift pane drags start here.
			if a.paneOpsMousePress(int(e.EventX), int(e.EventY), e.State) {
				return false
			}

			if int(e.EventY) >= render.HeaderHeight {
				if p := a.paneHitAt(int(e.EventX), int(e.EventY)); p != nil && p != a.activePane() {
					a.focusPane(p)
					a.renderScreen(true)
					activeTerm = p.Term
				}
			}

			if a.overScrollbar(int(e.EventX), int(e.EventY)) {
				if activeTerm.ScrollbackLen() > 0 {
					a.isSelecting = false
					a.dragScrollDelta = 0
					a.isDraggingScrollbar = true
					a.updateScrollbar(int(e.EventY))
					return false
				}
			}

			dir := platform.GetResizeDirection(int(e.EventX), int(e.EventY), int(a.currentWidth), int(a.currentHeight), 8)
			if dir != platform.ResizeNone {
				a.win.StartResize(dir, e.RootX, e.RootY)
				return false
			}

			if int(e.EventY) < render.HeaderHeight {
				if int(e.EventX) >= int(a.currentWidth)-36 {
					a.Close()
					return true
				} else if int(e.EventX) >= int(a.currentWidth)-72 && int(e.EventX) < int(a.currentWidth)-36 {
					a.win.ToggleMaximize()
					return false
				} else if int(e.EventX) >= int(a.currentWidth)-108 && int(e.EventX) < int(a.currentWidth)-72 {
					a.win.Minimize()
					return false
				} else if int(e.EventX) >= int(a.currentWidth)-144 && int(e.EventX) < int(a.currentWidth)-108 {
					a.isPrefOpen = !a.isPrefOpen
					a.prefIndex = 0
					a.triggerRedraw()
					return false
				}

				if a.canvas.NewTabHitBox[1] > 0 && int(e.EventX) >= a.canvas.NewTabHitBox[0] && int(e.EventX) <= a.canvas.NewTabHitBox[1] {
					if err := a.openTab(""); err != nil {
						a.reportTabError(err)
					}
					return false
				}

				for _, thb := range a.canvas.TabHitBoxes {
					if int(e.EventX) >= thb.CloseX && int(e.EventX) <= thb.CloseEndX {
						if idx := a.tabIndexByID(thb.ID); idx >= 0 {
							a.closeTab(idx)
						}
						return false
					}
				}

				for _, thb := range a.canvas.TabHitBoxes {
					if int(e.EventX) >= thb.StartX && int(e.EventX) <= thb.EndX {
						if idx := a.tabIndexByID(thb.ID); idx >= 0 && idx != a.activeTabIdx {
							a.switchTab(idx)
						}
						return false
					}
				}

				now := time.Now()
				if now.Sub(a.lastHeaderClickTime) < 300*time.Millisecond {
					dx := int(e.EventX) - a.lastHeaderClickX
					dy := int(e.EventY) - a.lastHeaderClickY
					if dx < 0 {
						dx = -dx
					}
					if dy < 0 {
						dy = -dy
					}
					if dx <= 5 && dy <= 5 {
						a.win.ToggleMaximize()
						a.lastHeaderClickTime = time.Time{}
						return false
					}
				}
				a.lastHeaderClickTime = now
				a.lastHeaderClickX = int(e.EventX)
				a.lastHeaderClickY = int(e.EventY)

				a.win.StartDrag(e.RootX, e.RootY)
				return false
			}

			if activeTerm.MouseTracking() && (e.State&platform.ModShift) == 0 {
				if a.sendMouseEvent(0, true, int(e.EventX), int(e.EventY), e.State) {
					a.mouseBtnHeld, a.mouseHeldBtn = true, 0
					return false
				}
			}

			now := time.Now()
			cx, cy := a.toCellCoords(int(e.EventX), int(e.EventY))
			cx = a.canvas.LogicalColumnAt(int(e.EventX), cy, cx)
			dx := int(e.EventX) - a.lastClickX
			dy := int(e.EventY) - a.lastClickY
			if dx < 0 {
				dx = -dx
			}
			if dy < 0 {
				dy = -dy
			}
			if now.Sub(a.lastClickTime) < 350*time.Millisecond && dx <= 5 && dy <= 5 {
				a.clickCount++
			} else {
				a.clickCount = 1
			}
			a.lastClickTime = now
			a.lastClickX = int(e.EventX)
			a.lastClickY = int(e.EventY)

			switch a.clickCount {
			case 1:
				a.isDraggingScrollbar = false
				a.isSelecting = true
				a.dragScrollDelta = 0
				a.lastDragCol = cx
				activeTerm.StartSelection(cx, cy)
			case 2:
				a.isSelecting = false
				a.dragScrollDelta = 0
				activeTerm.SelectWord(cx, cy)
				if txt := activeTerm.GetSelectedText(); txt != "" {
					a.win.SetPrimary(txt)
				}
			default:
				a.isSelecting = false
				a.dragScrollDelta = 0
				activeTerm.SelectLine(cy)
				if txt := activeTerm.GetSelectedText(); txt != "" {
					a.win.SetPrimary(txt)
				}
			}
			a.triggerRedraw()
		case 2:
			if int(e.EventY) < render.HeaderHeight {
				for _, thb := range a.canvas.TabHitBoxes {
					if int(e.EventX) >= thb.StartX && int(e.EventX) <= thb.EndX {
						if idx := a.tabIndexByID(thb.ID); idx >= 0 {
							a.closeTab(idx)
						}
						return false
					}
				}
				return false
			}
			if p := a.paneHitAt(int(e.EventX), int(e.EventY)); p != nil && p != a.activePane() {
				a.focusPane(p)
				activeTerm = p.Term
			}
			if activeTerm.MouseTracking() && (e.State&platform.ModShift) == 0 {
				if a.sendMouseEvent(1, true, int(e.EventX), int(e.EventY), e.State) {
					a.mouseBtnHeld, a.mouseHeldBtn = true, 1
					return false
				}
			}
			a.win.PastePrimary()
		case 3:
			if p := a.paneHitAt(int(e.EventX), int(e.EventY)); p != nil && p != a.activePane() {
				a.focusPane(p)
				activeTerm = p.Term
			}
			if activeTerm.MouseTracking() && (e.State&platform.ModShift) == 0 {
				if a.sendMouseEvent(2, true, int(e.EventX), int(e.EventY), e.State) {
					a.mouseBtnHeld, a.mouseHeldBtn = true, 2
					return false
				}
			}
			if activeTerm.HasSelection() {
				text := activeTerm.GetSelectedText()
				if text != "" {
					a.win.SetClipboard(text)
					a.win.SetPrimary(text)
				}
				activeTerm.ClearSelection()
				a.triggerRedraw()
			} else {
				a.win.Paste()
			}
		case 4:
			if a.isPrefOpen {
				items := getSettingsItems(a.config, a.isSearchOpen)
				if a.prefIndex > 0 {
					a.prefIndex--
				} else {
					a.prefIndex = len(items) - 1
				}
				a.triggerRedraw()
				return false
			}
			if (e.State & platform.ModCtrl) != 0 {
				a.applyZoom(platform.ActionZoomIn)
				return false
			}
			wheelPane, wheelRect := a.activePane(), a.activeRect()
			if p := a.paneHitAt(int(e.EventX), int(e.EventY)); p != nil {
				wheelPane, wheelRect = p, a.rects[p]
			}
			if wheelPane.Term.MouseTracking() && (e.State&platform.ModShift) == 0 {
				if a.sendMouseEventTo(wheelPane, wheelRect, 64, true, int(e.EventX), int(e.EventY), e.State) {
					return false
				}
			}
			if wheelPane.Term.IsAlt() {
				writePTY(wheelPane.PTY, []byte("\x1b[A\x1b[A\x1b[A"))
			} else {
				wheelPane.Term.Scroll(3)
				a.triggerRedraw()
			}
		case 5:
			if a.isPrefOpen {
				items := getSettingsItems(a.config, a.isSearchOpen)
				if a.prefIndex < len(items)-1 {
					a.prefIndex++
				} else {
					a.prefIndex = 0
				}
				a.triggerRedraw()
				return false
			}
			if (e.State & platform.ModCtrl) != 0 {
				a.applyZoom(platform.ActionZoomOut)
				return false
			}
			wheelPane, wheelRect := a.activePane(), a.activeRect()
			if p := a.paneHitAt(int(e.EventX), int(e.EventY)); p != nil {
				wheelPane, wheelRect = p, a.rects[p]
			}
			if wheelPane.Term.MouseTracking() && (e.State&platform.ModShift) == 0 {
				if a.sendMouseEventTo(wheelPane, wheelRect, 65, true, int(e.EventX), int(e.EventY), e.State) {
					return false
				}
			}
			if wheelPane.Term.IsAlt() {
				writePTY(wheelPane.PTY, []byte("\x1b[B\x1b[B\x1b[B"))
			} else {
				wheelPane.Term.Scroll(-3)
				a.triggerRedraw()
			}
		}

	case platform.ButtonReleaseEvent:
		if e.Detail == 1 && a.paneOpsMouseRelease(int(e.EventX), int(e.EventY)) {
			return false
		}
		if e.State&platform.ModShift == 0 {
			btn := -1
			switch e.Detail {
			case 1:
				btn = 0
			case 2:
				btn = 1
			case 3:
				btn = 2
			}
			if btn >= 0 {
				// Release goes to the pane under the pointer when
				// there is one, else the focused pane: a press
				// reported to a program should see its release.
				releasePane, releaseRect := a.activePane(), a.activeRect()
				if p := a.paneHitAt(int(e.EventX), int(e.EventY)); p != nil {
					releasePane, releaseRect = p, a.rects[p]
				}
				if a.mouseBtnHeld && a.mouseHeldBtn == btn {
					a.mouseBtnHeld = false
				}
				if a.sendMouseEventTo(releasePane, releaseRect, btn, false, int(e.EventX), int(e.EventY), e.State) {
					return false
				}
			}
		} else if e.Detail >= 1 && e.Detail <= 3 && a.mouseBtnHeld && a.mouseHeldBtn == int(e.Detail)-1 {
			a.mouseBtnHeld = false
		}
		if e.Detail == 1 {
			if a.isDraggingScrollbar {
				a.isDraggingScrollbar = false
			}
			if a.isSelecting {
				a.isSelecting = false
				a.dragScrollDelta = 0
				if activeTerm.HasSelection() {
					txt := activeTerm.GetSelectedText()
					if txt != "" {
						a.win.SetPrimary(txt)
					}
				} else {
					activeTerm.ClearSelection()
					a.triggerRedraw()
				}
			}
		}

	case platform.PasteNotifyEvent:
		if len(e.Text) > 0 {
			a.handlePastedData([]byte(e.Text))
		}

	case platform.ConfigureNotifyEvent:
		lastCfg := e
	drainCfg:
		for {
			select {
			case nextEv, ok := <-xEventCh:
				if !ok {
					return true
				}
				if cfg, isCfg := nextEv.(platform.ConfigureNotifyEvent); isCfg {
					lastCfg = cfg
					continue
				}
				*pendingEvent = nextEv
				break drainCfg
			default:
				break drainCfg
			}
		}
		e = lastCfg

		if scale := a.win.Scale(); scale > 0 && scale != a.displayScale {
			_ = a.fontEngine.SetFontSize(a.fontEngine.FontSize() * scale / a.displayScale)
			a.displayScale = scale
			a.charW = a.fontEngine.CharWidth()
			a.charH = a.fontEngine.CharHeight()
		}
		if e.Width != a.currentWidth || e.Height != a.currentHeight {
			a.currentWidth = e.Width
			a.currentHeight = e.Height

			a.canvas.Resize(int(a.currentWidth), int(a.currentHeight))
			a.relayout()

			if a.isSearchOpen {
				a.updateSearchMatches()
			}

			a.renderScreen(true)
		}

	case platform.ExposeEvent:
		a.renderScreen(true)

	case platform.MappingNotifyEvent:

	case platform.FocusInEvent:
		a.windowFocused = true
		a.canvas.SetWindowFocused(true)
		a.reportFocus(true)
		a.triggerRedraw()

	case platform.FocusOutEvent:
		a.windowFocused = false
		a.canvas.SetWindowFocused(false)
		a.reportFocus(false)
		a.isSelecting = false
		a.isDraggingScrollbar = false
		a.mouseBtnHeld = false
		// Releases for keys held across the focus change may never
		// arrive; forget consumed presses so nothing stays stuck.
		clear(a.consumedPress)
		a.cancelPaneOpsDrag()
		if a.hoveredURL != nil || a.hoveredLink != nil {
			a.hoveredURL = nil
			a.hoveredLink = nil
			a.canvas.SetHoveredLink("", "")
			a.triggerRedraw()
		}

	case platform.CloseRequestEvent:
		return true
	}

	return false
}
