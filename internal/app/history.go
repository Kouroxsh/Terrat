package app

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/Kouroxsh/Terrat/internal/platform"
	"github.com/Kouroxsh/Terrat/internal/render"
)

type moment struct {
	at   time.Time
	text string
}

type timeline struct {
	frames []moment
	size   int
	next   time.Time
	dirty  bool
}

const historyLimit = 4 << 20

func (h *timeline) add(now time.Time, s string) {
	if len(s) > historyLimit || len(h.frames) > 0 && h.frames[len(h.frames)-1].text == s {
		return
	}
	for len(h.frames) >= 600 || h.size+len(s) > historyLimit {
		h.size -= len(h.frames[0].text)
		h.frames[0] = moment{}
		h.frames = h.frames[1:]
	}
	h.frames = append(h.frames, moment{now, s})
	h.size += len(s)
}

// Only the UI loop owns screen snapshots and the frozen review.
func (a *App) setRewind(enabled bool) {
	a.config.Rewind = enabled
	a.review = nil
	for _, p := range a.paneByID {
		p.Term.SetOutputTracking(enabled)
		if !enabled {
			p.history = timeline{}
		}
	}
}

func (a *App) syncErase(p *Pane) {
	if epoch := p.Term.EraseEpoch(); epoch != p.eraseEpoch {
		p.eraseEpoch = epoch
		p.history = timeline{}
		if p == a.activePane() {
			a.review = nil
		}
	}
}

func (a *App) capture(p *Pane, now time.Time, force bool) {
	if !a.config.Rewind {
		return
	}
	a.syncErase(p)
	h := &p.history
	if !force && now.Before(h.next) {
		h.dirty = true
		return
	}
	h.next = now.Add(65 * time.Millisecond)
	h.dirty = false
	h.add(now, p.Term.ScreenText())
}

