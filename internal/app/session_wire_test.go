package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/render"
	"github.com/Kouroxsh/Terrat/internal/session"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

// fakeSessionPane is a pane with a terminal but no PTY, for snapshot
// tests that must not spawn shells.
func fakeSessionPane(id int, cwd, text string) *Pane {
	term := terminal.New(80, 24)
	if text != "" {
		_, _ = term.Write([]byte(text))
	}
	return &Pane{ID: id, Title: "bash", Term: term, cols: 80, rows: 24, lastCwd: cwd}
}

func TestSnapshotSessionTree(t *testing.T) {
	left := fakeSessionPane(1, "/tmp/left", "left history")
	right := fakeSessionPane(2, "/tmp/right", "right history")
	other := fakeSessionPane(3, "/tmp/other", "")
	tab1 := &Tab{ID: 10, focused: right, root: &node{
		dir: SplitVertical, ratio: 0.3,
		first: &node{pane: left}, second: &node{pane: right},
	}}
	tab2 := &Tab{ID: 11, focused: other, root: &node{pane: other}}
	a := &App{
		config: &config.Config{RestoreLayout: true, RestoreScrollback: true},
		tabs:   []*Tab{tab1, tab2}, activeTabIdx: 1,
		currentWidth: 1200, currentHeight: 700, paneCols: 80, paneRows: 24,
	}

	state := a.snapshotSession()
	if state == nil || len(state.Workspaces) != 1 {
		t.Fatalf("state = %+v", state)
	}
	ws := state.Workspaces[0]
	if ws.ActiveTab != 1 || len(ws.Tabs) != 2 {
		t.Fatalf("workspace = %+v", ws)
	}
	root := ws.Tabs[0].Root
	if root.Dir != session.SplitVertical || root.Ratio != 0.3 {
		t.Fatalf("split = %+v", root)
	}
	if ws.Tabs[0].FocusedPaneID != 2 {
		t.Fatalf("focus = %d, want 2", ws.Tabs[0].FocusedPaneID)
	}
	panes := root.Panes()
	if len(panes) != 2 || panes[0].Cwd != "/tmp/left" || panes[1].Cwd != "/tmp/right" {
		t.Fatalf("panes = %+v", panes)
	}
	if !strings.Contains(panes[0].Scrollback, "left history") {
		t.Fatalf("scrollback = %q", panes[0].Scrollback)
	}
	if state.Window.WidthPx != 1200 || state.Window.Cols != 80 {
		t.Fatalf("window = %+v", state.Window)
	}
	if err := state.Validate(); err != nil {
		t.Fatal(err)
	}

	// Without scrollback, layout and cwd still snapshot.
	bare := a.snapshotSessionWith(false)
	if got := bare.Workspaces[0].Tabs[0].Root.Panes()[0].Scrollback; got != "" {
		t.Fatalf("scrollback without opt-in = %q", got)
	}
}

func TestSnapshotSessionAltScreenAndBounds(t *testing.T) {
	p := fakeSessionPane(1, "/tmp", "shell history\r\n")
	_, _ = p.Term.Write([]byte("\x1b[?1049heditor screen"))
	tab := &Tab{ID: 1, focused: p, root: &node{pane: p}}
	a := &App{config: &config.Config{RestoreLayout: true}, tabs: []*Tab{tab}}

	state := a.snapshotSession()
	if got := state.Workspaces[0].Tabs[0].Root.Pane.Scrollback; got != "" {
		t.Fatalf("alt-screen scrollback = %q, want empty", got)
	}

	long := strings.Repeat("x", 200) + "\n"
	bounded := boundScrollbackText(strings.Repeat(long, 10000))
	if len(bounded) > session.MaxScrollbackBytes {
		t.Fatalf("bounded scrollback = %d bytes", len(bounded))
	}
	if lines := strings.Count(bounded, "\n") + 1; lines > session.MaxScrollbackLines {
		t.Fatalf("bounded lines = %d", lines)
	}
}

