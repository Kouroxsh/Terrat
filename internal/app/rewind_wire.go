package app

// App-side wiring for the disk-backed Rewind store (internal/rewind).
//
// The in-memory timeline in history.go is unchanged: it still feeds the
// review UI. This file adds persistence beside it:
//
//   - feedRewind consumes each pane's raw PTY stream through an OSC 133
//     parser and stores one entry per finished command.
//   - captureRewindScreen stores throttled screen snapshots.
//   - Search, bookmarks, compare, export and the privacy actions are
//     thin wrappers over the store for the UI to call.
//
// Opt-in contract: nothing is opened, created or stored while
// config.Rewind is off. The store directory is created lazily on the
// first capture after the user enables Rewind. Turning Rewind off stops
// all capture but deliberately does NOT delete what is already stored:
// disabling is a pause, not an erase. Deletion is explicit only, via
// rewindClear / rewindDelete. Read-side actions (search, bookmarks,
// export, clear, delete) still work while Rewind is off when a store
// from an earlier enabled period exists, so the user can always review
// or erase old captures; they never create a store that does not exist.
//
// Retention defaults to rewind.DefaultConfig (5000 entries, 64 MiB,
// 30 days, bookmarks exempt); config's rewind_max_* fields override
// individual limits, with zero meaning the default. See rewindRetention.
//
// Threading: feedRewind runs on the pane's PTY reader goroutine (one per
// pane, so its parser needs no lock of its own, but pane state is still
// mutex-guarded because captureRewindScreen runs on the UI loop). The
// store itself is safe for concurrent use. Errors on the capture path
// never block or spam: the latest one is kept for rewindTakeError.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kouroxsh/Terrat/internal/rewind"
)

// ErrRewindDisabled is returned by read-side actions when Rewind is off
// and no store from an earlier enabled period exists.
var ErrRewindDisabled = errors.New("rewind is off and nothing is stored")

const (
	// rewindScreenInterval throttles disk screen captures per pane. The
	// in-memory timeline captures far more often; writing (and fsyncing)
	// a screen to disk every 65ms would burn the retention budget in
	// minutes. Command entries are not throttled: one per command.
	rewindScreenInterval = 5 * time.Second
	// rewindSearchLimit caps UI search results when the caller does not.
	rewindSearchLimit = 200
)

// rewindPaneState is one pane's capture state. mu guards everything:
// feedRewind (PTY goroutine) and captureRewindScreen (UI loop) both
// touch it.
type rewindPaneState struct {
	mu         sync.Mutex
	parser     rewind.Parser
	pendingCwd string // cwd seen at command start (OSC 133 C)
	dirty      bool   // PTY data arrived since the last screen capture
	lastScreen string // last stored screen text, for deduplication
	lastAt     time.Time
}

// rewindWire is the App's Rewind state, in a side table keyed by the
// App; there is one App per process. It is released in Close.
type rewindWire struct {
	mu        sync.Mutex
	store     *rewind.Store
	retention rewind.Config // limits the open store was opened with
	storeErr  error         // sticky open failure, retried on re-enable
	sessionID string
	lastErr   error
	// generation bumps on disable and on clear, so a chunk already in
	// flight on a PTY goroutine cannot store after either takes effect.
	generation uint64
	panes      map[*Pane]*rewindPaneState
	// dirOverride replaces rewind.DefaultDir; tests set it, the app
	// leaves it empty.
	dirOverride string
}

var rewindWireByApp sync.Map // *App -> *rewindWire

func (a *App) rewindState() *rewindWire {
	w, _ := rewindWireByApp.LoadOrStore(a, &rewindWire{panes: make(map[*Pane]*rewindPaneState)})
	return w.(*rewindWire)
}

// releaseRewindWire forgets the App's Rewind state. Call it from Close.
// Stored entries are untouched; the store holds no open files.
func (a *App) releaseRewindWire() {
	rewindWireByApp.Delete(a)
	for p := range a.paneByID {
		rewindAppByPane.Delete(p)
	}
}

