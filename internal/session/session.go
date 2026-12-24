// Package session persists terminal session state (workspaces, tabs, pane
// split trees, per-pane cwd/command/scrollback, window size) and provides
// crash detection plus an optional local session server that holds PTYs
// across client detach/reattach.
//
// The package is library-only: it knows nothing about the app's Pane/Tab
// types. The app snapshots its live state into a State, hands it to a Store
// (directly or via Autosaver), and rebuilds panes from a loaded State.
//
// Safety notes for whoever wires this into the app:
//
//   - Scrollback is stored as plain text with terminal control characters
//     stripped (see sanitizeText). Replay it into the terminal emulator as
//     text, never into the PTY: stored text must not be able to inject
//     input into a shell, and escape sequences must not be able to trigger
//     terminal side effects (title changes, OSC 52 clipboard writes, ...).
//   - Pane.Command is the argv the pane was started with. Re-running it on
//     restore is the caller's decision; a pane that was running ssh or an
//     editor when the app died should arguably come back as a plain shell
//     in the saved cwd. The state file is 0600 and written only by this
//     package, but treat its contents as untrusted anyway (Normalize and
//     Validate run on every load).
package session

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// CurrentVersion is the on-disk format version written by Store.Save.
//
// Version 1 was the app's original layout-only file (tabs of cwd/split
// nodes, no scrollback, command or window size). Load migrates it.
const CurrentVersion = 2

// Bounds applied on save and load. They exist so a corrupt or hostile state
// file cannot make the app allocate unbounded memory or spawn unbounded
// panes, and so autosave stays cheap.
const (
	MaxWorkspaces        = 16
	MaxTabsPerWorkspace  = 64
	MaxPanes             = 128 // across the whole state
	MaxSplitDepth        = 32
	MaxScrollbackLines   = 5000
	MaxScrollbackBytes   = 512 << 10 // per pane
	MaxCommandArgs       = 64
	MaxCommandArgBytes   = 4 << 10
	MaxTitleBytes        = 512
	MaxCwdBytes          = 4 << 10
	MaxStateFileBytes    = 32 << 20
	DefaultAutosaveEvery = 5 * time.Second
)

// ErrInvalidState is returned (wrapped) when a State fails validation.
var ErrInvalidState = errors.New("session: invalid state")

// SplitDir says how a split node divides its area. The string values are
// what lands on disk; they are stable format, do not rename them.
type SplitDir string

const (
	// SplitVertical puts the two children side by side (a vertical divider).
	SplitVertical SplitDir = "vertical"
	// SplitHorizontal stacks the two children (a horizontal divider).
	SplitHorizontal SplitDir = "horizontal"
)

// WindowSize is the window geometry at save time. Pixel dimensions let the
// app restore the window itself; Cols/Rows are the focused pane's grid (or
// the whole-window grid, caller's choice) for PTYs started before the first
// layout pass. Zero means unknown.
type WindowSize struct {
	WidthPx  int `json:"width_px,omitempty"`
	HeightPx int `json:"height_px,omitempty"`
	Cols     int `json:"cols,omitempty"`
	Rows     int `json:"rows,omitempty"`
}

// Pane is one terminal pane: where it was, what it was running, and the
// text it showed.
type Pane struct {
	ID int `json:"id"`
	// Cwd is the pane's working directory (absolute, or empty for default).
	Cwd string `json:"cwd,omitempty"`
	// Command is the argv the pane was started with, e.g. ["/bin/zsh","-l"]
	// or ["ssh","host"]. Empty means the default shell. See the package
	// comment before re-running it on restore.
	Command []string `json:"command,omitempty"`
	// Title is the last window title the pane reported.
	Title string `json:"title,omitempty"`
	// Scrollback is plain text, oldest line first, lines joined by "\n".
	// Bounded to MaxScrollbackLines/MaxScrollbackBytes, oldest dropped.
	Scrollback string `json:"scrollback,omitempty"`
	Cols       int    `json:"cols,omitempty"`
	Rows       int    `json:"rows,omitempty"`
}