// newRestoreApp is a tab-less headless App that restoreSession can
// build real panes in.
func newRestoreApp(t *testing.T) *App {
	t.Helper()
	fe, err := render.NewFontEngine(13)
	if err != nil {
		t.Fatal(err)
	}
	canvas := render.NewCanvas(fe)
	canvas.Resize(1200, 700)
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{
		config:           &config.Config{RestoreLayout: true, RestoreScrollback: true},
		canvas:           canvas,
		fontEngine:       fe,
		activeTheme:      terminal.ThemeTokyoNight,
		paneByID:         make(map[int]*Pane),
		paneTab:          make(map[*Pane]*Tab),
		nextPaneID:       1,
		nextTabID:        1,
		currentWidth:     1200,
		currentHeight:    700,
		charW:            fe.CharWidth(),
		charH:            fe.CharHeight(),
		redrawCh:         make(chan struct{}, 1),
		tabExitNotifyCh:  make(chan int, 16),
		ptyDataNotifyCh:  make(chan int, 128),
		tabTitleNotifyCh: make(chan tabTitleMsg, 32),
		ctx:              ctx,
		cancel:           cancel,
	}
	t.Cleanup(func() {
		for _, tab := range a.tabs {
			for _, p := range tab.panes() {
				p.Close()
			}
		}
		cancel()
	})
	return a
}

func TestRestoreSessionRoundTrip(t *testing.T) {
	dir := t.TempDir()
	state := &session.State{
		Version: session.CurrentVersion,
		Workspaces: []*session.Workspace{{
			ID: 1, ActiveTab: 0,
			Tabs: []*session.Tab{{
				ID: 10, FocusedPaneID: 7,
				Root: &session.Node{
					Dir: session.SplitHorizontal, Ratio: 0.4,
					First: &session.Node{Pane: &session.Pane{
						ID: 5, Cwd: dir, Title: "work",
						Scrollback: "old output line\nsecond line",
						// Never re-run: must come back as a plain shell.
						Command: []string{"ssh", "prod"},
					}},
					Second: &session.Node{Pane: &session.Pane{ID: 7, Cwd: dir}},
				},
			}},
		}},
	}

	a := newRestoreApp(t)
	if err := a.restoreSession(state); err != nil {
		t.Skipf("PTY start not supported here: %v", err)
	}
	if len(a.tabs) != 1 || len(a.paneByID) != 2 {
		t.Fatalf("tabs/panes = %d/%d", len(a.tabs), len(a.paneByID))
	}
	if a.tabs[0].ID != 10 || a.activePane() == nil || a.activePane().ID != 7 {
		t.Fatalf("tab/focus = %d/%v", a.tabs[0].ID, a.activePane())
	}
	if a.tabs[0].root.dir != SplitHorizontal || a.tabs[0].root.ratio != 0.4 {
		t.Fatalf("split = %+v", a.tabs[0].root)
	}
	restored := a.paneByID[5]
	if restored == nil {
		t.Fatal("pane 5 not restored with its ID")
	}
	if got := restored.Term.GetAllText(); !strings.Contains(got, "old output line") {
		t.Fatalf("replayed scrollback missing: %q", got)
	}
	if name := restored.PTY.ShellName(); name == "ssh" || name == "" {
		t.Fatalf("restored pane runs %q, want a shell", name)
	}
	if cwd := restored.knownCwd(); cwd != dir {
		t.Fatalf("cwd = %q, want %q", cwd, dir)
	}
	if a.nextPaneID <= 7 || a.nextTabID <= 10 {
		t.Fatalf("next IDs = %d/%d", a.nextPaneID, a.nextTabID)
	}
	// Restoring over live tabs is refused.
	if err := a.restoreSession(state); err == nil {
		t.Fatal("second restore must fail")
	}

	// And the restored app snapshots back to the same shape.
	snap := a.snapshotSession()
	panes := snap.Workspaces[0].Tabs[0].Root.Panes()
	if len(panes) != 2 || panes[0].ID != 5 || panes[1].ID != 7 {
		t.Fatalf("round-trip panes = %+v", panes)
	}
	if !strings.Contains(panes[0].Scrollback, "old output line") {
		t.Fatalf("round-trip scrollback = %q", panes[0].Scrollback)
	}
}

