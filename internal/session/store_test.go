package session

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	return NewStore(filepath.Join(t.TempDir(), "state", "session.json"))
}

func TestSaveLoadRoundTrip(t *testing.T) {
	store := testStore(t)
	want := sampleState()

	changed, err := store.Save(want)
	if err != nil || !changed {
		t.Fatalf("Save = %v, %v", changed, err)
	}
	// Saving the same content again is a deduped no-op.
	changed, err = store.Save(want)
	if err != nil || changed {
		t.Fatalf("second Save = %v, %v; want unchanged", changed, err)
	}
	// The caller's state is not mutated by Save.
	if want.Version != 0 || !want.SavedAt.IsZero() {
		t.Errorf("Save mutated caller state: version %d savedAt %v", want.Version, want.SavedAt)
	}

	fi, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Errorf("state file perms = %o, want 600", fi.Mode().Perm())
	}

	got, info, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if info.Source != SourceMain || info.MigratedFrom != 0 {
		t.Errorf("info = %+v", info)
	}
	if got.Version != CurrentVersion || got.SavedAt.IsZero() {
		t.Errorf("version/savedAt = %d/%v", got.Version, got.SavedAt)
	}
	// Compare structure ignoring version/timestamp.
	got.Version, got.SavedAt = 0, want.SavedAt
	wantNorm := sampleState()
	wantNorm.Normalize()
	if !reflect.DeepEqual(got, wantNorm) {
		t.Errorf("round trip mismatch:\ngot  %+v\nwant %+v", got.Workspaces[0].Tabs[0].Root.First.Pane,
			wantNorm.Workspaces[0].Tabs[0].Root.First.Pane)
	}
}

func TestLoadFirstRun(t *testing.T) {
	store := testStore(t)
	st, info, err := store.Load()
	if st != nil || err != nil || info.Source != SourceNone {
		t.Errorf("Load = %v, %+v, %v; want nil/SourceNone/nil", st, info, err)
	}
}