// rewindAppByPane lets the PTY reader goroutine, which knows its pane
// but not the App, reach feedRewind. registerRewindPane is called when
// the App creates a pane; forgetRewindPane when it closes one.
var rewindAppByPane sync.Map // *Pane -> *App

func (a *App) registerRewindPane(p *Pane) {
	if p != nil {
		rewindAppByPane.Store(p, a)
	}
}

func (a *App) forgetRewindPane(p *Pane) {
	if p == nil {
		return
	}
	rewindAppByPane.Delete(p)
	w := a.rewindState()
	w.mu.Lock()
	delete(w.panes, p)
	w.mu.Unlock()
}

// feedRewindPane is the PTY read path's one call: it routes raw output
// bytes to the owning App's feedRewind. Call it after Term.Write so a
// finished command's grid text already includes the final chunk.
func feedRewindPane(p *Pane, data []byte) {
	if v, ok := rewindAppByPane.Load(p); ok {
		v.(*App).feedRewind(p, data)
	}
}

func (a *App) rewindEnabled() bool {
	return a != nil && a.config != nil && a.config.Rewind
}

// rewindRetention is the store configuration captures run under: the
// package defaults, overridden by config's rewind_max_entries,
// rewind_max_bytes and rewind_max_age_days where they are positive
// (zero means the default). It is read when the store opens, so a
// config reload that changes retention takes effect on the next store
// open; rewindEnabledChanged(true) drops the open store for exactly
// that reason when the limits changed.
func (a *App) rewindRetention() rewind.Config {
	cfg := rewind.DefaultConfig()
	if a == nil || a.config == nil {
		return cfg
	}
	if a.config.RewindMaxEntries > 0 {
		cfg.MaxEntries = a.config.RewindMaxEntries
	}
	if a.config.RewindMaxBytes > 0 {
		cfg.MaxBytes = a.config.RewindMaxBytes
	}
	if a.config.RewindMaxAgeDays > 0 {
		cfg.MaxAge = time.Duration(a.config.RewindMaxAgeDays) * 24 * time.Hour
	}
	return cfg
}

// rewindStore lazily opens the store for writing. It returns nil when
// Rewind is off: capture paths must store nothing then, and must not
// even create the directory.
func (a *App) rewindStore() (*rewind.Store, error) {
	if !a.rewindEnabled() {
		return nil, nil
	}
	return a.openRewindStore()
}

// rewindStoreForRead opens the store for review/privacy actions. While
// Rewind is off it only opens a store that already exists on disk, so
// old captures stay reachable and erasable without a fresh directory
// appearing for users who never enabled the feature.
func (a *App) rewindStoreForRead() (*rewind.Store, error) {
	if a.rewindEnabled() {
		return a.openRewindStore()
	}
	w := a.rewindState()
	w.mu.Lock()
	already := w.store
	w.mu.Unlock()
	if already != nil {
		return already, nil
	}
	dir := w.dirOverride
	if dir == "" {
		var err error
		dir, err = rewind.DefaultDir()
		if err != nil {
			return nil, err
		}
	}
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return nil, ErrRewindDisabled
		}
		return nil, err
	}
	return a.openRewindStore()
}

func (a *App) openRewindStore() (*rewind.Store, error) {
	w := a.rewindState()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.store != nil {
		return w.store, nil
	}
	if w.storeErr != nil {
		return nil, w.storeErr
	}
	dir := w.dirOverride
	if dir == "" {
		var err error
		dir, err = rewind.DefaultDir()
		if err != nil {
			w.storeErr = err
			return nil, err
		}
	}
	store, err := rewind.Open(dir, a.rewindRetention())
	if err != nil {
		// Sticky until rewindEnabledChanged(true) clears it, so a broken
		// data directory does not retry (and re-fail) on every chunk.
		w.storeErr = err
		return nil, err
	}
	w.store = store
	w.retention = a.rewindRetention()
	if w.sessionID == "" {
		w.sessionID = newRewindSessionID()
	}
	return store, nil
}

func newRewindSessionID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err == nil {
		return fmt.Sprintf("%d-%s", os.Getpid(), hex.EncodeToString(b[:]))
	}
	return fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
}

