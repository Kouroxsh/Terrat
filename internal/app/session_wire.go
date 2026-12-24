package app

// App-side wiring for session persistence (internal/session): snapshot
// the tab/pane tree into a session.State, restore it at startup, detect
// a crashed previous run, and autosave from the event loop.
//
// This supersedes the old layout.json path: the session store
// migrates layout.json on first load (LegacyPath), then owns
// persistence.
//
// Opt-in contract: everything here is gated on config.RestoreLayout,
// the existing "Restore tabs and panes" toggle, and a custom command
// (terrat -e ...) bypasses it entirely. While
// gated off, nothing is read, written or locked.
//
// Scrollback: persisted only under the separate restore_scrollback
// opt-in (default off), on top of RestoreLayout. Layout restore alone
// stores no terminal output, matching what layout.json promised. The
// state file is 0600 under XDG_STATE_HOME either way.
//
// Command re-run policy: a restored pane is a plain shell in its saved
// cwd, with one exception — if the pane was running a different known
// shell (zsh while the default is bash), that shell is restarted by
// name, reusing reopenCmd's allowlist. Whatever was running inside the
// shell (ssh, an editor, a build) is never re-run, and a saved command
// that is not a lone known shell is ignored on restore even if a
// future snapshot starts recording argv. Snapshot therefore records
// only the shell name, never a full command line.
//
// Threading: snapshot, restore and the autosave tick run on the UI
// event loop, which owns the tab tree. That is why the tick exists
// instead of session.Autosaver: its goroutine would snapshot the tree
// off-thread. The tick is cheap when idle because Store.Save
// deduplicates unchanged content and writes nothing.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/pty"
	"github.com/Kouroxsh/Terrat/internal/session"
)

// sessionPersistScrollback reports whether pane scrollback may be
// stored in the session state: the restore_scrollback opt-in, on top
// of RestoreLayout.
func (a *App) sessionPersistScrollback() bool {
	return a != nil && a.config != nil && a.config.RestoreScrollback
}

// sessionAutosaveInterval is how often sessionTick snapshots at most.
// A crash loses at most this much layout/scrollback change.
const sessionAutosaveInterval = session.DefaultAutosaveEvery

// sessionWire is the App's session state, in a side table like paneOps.
type sessionWire struct {
	store *session.Store
	// pathOverride replaces session.DefaultPath; tests set it.
	pathOverride string
	// legacyOverride replaces the layout.json path; tests set it.
	legacyOverride string

	begun          bool // BeginRun succeeded; we hold the run lock
	secondInstance bool // another live process holds it; never save
	crashed        bool // previous run left its marker behind
	lastSave       time.Time
	lastErr        error
}

var sessionWireByApp sync.Map // *App -> *sessionWire

func (a *App) sessionState() *sessionWire {
	w, _ := sessionWireByApp.LoadOrStore(a, &sessionWire{})
	return w.(*sessionWire)
}

// releaseSessionWire forgets the App's session state. Call it from
// Close, after sessionShutdown.
func (a *App) releaseSessionWire() {
	sessionWireByApp.Delete(a)
}

// sessionEnabled reports whether session persistence applies at all:
// the RestoreLayout opt-in, and no custom command.
func (a *App) sessionEnabled() bool {
	return a != nil && a.config != nil && a.config.RestoreLayout && len(a.customCmd) == 0
}

// sessionStore lazily builds the store, pointing LegacyPath at the old
// layout.json beside config.json so a first load migrates it. Building
// the store touches no disk; BeginRun/Load/Save do.
func (a *App) sessionStore() (*session.Store, error) {
	w := a.sessionState()
	if w.store != nil {
		return w.store, nil
	}
	path := w.pathOverride
	if path == "" {
		var err error
		path, err = session.DefaultPath()
		if err != nil {
			return nil, err
		}
	}
	store := session.NewStore(path)
	if w.legacyOverride != "" {
		store.LegacyPath = w.legacyOverride
	} else if cfgPath, err := config.ConfigPath(); err == nil {
		store.LegacyPath = filepath.Join(filepath.Dir(cfgPath), "layout.json")
	}
	w.store = store
	return store, nil
}

// --- Lifecycle -------------------------------------------------------

