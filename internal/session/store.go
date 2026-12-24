package session

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// Errors returned by Store.
var (
	// ErrCorrupt: neither the state file nor its backup could be read.
	// Load returns a nil State with this error; start fresh.
	ErrCorrupt = errors.New("session: saved state is corrupt")
	// ErrUnsupportedVersion: the file was written by a newer format than
	// this build understands. Save refuses to overwrite such a file.
	ErrUnsupportedVersion = errors.New("session: saved state version not supported")
	// ErrAlreadyRunning: another live process holds the run lock.
	ErrAlreadyRunning = errors.New("session: another instance is running")
)

// LoadSource says where a loaded State came from.
type LoadSource int

const (
	SourceNone   LoadSource = iota // no saved state existed (first run)
	SourceMain                     // the state file
	SourceBackup                   // the .bak last-good copy (main was unusable)
	SourceLegacy                   // migrated from the legacy layout file
)

func (s LoadSource) String() string {
	switch s {
	case SourceMain:
		return "main"
	case SourceBackup:
		return "backup"
	case SourceLegacy:
		return "legacy"
	default:
		return "none"
	}
}

// LoadInfo describes a Load result beyond the State itself.
type LoadInfo struct {
	Source LoadSource
	// MigratedFrom is the on-disk version the state was migrated from,
	// or 0 if it was already current.
	MigratedFrom int
	// MainErr is why the main file was not used, when Source is
	// SourceBackup or SourceLegacy. Surface it (a notice is enough);
	// the returned State is still usable.
	MainErr error
}

// Store owns one state file plus its sidecars:
//
//	<path>          current state (0600)
//	<path>.bak      previous good state (0600)
//	<path>.lock     flock held for the process lifetime (see BeginRun)
//	<path>.running  marker present while running; left behind by a crash
//
// A Store is safe for concurrent use. One Store per process is expected;
// BeginRun's lock keeps a second process from autosaving over the first.
type Store struct {
	path string
	// LegacyPath, if set, is the old layout-only file (layout.json).
	// Load migrates it when no state file exists yet. Save never writes it.
	LegacyPath string

	mu       sync.Mutex
	now      func() time.Time
	lastHash [sha256.Size]byte
	hasHash  bool
	// Signature of the main file as last validated by us, so Save can
	// rotate it into .bak without re-parsing it every autosave.
	goodSize  int64
	goodMtime time.Time
	hasGood   bool

	lockFile *os.File
}

// NewStore returns a Store for the state file at path. The parent
// directory is created (0700) on first save.
func NewStore(path string) *Store {
	return &Store{path: path, now: time.Now}
}

// Path returns the state file path.
func (s *Store) Path() string { return s.path }

// DefaultPath is where the state file belongs: $XDG_STATE_HOME/terrat/
// session.json, falling back to ~/.local/state/terrat/session.json.
// Scrollback is state, not config, so it does not live next to config.json.
func DefaultPath() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "terrat", "session.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "terrat", "session.json"), nil
}

// Save normalizes and validates state, then writes it atomically:
// temp file in the same directory, fsync, rename over the old file,
// fsync the directory. The previous good file is rotated to <path>.bak
// first (hard link, so no copy), but only if it still parses — a corrupt
// main never overwrites a good backup.
//
// Saving content identical to the last save (ignoring SavedAt) is a no-op
// and reports changed=false, which makes frequent autosave cheap.
// The caller's State is not mutated.
func (s *Store) Save(state *State) (changed bool, err error) {
	if state == nil {
		return false, fmt.Errorf("%w: nil state", ErrInvalidState)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	// Never clobber a file from a newer format version.
	if v, ok := sniffVersion(s.path); ok && v > CurrentVersion {
		return false, fmt.Errorf("%w: %s is version %d, this build writes %d",
			ErrUnsupportedVersion, s.path, v, CurrentVersion)
	}

	cp := state.clone()
	cp.Version = CurrentVersion
	cp.SavedAt = time.Time{}
	cp.Normalize()
	if err := cp.Validate(); err != nil {
		return false, err
	}
	data, err := json.Marshal(cp)
	if err != nil {
		return false, err
	}
	hash := sha256.Sum256(data)
	if s.hasHash && hash == s.lastHash {
		if _, err := os.Stat(s.path); err == nil {
			return false, nil // unchanged and still on disk
		}
	}
	cp.SavedAt = s.now().UTC()
	if data, err = json.Marshal(cp); err != nil {
		return false, err
	}
	data = append(data, '\n')
	if len(data) > MaxStateFileBytes {
		return false, fmt.Errorf("%w: serialized state is %d bytes, max %d",
			ErrInvalidState, len(data), MaxStateFileBytes)
	}

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return false, err
	}
	s.rotateBackupLocked()

	if err := writeFileAtomic(s.path, data); err != nil {
		return false, err
	}
	s.lastHash, s.hasHash = hash, true
	if fi, err := os.Stat(s.path); err == nil {
		s.goodSize, s.goodMtime, s.hasGood = fi.Size(), fi.ModTime(), true
	}
	return true, nil
}