// rewindEnabledChanged is the hook for the Rewind toggle, beside
// setRewind. Enabling clears a sticky open error so capture retries;
// the store itself opens lazily on the first capture. Disabling drops
// every pane's parser and pending state so nothing half-captured leaks
// into a later enabled period. It never deletes stored entries.
func (a *App) rewindEnabledChanged(enabled bool) {
	w := a.rewindState()
	w.mu.Lock()
	defer w.mu.Unlock()
	if enabled {
		w.storeErr = nil
		// Retention is fixed when the store opens. If a config reload
		// changed the limits, drop the open store so the next capture
		// reopens it under the new ones; stored entries are untouched.
		if w.store != nil {
			want := a.rewindRetention()
			if want.MaxEntries != w.retention.MaxEntries ||
				want.MaxBytes != w.retention.MaxBytes ||
				want.MaxAge != w.retention.MaxAge {
				w.store = nil
			}
		}
		return
	}
	w.generation++
	w.panes = make(map[*Pane]*rewindPaneState)
}

// rewindNoteError records a capture-path failure for the UI to surface
// once via rewindTakeError, instead of logging per PTY chunk.
func (a *App) rewindNoteError(err error) {
	if err == nil {
		return
	}
	w := a.rewindState()
	w.mu.Lock()
	w.lastErr = err
	w.mu.Unlock()
}

// rewindTakeError returns and clears the latest capture error, if any.
// The UI loop polls it on a ticker and shows a notice.
func (a *App) rewindTakeError() error {
	w := a.rewindState()
	w.mu.Lock()
	defer w.mu.Unlock()
	err := w.lastErr
	w.lastErr = nil
	return err
}

func (w *rewindWire) paneState(p *Pane) *rewindPaneState {
	w.mu.Lock()
	defer w.mu.Unlock()
	st, ok := w.panes[p]
	if !ok {
		st = &rewindPaneState{}
		w.panes[p] = st
	}
	return st
}

// feedRewind consumes one chunk of p's raw PTY output. It is called
// from the pane's reader goroutine, after the chunk reached the
// terminal grid. While Rewind is off it returns immediately and keeps
// no state. On OSC 133 command-done it stores one command entry.
//
// Shells without OSC 133 integration produce no command entries; their
// screens are still captured by captureRewindScreen, and the terminal's
// Enter-fallback Outputs remain available to the in-memory review.
func (a *App) feedRewind(p *Pane, data []byte) {
	if p == nil || len(data) == 0 || !a.rewindEnabled() {
		return
	}
	store, err := a.rewindStore()
	if err != nil {
		a.rewindNoteError(err)
		return
	}
	if store == nil {
		return
	}
	w := a.rewindState()
	gen := w.generationValue()
	st := w.paneState(p)

	st.mu.Lock()
	st.dirty = true
	events := st.parser.Feed(data)
	// Count completions first: the terminal's Outputs only ever holds
	// the latest command, so it is only trustworthy for a chunk with
	// exactly one. Several commands in one chunk (a pasted script)
	// fall back to each event's own captured output.
	done := 0
	for _, ev := range events {
		if ev.Kind == rewind.EventCommandDone {
			done++
		}
	}
	type pendingEntry struct {
		entry rewind.Entry
	}
	var entries []pendingEntry
	for _, ev := range events {
		switch ev.Kind {
		case rewind.EventCommandExec:
			// The cwd the command was launched from; by done-time the
			// shell may already have cd'ed elsewhere.
			st.pendingCwd = p.knownCwd()
		case rewind.EventCommandDone:
			if entry, ok := a.rewindCommandEntry(p, st, ev, done == 1); ok {
				entries = append(entries, pendingEntry{entry})
			}
			st.pendingCwd = ""
		case rewind.EventPromptStart:
			st.pendingCwd = ""
		}
	}
	st.mu.Unlock()

	for _, pe := range entries {
		if !a.rewindEnabled() || w.generationValue() != gen {
			return // disabled or cleared while this chunk was processed
		}
		if _, err := store.Add(pe.entry); err != nil {
			a.rewindNoteError(err)
		}
	}
}

