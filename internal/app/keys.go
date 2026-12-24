package app

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Kouroxsh/Terrat/internal/diagnostics"
	"github.com/Kouroxsh/Terrat/internal/platform"
)

// The key path. The platform layer reports press, repeat and release
// with raw key information; policy lives here:
//
//   - A press is first matched against the user's keybindings. A bound
//     chord runs its action and is consumed: its legacy bytes are
//     never also sent to the program. An unbound chord goes to the
//     focused pane, encoded with the kitty keyboard protocol under
//     the flags the program requested, falling back to the legacy
//     bytes when the encoder declines. The platform's Action hint is
//     ignored: bindings decide.
//   - Modals (review, pending paste confirmation, preferences,
//     search) take keys before the program and before most bindings;
//     only the toggle bindings that dismiss or guard them get through,
//     as they always have.
//   - A repeat re-fires a consumed binding, repeats modal handling
//     while the modal is still open, and otherwise repeats to the
//     program like the press did.
//   - A release never runs a shortcut, never reaches a modal and
//     never sends legacy bytes. It is reported to the program only
//     when the press was not consumed, as a kitty release event.
//
// consumedPress remembers how each physical key's press was consumed
// (by event Detail, stable across the phases) so repeat and release
// can match it even if modifiers were let go first.
type consumedKey struct {
	action string // bound action name, when consumed as a shortcut
	modal  bool   // consumed by a modal or a local interception
}

func (a *App) recordConsumed(e platform.KeyPressEvent, c consumedKey) {
	if e.Type == platform.KeyRepeat || e.Type == platform.KeyRelease {
		return
	}
	if a.consumedPress == nil {
		a.consumedPress = make(map[uint8]consumedKey)
	}
	a.consumedPress[e.Detail] = c
}

// handleKeyRelease is the release guard at the top of handleEvent.
func (a *App) handleKeyRelease(e platform.KeyPressEvent) {
	if _, consumed := a.consumedPress[e.Detail]; consumed {
		delete(a.consumedPress, e.Detail)
		return
	}
	p := a.activePane()
	if p == nil {
		return
	}
	flags := platform.KittyFlags(p.Term.KittyKeyboardFlags())
	if data, ok := platform.EncodeKittyKey(e.KittyEvent(), flags); ok && len(data) > 0 {
		writePTY(p.PTY, data)
	}
}

// modalOpen reports whether a modal owns the keyboard.
func (a *App) modalOpen() bool {
	return a.review != nil || a.pendingPaste != "" || a.isPrefOpen || a.isSearchOpen
}

// handleKeyEvent routes a press or repeat. Releases never reach it.
func (a *App) handleKeyEvent(e platform.KeyPressEvent) {
	if e.Type != platform.KeyRepeat {
		a.handleKeyPress(e)
		return
	}
	if c, consumed := a.consumedPress[e.Detail]; consumed {
		switch {
		case c.action != "":
			a.runBoundAction(c.action, e)
		case a.modalOpen():
			// Repeat the modal handling (holding Backspace in
			// search, holding an arrow in review). If the press
			// closed the modal, the repeat is dropped instead of
			// leaking to the program.
			a.handleKeyPress(e)
		}
		return
	}
	if a.modalOpen() {
		// A modal opened after this key went to the program; its
		// repeats belong to the modal now, not the program.
		a.handleKeyPress(e)
		return
	}
	if a.sendKeyToPTY(e) {
		// Intercepted locally on repeat (ghost accept, copy/paste):
		// record it so the release does not report a key the
		// program never saw pressed. Repeats are not recorded by
		// recordConsumed, so write the entry directly.
		if a.consumedPress == nil {
			a.consumedPress = make(map[uint8]consumedKey)
		}
		a.consumedPress[e.Detail] = consumedKey{modal: true}
	}
}

func isRewindRawAction(name string) bool {
	switch name {
	case "rewind_toggle", "rewind_review", "rewind_review_all", "copy_last_output":
		return true
	}
	return false
}

func isScrollAction(name string) bool {
	switch name {
	case "scroll_up", "scroll_down", "scroll_top", "scroll_bottom":
		return true
	}
	return false
}

