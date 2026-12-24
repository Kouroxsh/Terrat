package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/rewind"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

// newRewindTestApp is a headless App with one fake pane (no PTY) and
// the Rewind store pointed at a temp directory.
func newRewindTestApp(t *testing.T, enabled bool) (*App, *Pane, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "rewind")
	term := terminal.New(80, 24)
	term.SetOutputTracking(enabled)
	p := &Pane{ID: 3, Title: "bash", Term: term, lastCwd: "/tmp/work"}
	a := &App{
		config:   &config.Config{Rewind: enabled},
		paneByID: map[int]*Pane{p.ID: p},
		paneTab:  make(map[*Pane]*Tab),
		redrawCh: make(chan struct{}, 1),
	}
	a.rewindState().dirOverride = dir
	a.registerRewindPane(p)
	t.Cleanup(func() { a.releaseRewindWire() })
	return a, p, dir
}

// feedPTY mimics the reader goroutine: grid first, then the parser.
func feedPTY(a *App, p *Pane, data string) {
	_, _ = p.Term.Write([]byte(data))
	a.feedRewind(p, []byte(data))
}

const osc = "\x1b]133;"

func TestFeedRewindStoresCommand(t *testing.T) {
	a, p, _ := newRewindTestApp(t, true)
	feedPTY(a, p, osc+"A\x07$ "+osc+"B\x07echo hi\r\n"+osc+"C\x07hi\r\n"+osc+"D;0\x07"+osc+"A\x07$ ")

	entries, err := a.rewindEntries(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1: %+v", len(entries), entries)
	}
	e := entries[0]
	if e.Kind != rewind.KindCommand || e.Command != "echo hi" || e.Output != "hi" {
		t.Fatalf("entry = %+v", e)
	}
	if code, ok := e.Exit(); !ok || code != 0 {
		t.Fatalf("exit = %d, %v", code, ok)
	}
	if e.CWD != "/tmp/work" || e.PaneID != "3" || e.SessionID == "" {
		t.Fatalf("entry metadata = %+v", e)
	}
}

func TestFeedRewindOffStoresNothing(t *testing.T) {
	a, p, dir := newRewindTestApp(t, false)
	feedPTY(a, p, osc+"B\x07echo hi\r\n"+osc+"C\x07hi\r\n"+osc+"D;0\x07")
	a.captureRewindScreen(p, time.Now(), true)

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("store dir created while off: %v", err)
	}
	if _, err := a.rewindSearch("hi", false, false); !errors.Is(err, ErrRewindDisabled) {
		t.Fatalf("search while off = %v, want ErrRewindDisabled", err)
	}
	if err := a.rewindClear(); err != nil {
		t.Fatalf("clear with nothing stored = %v, want nil", err)
	}
}

