package rewind

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const storeFile = "entries.jsonl"

// Store is a disk-backed collection of entries, oldest first.
//
// On disk it is one JSON object per line in <dir>/entries.jsonl, inside a
// 0700 directory with a 0600 file: captures can contain anything that was
// on screen, so they are private by default. Adds append one line;
// deletions, bookmark changes, clears and pruning rewrite the file
// atomically (temp file, fsync, rename, fsync directory), so a crash
// leaves either the old or the new file, never a torn one. A torn final
// append or any other corrupt line is skipped on load and the file is
// rewritten clean (see SkippedOnLoad).
type Store struct {
	mu      sync.RWMutex
	dir     string
	cfg     Config
	entries []Entry // chronological, oldest first
	bytes   int64   // sum of entry sizes
	seq     uint64
	skipped int // corrupt lines skipped by Open
}

// DefaultDir returns the conventional per-user data directory for the
// store: $XDG_DATA_HOME/terrat/rewind, or ~/.local/share/terrat/rewind.
func DefaultDir() (string, error) {
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "terrat", "rewind"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("rewind: locate home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "terrat", "rewind"), nil
}

// Open loads (or creates) the store in dir, creating dir with 0700
// permissions if needed, tightening the data file to 0600, skipping any
// corrupt lines, and applying retention. There is no Close: the store
// holds no open files between calls.
func Open(dir string, cfg Config) (*Store, error) {
	if dir == "" {
		return nil, fmt.Errorf("rewind: empty store directory")
	}
	_, statErr := os.Stat(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("rewind: create store directory: %w", err)
	}
	if os.IsNotExist(statErr) {
		// We created it; make the mode exact regardless of umask.
		// A pre-existing directory's permissions are left alone.
		_ = os.Chmod(dir, 0o700)
	}
	s := &Store{dir: dir, cfg: cfg.normalized()}
	s.cleanStaleTemps()
	if err := s.load(); err != nil {
		return nil, err
	}
	// Retention may have tightened since the file was written, and a
	// corrupt or torn file should be healed before anything appends.
	if removed := s.pruneLocked(); removed > 0 || s.skipped > 0 {
		if err := s.rewriteLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Dir returns the store directory.
func (s *Store) Dir() string { return s.dir }

// Path returns the data file path.
func (s *Store) Path() string { return filepath.Join(s.dir, storeFile) }

// SkippedOnLoad reports how many corrupt lines Open skipped and dropped.
func (s *Store) SkippedOnLoad() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.skipped
}

// Len returns the number of stored entries.
func (s *Store) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.entries)
}

// Bytes returns the estimated payload size of all stored entries, the
// quantity MaxBytes limits.
func (s *Store) Bytes() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bytes
}

// List returns a copy of all entries, oldest first.
func (s *Store) List() []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Entry(nil), s.entries...)
}

// Get returns the entry with the given ID.
func (s *Store) Get(id string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// Bookmarks returns all bookmarked entries, oldest first.
func (s *Store) Bookmarks() []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Entry
	for _, e := range s.entries {
		if e.Bookmarked {
			out = append(out, e)
		}
	}
	return out
}

// Add stores one entry, assigning an ID and timestamp when zero, then
// applies retention. A caller-supplied ID must be unique in the store. A backdated entry may be pruned immediately by
// MaxAge; the returned entry is still the one that was offered. An entry
// larger than MaxBytes is rejected with ErrTooLarge.
func (s *Store) Add(e Entry) (Entry, error) {
	added, err := s.AddMany([]Entry{e})
	if err != nil {
		return Entry{}, err
	}
	return added[0], nil
}