// Node is one node of a tab's split tree: either a leaf (Pane != nil) or a
// split with exactly two children.
type Node struct {
	Pane *Pane `json:"pane,omitempty"`

	Dir SplitDir `json:"dir,omitempty"`
	// Ratio is the fraction of the area given to First, in (0,1),
	// matching the app layout tree's node ratio. Zero means an even
	// split and normalizes to 0.5.
	Ratio  float64 `json:"ratio,omitempty"`
	First  *Node   `json:"first,omitempty"`
	Second *Node   `json:"second,omitempty"`
}

// IsLeaf reports whether n holds a pane rather than a split.
func (n *Node) IsLeaf() bool { return n != nil && n.Pane != nil }

// Panes returns the leaf panes under n in layout order (left/top first).
func (n *Node) Panes() []*Pane {
	var out []*Pane
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.Pane != nil {
			out = append(out, n.Pane)
			return
		}
		walk(n.First)
		walk(n.Second)
	}
	walk(n)
	return out
}

// Tab is one tab: a split tree plus which pane had focus.
type Tab struct {
	ID            int   `json:"id"`
	Root          *Node `json:"root"`
	FocusedPaneID int   `json:"focused_pane_id,omitempty"`
}

// Workspace is a named group of tabs. The app currently has a single
// implicit workspace; the level exists so adding more does not need a
// format change.
type Workspace struct {
	ID        int    `json:"id"`
	Name      string `json:"name,omitempty"`
	Tabs      []*Tab `json:"tabs"`
	ActiveTab int    `json:"active_tab,omitempty"` // index into Tabs
}

// State is the whole persisted session.
type State struct {
	Version         int          `json:"version"`
	SavedAt         time.Time    `json:"saved_at,omitempty"`
	Window          WindowSize   `json:"window,omitempty"`
	Workspaces      []*Workspace `json:"workspaces"`
	ActiveWorkspace int          `json:"active_workspace,omitempty"` // index into Workspaces
}

// PaneCount returns the total number of panes in the state.
func (s *State) PaneCount() int {
	n := 0
	for _, ws := range s.Workspaces {
		for _, t := range ws.Tabs {
			n += len(t.Root.Panes())
		}
	}
	return n
}

// Normalize repairs minor inconsistencies in place and enforces every bound:
// active indices are clamped, focus falls back to the first pane, ratios
// default/clamp, scrollback and strings are truncated and stripped of
// control characters. It does not invent structure: a state with no
// workspaces or an empty tab stays invalid and Validate will reject it.
//
// Store.Save and Store.Load both Normalize a copy, so callers do not have
// to; it is exported for the app to sanitize a snapshot before comparing
// or displaying it.
func (s *State) Normalize() {
	if s == nil {
		return
	}
	if len(s.Workspaces) > MaxWorkspaces {
		s.Workspaces = s.Workspaces[:MaxWorkspaces]
	}
	s.ActiveWorkspace = clampIndex(s.ActiveWorkspace, len(s.Workspaces))
	s.Window.WidthPx = clampRange(s.Window.WidthPx, 0, 65535)
	s.Window.HeightPx = clampRange(s.Window.HeightPx, 0, 65535)
	s.Window.Cols = clampRange(s.Window.Cols, 0, 4096)
	s.Window.Rows = clampRange(s.Window.Rows, 0, 4096)

	panes := 0
	for _, ws := range s.Workspaces {
		if ws == nil {
			continue
		}
		ws.Name = truncateBytes(sanitizeLine(ws.Name), MaxTitleBytes)
		if len(ws.Tabs) > MaxTabsPerWorkspace {
			ws.Tabs = ws.Tabs[:MaxTabsPerWorkspace]
		}
		ws.ActiveTab = clampIndex(ws.ActiveTab, len(ws.Tabs))
		for _, t := range ws.Tabs {
			if t == nil {
				continue
			}
			panes += normalizeNode(t.Root, 0)
			// Focus must name a pane in this tab; fall back to the first.
			found := false
			for _, p := range t.Root.Panes() {
				if p.ID == t.FocusedPaneID {
					found = true
					break
				}
			}
			if !found {
				if ps := t.Root.Panes(); len(ps) > 0 {
					t.FocusedPaneID = ps[0].ID
				}
			}
		}
	}
	_ = panes // pane-count enforcement is Validate's job; truncating a tree mid-way would corrupt it
}