func TestRewindDisableKeepsStoredEntries(t *testing.T) {
	a, p, _ := newRewindTestApp(t, true)
	feedPTY(a, p, osc+"B\x07make\r\n"+osc+"C\x07built\r\n"+osc+"D;0\x07")

	// Disabling pauses capture; it must not delete.
	a.config.Rewind = false
	a.rewindEnabledChanged(false)
	feedPTY(a, p, osc+"B\x07make again\r\n"+osc+"C\x07built\r\n"+osc+"D;0\x07")

	entries, err := a.rewindEntries(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Command != "make" {
		t.Fatalf("entries after disable = %+v", entries)
	}
	// Explicit clear is the erase, and works while off.
	if err := a.rewindClear(); err != nil {
		t.Fatal(err)
	}
	entries, err = a.rewindEntries(0)
	if err != nil || len(entries) != 0 {
		t.Fatalf("entries after clear = %+v, %v", entries, err)
	}
}

func TestFeedRewindMultipleCommandsOneChunk(t *testing.T) {
	a, p, _ := newRewindTestApp(t, true)
	chunk := osc + "B\x07one\r\n" + osc + "C\x07first\r\n" + osc + "D;0\x07" +
		osc + "B\x07two\r\n" + osc + "C\x07second\r\n" + osc + "D;1\x07"
	feedPTY(a, p, chunk)

	entries, err := a.rewindEntries(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v", entries)
	}
	// Newest first; each keeps its own output, not the terminal's last.
	if entries[0].Command != "two" || !strings.Contains(entries[0].Output, "second") {
		t.Fatalf("newest = %+v", entries[0])
	}
	if entries[1].Command != "one" || !strings.Contains(entries[1].Output, "first") {
		t.Fatalf("oldest = %+v", entries[1])
	}
	if code, _ := entries[0].Exit(); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
}

func TestFeedRewindSkipsEmptyAndFullScreenOutput(t *testing.T) {
	a, p, _ := newRewindTestApp(t, true)
	// Bare Enter: no command, no output, nothing stored.
	feedPTY(a, p, osc+"B\x07\r\n"+osc+"C\x07"+osc+"D;0\x07")
	// Full-screen program: name and exit kept, redraw stream dropped.
	feedPTY(a, p, osc+"B\x07vim file\r\n"+osc+"C\x07\x1b[?1049h\x1b[Hgarbage\x1b[?1049l"+osc+"D;0\x07")

	entries, err := a.rewindEntries(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Command != "vim file" || entries[0].Output != "" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestCaptureRewindScreenThrottlesAndDedupes(t *testing.T) {
	a, p, _ := newRewindTestApp(t, true)
	now := time.Now()
	_, _ = p.Term.Write([]byte("screen one"))
	a.feedRewind(p, []byte("screen one")) // marks dirty, no markers
	a.captureRewindScreen(p, now, false)
	a.captureRewindScreen(p, now.Add(time.Second), false) // throttled
	a.captureRewindScreen(p, now.Add(10*time.Second), true)
	// ^ forced but identical screen: deduplicated.

	_, _ = p.Term.Write([]byte("\r\nscreen two"))
	a.feedRewind(p, []byte("\r\nscreen two"))
	a.captureRewindScreen(p, now.Add(11*time.Second), false)

	entries, err := a.rewindEntries(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v", entries)
	}
	for _, e := range entries {
		if e.Kind != rewind.KindScreen {
			t.Fatalf("kind = %q", e.Kind)
		}
	}
	if !strings.Contains(entries[0].Screen, "screen two") {
		t.Fatalf("newest screen = %q", entries[0].Screen)
	}
}

func TestRewindSearchBookmarksDiffExportDelete(t *testing.T) {
	a, p, _ := newRewindTestApp(t, true)
	feedPTY(a, p, osc+"B\x07grep Error log\r\n"+osc+"C\x07Error E42\r\n"+osc+"D;0\x07")
	feedPTY(a, p, osc+"B\x07grep Error log\r\n"+osc+"C\x07Error E99\r\n"+osc+"D;0\x07")

	// Substring, case-insensitive by default.
	results, err := a.rewindSearch("error e", false, false)
	if err != nil || len(results) != 2 {
		t.Fatalf("search = %d, %v", len(results), err)
	}
	// Regex toggle.
	results, err = a.rewindSearch(`E\d\d`, true, false)
	if err != nil || len(results) != 2 {
		t.Fatalf("regex search = %d, %v", len(results), err)
	}
	if _, err := a.rewindSearch("[", true, false); err == nil {
		t.Fatal("invalid regex must error")
	}

	entries, _ := a.rewindEntries(0)
	newest, oldest := entries[0], entries[1]

	on, err := a.rewindToggleBookmark(newest.ID)
	if err != nil || !on {
		t.Fatalf("toggle bookmark = %v, %v", on, err)
	}
	bookmarks, err := a.rewindBookmarks()
	if err != nil || len(bookmarks) != 1 || bookmarks[0].ID != newest.ID {
		t.Fatalf("bookmarks = %+v, %v", bookmarks, err)
	}

	lines, err := a.rewindDiffLines(oldest.ID, newest.ID)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "- Error E42") || !strings.Contains(joined, "+ Error E99") {
		t.Fatalf("diff lines = %q", joined)
	}
	same, err := a.rewindDiffLines(newest.ID, newest.ID)
	if err != nil || len(same) != 1 || same[0] != "  No changes" {
		t.Fatalf("same diff = %v, %v", same, err)
	}

	exportDir := t.TempDir()
	path, err := a.rewindExportTo([]string{newest.ID}, rewind.FormatMarkdown, exportDir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "Error E99") {
		t.Fatalf("export = %q, %v", data, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("export mode = %v, want 0600", info.Mode().Perm())
	}
	// A second export in the same second must not overwrite the first.
	path2, err := a.rewindExportTo(nil, rewind.FormatText, exportDir)
	if err != nil || path2 == path {
		t.Fatalf("second export = %q, %v", path2, err)
	}

	if err := a.rewindDelete(oldest.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.rewindDelete(oldest.ID); !errors.Is(err, rewind.ErrNotFound) {
		t.Fatalf("re-delete = %v, want ErrNotFound", err)
	}
	n, _, _, err := a.rewindStats()
	if err != nil || n != 1 {
		t.Fatalf("stats = %d, %v", n, err)
	}
}

func TestRewindExportDirFromUserDirs(t *testing.T) {
	home := t.TempDir()
	configHome := filepath.Join(home, ".config")
	if err := os.MkdirAll(configHome, 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := "# comment\nXDG_DOCUMENTS_DIR=\"$HOME/Documents\"\nXDG_DOWNLOAD_DIR=\"$HOME/My Downloads\"\n"
	if err := os.WriteFile(filepath.Join(configHome, "user-dirs.dirs"), []byte(dirs), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", configHome)

	dir, err := rewindExportDir()
	if err != nil || dir != filepath.Join(home, "My Downloads") {
		t.Fatalf("export dir = %q, %v", dir, err)
	}

	// Without user-dirs.dirs it falls back to ~/Downloads.
	if err := os.Remove(filepath.Join(configHome, "user-dirs.dirs")); err != nil {
		t.Fatal(err)
	}
	dir, err = rewindExportDir()
	if err != nil || dir != filepath.Join(home, "Downloads") {
		t.Fatalf("fallback export dir = %q, %v", dir, err)
	}
}