// AddMany stores entries with a single append (or one rewrite when
// pruning removes older entries), for capture bursts.
func (s *Store) AddMany(entries []Entry) ([]Entry, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	prepared := make([]Entry, len(entries))
	for i, e := range entries {
		if s.cfg.MaxBytes > 0 && e.size() > s.cfg.MaxBytes {
			return nil, fmt.Errorf("%w: %d bytes over limit %d", ErrTooLarge, e.size(), s.cfg.MaxBytes)
		}
		if e.Time.IsZero() {
			e.Time = s.cfg.Now()
		}
		e.Time = e.Time.UTC()
		if e.ID == "" {
			e.ID = s.newIDLocked(e.Time)
		}
		e.Version = formatVersion
		prepared[i] = e
	}

	backup, backupBytes := s.snapshotLocked()
	s.entries = append(s.entries, prepared...)
	// Entries normally arrive in time order; keep the slice chronological
	// even when a caller backdates one. Stable, so equal times keep
	// insertion order.
	sort.SliceStable(s.entries, func(i, j int) bool {
		return s.entries[i].Time.Before(s.entries[j].Time)
	})
	s.recountLocked()
	removed := s.pruneLocked()

	var err error
	if removed > 0 {
		err = s.rewriteLocked()
	} else {
		err = s.appendLocked(prepared)
	}
	if err != nil {
		s.entries, s.bytes = backup, backupBytes
		return nil, err
	}
	return prepared, nil
}

// Delete removes one entry permanently. It returns ErrNotFound when the
// ID is unknown.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, e := range s.entries {
		if e.ID != id {
			continue
		}
		backup, backupBytes := s.snapshotLocked()
		s.entries = append(s.entries[:i], s.entries[i+1:]...)
		s.recountLocked()
		if err := s.rewriteLocked(); err != nil {
			s.entries, s.bytes = backup, backupBytes
			return err
		}
		return nil
	}
	return fmt.Errorf("%w: %s", ErrNotFound, id)
}

// Clear removes every entry, bookmarks included, and replaces the data
// file with an empty one. This is the privacy "forget everything" path.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup, backupBytes := s.snapshotLocked()
	s.entries = nil
	s.bytes = 0
	if err := s.rewriteLocked(); err != nil {
		s.entries, s.bytes = backup, backupBytes
		return err
	}
	return nil
}

// SetBookmark marks or unmarks an entry. Bookmarks persist on disk and
// exempt the entry from retention pruning.
func (s *Store) SetBookmark(id string, bookmarked bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.entries {
		if s.entries[i].ID != id {
			continue
		}
		if s.entries[i].Bookmarked == bookmarked {
			return nil
		}
		backup, backupBytes := s.snapshotLocked()
		s.entries[i].Bookmarked = bookmarked
		// Unbookmarking can make the entry prunable again.
		s.pruneLocked()
		if err := s.rewriteLocked(); err != nil {
			s.entries, s.bytes = backup, backupBytes
			return err
		}
		return nil
	}
	return fmt.Errorf("%w: %s", ErrNotFound, id)
}

// ToggleBookmark flips an entry's bookmark and returns the new state.
func (s *Store) ToggleBookmark(id string) (bool, error) {
	e, ok := s.Get(id)
	if !ok {
		return false, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if err := s.SetBookmark(id, !e.Bookmarked); err != nil {
		return false, err
	}
	return !e.Bookmarked, nil
}

// Prune applies retention now (age limits bite as time passes even
// without new entries) and reports how many entries were removed.
func (s *Store) Prune() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup, backupBytes := s.snapshotLocked()
	removed := s.pruneLocked()
	if removed == 0 {
		return 0, nil
	}
	if err := s.rewriteLocked(); err != nil {
		s.entries, s.bytes = backup, backupBytes
		return 0, err
	}
	return removed, nil
}

// pruneLocked drops expired entries, then oldest non-bookmarked entries
// until count and byte limits hold. Caller holds s.mu (or is in Open).
func (s *Store) pruneLocked() int {
	cfg := s.cfg
	if cfg.MaxEntries < 0 && cfg.MaxBytes < 0 && cfg.MaxAge < 0 {
		return 0
	}
	removed := 0
	if cfg.MaxAge > 0 {
		cutoff := cfg.Now().Add(-cfg.MaxAge)
		kept := s.entries[:0]
		for _, e := range s.entries {
			if !e.Bookmarked && e.Time.Before(cutoff) {
				removed++
				continue
			}
			kept = append(kept, e)
		}
		// Zero the tail so dropped entries can be garbage collected.
		for i := len(kept); i < len(s.entries); i++ {
			s.entries[i] = Entry{}
		}
		s.entries = kept
	}
	s.recountLocked()
	for (cfg.MaxEntries > 0 && len(s.entries) > cfg.MaxEntries) ||
		(cfg.MaxBytes > 0 && s.bytes > cfg.MaxBytes) {
		i := -1
		for j, e := range s.entries {
			if !e.Bookmarked {
				i = j
				break
			}
		}
		if i < 0 {
			break // only bookmarks left; they are exempt
		}
		s.bytes -= s.entries[i].size()
		s.entries = append(s.entries[:i], s.entries[i+1:]...)
		removed++
	}
	return removed
}