// rotateBackupLocked preserves the current main file as .bak if it is a
// valid state. Best effort: a failed rotation must not block the save.
func (s *Store) rotateBackupLocked() {
	fi, err := os.Stat(s.path)
	if err != nil || !fi.Mode().IsRegular() {
		return
	}
	if !(s.hasGood && fi.Size() == s.goodSize && fi.ModTime().Equal(s.goodMtime)) {
		// Not a file we wrote/validated: check before trusting it as
		// the last-good copy.
		if _, _, err := readStateFile(s.path); err != nil {
			return
		}
	}
	bak := s.path + ".bak"
	tmp := bak + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Link(s.path, tmp); err != nil {
		return
	}
	if err := os.Rename(tmp, bak); err != nil {
		_ = os.Remove(tmp)
	}
}

// Load reads the saved state, migrating old versions and falling back to
// the .bak copy when the main file is corrupt, truncated or invalid.
//
//   - No file at all: (nil, SourceNone, nil) — first run, start fresh.
//   - Main unusable, backup/legacy good: (state, info with MainErr, nil).
//   - Nothing usable but something existed: (nil, info, ErrCorrupt or
//     ErrUnsupportedVersion). Start fresh, but tell the user why.
func (s *Store) Load() (*State, LoadInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, migrated, mainErr := readStateFile(s.path)
	if mainErr == nil {
		s.noteGoodLocked()
		return state, LoadInfo{Source: SourceMain, MigratedFrom: migrated}, nil
	}
	if errors.Is(mainErr, os.ErrNotExist) {
		// No main file: a backup without a main means a crash mid-save
		// on a filesystem that lost the rename, or manual deletion.
		// The backup is still the best state available.
		if state, migrated, err := readStateFile(s.path + ".bak"); err == nil {
			return state, LoadInfo{Source: SourceBackup, MigratedFrom: migrated, MainErr: mainErr}, nil
		}
		if s.LegacyPath != "" {
			if state, migrated, err := readStateFile(s.LegacyPath); err == nil {
				return state, LoadInfo{Source: SourceLegacy, MigratedFrom: migrated}, nil
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, LoadInfo{Source: SourceNone}, fmt.Errorf("%w: legacy layout: %v", ErrCorrupt, err)
			}
		}
		return nil, LoadInfo{Source: SourceNone}, nil
	}

	// Main exists but is unusable: fall back to the last good copy.
	if state, migrated, err := readStateFile(s.path + ".bak"); err == nil {
		return state, LoadInfo{Source: SourceBackup, MigratedFrom: migrated, MainErr: mainErr}, nil
	}
	if errors.Is(mainErr, ErrUnsupportedVersion) {
		return nil, LoadInfo{Source: SourceNone, MainErr: mainErr}, mainErr
	}
	return nil, LoadInfo{Source: SourceNone, MainErr: mainErr},
		fmt.Errorf("%w: %v (backup also unusable)", ErrCorrupt, mainErr)
}

func (s *Store) noteGoodLocked() {
	if fi, err := os.Stat(s.path); err == nil {
		s.goodSize, s.goodMtime, s.hasGood = fi.Size(), fi.ModTime(), true
	}
}