// handleKeyPress routes one press (or a modal repeat) through modal
// precedence, then the keybindings, then the program.
func (a *App) handleKeyPress(e platform.KeyPressEvent) {
	name, bound := lookupBinding(a.keybindings(), e.KeySym, e.State)
	consumeAction := func() {
		a.recordConsumed(e, consumedKey{action: name})
		a.runBoundAction(name, e)
	}
	consumeModal := func() {
		a.recordConsumed(e, consumedKey{modal: true})
	}

	if a.review != nil {
		if a.config != nil && a.config.Rewind {
			a.syncErase(a.activePane())
		}
		if bound && isRewindRawAction(name) {
			consumeAction()
			return
		}
		consumeModal()
		a.reviewEvent(e)
		return
	}
	if a.pendingPaste != "" {
		if bound && isRewindRawAction(name) {
			consumeAction()
			return
		}
		consumeModal()
		a.pendingPasteKey(e)
		return
	}
	if a.isPrefOpen {
		if bound && (name == "preferences" || name == "rewind_toggle") {
			consumeAction()
			return
		}
		consumeModal()
		a.preferencesKey(e)
		return
	}
	// Pane/tab management keys, before the preferences toggle and
	// guarded out of both modals. Escape cancelling a drag rides
	// along here; it is not bindable.
	if !a.isSearchOpen && a.handlePaneOpsKey(e.KeySym, e.State) {
		if bound {
			a.recordConsumed(e, consumedKey{action: name})
		} else {
			consumeModal()
		}
		return
	}
	if bound && name == "preferences" {
		consumeAction()
		return
	}
	if a.isSearchOpen {
		if bound && (name == "search" || name == "rewind_toggle") {
			consumeAction()
			return
		}
		consumeModal()
		a.searchKey(e)
		return
	}
	if bound {
		// Scroll bindings belong to the scrollback. On the alternate
		// screen there is none, so the chord is the program's: an
		// editor gets its Shift+PageUp.
		if !(isScrollAction(name) && a.activePane().Term.IsAlt()) {
			consumeAction()
			return
		}
	}
	if a.sendKeyToPTY(e) {
		consumeModal()
	}
}

// runBoundAction executes a bound action by name. Every action
// consumes its chord; the bytes are never also sent.
func (a *App) runBoundAction(name string, e platform.KeyPressEvent) {
	if a.runPaneOpAction(name) {
		return
	}
	switch name {
	case "rewind_toggle":
		// The emergency off switch. Enabling Rewind stays a
		// deliberate Preferences choice, as before: this chord can
		// stop capture instantly but cannot start it.
		if a.config.Rewind {
			a.toggleRewind()
		} else {
			a.showNotice("Enable Rewind in Preferences")
		}
	case "rewind_review":
		a.openReview(false)
	case "rewind_review_all":
		a.openReview(true)
	case "copy_last_output":
		if !a.config.Rewind {
			a.showNotice("Enable Rewind in Preferences")
			return
		}
		_, output := a.activePane().Term.Outputs()
		if output != "" && a.win != nil {
			a.win.SetClipboard(output)
			a.showNotice("Copied last output")
		} else {
			a.showNotice("No captured output")
		}
	default:
		if action, ok := platformActionFor(name); ok {
			a.runPlatformAction(action)
		}
	}
}