func (s *Store) recountLocked() {
	s.bytes = 0
	for _, e := range s.entries {
		s.bytes += e.size()
	}
}

func (s *Store) snapshotLocked() ([]Entry, int64) {
	return append([]Entry(nil), s.entries...), s.bytes
}

func (s *Store) newIDLocked(t time.Time) string {
	s.seq++
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%013d-%06d-%s", t.UnixMilli(), s.seq, hex.EncodeToString(b[:]))
}

// load reads the data file, skipping blank and corrupt lines. A missing
// file is an empty store.
func (s *Store) load() error {
	data, err := os.ReadFile(s.Path())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("rewind: read store: %w", err)
	}
	// Captures are private; tighten permissions a previous version or a
	// careless copy may have loosened.
	_ = os.Chmod(s.Path(), 0o600)

	torn := len(data) > 0 && data[len(data)-1] != '\n'
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil || e.ID == "" || e.Time.IsZero() {
			s.skipped++
			continue
		}
		s.entries = append(s.entries, e)
	}
	if torn {
		// The final line had no newline: either a torn append (already
		// counted corrupt above) or a complete entry whose newline was
		// lost. Either way the file is rewritten before the next append
		// can fuse onto that line.
		s.skipped = max(s.skipped, 1)
	}
	sort.SliceStable(s.entries, func(i, j int) bool {
		return s.entries[i].Time.Before(s.entries[j].Time)
	})
	s.recountLocked()
	return nil
}

// appendLocked appends entries as JSON lines and fsyncs before returning.
func (s *Store) appendLocked(entries []Entry) error {
	f, err := os.OpenFile(s.Path(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("rewind: open store for append: %w", err)
	}
	defer f.Close()
	_ = f.Chmod(0o600)
	enc := json.NewEncoder(f)
	for _, e := range entries {
		if err := enc.Encode(e); err != nil {
			return fmt.Errorf("rewind: encode entry: %w", err)
		}
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("rewind: sync store: %w", err)
	}
	return nil
}

// rewriteLocked atomically replaces the data file with the in-memory
// entries: temp file in the same directory, fsync, rename, fsync dir.
func (s *Store) rewriteLocked() error {
	tmp, err := os.CreateTemp(s.dir, storeFile+".tmp-*")
	if err != nil {
		return fmt.Errorf("rewind: create temp store: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("rewind: chmod temp store: %w", err)
	}
	enc := json.NewEncoder(tmp)
	for _, e := range s.entries {
		if err := enc.Encode(e); err != nil {
			tmp.Close()
			return fmt.Errorf("rewind: encode entry: %w", err)
		}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("rewind: sync temp store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("rewind: close temp store: %w", err)
	}
	if err := os.Rename(tmpName, s.Path()); err != nil {
		return fmt.Errorf("rewind: replace store: %w", err)
	}
	return syncDir(s.dir)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("rewind: open store directory: %w", err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("rewind: sync store directory: %w", err)
	}
	return nil
}

// cleanStaleTemps removes temp files a crash left mid-rewrite. Only our
// own naming pattern is touched.
func (s *Store) cleanStaleTemps() {
	names, err := filepath.Glob(filepath.Join(s.dir, storeFile+".tmp-*"))
	if err != nil {
		return
	}
	for _, name := range names {
		if strings.HasPrefix(filepath.Base(name), storeFile+".tmp-") {
			_ = os.Remove(name)
		}
	}
}