// readStateFile parses, migrates, normalizes and validates one file.
func readStateFile(path string) (state *State, migratedFrom int, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	if !fi.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%s is not a regular file", path)
	}
	if fi.Size() > MaxStateFileBytes {
		return nil, 0, fmt.Errorf("%s is %d bytes, max %d", path, fi.Size(), MaxStateFileBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	return decodeState(data)
}

func decodeState(data []byte) (*State, int, error) {
	var header struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return nil, 0, fmt.Errorf("parse: %w", err)
	}
	switch {
	case header.Version == CurrentVersion:
		var st State
		if err := json.Unmarshal(data, &st); err != nil {
			return nil, 0, fmt.Errorf("parse: %w", err)
		}
		st.Normalize()
		if err := st.Validate(); err != nil {
			return nil, 0, err
		}
		return &st, 0, nil
	case header.Version == 1:
		st, err := migrateV1(data)
		if err != nil {
			return nil, 0, err
		}
		st.Normalize()
		if err := st.Validate(); err != nil {
			return nil, 0, fmt.Errorf("migrated v1 state: %w", err)
		}
		return st, 1, nil
	case header.Version > CurrentVersion:
		return nil, 0, fmt.Errorf("%w: version %d, this build reads up to %d",
			ErrUnsupportedVersion, header.Version, CurrentVersion)
	default:
		return nil, 0, fmt.Errorf("missing or invalid version %d", header.Version)
	}
}

// The v1 layout file written by the app's workspace.go. Field names and
// split values must match it exactly: SplitVertical=0, SplitHorizontal=1,
// and a leaf is a node with no children (its Split field is meaningless).
type legacyNode struct {
	Dir   string      `json:"dir,omitempty"`
	Split int         `json:"split,omitempty"`
	Ratio float64     `json:"ratio,omitempty"`
	A, B  *legacyNode `json:",omitempty"`
	Focus bool        `json:"focus,omitempty"`
}

type legacyWorkspace struct {
	Version int
	Active  int
	Tabs    []*legacyNode
}

func migrateV1(data []byte) (*State, error) {
	var w legacyWorkspace
	if err := json.Unmarshal(data, &w); err != nil {
		return nil, fmt.Errorf("parse v1 layout: %w", err)
	}
	if len(w.Tabs) == 0 {
		return nil, fmt.Errorf("v1 layout has no tabs")
	}
	nextPane := 1
	var convert func(n *legacyNode, depth int) (*Node, int, error)
	convert = func(n *legacyNode, depth int) (*Node, int, error) {
		if n == nil || depth > MaxSplitDepth {
			return nil, 0, fmt.Errorf("v1 layout tree too deep or nil")
		}
		if n.A == nil && n.B == nil {
			p := &Pane{ID: nextPane, Cwd: n.Dir}
			nextPane++
			focus := 0
			if n.Focus {
				focus = p.ID
			}
			return &Node{Pane: p}, focus, nil
		}
		if n.A == nil || n.B == nil {
			return nil, 0, fmt.Errorf("v1 layout split with one child")
		}
		dir := SplitVertical
		if n.Split == 1 {
			dir = SplitHorizontal
		} else if n.Split != 0 {
			return nil, 0, fmt.Errorf("v1 layout split value %d", n.Split)
		}
		first, focusA, err := convert(n.A, depth+1)
		if err != nil {
			return nil, 0, err
		}
		second, focusB, err := convert(n.B, depth+1)
		if err != nil {
			return nil, 0, err
		}
		focus := focusA
		if focus == 0 {
			focus = focusB
		}
		return &Node{Dir: dir, Ratio: n.Ratio, First: first, Second: second}, focus, nil // 0 ratio normalizes to 0.5
	}

	ws := &Workspace{ID: 1, ActiveTab: w.Active}
	for i, root := range w.Tabs {
		node, focus, err := convert(root, 0)
		if err != nil {
			return nil, err
		}
		ws.Tabs = append(ws.Tabs, &Tab{ID: i + 1, Root: node, FocusedPaneID: focus})
	}
	return &State{
		Version:    CurrentVersion,
		Workspaces: []*Workspace{ws},
	}, nil
}