func TestRestoreCmdPolicy(t *testing.T) {
	if got := restoreCmd([]string{"ssh", "host"}); got != nil {
		t.Fatalf("ssh = %v, want nil", got)
	}
	if got := restoreCmd([]string{"vim"}); got != nil {
		t.Fatalf("vim = %v, want nil", got)
	}
	if got := restoreCmd([]string{"bash", "-l"}); got != nil {
		t.Fatalf("bash with args = %v, want nil", got)
	}
	if got := restoreCmd([]string{"/bin/sh"}); len(got) != 1 || got[0] != "sh" {
		t.Fatalf("sh = %v", got)
	}
	if got := restoreCmd(nil); got != nil {
		t.Fatalf("nil = %v", got)
	}
}

func TestSanitizeReplayText(t *testing.T) {
	in := "ok\x1b[31mred\x1b]52;c;evil\x07\nnext\tline\x00\x9b"
	got := sanitizeReplayText(in)
	if strings.ContainsAny(got, "\x1b\x07\x00") || !strings.Contains(got, "ok[31mred") {
		t.Fatalf("sanitized = %q", got)
	}
	if !strings.Contains(got, "next\tline") {
		t.Fatalf("sanitized lost text: %q", got)
	}
}

// newSessionTestApp is a gated-on App with one fake tab and the store
// pointed at temp paths.
func newSessionTestApp(t *testing.T, dir string) *App {
	t.Helper()
	p := fakeSessionPane(1, "/tmp", "history")
	a := &App{
		config: &config.Config{RestoreLayout: true, RestoreScrollback: true},
		tabs:   []*Tab{{ID: 1, focused: p, root: &node{pane: p}}},
	}
	w := a.sessionState()
	w.pathOverride = filepath.Join(dir, "session.json")
	w.legacyOverride = filepath.Join(dir, "layout.json")
	return a
}

func TestSessionLifecycleCleanAndCrash(t *testing.T) {
	dir := t.TempDir()
	a := newSessionTestApp(t, dir)
	info, err := a.sessionBegin()
	if err != nil || info.Crashed {
		t.Fatalf("begin = %+v, %v", info, err)
	}
	if _, err := a.sessionSaveNow(); err != nil {
		t.Fatal(err)
	}
	if err := a.sessionShutdown(); err != nil {
		t.Fatal(err)
	}

	// Clean exit: next run sees no crash and loads the state.
	b := newSessionTestApp(t, dir)
	info, err = b.sessionBegin()
	if err != nil || info.Crashed {
		t.Fatalf("begin after clean exit = %+v, %v", info, err)
	}
	state, load, err := b.sessionLoad()
	if err != nil || state == nil || load.Source != session.SourceMain {
		t.Fatalf("load = %v, %+v, %v", state, load, err)
	}
	// Simulate a crash: drop the lock, keep the marker.
	store, _ := b.sessionStore()
	store.AbandonRun()

	c := newSessionTestApp(t, dir)
	info, err = c.sessionBegin()
	if err != nil || !info.Crashed || !c.sessionCrashed() {
		t.Fatalf("begin after crash = %+v, %v", info, err)
	}
	if err := c.sessionShutdown(); err != nil {
		t.Fatal(err)
	}
}