// sessionBegin claims the run lock and reports whether the previous
// run crashed. Call once at startup, before loading or restoring.
//
// A second live instance is not an error here: it degrades to
// secondInstance mode, in which this process neither restores (the
// first instance owns that session) nor autosaves over it, and simply
// opens fresh. sessionSecondInstance lets the UI say so in a notice.
func (a *App) sessionBegin() (session.RunInfo, error) {
	if !a.sessionEnabled() {
		return session.RunInfo{}, nil
	}
	w := a.sessionState()
	if w.begun || w.secondInstance {
		return session.RunInfo{Crashed: w.crashed}, nil
	}
	store, err := a.sessionStore()
	if err != nil {
		return session.RunInfo{}, err
	}
	info, err := store.BeginRun()
	if errors.Is(err, session.ErrAlreadyRunning) {
		w.secondInstance = true
		return info, nil
	}
	if err != nil {
		return info, err
	}
	w.begun = true
	w.crashed = info.Crashed
	return info, nil
}

// sessionSecondInstance reports degraded second-instance mode.
func (a *App) sessionSecondInstance() bool {
	return a.sessionState().secondInstance
}

// sessionCrashed reports whether the previous run died without a clean
// exit, for a "recovered session" notice after restore.
func (a *App) sessionCrashed() bool {
	return a.sessionState().crashed
}

// sessionLoad reads the saved state, migrating layout.json when no
// session file exists yet. A nil state with a nil error means first
// run: open fresh. In second-instance mode it returns nil state, so a
// duplicate process never restores the owner's session.
func (a *App) sessionLoad() (*session.State, session.LoadInfo, error) {
	if !a.sessionEnabled() || a.sessionState().secondInstance {
		return nil, session.LoadInfo{Source: session.SourceNone}, nil
	}
	store, err := a.sessionStore()
	if err != nil {
		return nil, session.LoadInfo{}, err
	}
	return store.Load()
}

// sessionStartup is the whole startup sequence for the NewApp hook:
// begin, load, restore. restored is false when there was nothing to
// restore (first run, gated off, second instance, or unusable state),
// and the caller opens a fresh tab instead. A load error still returns
// restored=false with the error for a notice; the app must open either
// way. Whether the previous run crashed is in info.Crashed — restore
// happens regardless, matching RestoreLayout semantics; the flag only
// drives the notice wording.
func (a *App) sessionStartup() (restored bool, info session.RunInfo, load session.LoadInfo, err error) {
	info, err = a.sessionBegin()
	if err != nil {
		return false, info, load, err
	}
	state, load, err := a.sessionLoad()
	if err != nil {
		return false, info, load, err
	}
	if state == nil {
		return false, info, load, nil
	}
	if err := a.restoreSession(state); err != nil {
		return false, info, load, err
	}
	return true, info, load, nil
}

// sessionShutdown is the clean-quit path: one final save, then mark
// the exit clean so the next launch does not offer crash recovery.
// Call it from Close while the panes are still alive (their cwds are
// read for the snapshot), before they are closed. In second-instance
// mode, or when gated off, it does nothing — notably it must not mark
// clean exit for a lock this process never held.
func (a *App) sessionShutdown() error {
	w := a.sessionState()
	if w.secondInstance || !w.begun {
		return nil
	}
	// Save only while still enabled, but mark the clean exit either
	// way: toggling RestoreLayout off mid-run must not leave the
	// marker behind to report a false crash next launch.
	var saveErr error
	if a.sessionEnabled() {
		_, saveErr = a.sessionSaveNow()
	}
	store, err := a.sessionStore()
	if err != nil {
		return err
	}
	if err := store.MarkCleanExit(); err != nil {
		return err
	}
	w.begun = false
	return saveErr
}

// sessionEnabledChanged is the hook for the RestoreLayout toggle.
// Turning it on begins the run (if startup did not, because it was off
// then) and saves immediately, as toggling restore on always has.
// Turning it off stops autosaving but, like Rewind, does not delete
// the saved state; clearSessionData is the explicit erase. Note the
// asymmetry: a state saved while on, including scrollback, stays on
// disk while off until cleared or overwritten by a later enabled run.
func (a *App) sessionEnabledChanged(enabled bool) error {
	if !enabled {
		return nil
	}
	if _, err := a.sessionBegin(); err != nil {
		return err
	}
	_, err := a.sessionSaveNow()
	return err
}

