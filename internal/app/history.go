package app

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Kouroxsh/Terrat/internal/platform"
	"github.com/Kouroxsh/Terrat/internal/render"
	"github.com/Kouroxsh/Terrat/internal/rewind"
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
	a.rewindEnabledChanged(enabled)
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
	// Stored (global) review: frames come from the disk-backed
	// Rewind store, with entry metadata alongside. ids[i] is the
	// store entry behind frames[i].
	stored       bool
	ids          []string
	kinds        []string
	bookmarked   []bool
	regex        bool // global search treats the query as a regexp
	confirmClear bool
	diffKey      string // anchor/index pair lines currently diff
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
	v.confirmClear = false
	v.diffKey = ""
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

// openReview opens the Rewind review. The plain review steps through
// this pane's in-memory timeline; the "all" review (rewind_review_all)
// compares the last two command outputs, as it always has, and opens
// the stored, cross-session history when there are no outputs to
// compare. From any review, G switches to the stored history with
// global search, bookmarks, compare and export. Stored history stays
// reviewable and erasable while Rewind is off; opening review never
// creates the store.
func (a *App) openReview(outputs bool) {
	p := a.activePane()
	if outputs && a.config.Rewind {
		if old, last := p.Term.Outputs(); old == "" || last == "" {
			if entries, ok := a.rewindStoredEntries(0); ok {
				a.openStoredReview(entries)
				return
			}
		}
	}
	if !a.config.Rewind {
		if entries, ok := a.rewindStoredEntries(0); ok {
			a.openStoredReview(entries)
			return
		}
		a.showNotice("Enable Rewind in Preferences")
		return
	}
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

// entryDisplayText is how a stored entry reads in review: the command
// first when there is one, then its output or screen.
func entryDisplayText(e rewind.Entry) string {
	if e.Command != "" {
		if e.Output != "" {
			return "$ " + e.Command + "\n" + e.Output
		}
		return "$ " + e.Command
	}
	return e.Text()
}

// storedReview builds a review over stored entries, which arrive
// newest first and are shown oldest first so stepping matches the
// timeline.
func storedReview(entries []rewind.Entry) *review {
	v := &review{anchor: -1, stored: true}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		v.frames = append(v.frames, moment{at: e.Time, text: entryDisplayText(e)})
		v.ids = append(v.ids, e.ID)
		v.kinds = append(v.kinds, string(e.Kind))
		v.bookmarked = append(v.bookmarked, e.Bookmarked)
	}
	return v
}

func (a *App) openStoredReview(entries []rewind.Entry) {
	v := storedReview(entries)
	if len(v.frames) == 0 {
		a.showNotice("No stored Rewind history")
		return
	}
	v.move(len(v.frames) - 1)
	a.review = v
	a.isSelecting = false
	a.dragScrollDelta = 0
	a.isDraggingScrollbar = false
	a.triggerRedraw()
}

// loadGlobalReview switches the open review to the stored history.
func (a *App) loadGlobalReview() {
	entries, ok := a.rewindStoredEntries(0)
	if !ok {
		if a.review != nil {
			a.review.notice = "No stored history yet"
		}
		return
	}
	a.openStoredReview(entries)
}

// runGlobalSearch replaces the stored review's frames with the
// entries matching the query across every pane and session. An empty
// query reloads the whole stored history.
func (a *App) runGlobalSearch() {
	v := a.review
	if v == nil || !v.stored {
		return
	}
	if strings.TrimSpace(v.query) == "" {
		entries, ok := a.rewindStoredEntries(0)
		if !ok {
			v.notice = "No stored history yet"
			return
		}
		query, regex := v.query, v.regex
		a.openStoredReview(entries)
		a.review.query, a.review.regex = query, regex
		return
	}
	results, err := a.rewindSearch(v.query, v.regex, false)
	if err != nil {
		v.notice = "Search: " + err.Error()
		return
	}
	if len(results) == 0 {
		v.notice = "No match"
		return
	}
	entries := make([]rewind.Entry, len(results))
	for i, r := range results {
		entries[i] = r.Entry
	}
	query, regex := v.query, v.regex
	a.openStoredReview(entries)
	a.review.query, a.review.regex = query, regex
	a.review.notice = fmt.Sprintf("%d match(es)", len(results))
}

// applyStoredDiff renders the compare view from the store's own diff
// when both frames are stored entries.
func (a *App) applyStoredDiff() {
	v := a.review
	if v == nil || !v.stored || v.anchor < 0 || v.index == v.anchor {
		return
	}
	if v.anchor >= len(v.ids) || v.index >= len(v.ids) {
		return
	}
	key := v.ids[v.anchor] + ">" + v.ids[v.index]
	if v.diffKey == key {
		return
	}
	lines, err := a.rewindDiffLines(v.ids[v.anchor], v.ids[v.index])
	if err != nil {
		return
	}
	v.lines = lines
	v.diffKey = key
}

func (a *App) reviewRows() int {
	return max(1, (a.canvas.Height-render.HeaderHeight-2*a.charH-48)/a.charH)
}