func normalizeNode(n *Node, depth int) int {
	if n == nil || depth > MaxSplitDepth {
		return 0
	}
	if n.Pane != nil {
		normalizePane(n.Pane)
		// A leaf carrying split fields is ambiguous; drop them.
		n.Dir, n.Ratio, n.First, n.Second = "", 0, nil, nil
		return 1
	}
	if n.Ratio == 0 {
		n.Ratio = 0.5
	}
	n.Ratio = clampFloat(n.Ratio, 0.05, 0.95)
	return normalizeNode(n.First, depth+1) + normalizeNode(n.Second, depth+1)
}

func normalizePane(p *Pane) {
	p.Cwd = truncateBytes(sanitizeLine(p.Cwd), MaxCwdBytes)
	if p.Cwd != "" && !filepath.IsAbs(p.Cwd) {
		p.Cwd = ""
	}
	p.Title = truncateBytes(sanitizeLine(p.Title), MaxTitleBytes)
	if len(p.Command) > MaxCommandArgs {
		p.Command = p.Command[:MaxCommandArgs]
	}
	for i, a := range p.Command {
		p.Command[i] = truncateBytes(sanitizeLine(a), MaxCommandArgBytes)
	}
	// An empty argv[0] would fail exec; treat the whole command as absent.
	if len(p.Command) > 0 && p.Command[0] == "" {
		p.Command = nil
	}
	p.Scrollback = boundScrollback(sanitizeText(p.Scrollback))
	p.Cols = clampRange(p.Cols, 0, 4096)
	p.Rows = clampRange(p.Rows, 0, 4096)
}

// Validate reports whether s is structurally sound and within bounds.
// It does not mutate s; call Normalize first to repair what can be repaired.
func (s *State) Validate() error {
	if s == nil {
		return fmt.Errorf("%w: nil state", ErrInvalidState)
	}
	if len(s.Workspaces) == 0 {
		return fmt.Errorf("%w: no workspaces", ErrInvalidState)
	}
	if len(s.Workspaces) > MaxWorkspaces {
		return fmt.Errorf("%w: %d workspaces, max %d", ErrInvalidState, len(s.Workspaces), MaxWorkspaces)
	}
	if s.ActiveWorkspace < 0 || s.ActiveWorkspace >= len(s.Workspaces) {
		return fmt.Errorf("%w: active workspace %d out of range", ErrInvalidState, s.ActiveWorkspace)
	}
	panes := 0
	seenPane := map[int]bool{}
	for wi, ws := range s.Workspaces {
		if ws == nil {
			return fmt.Errorf("%w: workspace %d is nil", ErrInvalidState, wi)
		}
		if len(ws.Tabs) == 0 {
			return fmt.Errorf("%w: workspace %d has no tabs", ErrInvalidState, wi)
		}
		if len(ws.Tabs) > MaxTabsPerWorkspace {
			return fmt.Errorf("%w: workspace %d has %d tabs, max %d", ErrInvalidState, wi, len(ws.Tabs), MaxTabsPerWorkspace)
		}
		if ws.ActiveTab < 0 || ws.ActiveTab >= len(ws.Tabs) {
			return fmt.Errorf("%w: workspace %d active tab %d out of range", ErrInvalidState, wi, ws.ActiveTab)
		}
		for ti, t := range ws.Tabs {
			if t == nil || t.Root == nil {
				return fmt.Errorf("%w: workspace %d tab %d is empty", ErrInvalidState, wi, ti)
			}
			if err := validateNode(t.Root, 0, &panes, seenPane); err != nil {
				return err
			}
			focusOK := false
			for _, p := range t.Root.Panes() {
				if p.ID == t.FocusedPaneID {
					focusOK = true
				}
			}
			if !focusOK {
				return fmt.Errorf("%w: workspace %d tab %d focus %d not in tab", ErrInvalidState, wi, ti, t.FocusedPaneID)
			}
		}
	}
	if panes > MaxPanes {
		return fmt.Errorf("%w: %d panes, max %d", ErrInvalidState, panes, MaxPanes)
	}
	return nil
}