func (a *App) runPlatformAction(action platform.ActionType) {
	activeTerm := a.activePane().Term
	switch action {
	case platform.ActionPreferences:
		a.isPrefOpen = !a.isPrefOpen
		if a.isPrefOpen {
			a.prefIndex = 0
		}
		a.triggerRedraw()
	case platform.ActionSearch:
		a.isSearchOpen = !a.isSearchOpen
		if !a.isSearchOpen {
			a.searchMatches = nil
		} else {
			a.updateSearchMatches()
			a.scrollToActiveMatch()
		}
		a.triggerRedraw()
	case platform.ActionZoomIn, platform.ActionZoomOut, platform.ActionZoomReset:
		a.applyZoom(action)
	case platform.ActionToggleDiagnostics:
		a.config.Diagnostics = !a.config.Diagnostics
		_ = a.saveConfig()
		if !a.config.Diagnostics {
			a.activeDiag = nil
		} else {
			a.updateDiagnostics()
		}
		a.triggerRedraw()
	case platform.ActionNewTab:
		if err := a.openTab(""); err != nil {
			a.reportTabError(err)
		}
	case platform.ActionCloseTab:
		if p := a.activePane(); p != nil {
			a.closePane(p)
		}
	case platform.ActionSplitVertical:
		a.splitFocused(SplitVertical)
	case platform.ActionSplitHorizontal:
		a.splitFocused(SplitHorizontal)
	case platform.ActionFocusLeft:
		a.moveFocus(FocusLeft)
	case platform.ActionFocusRight:
		a.moveFocus(FocusRight)
	case platform.ActionFocusUp:
		a.moveFocus(FocusUp)
	case platform.ActionFocusDown:
		a.moveFocus(FocusDown)
	case platform.ActionNextTab:
		if len(a.tabs) > 1 {
			a.switchTab((a.activeTabIdx + 1) % len(a.tabs))
		}
	case platform.ActionPrevTab:
		if len(a.tabs) > 1 {
			a.switchTab((a.activeTabIdx - 1 + len(a.tabs)) % len(a.tabs))
		}
	case platform.ActionCopy:
		if activeTerm.HasSelection() && a.win != nil {
			if text := activeTerm.GetSelectedText(); text != "" {
				a.win.SetClipboard(text)
				a.win.SetPrimary(text)
			}
			activeTerm.ClearSelection()
			a.triggerRedraw()
		}
	case platform.ActionPaste:
		if a.win != nil {
			a.win.Paste()
		}
	case platform.ActionSelectAll:
		activeTerm.SelectAll()
		if txt := activeTerm.GetSelectedText(); txt != "" && a.win != nil {
			a.win.SetPrimary(txt)
		}
		a.triggerRedraw()
	case platform.ActionScrollUp:
		activeTerm.Scroll(a.paneRows / 2)
		a.triggerRedraw()
	case platform.ActionScrollDown:
		activeTerm.Scroll(-a.paneRows / 2)
		a.triggerRedraw()
	case platform.ActionScrollTop:
		activeTerm.ScrollToTop()
		a.triggerRedraw()
	case platform.ActionScrollBottom:
		activeTerm.ResetScroll()
		a.triggerRedraw()
	default:
		if action >= platform.ActionSwitchTab1 && action <= platform.ActionSwitchTab9 {
			if tIdx := int(action - platform.ActionSwitchTab1); tIdx < len(a.tabs) {
				a.switchTab(tIdx)
			}
		}
	}
}

// pendingPasteKey answers the multiline-prod-paste confirmation.
func (a *App) pendingPasteKey(e platform.KeyPressEvent) {
	if e.KeySym >= 0xffe1 && e.KeySym <= 0xffee {
		return // a modifier alone decides nothing
	}
	text := a.pendingPaste
	a.pendingPaste = ""
	if (e.KeySym == 0xff0d || e.KeySym == 0xff8d) && a.activePane().PTY.ForegroundSSH() == a.pasteHost {
		a.currentInputBuffer = ""
		a.doWritePastedText(text)
	}
	a.triggerRedraw()
}

// preferencesKey drives the preferences modal. Keys never reach the
// program from here.
func (a *App) preferencesKey(e platform.KeyPressEvent) {
	items := getSettingsItems(a.config, a.isSearchOpen)
	switch e.KeySym {
	case 0xff52, 'k', 'K':
		if a.prefIndex > 0 {
			a.prefIndex--
		} else {
			a.prefIndex = len(items) - 1
		}
		a.triggerRedraw()
	case 0xff54, 'j', 'J':
		if a.prefIndex < len(items)-1 {
			a.prefIndex++
		} else {
			a.prefIndex = 0
		}
		a.triggerRedraw()
	case 0xff51, 'h', 'H', '-':
		if a.prefIndex >= 0 && a.prefIndex < len(items) {
			a.executeSettingsAction(items[a.prefIndex], true)
		}
	case 0xff53, 'l', 'L', '+', '=':
		if a.prefIndex >= 0 && a.prefIndex < len(items) {
			a.executeSettingsAction(items[a.prefIndex], false)
		}
	case 0xff0d, ' ':
		if a.prefIndex >= 0 && a.prefIndex < len(items) {
			a.executeSettingsAction(items[a.prefIndex], false)
		}
	case 0xff1b, 'q', 'Q':
		a.isPrefOpen = false
		a.triggerRedraw()
	case '1', '2', '3', '4', '5', '6', '7', '8', '9', '0':
		idx := int(e.KeySym - '1')
		if e.KeySym == '0' {
			idx = 9
		}
		if idx >= 0 && idx < len(items) {
			a.prefIndex = idx
			a.executeSettingsAction(items[a.prefIndex], false)
		}
	}
}