// Bounded longest common subsequence. Large outputs use a linear fallback
// after trimming common context, keeping the event loop responsive.
func lineDiff(old, newText string) string {
	if old == newText {
		return "  No changes"
	}
	x, y := strings.Split(old, "\n"), strings.Split(newText, "\n")
	var b strings.Builder
	emit := func(prefix, s string) { b.WriteString(prefix); b.WriteString(s); b.WriteByte('\n') }
	for len(x) > 0 && len(y) > 0 && x[0] == y[0] {
		emit("  ", x[0])
		x = x[1:]
		y = y[1:]
	}
	k := 0
	for k < min(len(x), len(y)) && x[len(x)-1-k] == y[len(y)-1-k] {
		k++
	}
	tail := x[len(x)-k:]
	x = x[:len(x)-k]
	y = y[:len(y)-k]
	w := len(y) + 1
	if len(x) > 0 && len(y) > 0 && (len(x)+1) <= 1000000/w {
		dp := make([]int, (len(x)+1)*w)
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				p := i*w + j
				if x[i] == y[j] {
					dp[p] = dp[p+w+1] + 1
				} else {
					dp[p] = max(dp[p+1], dp[p+w])
				}
			}
		}
		i, j := 0, 0
		for i < len(x) && j < len(y) {
			if x[i] == y[j] {
				emit("  ", x[i])
				i++
				j++
			} else if dp[(i+1)*w+j] >= dp[i*w+j+1] {
				emit("- ", x[i])
				i++
			} else {
				emit("+ ", y[j])
				j++
			}
		}
		x = x[i:]
		y = y[j:]
	}
	for _, s := range x {
		emit("- ", s)
	}
	for _, s := range y {
		emit("+ ", s)
	}
	for _, s := range tail {
		emit("  ", s)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

type review struct {
	frames                                  []moment
	index, anchor, offset, first, last      int
	lines                                   []string
	query, notice                           string
	searching, dragging, selecting, outputs bool
}

func (v *review) move(idx int) {
	v.index = min(max(0, idx), len(v.frames)-1)
	s := v.frames[v.index].text
	if v.anchor >= 0 && v.index != v.anchor {
		s = lineDiff(v.frames[v.anchor].text, s)
	}
	v.lines = strings.Split(s, "\n")
	v.offset = 0
	v.first = -1
	v.last = -1
	v.notice = ""
}

func (v *review) find(dir int, include bool) {
	if v.query == "" {
		return
	}
	size := len(v.frames)
	q := strings.ToLower(v.query)
	for n := 0; n < size; n++ {
		k := n
		if !include {
			k++
		}
		i := (v.index + dir*k + size) % size
		if strings.Contains(strings.ToLower(v.frames[i].text), q) {
			v.anchor = -1
			v.move(i)
			for j, s := range v.lines {
				if strings.Contains(strings.ToLower(s), q) {
					v.offset = max(0, j-3)
					break
				}
			}
			return
		}
	}
	v.notice = "No match"
}

func (v *review) selected() string {
	if v.first < 0 {
		return strings.Join(v.lines, "\n")
	}
	return strings.Join(v.lines[min(v.first, v.last):max(v.first, v.last)+1], "\n")
}

func (a *App) openReview(outputs bool) {
	if !a.config.Rewind {
		a.showNotice("Enable Rewind in Preferences")
		return
	}
	p := a.activePane()
	a.syncErase(p)
	v := &review{anchor: -1, outputs: outputs}
	if outputs {
		old, last := p.Term.Outputs()
		if last == "" || old == "" {
			a.showNotice("Need two non-empty command outputs")
			return
		}
		v.frames = []moment{{text: old}, {text: last}}
		v.anchor = 0
	} else {
		a.capture(p, time.Now(), true)
		v.frames = append([]moment(nil), p.history.frames...)
		if len(v.frames) == 0 {
			a.showNotice("No saved screens")
			return
		}
	}
	v.move(len(v.frames) - 1)
	a.review = v
	a.isSelecting = false
	a.dragScrollDelta = 0
	a.isDraggingScrollbar = false
	a.triggerRedraw()
}

func (a *App) reviewRows() int {
	return max(1, (a.canvas.Height-render.HeaderHeight-2*a.charH-48)/a.charH)
}

func (a *App) renderReview() {
	v := a.review
	title := fmt.Sprintf("REWIND    %s    %d / %d", v.frames[v.index].at.Format("15:04:05.000"), v.index+1, len(v.frames))
	if v.outputs {
		title = fmt.Sprintf("COMMAND OUTPUT    %d / 2", v.index+1)
	}
	if v.anchor >= 0 {
		if v.index == v.anchor {
			title += "    Pinned. Step to compare"
		} else {
			title += fmt.Sprintf("    DIFF  %d -> %d", v.anchor+1, v.index+1)
		}
	}
	if v.query != "" || v.searching {
		title += "    /" + v.query
	}
	if v.notice != "" {
		title += "    " + v.notice
	}
	help := "Left/Right  Step    /  Find    D  Compare    C  Copy    Del  Clear    Esc  Live"
	if v.searching {
		help = "Type to find    Enter  Earlier    Shift+Enter  Later    Esc  Done"
	}
	v.offset = min(max(0, v.offset), max(0, len(v.lines)-a.reviewRows()))
	ratio := float64(v.index) / float64(max(1, len(v.frames)-1))
	a.canvas.History(a.activeTheme, title, help, v.query, v.lines, v.offset, min(v.first, v.last), max(v.first, v.last), ratio, v.anchor >= 0 && v.index != v.anchor)
}

func (a *App) reviewEvent(ev platform.Event) bool {
	v := a.review
	drag := func(x, y int) {
		if v.dragging {
			w := max(1, a.canvas.Width-32)
			v.move(((x-16)*(len(v.frames)-1) + w/2) / w)
		} else if v.selecting {
			row := (y - render.HeaderHeight - a.charH - 18) / a.charH
			v.last = min(len(v.lines)-1, max(0, row+v.offset))
		}
	}
	switch e := ev.(type) {
	case platform.KeyPressEvent:
		k := e.KeySym
		step := 1
		if e.State&platform.ModShift != 0 {
			step = 10
		}
		if v.searching {
			switch k {
			case 0xff1b:
				v.searching = false
				v.notice = ""
			case 0xff08:
				r := []rune(v.query)
				if len(r) > 0 {
					v.query = string(r[:len(r)-1])
				}
				v.notice = ""
				v.find(-1, true)
			case 0xff0d, 0xff8d:
				dir := -1
				if step > 1 {
					dir = 1
				}
				v.find(dir, false)
			default:
				for _, r := range string(e.Bytes) {
					if unicode.IsPrint(r) && len(v.query) < 128 {
						v.query += string(r)
					}
				}
				v.find(-1, true)
			}
		} else {
			switch k {
			case 0xff1b, 'q', 'Q':
				a.review = nil
			case 0xff51:
				v.move(v.index - step)
			case 0xff53:
				v.move(v.index + step)
			case 0xff50:
				v.move(0)
			case 0xff57:
				v.move(len(v.frames) - 1)
			case 0xff52:
				v.offset--
			case 0xff54:
				v.offset++
			case 0xff55:
				v.offset -= a.reviewRows()
			case 0xff56:
				v.offset += a.reviewRows()
			case '/', 'f', 'F':
				v.searching = true
				v.query = ""
				v.notice = ""
			case 'd', 'D':
				if v.anchor >= 0 {
					v.anchor = -1
				} else {
					v.anchor = v.index
				}
				v.move(v.index)
			case 'c', 'C':
				if text := v.selected(); text != "" {
					a.win.SetClipboard(text)
					v.notice = "Copied"
				}
			case 0xffff:
				p := a.activePane()
				p.history = timeline{}
				p.Term.ForgetOutputs()
				a.review = nil
				a.showNotice("Pane history cleared")
			}
		}
	case platform.ButtonPressEvent:
		x, y := int(e.EventX), int(e.EventY)
		if y < render.HeaderHeight && e.Detail == 1 {
			a.review = nil
			a.triggerRedraw()
			return false
		}
		switch e.Detail {
		case 4:
			v.offset -= 3
		case 5:
			v.offset += 3
		case 1:
			if y >= a.canvas.Height-a.charH-30 {
				v.dragging = true
				drag(x, y)
			} else if y >= render.HeaderHeight+a.charH+18 {
				v.selecting = true
				drag(x, y)
				v.first = v.last
			}
		}
	case platform.MotionNotifyEvent:
		if !v.dragging && !v.selecting {
			return true
		}
		drag(int(e.EventX), int(e.EventY))
	case platform.ButtonReleaseEvent:
		v.dragging = false
		v.selecting = false
	case platform.FocusOutEvent:
		v.dragging = false
		v.selecting = false
		return false
	case platform.PasteNotifyEvent:
		return true
	default:
		return false
	}
	a.triggerRedraw()
	return true
}
