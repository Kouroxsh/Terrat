package rewind

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func openTemp(t *testing.T, cfg Config) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "rewind")
	s, err := Open(dir, cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s, dir
}

func intPtr(n int) *int { return &n }

func TestAddGetListPersist(t *testing.T) {
	s, dir := openTemp(t, Config{})
	e1, err := s.Add(Entry{Kind: KindCommand, PaneID: "p1", CWD: "/tmp", Command: "ls", ExitCode: intPtr(0), Output: "a\nb"})
	if err != nil {
		t.Fatal(err)
	}
	e2, err := s.Add(Entry{Kind: KindScreen, Screen: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if e1.ID == "" || e2.ID == "" || e1.ID == e2.ID {
		t.Fatalf("IDs not assigned/unique: %q %q", e1.ID, e2.ID)
	}
	if e1.Time.IsZero() {
		t.Fatal("Time not assigned")
	}
	got, ok := s.Get(e1.ID)
	if !ok || got.Command != "ls" || got.Output != "a\nb" {
		t.Fatalf("Get = %+v, %v", got, ok)
	}
	if code, ok := got.Exit(); !ok || code != 0 {
		t.Fatalf("Exit = %d, %v", code, ok)
	}
	if _, ok := e2.Exit(); ok {
		t.Fatal("screen entry should have unknown exit code")
	}

	// Permissions: 0700 dir, 0600 file.
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir perm = %v, %v", fi.Mode().Perm(), err)
	}
	if fi, err := os.Stat(s.Path()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file perm = %v, %v", fi.Mode().Perm(), err)
	}

	reopened, err := Open(dir, Config{})
	if err != nil {
		t.Fatal(err)
	}
	list := reopened.List()
	if len(list) != 2 || list[0].ID != e1.ID || list[1].ID != e2.ID {
		t.Fatalf("reopened list = %+v", list)
	}
	if reopened.SkippedOnLoad() != 0 {
		t.Fatalf("SkippedOnLoad = %d", reopened.SkippedOnLoad())
	}
}

func TestRetentionCountAndBookmarkExemption(t *testing.T) {
	s, _ := openTemp(t, Config{MaxEntries: 3, MaxBytes: -1, MaxAge: -1})
	var ids []string
	for i := 0; i < 3; i++ {
		e, err := s.Add(Entry{Command: fmt.Sprint(i)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
	}
	if err := s.SetBookmark(ids[0], true); err != nil {
		t.Fatal(err)
	}
	for i := 3; i < 6; i++ {
		if _, err := s.Add(Entry{Command: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	list := s.List()
	if len(list) != 3 {
		t.Fatalf("Len = %d, want 3: %+v", len(list), list)
	}
	if list[0].ID != ids[0] || !list[0].Bookmarked {
		t.Fatalf("bookmarked oldest was pruned: %+v", list)
	}
	if list[1].Command != "4" || list[2].Command != "5" {
		t.Fatalf("wrong survivors: %+v", list)
	}
	if bm := s.Bookmarks(); len(bm) != 1 || bm[0].ID != ids[0] {
		t.Fatalf("Bookmarks = %+v", bm)
	}
}

func TestRetentionBytesAndTooLarge(t *testing.T) {
	s, _ := openTemp(t, Config{MaxEntries: -1, MaxBytes: 2000, MaxAge: -1})
	big := Entry{Output: strings.Repeat("x", 5000)}
	if _, err := s.Add(big); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize Add err = %v, want ErrTooLarge", err)
	}
	for i := 0; i < 10; i++ {
		if _, err := s.Add(Entry{Output: strings.Repeat("y", 400)}); err != nil {
			t.Fatal(err)
		}
	}
	if s.Bytes() > 2000 {
		t.Fatalf("Bytes = %d over limit", s.Bytes())
	}
	if s.Len() == 0 || s.Len() >= 10 {
		t.Fatalf("Len = %d, pruning did not happen", s.Len())
	}
}

func TestRetentionAgeWithFakeClock(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	cfg := Config{MaxEntries: -1, MaxBytes: -1, MaxAge: 24 * time.Hour,
		Now: func() time.Time { return now }}
	s, dir := openTemp(t, cfg)
	old, err := s.Add(Entry{Time: now.Add(-48 * time.Hour), Command: "old"})
	if err != nil {
		t.Fatal(err)
	}
	// Backdated past MaxAge: pruned immediately.
	if _, ok := s.Get(old.ID); ok {
		t.Fatal("expired entry was kept")
	}
	kept, err := s.Add(Entry{Command: "kept", Bookmarked: true})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := s.Add(Entry{Command: "fresh"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(72 * time.Hour)
	removed, err := s.Prune()
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("Prune removed %d, want 1", removed)
	}
	if _, ok := s.Get(fresh.ID); ok {
		t.Fatal("aged entry survived Prune")
	}
	if _, ok := s.Get(kept.ID); !ok {
		t.Fatal("bookmarked entry pruned by age")
	}
	// Age pruning also applies on Open.
	reopened, err := Open(dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Len() != 1 {
		t.Fatalf("reopened Len = %d", reopened.Len())
	}
}

func TestDeleteClearBookmarkPersist(t *testing.T) {
	s, dir := openTemp(t, Config{})
	a, _ := s.Add(Entry{Command: "a"})
	b, _ := s.Add(Entry{Command: "b"})
	if err := s.Delete("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete unknown err = %v", err)
	}
	state, err := s.ToggleBookmark(a.ID)
	if err != nil || !state {
		t.Fatalf("ToggleBookmark = %v, %v", state, err)
	}
	if err := s.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, Config{})
	if err != nil {
		t.Fatal(err)
	}
	list := reopened.List()
	if len(list) != 1 || list[0].ID != a.ID || !list[0].Bookmarked {
		t.Fatalf("after reopen: %+v", list)
	}
	if err := reopened.Clear(); err != nil {
		t.Fatal(err)
	}
	if reopened.Len() != 0 || reopened.Bytes() != 0 {
		t.Fatal("Clear left entries")
	}
	data, err := os.ReadFile(reopened.Path())
	if err != nil || len(data) != 0 {
		t.Fatalf("data file after Clear: %d bytes, %v", len(data), err)
	}
	again, err := Open(dir, Config{})
	if err != nil || again.Len() != 0 {
		t.Fatalf("reopen after Clear: %v entries, %v", again.Len(), err)
	}
}

func TestCorruptRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "rewind")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	good := `{"id":"good-1","time":"2026-12-24T10:00:00Z","command":"ls","output":"x"}` + "\n"
	good2 := `{"id":"good-2","time":"2026-12-24T11:00:00Z","command":"pwd"}` + "\n"
	content := good +
		"this is not json\n" +
		`{"id":"","time":"2026-12-24T10:30:00Z"}` + "\n" + // no ID
		`{"id":"no-time"}` + "\n" +
		good2 +
		`{"id":"torn","time":"2026-12-24T12:00:00Z","command":"ec` // torn append, no newline
	path := filepath.Join(dir, storeFile)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// A stale temp file from a crashed rewrite must be cleaned up.
	stale := filepath.Join(dir, storeFile+".tmp-123")
	if err := os.WriteFile(stale, []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Open(dir, Config{})
	if err != nil {
		t.Fatalf("Open with corrupt file: %v", err)
	}
	if s.Len() != 2 {
		t.Fatalf("Len = %d, want 2 good entries: %+v", s.Len(), s.List())
	}
	if s.SkippedOnLoad() < 3 {
		t.Fatalf("SkippedOnLoad = %d, want >= 3", s.SkippedOnLoad())
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale temp file not cleaned")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("file perm after heal = %v, want 0600", fi.Mode().Perm())
	}
	// The healed file accepts appends that survive a reopen.
	if _, err := s.Add(Entry{Command: "after"}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, Config{})
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Len() != 3 || reopened.SkippedOnLoad() != 0 {
		t.Fatalf("reopened Len=%d skipped=%d", reopened.Len(), reopened.SkippedOnLoad())
	}
}

func TestAddManyAndChronologicalOrder(t *testing.T) {
	s, _ := openTemp(t, Config{MaxAge: -1})
	base := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	added, err := s.AddMany([]Entry{
		{Time: base.Add(time.Hour), Command: "later"},
		{Time: base, Command: "earlier"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 2 || added[0].ID == "" {
		t.Fatalf("added = %+v", added)
	}
	list := s.List()
	if list[0].Command != "earlier" || list[1].Command != "later" {
		t.Fatalf("not chronological: %+v", list)
	}
}

func TestConcurrentUse(t *testing.T) {
	s, _ := openTemp(t, Config{MaxEntries: 500, MaxBytes: -1, MaxAge: -1})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				e, err := s.Add(Entry{PaneID: fmt.Sprint(g), Command: "echo", Output: "hello world"})
				if err != nil {
					t.Error(err)
					return
				}
				if _, err := s.Search(Query{Text: "hello"}); err != nil {
					t.Error(err)
					return
				}
				_ = s.List()
				if i%17 == 0 {
					_ = s.SetBookmark(e.ID, true)
				}
			}
		}(g)
	}
	wg.Wait()
	if s.Len() > 500 {
		t.Fatalf("Len = %d over cap", s.Len())
	}
}