// rewindCommandEntry builds the store entry for a finished command.
// Caller holds st.mu. ok is false for an empty command with no output
// (a bare Enter at the prompt), which is not worth storing.
func (a *App) rewindCommandEntry(p *Pane, st *rewindPaneState, ev rewind.Event, soleDone bool) (rewind.Entry, bool) {
	output := ""
	// A full-screen program's raw stream is cursor-addressed redraws,
	// not text; storing its stripped form would keep garbage. Such a
	// command keeps its name and exit code, and the screen snapshot
	// below carries what was visible when it ended.
	fullScreen := strings.Contains(ev.Output, "\x1b[?1049h") ||
		strings.Contains(ev.Output, "\x1b[?1047h") ||
		strings.Contains(ev.Output, "\x1b[?47h")
	if !fullScreen {
		if soleDone && p.Term != nil {
			// Grid text: wrapped lines rejoined, redraws resolved.
			if _, last := p.Term.Outputs(); last != "" {
				output = last
			}
		}
		if output == "" && ev.Output != "" {
			output = strings.TrimRight(rewind.StripANSI(ev.Output), "\n")
		}
	}
	if ev.Command == "" && output == "" {
		return rewind.Entry{}, false
	}
	cwd := st.pendingCwd
	if cwd == "" {
		cwd = p.knownCwd()
	}
	entry := rewind.Entry{
		Kind:      rewind.KindCommand,
		PaneID:    strconv.Itoa(p.ID),
		SessionID: a.rewindState().sessionIDValue(),
		CWD:       cwd,
		Command:   ev.Command,
		Output:    output,
	}
	if ev.HasExitCode {
		code := ev.ExitCode
		entry.ExitCode = &code
	}
	// The screen is context when there is no output to keep (cd, clear,
	// a full-screen program). With output present it would mostly
	// duplicate it at several KiB per command.
	if output == "" && p.Term != nil {
		entry.Screen = p.Term.ScreenText()
	}
	return entry, true
}

func (w *rewindWire) generationValue() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.generation
}

func (w *rewindWire) sessionIDValue() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sessionID
}

// captureRewindScreen stores a screen snapshot for p, throttled to
// rewindScreenInterval per pane and deduplicated against the last
// stored screen. It runs on the UI loop, beside the in-memory capture.
// force bypasses the throttle (still deduplicated), for moments like
// opening the review or quitting. A pane sitting at a password prompt
// is skipped: its screen is exactly what must not land on disk.
func (a *App) captureRewindScreen(p *Pane, now time.Time, force bool) {
	if p == nil || p.Term == nil || !a.rewindEnabled() {
		return
	}
	store, err := a.rewindStore()
	if err != nil {
		a.rewindNoteError(err)
		return
	}
	if store == nil {
		return
	}
	w := a.rewindState()
	gen := w.generationValue()
	st := w.paneState(p)
	st.mu.Lock()
	if !force && (!st.dirty || now.Before(st.lastAt.Add(rewindScreenInterval))) {
		st.mu.Unlock()
		return
	}
	if a.isPasswordPrompt(p.Term) {
		st.mu.Unlock()
		return
	}
	screen := p.Term.ScreenText()
	if screen == "" || screen == st.lastScreen {
		st.dirty = false
		st.mu.Unlock()
		return
	}
	st.lastScreen = screen
	st.lastAt = now
	st.dirty = false
	st.mu.Unlock()

	if !a.rewindEnabled() || w.generationValue() != gen {
		return
	}
	_, err = store.Add(rewind.Entry{
		Kind:      rewind.KindScreen,
		Time:      now,
		PaneID:    strconv.Itoa(p.ID),
		SessionID: a.rewindState().sessionIDValue(),
		CWD:       p.knownCwd(),
		Screen:    screen,
	})
	if err != nil {
		a.rewindNoteError(err)
	}
}

