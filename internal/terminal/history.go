package terminal

import "strings"

// ScreenText reads the live grid, independent of the user's scroll position.
// Store text only: never replay escape sequences or write history to the PTY.
func (t *Terminal) ScreenText() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	var b strings.Builder
	for i, row := range t.activeGrid() {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(cellText(row))
	}
	return strings.TrimRight(b.String(), "\n")
}

func cellText(row []Cell) string {
	var b strings.Builder
	for _, c := range row {
		if c.Continuation {
			continue
		}
		r := c.Char
		if r == 0 {
			r = ' '
		}
		b.WriteRune(r)
		for _, extra := range c.ExtraRunes() {
			b.WriteRune(extra)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// Enter supplies a fallback boundary for shells without OSC 133. Keep only
// the last two outputs, with a hard size limit, even on very long commands.
type outputHistory struct {
	start             int
	pending, semantic bool
	last, previous    string
}

func (t *Terminal) MarkCommand() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.trackOutput || t.isAlt {
		return
	}
	t.finishOutput(t.cursorY)
	t.output.start = t.cursorY + 1
	t.output.pending = true
	t.output.semantic = false
}

func (t *Terminal) outputMarker(value string) {
	if !t.trackOutput || t.isAlt {
		return
	}
	tag, _, _ := strings.Cut(value, ";")
	switch tag {
	case "C":
		t.output.start = t.cursorY
		if t.cursorX != 0 {
			t.output.start++
		}
		t.output.pending = true
		t.output.semantic = true
	case "D", "A":
		if t.output.pending && (tag == "A" || t.output.semantic) {
			end := t.cursorY
			if t.cursorX > 0 {
				end++
			}
			t.finishOutput(end)
		}
	}
}

func (t *Terminal) readOutput(end int) string {
	start := t.output.start
	if start < -len(t.scrollback) || start >= end {
		return ""
	}
	var b strings.Builder
	for i := start; i < min(end, t.rows); i++ {
		var row []Cell
		var wrap bool
		if i < 0 {
			j := len(t.scrollback) + i
			row = t.scrollback[j]
			wrap = t.scrollbackWrapped[j]
		} else {
			row = t.lines[i]
			wrap = t.linesWrapped[i]
		}
		if i > start && !wrap {
			b.WriteByte('\n')
		}
		b.WriteString(cellText(row))
		if b.Len() > 1<<20 {
			return ""
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (t *Terminal) finishOutput(end int) {
	if !t.output.pending {
		return
	}
	t.output.previous, t.output.last = t.output.last, t.readOutput(end)
	t.output.pending = false
}

func (t *Terminal) Outputs() (string, string) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.output.pending {
		if t.isAlt {
			return "", ""
		}
		return t.output.last, t.readOutput(t.cursorY)
	}
	return t.output.previous, t.output.last
}

// SetOutputTracking gates both shell markers and the Enter fallback.
func (t *Terminal) SetOutputTracking(enabled bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.trackOutput = enabled
	if !enabled {
		t.output = outputHistory{}
	}
}

// EraseEpoch changes when an application requests erasing saved lines (CSI 3 J).
func (t *Terminal) EraseEpoch() uint64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.eraseEpoch
}

func (t *Terminal) ForgetOutputs() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.output = outputHistory{}
}