func (a *App) renderReview() {
	v := a.review
	a.applyStoredDiff()
	title := fmt.Sprintf("REWIND    %s    %d / %d", v.frames[v.index].at.Format("15:04:05.000"), v.index+1, len(v.frames))
	if v.stored {
		title = fmt.Sprintf("REWIND (stored)    %s    %s    %d / %d",
			v.frames[v.index].at.Format("2006-01-02 15:04:05"), v.kinds[v.index], v.index+1, len(v.frames))
		if v.bookmarked[v.index] {
			title += "    [bookmarked]"
		}
	}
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
		if v.stored && v.regex {
			title += "    [regex]"
		}
	}
	if v.notice != "" {
		title += "    " + v.notice
	}
	help := "Left/Right  Step    /  Find    D  Compare    C  Copy    G  Global    Del  Clear    Esc  Live"
	if v.stored {
		help = "Left/Right  Step    /  Search all    D  Compare    B  Bookmark    E  Export    Del  Delete    Shift+Del  Clear all    Esc  Live"
	}
	if v.searching {
		if v.stored {
			help = "Type to search all history    Enter  Search    Tab  Regex on/off    Esc  Done"
		} else {
			help = "Type to find    Enter  Earlier    Shift+Enter  Later    Esc  Done"
		}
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
			case 0xff09: // Tab toggles regexp search in stored review
				if v.stored {
					v.regex = !v.regex
					v.notice = ""
				}
			case 0xff08:
				r := []rune(v.query)
				if len(r) > 0 {
					v.query = string(r[:len(r)-1])
				}
				v.notice = ""
				if !v.stored {
					v.find(-1, true)
				}
			case 0xff0d, 0xff8d:
				if v.stored {
					v.searching = false
					a.runGlobalSearch()
				} else {
					dir := -1
					if step > 1 {
						dir = 1
					}
					v.find(dir, false)
				}
			default:
				text := e.Text
				if text == "" && utf8.Valid(e.Bytes) {
					text = string(e.Bytes)
				}
				for _, r := range text {
					if unicode.IsPrint(r) && len(v.query) < 128 {
						v.query += string(r)
					}
				}
				if !v.stored {
					v.find(-1, true)
				}
			}
		} else {
			if k != 0xffff {
				v.confirmClear = false
			}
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
			case 'g', 'G':
				a.loadGlobalReview()
			case 'd', 'D':
				if v.anchor >= 0 {
					v.anchor = -1
				} else {
					v.anchor = v.index
				}
				v.move(v.index)
			case 'b', 'B':
				a.reviewToggleBookmark()
			case 'e':
				a.reviewExport(false)
			case 'E':
				a.reviewExport(true)
			case 'c', 'C':
				if text := v.selected(); text != "" && a.win != nil {
					a.win.SetClipboard(text)
					v.notice = "Copied"
				}
			case 0xffff:
				a.reviewDelete(e.State&platform.ModShift != 0)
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

// reviewToggleBookmark flips the current stored entry's bookmark.
// Bookmarks are exempt from retention pruning.
func (a *App) reviewToggleBookmark() {
	v := a.review
	if v == nil || !v.stored || v.index >= len(v.ids) {
		if v != nil {
			v.notice = "Bookmarks need stored history (G)"
		}
		return
	}
	on, err := a.rewindToggleBookmark(v.ids[v.index])
	if err != nil {
		v.notice = "Bookmark: " + err.Error()
		return
	}
	v.bookmarked[v.index] = on
	if on {
		v.notice = "Bookmarked"
	} else {
		v.notice = "Bookmark removed"
	}
}

// reviewExport writes the current stored entry (or every entry in
// the current list, with all) to a Markdown file in Downloads.
func (a *App) reviewExport(all bool) {
	v := a.review
	if v == nil || !v.stored || v.index >= len(v.ids) {
		if v != nil {
			v.notice = "Export needs stored history (G)"
		}
		return
	}
	ids := []string{v.ids[v.index]}
	if all {
		ids = append([]string(nil), v.ids...)
	}
	path, err := a.rewindExport(ids, rewind.FormatMarkdown)
	if err != nil {
		v.notice = "Export: " + err.Error()
		return
	}
	v.notice = "Exported to " + path
}

// reviewDelete is the Delete key in review. In the timeline it clears
// this pane's in-memory history, as it always has. In stored review
// it deletes the current entry; Shift+Delete clears every stored
// entry and the in-memory timelines, after a confirming second press.
func (a *App) reviewDelete(shift bool) {
	v := a.review
	if v == nil {
		return
	}
	if shift {
		if !v.confirmClear {
			v.confirmClear = true
			v.notice = "Shift+Del again to clear ALL Rewind history"
			return
		}
		if err := a.rewindClear(); err != nil {
			v.notice = "Clear: " + err.Error()
			return
		}
		a.showNotice("All Rewind history cleared")
		return
	}
	if !v.stored {
		p := a.activePane()
		p.history = timeline{}
		p.Term.ForgetOutputs()
		a.review = nil
		a.showNotice("Pane history cleared")
		return
	}
	if v.index >= len(v.ids) {
		return
	}
	if err := a.rewindDelete(v.ids[v.index]); err != nil {
		v.notice = "Delete: " + err.Error()
		return
	}
	i := v.index
	v.frames = append(v.frames[:i], v.frames[i+1:]...)
	v.ids = append(v.ids[:i], v.ids[i+1:]...)
	v.kinds = append(v.kinds[:i], v.kinds[i+1:]...)
	v.bookmarked = append(v.bookmarked[:i], v.bookmarked[i+1:]...)
	v.anchor = -1
	if len(v.frames) == 0 {
		a.review = nil
		a.showNotice("Stored entry deleted")
		return
	}
	v.move(min(i, len(v.frames)-1))
	v.notice = "Stored entry deleted"
}