// clearSessionData deletes the saved state and its backup. The run
// lock and marker are left alone: this process is still running, and
// the next autosave (while enabled) will write a fresh state. Pair it
// with turning RestoreLayout off for a full erase.
func (a *App) clearSessionData() error {
	store, err := a.sessionStore()
	if err != nil {
		return err
	}
	var first error
	for _, path := range []string{store.Path(), store.Path() + ".bak"} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) && first == nil {
			first = err
		}
	}
	return first
}

// --- Autosave --------------------------------------------------------

// sessionTick is the autosave integration, called from the event loop
// on its existing save ticker. It snapshots and saves at most once per
// sessionAutosaveInterval; unchanged content writes nothing. Errors
// are kept for sessionTakeError instead of failing the loop, and the
// next tick retries.
func (a *App) sessionTick(now time.Time) {
	if !a.sessionEnabled() {
		return
	}
	w := a.sessionState()
	if w.secondInstance || !w.begun {
		return
	}
	if !w.lastSave.IsZero() && now.Sub(w.lastSave) < sessionAutosaveInterval {
		return
	}
	w.lastSave = now
	if _, err := a.sessionSaveNow(); err != nil {
		w.lastErr = err
	}
}

// sessionTakeError returns and clears the latest autosave error.
func (a *App) sessionTakeError() error {
	w := a.sessionState()
	err := w.lastErr
	w.lastErr = nil
	return err
}

// sessionSaveNow snapshots and saves synchronously, reporting whether
// the file changed. It refuses in second-instance mode and while gated
// off, and skips silently when there are no tabs (mid-teardown): the
// previously saved state stands.
func (a *App) sessionSaveNow() (bool, error) {
	if !a.sessionEnabled() || a.sessionState().secondInstance {
		return false, nil
	}
	state := a.snapshotSession()
	if state == nil {
		return false, nil
	}
	store, err := a.sessionStore()
	if err != nil {
		return false, err
	}
	return store.Save(state)
}

// --- Snapshot --------------------------------------------------------

// snapshotSession captures the live tab tree as a session.State, or
// nil when there is nothing to save. It does not check the opt-in:
// sessionSaveNow gates, and tests snapshot directly. Scrollback is
// included only when restore_scrollback allows it.
func (a *App) snapshotSession() *session.State {
	return a.snapshotSessionWith(a.sessionPersistScrollback())
}

func (a *App) snapshotSessionWith(includeScrollback bool) *session.State {
	if len(a.tabs) == 0 {
		return nil
	}
	ws := &session.Workspace{ID: 1, ActiveTab: a.activeTabIdx}
	for _, t := range a.tabs {
		if t == nil || t.root == nil {
			continue
		}
		st := &session.Tab{ID: t.ID, Root: snapshotSessionNode(t.root, includeScrollback)}
		if t.focused != nil {
			st.FocusedPaneID = t.focused.ID
		}
		ws.Tabs = append(ws.Tabs, st)
	}
	if len(ws.Tabs) == 0 {
		return nil
	}
	if ws.ActiveTab < 0 || ws.ActiveTab >= len(ws.Tabs) {
		ws.ActiveTab = 0
	}
	return &session.State{
		Version: session.CurrentVersion,
		Window: session.WindowSize{
			WidthPx:  int(a.currentWidth),
			HeightPx: int(a.currentHeight),
			Cols:     a.paneCols,
			Rows:     a.paneRows,
		},
		Workspaces:      []*session.Workspace{ws},
		ActiveWorkspace: 0,
	}
}

func snapshotSessionNode(n *node, includeScrollback bool) *session.Node {
	if n == nil {
		return nil
	}
	if n.pane != nil {
		return &session.Node{Pane: snapshotSessionPane(n.pane, includeScrollback)}
	}
	dir := session.SplitVertical
	if n.dir == SplitHorizontal {
		dir = session.SplitHorizontal
	}
	ratio := n.ratio
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5 // zero is the app's even split; the format wants (0,1)
	}
	return &session.Node{
		Dir:    dir,
		Ratio:  ratio,
		First:  snapshotSessionNode(n.first, includeScrollback),
		Second: snapshotSessionNode(n.second, includeScrollback),
	}
}