func TestSessionSecondInstanceDegrades(t *testing.T) {
	dir := t.TempDir()
	a := newSessionTestApp(t, dir)
	if _, err := a.sessionBegin(); err != nil {
		t.Fatal(err)
	}
	defer a.sessionShutdown()
	if _, err := a.sessionSaveNow(); err != nil {
		t.Fatal(err)
	}

	b := newSessionTestApp(t, dir)
	if _, err := b.sessionBegin(); err != nil {
		t.Fatalf("second begin must degrade, not error: %v", err)
	}
	if !b.sessionSecondInstance() {
		t.Fatal("second instance not flagged")
	}
	if state, _, err := b.sessionLoad(); state != nil || err != nil {
		t.Fatalf("second instance load = %v, %v", state, err)
	}
	// It must not save over the owner's state, nor mark clean exit.
	b.tabs[0].focused.Title = "intruder"
	if changed, err := b.sessionSaveNow(); changed || err != nil {
		t.Fatalf("second instance save = %v, %v", changed, err)
	}
	if err := b.sessionShutdown(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil || strings.Contains(string(data), "intruder") {
		t.Fatalf("state overwritten by second instance: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "session.json.running")); err != nil {
		t.Fatalf("running marker removed by second instance: %v", err)
	}
}

func TestSessionLegacyMigrationAndClear(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"Version":1,"Active":0,"Tabs":[{"dir":"/tmp","focus":true}]}`
	if err := os.WriteFile(filepath.Join(dir, "layout.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newSessionTestApp(t, dir)
	if _, err := a.sessionBegin(); err != nil {
		t.Fatal(err)
	}
	defer a.sessionShutdown()

	state, load, err := a.sessionLoad()
	if err != nil || state == nil {
		t.Fatalf("legacy load = %v, %v", state, err)
	}
	if load.Source != session.SourceLegacy || load.MigratedFrom != 1 {
		t.Fatalf("load info = %+v", load)
	}
	if cwd := state.Workspaces[0].Tabs[0].Root.Pane.Cwd; cwd != "/tmp" {
		t.Fatalf("migrated cwd = %q", cwd)
	}
	// First save writes the new format; layout.json is left in place.
	if _, err := a.sessionSaveNow(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "session.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "layout.json")); err != nil {
		t.Fatalf("legacy file removed: %v", err)
	}
	if err := a.clearSessionData(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "session.json")); !os.IsNotExist(err) {
		t.Fatalf("state not cleared: %v", err)
	}
}

func TestSessionGatedOffAndTick(t *testing.T) {
	dir := t.TempDir()
	a := newSessionTestApp(t, dir)
	a.config.RestoreLayout = false
	if _, err := a.sessionBegin(); err != nil {
		t.Fatal(err)
	}
	a.sessionTick(time.Now())
	if _, err := os.Stat(filepath.Join(dir, "session.json")); !os.IsNotExist(err) {
		t.Fatalf("saved while gated off: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "session.json.lock")); !os.IsNotExist(err) {
		t.Fatalf("locked while gated off: %v", err)
	}
	// A custom command bypasses persistence too.
	a.config.RestoreLayout = true
	a.customCmd = []string{"sleep", "60"}
	if a.sessionEnabled() {
		t.Fatal("custom command must bypass session persistence")
	}
	a.customCmd = nil

	if _, err := a.sessionBegin(); err != nil {
		t.Fatal(err)
	}
	defer a.sessionShutdown()
	now := time.Now()
	a.sessionTick(now)
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Inside the interval the tick does not re-save.
	a.tabs[0].focused.Title = "changed"
	a.sessionTick(now.Add(time.Second))
	again, _ := os.ReadFile(filepath.Join(dir, "session.json"))
	if string(again) != string(data) {
		t.Fatal("tick saved inside the interval")
	}
	a.sessionTick(now.Add(sessionAutosaveInterval + time.Second))
	again, _ = os.ReadFile(filepath.Join(dir, "session.json"))
	if !strings.Contains(string(again), "changed") {
		t.Fatal("tick did not save after the interval")
	}
}