// searchKey drives the scrollback search bar. The query is built from
// the text the key produced, so composed and non-Latin input works.
func (a *App) searchKey(e platform.KeyPressEvent) {
	isShift := e.State&platform.ModShift != 0
	isCtrl := e.State&platform.ModCtrl != 0
	isAlt := e.State&platform.ModAlt != 0
	switch e.KeySym {
	case 0xff1b:
		a.isSearchOpen = false
		a.searchMatches = nil
		a.triggerRedraw()
	case 0xff0d:
		if len(a.searchMatches) > 0 {
			if isShift {
				a.activeSearchIdx = (a.activeSearchIdx - 1 + len(a.searchMatches)) % len(a.searchMatches)
			} else {
				a.activeSearchIdx = (a.activeSearchIdx + 1) % len(a.searchMatches)
			}
			a.scrollToActiveMatch()
			a.triggerRedraw()
		}
	case 0xff08:
		if len(a.searchQuery) > 0 {
			rs := []rune(a.searchQuery)
			a.searchQuery = string(rs[:len(rs)-1])
			a.updateSearchMatches()
			a.scrollToActiveMatch()
			a.triggerRedraw()
		}
	case 0xff52:
		if len(a.searchMatches) > 0 {
			a.activeSearchIdx = (a.activeSearchIdx - 1 + len(a.searchMatches)) % len(a.searchMatches)
			a.scrollToActiveMatch()
			a.triggerRedraw()
		}
	case 0xff54:
		if len(a.searchMatches) > 0 {
			a.activeSearchIdx = (a.activeSearchIdx + 1) % len(a.searchMatches)
			a.scrollToActiveMatch()
			a.triggerRedraw()
		}
	default:
		if isCtrl || isAlt {
			return
		}
		text := e.Text
		if text == "" && utf8.Valid(e.Bytes) {
			text = string(e.Bytes)
		}
		added := false
		for _, r := range text {
			if r >= 32 && r != 0x7f && unicode.IsPrint(r) {
				a.searchQuery += string(r)
				added = true
			}
		}
		if added {
			a.updateSearchMatches()
			a.scrollToActiveMatch()
			a.triggerRedraw()
		}
	}
}

// encodeKeyForPTY is the byte form of an unbound key for p's program:
// kitty encoding under the flags it requested, legacy bytes when the
// encoder declines. Empty means nothing is sent.
func encodeKeyForPTY(e platform.KeyPressEvent, p *Pane) []byte {
	flags := platform.KittyFlags(p.Term.KittyKeyboardFlags())
	if data, ok := platform.EncodeKittyKey(e.KittyEvent(), flags); ok {
		return data
	}
	return e.Bytes
}