func validateNode(n *Node, depth int, panes *int, seen map[int]bool) error {
	if n == nil {
		return fmt.Errorf("%w: nil node in split tree", ErrInvalidState)
	}
	if depth > MaxSplitDepth {
		return fmt.Errorf("%w: split tree deeper than %d", ErrInvalidState, MaxSplitDepth)
	}
	if n.Pane != nil {
		if n.First != nil || n.Second != nil {
			return fmt.Errorf("%w: leaf node also has children", ErrInvalidState)
		}
		*panes++
		if seen[n.Pane.ID] {
			return fmt.Errorf("%w: duplicate pane id %d", ErrInvalidState, n.Pane.ID)
		}
		seen[n.Pane.ID] = true
		if n.Pane.Cwd != "" && !filepath.IsAbs(n.Pane.Cwd) {
			return fmt.Errorf("%w: pane %d cwd %q is not absolute", ErrInvalidState, n.Pane.ID, n.Pane.Cwd)
		}
		if len(n.Pane.Scrollback) > MaxScrollbackBytes {
			return fmt.Errorf("%w: pane %d scrollback over %d bytes", ErrInvalidState, n.Pane.ID, MaxScrollbackBytes)
		}
		return nil
	}
	if n.Dir != SplitVertical && n.Dir != SplitHorizontal {
		return fmt.Errorf("%w: split dir %q", ErrInvalidState, n.Dir)
	}
	if n.Ratio <= 0 || n.Ratio >= 1 {
		return fmt.Errorf("%w: split ratio %v outside (0,1)", ErrInvalidState, n.Ratio)
	}
	if err := validateNode(n.First, depth+1, panes, seen); err != nil {
		return err
	}
	return validateNode(n.Second, depth+1, panes, seen)
}

// clone deep-copies the state via its structure (no JSON round trip, so
// Save can normalize without mutating the caller's snapshot).
func (s *State) clone() *State {
	if s == nil {
		return nil
	}
	out := *s
	out.Workspaces = make([]*Workspace, len(s.Workspaces))
	for i, ws := range s.Workspaces {
		if ws == nil {
			continue
		}
		w := *ws
		w.Tabs = make([]*Tab, len(ws.Tabs))
		for j, t := range ws.Tabs {
			if t == nil {
				continue
			}
			tt := *t
			tt.Root = cloneNode(t.Root)
			w.Tabs[j] = &tt
		}
		out.Workspaces[i] = &w
	}
	return &out
}

func cloneNode(n *Node) *Node {
	if n == nil {
		return nil
	}
	out := *n
	if n.Pane != nil {
		p := *n.Pane
		p.Command = append([]string(nil), n.Pane.Command...)
		out.Pane = &p
	}
	out.First = cloneNode(n.First)
	out.Second = cloneNode(n.Second)
	return &out
}

// sanitizeText strips terminal control characters from scrollback text,
// keeping newline and tab. ESC, other C0 controls, DEL and C1 controls go:
// replayed text must be inert. Invalid UTF-8 is replaced.
func sanitizeText(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 0x20 && r != '\n' && r != '\t') || (r >= 0x7f && r <= 0x9f)
	}) && utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || (r >= 0x7f && r <= 0x9f):
			// drop
		default:
			b.WriteRune(r) // range replaces invalid bytes with U+FFFD
		}
	}
	return b.String()
}

// sanitizeLine is sanitizeText for single-line fields: newlines and tabs go too.
func sanitizeLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, s)
}

// boundScrollback keeps the newest MaxScrollbackLines lines within
// MaxScrollbackBytes, dropping oldest first. Trailing blank lines go.
func boundScrollback(s string) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > MaxScrollbackLines {
		lines = lines[len(lines)-MaxScrollbackLines:]
	}
	// Trim from the front until within the byte budget. Whole lines only,
	// except a single line longer than the budget, which is cut from the
	// left (its tail is the newest text).
	total := 0
	for _, l := range lines {
		total += len(l) + 1
	}
	for total > MaxScrollbackBytes && len(lines) > 1 {
		total -= len(lines[0]) + 1
		lines = lines[1:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > MaxScrollbackBytes {
		out = out[len(out)-MaxScrollbackBytes:]
		// Do not start mid-rune.
		for len(out) > 0 && !utf8.RuneStart(out[0]) {
			out = out[1:]
		}
	}
	return out
}

func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func clampIndex(i, n int) int {
	if n <= 0 || i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

func clampRange(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