var versionRe = regexp.MustCompile(`(?i)"version"\s*:\s*(\d+)`)

// sniffVersion reads just the head of the file to find its format version.
// Both writers put version first; this is a guard against clobbering a
// newer file, not a parser, so a miss simply means "proceed".
func sniffVersion(path string) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	head := make([]byte, 4096)
	n, _ := f.Read(head)
	m := versionRe.FindSubmatch(head[:n])
	if m == nil {
		return 0, false
	}
	v, err := strconv.Atoi(string(m[1]))
	return v, err == nil
}

// writeFileAtomic writes data to path via a same-directory temp file with
// 0600 permissions, fsyncs it, renames it over path, and fsyncs the
// directory so the rename itself survives a power loss.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDir(dir)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// RunInfo describes the previous run, as seen by BeginRun.
type RunInfo struct {
	// Crashed is true when the previous run left its running marker
	// behind: it was killed, crashed, or the machine lost power.
	// Offer to restore the autosaved state.
	Crashed bool
	// PreviousPID and PreviousStart identify that run, when known.
	PreviousPID   int
	PreviousStart time.Time
}

type runMarker struct {
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
}

// BeginRun claims the run lock and records that this process is running.
// Call it once at startup, before Load, and MarkCleanExit on a clean quit.
//
// The lock is an flock on <path>.lock, held until MarkCleanExit or process
// death. A stale lock file is therefore harmless: the OS releases the lock
// when a process dies, however it dies, so the next BeginRun simply takes
// it. What distinguishes a crash from a clean quit is the marker file,
// which only MarkCleanExit removes.
//
// If another live process holds the lock, BeginRun returns
// ErrAlreadyRunning (with its pid when readable) and this process should
// not autosave over the other's state.
func (s *Store) BeginRun() (RunInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lockFile != nil {
		return RunInfo{}, errors.New("session: BeginRun called twice")
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return RunInfo{}, err
	}
	lockPath := s.path + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return RunInfo{}, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		pid := readLockPID(f)
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			if pid > 0 {
				return RunInfo{}, fmt.Errorf("%w (pid %d)", ErrAlreadyRunning, pid)
			}
			return RunInfo{}, ErrAlreadyRunning
		}
		return RunInfo{}, err
	}

	var info RunInfo
	if data, err := os.ReadFile(s.path + ".running"); err == nil {
		info.Crashed = true
		var m runMarker
		if json.Unmarshal(data, &m) == nil {
			info.PreviousPID = m.PID
			info.PreviousStart = m.StartedAt
		}
	}

	// Record ourselves: pid in the lock file (for the next contender's
	// error message) and a fresh running marker.
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	fmt.Fprintf(f, "%d\n", os.Getpid())
	marker, _ := json.Marshal(runMarker{PID: os.Getpid(), StartedAt: s.now().UTC()})
	if err := writeFileAtomic(s.path+".running", marker); err != nil {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
		return RunInfo{}, err
	}
	s.lockFile = f
	return info, nil
}

func readLockPID(f *os.File) int {
	buf := make([]byte, 32)
	n, err := f.ReadAt(buf, 0)
	if err != nil && n == 0 {
		return 0
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(buf[:n])))
	if err != nil {
		return 0
	}
	return pid
}

// MarkCleanExit records a clean quit: the running marker is removed and
// the run lock released, so the next launch knows not to offer crash
// recovery. Save the final state before calling it. Idempotent.
func (s *Store) MarkCleanExit() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.path + ".running")
	if err != nil && errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	s.releaseLockLocked()
	return err
}

// AbandonRun releases the run lock but leaves the running marker, so the
// next BeginRun reports a crash. It exists for tests and for a process
// that is handing its session to a server and exiting without the session
// being "cleanly quit". Idempotent.
func (s *Store) AbandonRun() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseLockLocked()
}

func (s *Store) releaseLockLocked() {
	if s.lockFile != nil {
		syscall.Flock(int(s.lockFile.Fd()), syscall.LOCK_UN)
		s.lockFile.Close()
		s.lockFile = nil
	}
}