// --- UI-facing read/privacy API -------------------------------------
//
// All of these work while Rewind is off if a store already exists (see
// rewindStoreForRead); otherwise they return ErrRewindDisabled, except
// rewindClear, which is already satisfied then and returns nil.

// rewindEntries returns stored entries newest first, capped at limit
// (<= 0 means rewindSearchLimit), for the review list.
func (a *App) rewindEntries(limit int) ([]rewind.Entry, error) {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = rewindSearchLimit
	}
	all := store.List()
	out := make([]rewind.Entry, 0, min(limit, len(all)))
	for i := len(all) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, all[i])
	}
	return out, nil
}

// rewindStoredEntries is rewindEntries for callers that must not
// create the store: it only reads a store that already exists on disk
// (or is already open), even while Rewind is enabled. ok is false when
// there is no stored history to show.
func (a *App) rewindStoredEntries(limit int) (entries []rewind.Entry, ok bool) {
	w := a.rewindState()
	w.mu.Lock()
	open := w.store != nil
	dir := w.dirOverride
	w.mu.Unlock()
	if !open {
		if dir == "" {
			var err error
			dir, err = rewind.DefaultDir()
			if err != nil {
				return nil, false
			}
		}
		if _, err := os.Stat(dir); err != nil {
			return nil, false
		}
	}
	entries, err := a.rewindEntries(limit)
	if err != nil || len(entries) == 0 {
		return nil, false
	}
	return entries, true
}

// rewindSearch is the global search behind the review UI's find box:
// substring by default, RE2 when regex is set, case-insensitive unless
// asked otherwise. An invalid regex is an error the UI can show, never
// a silent empty result.
func (a *App) rewindSearch(text string, regex, caseSensitive bool) ([]rewind.Result, error) {
	return a.rewindSearchQuery(rewind.Query{
		Text:          text,
		Regex:         regex,
		CaseSensitive: caseSensitive,
		MaxResults:    rewindSearchLimit,
	})
}

// rewindSearchQuery is rewindSearch with the full query (field, pane,
// bookmark and time filters) for callers that need it.
func (a *App) rewindSearchQuery(q rewind.Query) ([]rewind.Result, error) {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return nil, err
	}
	return store.Search(q)
}

// rewindBookmarks returns bookmarked entries, oldest first.
func (a *App) rewindBookmarks() ([]rewind.Entry, error) {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return nil, err
	}
	return store.Bookmarks(), nil
}

// rewindToggleBookmark flips an entry's bookmark and returns the new
// state. Bookmarks are exempt from retention pruning.
func (a *App) rewindToggleBookmark(id string) (bool, error) {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return false, err
	}
	return store.ToggleBookmark(id)
}

// rewindDiff diffs two entries' primary text, old first.
func (a *App) rewindDiff(oldID, newID string) ([]rewind.DiffLine, error) {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return nil, err
	}
	return store.Compare(oldID, newID)
}

// rewindDiffLines is rewindDiff rendered for the existing review UI,
// whose lines carry the same "  " / "- " / "+ " prefixes. Identical
// entries render as the single "  No changes" line lineDiff produces.
func (a *App) rewindDiffLines(oldID, newID string) ([]string, error) {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return nil, err
	}
	oldEntry, ok := store.Get(oldID)
	if !ok {
		return nil, fmt.Errorf("%w: %s", rewind.ErrNotFound, oldID)
	}
	newEntry, ok := store.Get(newID)
	if !ok {
		return nil, fmt.Errorf("%w: %s", rewind.ErrNotFound, newID)
	}
	if oldEntry.Text() == newEntry.Text() {
		return []string{"  No changes"}, nil
	}
	return strings.Split(rewind.FormatDiff(rewind.Diff(oldEntry.Text(), newEntry.Text())), "\n"), nil
}

// rewindStats summarises the store for a preferences/status line.
func (a *App) rewindStats() (entries int, bytes int64, dir string, err error) {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return 0, 0, "", err
	}
	return store.Len(), store.Bytes(), store.Dir(), nil
}

// rewindDelete removes one entry permanently.
func (a *App) rewindDelete(id string) error {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return err
	}
	return store.Delete(id)
}