func TestCorruptMainFallsBackToBackup(t *testing.T) {
	store := testStore(t)
	first := sampleState()
	if _, err := store.Save(first); err != nil {
		t.Fatal(err)
	}
	second := sampleState()
	second.Workspaces[0].Tabs[1].Root.Pane.Cwd = "/var"
	if _, err := store.Save(second); err != nil {
		t.Fatal(err)
	}
	// .bak now holds the first state; destroy the main file.
	if err := os.WriteFile(store.Path(), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	got, info, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if info.Source != SourceBackup || info.MainErr == nil {
		t.Errorf("info = %+v, want backup with MainErr surfaced", info)
	}
	if cwd := got.Workspaces[0].Tabs[1].Root.Pane.Cwd; cwd != "/tmp" {
		t.Errorf("recovered cwd = %q, want first state's /tmp", cwd)
	}

	// Corrupt the backup too: error surfaces, no state.
	if err := os.WriteFile(store.Path()+".bak", []byte("garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	got, _, err = store.Load()
	if got != nil || !errors.Is(err, ErrCorrupt) {
		t.Errorf("Load = %v, %v; want nil, ErrCorrupt", got, err)
	}
}

func TestCorruptMainDoesNotOverwriteGoodBackupOnSave(t *testing.T) {
	store := testStore(t)
	if _, err := store.Save(sampleState()); err != nil {
		t.Fatal(err)
	}
	second := sampleState()
	second.Workspaces[0].Name = "second"
	if _, err := store.Save(second); err != nil {
		t.Fatal(err)
	}
	// Main is destroyed externally, then a fresh save happens. The good
	// backup (first state) must survive rotation.
	if err := os.WriteFile(store.Path(), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	third := sampleState()
	third.Workspaces[0].Name = "third"
	// A new Store, as after a restart, so no cached validation helps.
	if _, err := NewStore(store.Path()).Save(third); err != nil {
		t.Fatal(err)
	}
	bak, _, err := readStateFile(store.Path() + ".bak")
	if err != nil {
		t.Fatal(err)
	}
	if bak.Workspaces[0].Name != "main" {
		t.Errorf("backup name = %q, want untouched first state %q", bak.Workspaces[0].Name, "main")
	}
}

func TestUnsupportedVersion(t *testing.T) {
	store := testStore(t)
	if err := os.MkdirAll(filepath.Dir(store.Path()), 0700); err != nil {
		t.Fatal(err)
	}
	future := []byte(`{"version":99,"workspaces":[]}`)
	if err := os.WriteFile(store.Path(), future, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Load(); !errors.Is(err, ErrUnsupportedVersion) {
		t.Errorf("Load err = %v, want ErrUnsupportedVersion", err)
	}
	// And Save must refuse to clobber the newer file.
	if _, err := store.Save(sampleState()); !errors.Is(err, ErrUnsupportedVersion) {
		t.Errorf("Save err = %v, want ErrUnsupportedVersion", err)
	}
	data, _ := os.ReadFile(store.Path())
	if string(data) != string(future) {
		t.Error("future-version file was overwritten")
	}
}

// The exact shape internal/app/workspace.go writes for v1.
const legacyLayoutJSON = `{"Version":1,"Active":1,"Tabs":[` +
	`{"split":1,"ratio":0.7,"A":{"dir":"/home/user","focus":true},"B":{"dir":"/home/user/project"}},` +
	`{"dir":"/tmp"}]}`

func TestMigrateV1Layout(t *testing.T) {
	st, migrated, err := decodeState([]byte(legacyLayoutJSON))
	if err != nil {
		t.Fatal(err)
	}
	if migrated != 1 || st.Version != CurrentVersion {
		t.Errorf("migrated = %d, version = %d", migrated, st.Version)
	}
	ws := st.Workspaces[0]
	if ws.ActiveTab != 1 || len(ws.Tabs) != 2 {
		t.Fatalf("workspace = %+v", ws)
	}
	root := ws.Tabs[0].Root
	if root.Dir != SplitHorizontal || root.Ratio != 0.7 {
		t.Errorf("split = %q ratio %v, want horizontal/0.7", root.Dir, root.Ratio)
	}
	if root.First.Pane.Cwd != "/home/user" || root.Second.Pane.Cwd != "/home/user/project" {
		t.Errorf("cwds = %q %q", root.First.Pane.Cwd, root.Second.Pane.Cwd)
	}
	if ws.Tabs[0].FocusedPaneID != root.First.Pane.ID {
		t.Errorf("focus = %d, want %d", ws.Tabs[0].FocusedPaneID, root.First.Pane.ID)
	}
	if ws.Tabs[1].Root.Pane.Cwd != "/tmp" {
		t.Errorf("tab2 cwd = %q", ws.Tabs[1].Root.Pane.Cwd)
	}
	if st.PaneCount() != 3 {
		t.Errorf("panes = %d, want 3", st.PaneCount())
	}
	// Pane IDs are unique and assigned in layout order.
	ids := []int{root.First.Pane.ID, root.Second.Pane.ID, ws.Tabs[1].Root.Pane.ID}
	if !reflect.DeepEqual(ids, []int{1, 2, 3}) {
		t.Errorf("pane ids = %v", ids)
	}
}

func TestLegacyPathMigration(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "layout.json")
	if err := os.WriteFile(legacy, []byte(legacyLayoutJSON), 0600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(filepath.Join(dir, "session.json"))
	store.LegacyPath = legacy
	st, info, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if info.Source != SourceLegacy || info.MigratedFrom != 1 || st.PaneCount() != 3 {
		t.Errorf("info = %+v panes = %d", info, st.PaneCount())
	}
	// Once saved in the new format, the legacy file is ignored.
	if _, err := store.Save(st); err != nil {
		t.Fatal(err)
	}
	_, info, err = store.Load()
	if err != nil || info.Source != SourceMain {
		t.Errorf("after save: info = %+v err = %v", info, err)
	}
}

func TestCrashMarkerLogic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")

	// First run: no crash. Clean exit.
	s1 := NewStore(path)
	info, err := s1.BeginRun()
	if err != nil || info.Crashed {
		t.Fatalf("first BeginRun = %+v, %v", info, err)
	}
	// A second instance while the first holds the lock is refused.
	if _, err := NewStore(path).BeginRun(); !errors.Is(err, ErrAlreadyRunning) {
		t.Errorf("concurrent BeginRun err = %v, want ErrAlreadyRunning", err)
	}
	if err := s1.MarkCleanExit(); err != nil {
		t.Fatal(err)
	}
	if err := s1.MarkCleanExit(); err != nil { // idempotent
		t.Fatal(err)
	}

	// Second run: previous exit was clean.
	s2 := NewStore(path)
	info, err = s2.BeginRun()
	if err != nil || info.Crashed {
		t.Fatalf("after clean exit BeginRun = %+v, %v", info, err)
	}
	// Simulate a crash: lock released by "death", marker left behind.
	s2.AbandonRun()

	s3 := NewStore(path)
	info, err = s3.BeginRun()
	if err != nil {
		t.Fatal(err)
	}
	if !info.Crashed {
		t.Error("crash not detected after abandoned run")
	}
	if info.PreviousPID != os.Getpid() || info.PreviousStart.IsZero() {
		t.Errorf("previous run info = %+v", info)
	}
	if err := s3.MarkCleanExit(); err != nil {
		t.Fatal(err)
	}
}

func TestStaleLockFileIsHarmless(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")
	// Leftover lock file with a dead pid, no marker: flock is free, so
	// BeginRun takes it and reports no crash.
	if err := os.WriteFile(path+".lock", []byte("999999\n"), 0600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(path)
	info, err := store.BeginRun()
	if err != nil || info.Crashed {
		t.Fatalf("BeginRun = %+v, %v", info, err)
	}
	if err := store.MarkCleanExit(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(path, dir) {
		t.Fatal("sanity")
	}
}