// sendKeyToPTY sends an unbound key to the focused pane, with the
// local interceptions that have always sat on this path: Ctrl+C
// copies a selection instead of interrupting, Ctrl+V pastes outside
// the alternate screen, Right/Tab accepts ghost text, Alt+Enter
// applies a diagnostic quick fix. The copy/paste interceptions only
// fire when the final encoded bytes are exactly the control byte, so
// a program that asked for kitty encoding gets its real Ctrl+C. It
// reports whether the key was consumed locally.
func (a *App) sendKeyToPTY(e platform.KeyPressEvent) bool {
	p := a.activePane()
	if p == nil {
		return true
	}
	activeTerm := p.Term
	activePTY := p.PTY
	data := encodeKeyForPTY(e, p)
	if len(data) == 0 {
		return false
	}
	if len(data) == 1 && data[0] == 0x03 && activeTerm.HasSelection() {
		if a.win != nil {
			a.win.SetClipboard(activeTerm.GetSelectedText())
		}
		activeTerm.ClearSelection()
		a.triggerRedraw()
		return true
	}
	if len(data) == 1 && data[0] == 0x16 && !activeTerm.IsAlt() {
		if a.win != nil {
			a.win.Paste()
		}
		return true
	}
	if a.activeGhostText != "" && !activeTerm.IsAlt() {
		isAcceptKey := e.KeySym == 0xff53 || (e.KeySym == 0xff09 && e.State&platform.ModShift == 0)
		if isAcceptKey {
			if a.ghostEscapesSpace && len(a.currentInputBuffer) > 0 && a.currentInputBuffer[len(a.currentInputBuffer)-1] == ' ' && !strings.HasSuffix(a.currentInputBuffer, "\\ ") {
				writePTY(activePTY, []byte{0x08, '\\', ' '})
				a.currentInputBuffer = a.currentInputBuffer[:len(a.currentInputBuffer)-1] + "\\ "
			}
			writePTY(activePTY, []byte(a.activeGhostText))
			a.currentInputBuffer += a.activeGhostText
			a.activeGhostText = ""
			a.ghostEscapesSpace = false
			activeTerm.ClearSelection()
			activeTerm.ResetScroll()
			a.triggerRedraw()
			return true
		}
	}

	if !activeTerm.IsAlt() {
		if !activePTY.IsForegroundShell() || a.isPasswordPrompt(activeTerm) {
			a.currentInputBuffer = ""
			a.activeGhostText = ""
			a.activeDiag = nil
		} else {
			isAlt := e.State&platform.ModAlt != 0
			if isAlt && (e.KeySym == 0xff0d || e.KeySym == 0xff8d) && a.activeDiag != nil {
				diag := diagnostics.Analyze(strings.TrimSpace(a.currentInputBuffer))
				if diag != nil && diag.QuickFix != "" {
					writePTY(activePTY, []byte{0x15})
					writePTY(activePTY, []byte(diag.QuickFix))
					a.currentInputBuffer = diag.QuickFix
					a.updateGhostText()
					a.updateDiagnostics()
					activeTerm.ClearSelection()
					activeTerm.ResetScroll()
					a.triggerRedraw()
					return true
				}
			}
			// Typed-input tracking keys off the text the key
			// produced and its keysym, not the encoded bytes: under
			// kitty encoding the bytes are an escape sequence, but
			// the user still typed the same command.
			text := e.Text
			if text == "" && len(data) > 0 && data[0] >= 32 && data[0] != 127 && utf8.Valid(data) {
				text = string(data)
			}
			switch {
			case e.KeySym == 0xff0d || e.KeySym == 0xff8d:
				a.capture(p, time.Now(), true)
				a.captureRewindScreen(p, time.Now(), true)
				activeTerm.MarkCommand()
				trimmedCmd := strings.TrimSpace(a.currentInputBuffer)
				if len(trimmedCmd) >= 2 {
					a.suggestEngine.Add(trimmedCmd)
					if strings.HasPrefix(trimmedCmd, "alias ") || strings.HasPrefix(trimmedCmd, "abbr ") {
						diagnostics.RegisterAliasFromLine(trimmedCmd)
					}
				}
				a.currentInputBuffer = ""
				a.activeGhostText = ""
				a.activeDiag = nil
			case e.KeySym == 0xff08:
				if len(a.currentInputBuffer) > 0 {
					_, size := utf8.DecodeLastRuneInString(a.currentInputBuffer)
					a.currentInputBuffer = a.currentInputBuffer[:len(a.currentInputBuffer)-size]
					a.updateGhostText()
					a.updateDiagnostics()
				}
			case e.KeySym == 0xff1b || (len(data) == 1 && (data[0] == 0x03 || data[0] == 0x15 || data[0] == 0x17 || data[0] == 0x0b || data[0] == 0x12)):
				a.currentInputBuffer = ""
				a.activeGhostText = ""
				a.activeDiag = nil
			case e.KeySym == 0xff09 || e.KeySym == 0xff52 || e.KeySym == 0xff54:
				a.currentInputBuffer = ""
				a.activeGhostText = ""
				a.activeDiag = nil
			case text != "":
				a.currentInputBuffer += text
				a.updateGhostText()
				a.updateDiagnostics()
			}
		}
	}

	activeTerm.ClearSelection()
	writePTY(activePTY, data)
	activeTerm.ResetScroll()
	a.triggerRedraw()
	return false
}