// rewindClear is the privacy erase (UI loop only, like the rest of
// the review state it touches): every stored entry, bookmarks
// included, plus this window's in-memory timelines and outputs, so no
// copy of captured text survives in either place. With nothing stored
// it is a no-op success. It does not turn Rewind off; capture resumes
// with the next command while the feature stays enabled.
func (a *App) rewindClear() error {
	for _, p := range a.paneByID {
		p.history = timeline{}
		if p.Term != nil {
			p.Term.ForgetOutputs()
		}
	}
	a.review = nil
	w := a.rewindState()
	w.mu.Lock()
	w.generation++
	w.panes = make(map[*Pane]*rewindPaneState)
	w.mu.Unlock()

	store, err := a.rewindStoreForRead()
	if errors.Is(err, ErrRewindDisabled) {
		return nil
	}
	if err != nil {
		return err
	}
	return store.Clear()
}

// rewindPrune applies retention now (age limits bite as time passes
// even without new captures) and reports how many entries went.
func (a *App) rewindPrune() (int, error) {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return 0, err
	}
	return store.Prune()
}

// --- Export ----------------------------------------------------------
//
// Exports land in the user's Downloads directory (XDG_DOWNLOAD_DIR from
// user-dirs.dirs when set, else ~/Downloads), because an export is a
// file the user asked to take away and will look for there; Documents
// would bury it among their own files. The directory is created if
// missing. Files are 0600 and never overwrite an existing export: a
// numeric suffix is added instead. The returned path is for the UI
// notice ("Exported to ~/Downloads/...").

// rewindExport writes the given entries (empty ids: the whole store,
// oldest first) to a new file in Downloads and returns its path.
func (a *App) rewindExport(ids []string, format rewind.Format) (string, error) {
	dir, err := rewindExportDir()
	if err != nil {
		return "", err
	}
	return a.rewindExportTo(ids, format, dir)
}

// rewindExportTo is rewindExport with an explicit directory, for tests
// and a future save-as dialog.
func (a *App) rewindExportTo(ids []string, format rewind.Format, dir string) (string, error) {
	store, err := a.rewindStoreForRead()
	if err != nil {
		return "", err
	}
	text, err := store.ExportIDs(ids, format)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("rewind export: create directory: %w", err)
	}
	ext := ".txt"
	if format == rewind.FormatMarkdown {
		ext = ".md"
	}
	base := "terrat-rewind-" + time.Now().Format("20060102-150405")
	for n := 0; ; n++ {
		name := base + ext
		if n > 0 {
			name = fmt.Sprintf("%s-%d%s", base, n, ext)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("rewind export: create file: %w", err)
		}
		if _, err := f.WriteString(text); err != nil {
			f.Close()
			os.Remove(path)
			return "", fmt.Errorf("rewind export: write file: %w", err)
		}
		if err := f.Close(); err != nil {
			os.Remove(path)
			return "", fmt.Errorf("rewind export: close file: %w", err)
		}
		return path, nil
	}
}

// rewindExportDir resolves Downloads: XDG_DOWNLOAD_DIR from
// user-dirs.dirs (the xdg-user-dirs convention; the environment
// variable of the same name is not standard and is ignored), else
// ~/Downloads.
func rewindExportDir() (string, error) {
	if dir := xdgUserDir("XDG_DOWNLOAD_DIR"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("rewind export: locate home directory: %w", err)
	}
	return filepath.Join(home, "Downloads"), nil
}

// xdgUserDir reads one entry from user-dirs.dirs, expanding a leading
// $HOME. It returns "" when the file or entry is absent or unusable;
// a relative result is rejected rather than guessed at.
func xdgUserDir(key string) string {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(configHome) {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		configHome = filepath.Join(home, ".config")
	}
	data, err := os.ReadFile(filepath.Join(configHome, "user-dirs.dirs"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"`)
		if v == "$HOME" || strings.HasPrefix(v, "$HOME/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			v = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(v, "$HOME"), "/"))
		}
		if filepath.IsAbs(v) {
			return v
		}
		return ""
	}
	return ""
}
