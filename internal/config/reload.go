package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

// ErrConfigDeleted is returned once by Reloader.Poll when the config file
// disappears. The last good config stays in effect.
var ErrConfigDeleted = errors.New("config file deleted")

// parseConfigStrict decodes a config for reload: unlike Load, which salvages
// what it can at startup, anything wrong here is an error so the caller can
// keep the last good config instead of half-applying an edit.
func parseConfigStrict(data []byte, path string) (*Config, error) {
	cfg := DefaultConfig()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("parsing %s: trailing data after the config object", path)
	}
	cfg.path = path

	if cfg.Shell == "" && cfg.DefaultShell != "" {
		cfg.Shell = cfg.DefaultShell
	}
	cfg.DefaultShell = ""
	if cfg.Theme == "" {
		cfg.Theme = "auto"
	}
	if !terminal.IsValidThemePreference(cfg.Theme) {
		return nil, fmt.Errorf("parsing %s: unknown theme %q", path, cfg.Theme)
	}
	if cfg.FontSize < 7.0 || cfg.FontSize > 36.0 {
		return nil, fmt.Errorf("parsing %s: font_size %v out of range 7-36", path, cfg.FontSize)
	}
	if cfg.Opacity < 0.2 || cfg.Opacity > 1.0 {
		return nil, fmt.Errorf("parsing %s: opacity %v out of range 0.2-1.0", path, cfg.Opacity)
	}
	if cfg.RewindMaxEntries < 0 || cfg.RewindMaxBytes < 0 || cfg.RewindMaxAgeDays < 0 {
		return nil, fmt.Errorf("parsing %s: rewind retention limits must not be negative (0 means the default)", path)
	}
	return cfg, nil
}

type fileState struct {
	exists  bool
	modTime time.Time
	size    int64
	hash    [sha256.Size]byte
	hasHash bool
}

func statState(path string) (fileState, error) {
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fileState{}, nil
		}
		return fileState{}, err
	}
	return fileState{exists: true, modTime: fi.ModTime(), size: fi.Size()}, nil
}

// sameStat reports whether two states describe the same file version as far
// as mtime+size can tell.
func (s fileState) sameStat(other fileState) bool {
	return s.exists == other.exists &&
		(!s.exists || (s.size == other.size && s.modTime.Equal(other.modTime)))
}

// Reloader watches the config file for edits made outside the app. Poll it
// from the event loop; it only stats the file until mtime or size moves.
//
// The last good config and bindings are kept until a replacement parses
// strictly and its keybindings resolve, so a typo mid-edit never takes the
// running app down with it. An error is reported once per distinct file
// content, not on every poll.
//
// Saves made by the app itself must go through Reloader.Save (or be followed
// by MarkSaved) so they are not mistaken for external edits.
type Reloader struct {
	mu       sync.Mutex
	path     string
	cfg      *Config
	bindings *Bindings
	warnings []string
	state    fileState
}

// NewReloader starts watching cfg's file, with cfg as the last good config.
// If cfg's keybindings do not resolve, the returned Reloader still works —
// with default bindings — and the error says why; fixing the file and
// polling picks the bindings up.
func NewReloader(cfg *Config) (*Reloader, error) {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	path := cfg.path
	if path == "" {
		var err error
		path, err = ConfigPath()
		if err != nil {
			return nil, err
		}
		cfg.path = path
	}
	r := &Reloader{path: path, cfg: cfg}
	bindings, warnings, err := ResolveBindings(cfg.Keybindings)
	if err != nil {
		r.bindings = DefaultBindings()
	} else {
		r.bindings = bindings
		r.warnings = warnings
	}
	if state, statErr := statState(path); statErr == nil {
		r.state = state
		if state.exists {
			if data, readErr := os.ReadFile(path); readErr == nil {
				r.state.hash = sha256.Sum256(data)
				r.state.hasHash = true
			}
		}
	}
	return r, err
}

// Config returns the last good config. After Poll reports a change this is
// a new *Config; the app must swap its pointer to it.
func (r *Reloader) Config() *Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Bindings returns the last good resolved keybindings.
func (r *Reloader) Bindings() *Bindings {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bindings
}

// Warnings returns non-fatal problems with the last good keybindings.
func (r *Reloader) Warnings() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.warnings...)
}

// Poll checks the config file once. It returns changed=true when a new
// config was adopted. An invalid edit, an unreadable file, or a deletion
// keeps the last good config and returns the error once; later polls stay
// quiet until the file changes again.
func (r *Reloader) Poll() (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, err := statState(r.path)
	if err != nil {
		return false, err
	}
	if state.sameStat(r.state) {
		return false, nil
	}
	if !state.exists {
		r.state = state
		return false, fmt.Errorf("%w: %s; keeping the last good config", ErrConfigDeleted, r.path)
	}

	data, err := os.ReadFile(r.path)
	if err != nil {
		// Record the stat so the same failure is not reported every poll;
		// any fix changes mtime or size and is picked up then.
		r.state = state
		if os.IsNotExist(err) {
			return false, fmt.Errorf("%w: %s; keeping the last good config", ErrConfigDeleted, r.path)
		}
		return false, fmt.Errorf("reading %s: %w; keeping the last good config", r.path, err)
	}
	state.hash = sha256.Sum256(data)
	state.hasHash = true
	if r.state.hasHash && state.hash == r.state.hash {
		// Touched or rewritten with identical content, e.g. by Save.
		r.state = state
		return false, nil
	}

	cfg, err := parseConfigStrict(data, r.path)
	if err != nil {
		r.state = state
		return false, fmt.Errorf("%w; keeping the last good config", err)
	}
	bindings, warnings, err := ResolveBindings(cfg.Keybindings)
	if err != nil {
		r.state = state
		return false, fmt.Errorf("%w; keeping the last good config", err)
	}

	r.cfg = cfg
	r.bindings = bindings
	r.warnings = warnings
	r.state = state
	return true, nil
}

// Save writes cfg through the normal atomic Save and records the result, so
// the next Poll does not treat the app's own write as an external edit. cfg
// becomes the last good config; if its keybindings do not resolve, the
// previous bindings stay in effect and the error says why.
func (r *Reloader) Save(cfg *Config) error {
	if cfg == nil {
		return errors.New("config: Save of nil config")
	}
	cfg.path = r.path
	if err := Save(cfg); err != nil {
		return err
	}
	return r.MarkSaved(cfg)
}

// MarkSaved records that cfg was just written to the watched file by the
// app itself. Call it after a direct config.Save, or use Reloader.Save.
func (r *Reloader) MarkSaved(cfg *Config) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if cfg != nil {
		r.cfg = cfg
		if bindings, warnings, err := ResolveBindings(cfg.Keybindings); err != nil {
			r.recordFileLocked()
			return err
		} else {
			r.bindings = bindings
			r.warnings = warnings
		}
	}
	r.recordFileLocked()
	return nil
}

func (r *Reloader) recordFileLocked() {
	state, err := statState(r.path)
	if err != nil {
		return
	}
	if state.exists {
		if data, err := os.ReadFile(r.path); err == nil {
			state.hash = sha256.Sum256(data)
			state.hasHash = true
		}
	}
	r.state = state
}