func snapshotSessionPane(p *Pane, includeScrollback bool) *session.Pane {
	sp := &session.Pane{
		ID:    p.ID,
		Cwd:   p.knownCwd(),
		Title: p.Title,
		Cols:  p.cols,
		Rows:  p.rows,
	}
	// Only the shell's name is recorded, and only when it is a known
	// shell different from the default — the same rule reopenCmd
	// applies to a reopened tab. Anything else restores as the
	// default shell; see the re-run policy in the file comment.
	if p.PTY != nil {
		defaultShell := ""
		if parts := pty.ResolveUnixShell(pty.GetDefaultShell()); len(parts) > 0 {
			defaultShell = parts[0]
		}
		sp.Command = reopenCmd(p.PTY.ShellName(), defaultShell)
	}
	if includeScrollback && p.Term != nil && !p.Term.IsAlt() {
		// GetAllText is scrollback plus the visible grid, oldest
		// first. An alternate-screen pane (editor, pager) contributes
		// nothing: its grid is the program's, not shell history, and
		// the main screen's scrollback is not reachable through it.
		sp.Scrollback = boundScrollbackText(p.Term.GetAllText())
	}
	return sp
}

// boundScrollbackText keeps the newest lines of s within the session
// bounds, so the snapshot handed to Store.Save is already the size
// that will land on disk. Normalize enforces the same bounds again.
func boundScrollbackText(s string) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > session.MaxScrollbackLines {
		lines = lines[len(lines)-session.MaxScrollbackLines:]
	}
	total := 0
	for _, l := range lines {
		total += len(l) + 1
	}
	for total > session.MaxScrollbackBytes && len(lines) > 1 {
		total -= len(lines[0]) + 1
		lines = lines[1:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > session.MaxScrollbackBytes {
		out = out[len(out)-session.MaxScrollbackBytes:]
		for len(out) > 0 && !utf8.RuneStart(out[0]) {
			out = out[1:]
		}
	}
	return out
}

// --- Restore ---------------------------------------------------------

// restoreSession rebuilds tabs and panes from state. It is a startup
// operation: the App must have no tabs yet. Only the active workspace
// is restored (the app has one implicit workspace); other workspaces
// in the file are left for a future multi-workspace UI and are
// overwritten by the next save — a known limit, not silent data loss
// anyone can hit today, since nothing writes them.
//
// Each pane comes back as a plain shell in its saved cwd (a lone known
// shell in Command is restarted by name; anything else is ignored),
// with its scrollback replayed into the terminal as inert text —
// never into the PTY, and with control characters stripped here as
// well as by the store's Normalize, so a hand-edited state file cannot
// inject input or escape sequences. Pane and tab IDs from the state
// are preserved where usable, so Rewind entries keep naming the same
// pane across restarts.
//
// On failure every pane created along the way is closed and the App is
// left tab-less for the caller to open fresh.
func (a *App) restoreSession(state *session.State) error {
	if len(a.tabs) > 0 {
		return fmt.Errorf("session restore: app already has %d tabs", len(a.tabs))
	}
	if state == nil {
		return fmt.Errorf("session restore: nil state")
	}
	// Sanitize a copy: Load already did, but a caller-built state must
	// not bypass the bounds.
	cp := cloneSessionState(state)
	cp.Normalize()
	if err := cp.Validate(); err != nil {
		return err
	}
	ws := cp.Workspaces[cp.ActiveWorkspace]

	var created []*Pane
	fail := func(err error) error {
		for _, p := range created {
			p.Close()
			delete(a.paneTab, p)
			delete(a.paneByID, p.ID)
			a.forgetRewindPane(p)
		}
		a.tabs = nil
		a.activeTabIdx = 0
		return err
	}

	maxPaneID, maxTabID := 0, 0
	for _, st := range ws.Tabs {
		t := &Tab{ID: st.ID}
		if t.ID <= 0 {
			t.ID = a.nextTabID
		}
		maxTabID = max(maxTabID, t.ID)
		var build func(sn *session.Node, parent *node) (*node, error)
		build = func(sn *session.Node, parent *node) (*node, error) {
			n := &node{parent: parent, ratio: sn.Ratio}
			if sn.Dir == session.SplitHorizontal {
				n.dir = SplitHorizontal
			}
			if sn.Pane == nil {
				var err error
				if n.first, err = build(sn.First, n); err != nil {
					return nil, err
				}
				n.second, err = build(sn.Second, n)
				return n, err
			}
			sp := sn.Pane
			if sp.ID > 0 {
				// createPane takes nextPaneID; steering it preserves
				// the saved ID. IDs are unique (Validate), and the
				// registry is empty at startup, so no collision.
				a.nextPaneID = sp.ID
			}
			p, err := a.createPane(a.contentRect(), sp.Cwd, restoreCmd(sp.Command)...)
			if err != nil {
				return nil, err
			}
			maxPaneID = max(maxPaneID, p.ID)
			created = append(created, p)
			a.paneTab[p] = t
			a.registerRewindPane(p)
			if sp.Title != "" {
				p.Title = sp.Title
			}
			replayScrollback(p, sp.Scrollback)
			n.pane = p
			if t.focused == nil || sp.ID == st.FocusedPaneID {
				t.focused = p
			}
			return n, nil
		}
		root, err := build(st.Root, nil)
		if err != nil {
			return fail(fmt.Errorf("session restore: %w", err))
		}
		t.root = root
		a.tabs = append(a.tabs, t)
	}
	if maxPaneID >= a.nextPaneID {
		a.nextPaneID = maxPaneID + 1
	}
	if maxTabID >= a.nextTabID {
		a.nextTabID = maxTabID + 1
	}
	a.activeTabIdx = ws.ActiveTab
	a.relayout()
	a.switchTab(ws.ActiveTab)
	return nil
}

// restoreCmd decides what a restored pane runs: a lone known shell by
// name, or nothing (the default shell). A saved argv with arguments,
// an unknown program, or a shell that is no longer installed all come
// back as a plain shell — see the re-run policy in the file comment.
func restoreCmd(command []string) []string {
	if len(command) != 1 {
		return nil
	}
	name := strings.ToLower(filepath.Base(strings.TrimSpace(command[0])))
	if !knownShells[name] {
		return nil
	}
	if _, err := exec.LookPath(name); err != nil {
		return nil
	}
	return []string{name}
}

// replayScrollback writes saved scrollback into the terminal grid as
// inert text, oldest line first, ending with a blank line so the new
// shell's prompt starts below the restored history. It writes to the
// terminal, never the PTY: restored text is display, not input.
//
// The shell is already starting when this runs, so its first prompt
// could in principle land inside the replay; in practice the replay
// wins because it happens synchronously during restore, before the
// shell has forked and read its rc files. A prompt that does race in
// is cosmetic — the shell redraws on the next keystroke or resize.
func replayScrollback(p *Pane, scrollback string) {
	if p == nil || p.Term == nil || scrollback == "" {
		return
	}
	text := sanitizeReplayText(scrollback)
	if text == "" {
		return
	}
	_, _ = p.Term.Write([]byte(strings.ReplaceAll(text, "\n", "\r\n") + "\r\n"))
}

// sanitizeReplayText strips everything that could act on the terminal:
// ESC and other control characters go, newline and tab stay. The store
// already sanitizes on load; this is the second lock for states built
// by hand.
func sanitizeReplayText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || (r >= 0x7f && r <= 0x9f):
			// drop
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// cloneSessionState deep-copies a state so restore can Normalize
// without mutating the caller's copy.
func cloneSessionState(s *session.State) *session.State {
	out := *s
	out.Workspaces = make([]*session.Workspace, len(s.Workspaces))
	for i, ws := range s.Workspaces {
		if ws == nil {
			continue
		}
		w := *ws
		w.Tabs = make([]*session.Tab, len(ws.Tabs))
		for j, t := range ws.Tabs {
			if t == nil {
				continue
			}
			tt := *t
			tt.Root = cloneSessionNode(t.Root)
			w.Tabs[j] = &tt
		}
		out.Workspaces[i] = &w
	}
	return &out
}

func cloneSessionNode(n *session.Node) *session.Node {
	if n == nil {
		return nil
	}
	out := *n
	if n.Pane != nil {
		p := *n.Pane
		p.Command = append([]string(nil), n.Pane.Command...)
		out.Pane = &p
	}
	out.First = cloneSessionNode(n.First)
	out.Second = cloneSessionNode(n.Second)
	return &out
}
