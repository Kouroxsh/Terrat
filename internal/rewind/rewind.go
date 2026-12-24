// Package rewind is the Phase 2 Rewind engine: a disk-backed store of
// captured screens and command outputs with retention limits, global
// search, bookmarks, line diffs, text/Markdown export, and a standalone
// OSC 133 shell-integration parser.
//
// The package has no UI or PTY dependencies. The app feeds it entries
// (directly, or built from Parser events) and reads them back for review.
// A Store is safe for concurrent use; use one Store per directory.
package rewind

import (
	"errors"
	"time"
)

// Kind distinguishes a captured screen from a captured command run.
// It is optional: an empty Kind means "unspecified".
type Kind string

const (
	KindScreen  Kind = "screen"
	KindCommand Kind = "command"
)

// Entry is one captured moment: a screen snapshot, a command run, or both.
// Only Time is required; Add fills in ID and Time when they are zero.
type Entry struct {
	ID        string    `json:"id"`
	Time      time.Time `json:"time"`
	Kind      Kind      `json:"kind,omitempty"`
	PaneID    string    `json:"pane_id,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
	CWD       string    `json:"cwd,omitempty"`
	Command   string    `json:"command,omitempty"`
	// ExitCode is nil when the exit status is unknown (no OSC 133 D
	// marker, a plain screen capture, ...).
	ExitCode   *int   `json:"exit_code,omitempty"`
	Output     string `json:"output,omitempty"`
	Screen     string `json:"screen,omitempty"`
	Bookmarked bool   `json:"bookmarked,omitempty"`

	// Version is the on-disk format version, set by the store on write.
	Version int `json:"v,omitempty"`
}

const formatVersion = 1

// Exit returns the exit code and whether it is known.
func (e Entry) Exit() (int, bool) {
	if e.ExitCode == nil {
		return 0, false
	}
	return *e.ExitCode, true
}

// Text returns the entry's primary text: command output when present,
// otherwise the captured screen, otherwise the command line itself.
// Compare and Export use it.
func (e Entry) Text() string {
	if e.Output != "" {
		return e.Output
	}
	if e.Screen != "" {
		return e.Screen
	}
	return e.Command
}

// size estimates the entry's storage cost in bytes for retention limits.
func (e Entry) size() int64 {
	n := int64(len(e.ID) + len(e.PaneID) + len(e.SessionID) + len(e.CWD) +
		len(e.Command) + len(e.Output) + len(e.Screen))
	return n + 160 // JSON keys, timestamp, punctuation overhead
}

// Config bounds a Store. A zero field takes the default; a negative
// field disables that limit. Bookmarked entries are exempt from all
// retention pruning, so a store whose bookmarks alone exceed a limit
// stays over that limit until they are unbookmarked or deleted.
type Config struct {
	MaxEntries int           // default 5000
	MaxBytes   int64         // default 64 MiB of entry payload
	MaxAge     time.Duration // default 30 days

	// Now supplies the current time; nil means time.Now. It exists so
	// tests and the app can control retention and timestamps.
	Now func() time.Time
}

const (
	DefaultMaxEntries = 5000
	DefaultMaxBytes   = 64 << 20
	DefaultMaxAge     = 30 * 24 * time.Hour
)

// DefaultConfig returns the retention limits used for zero Config fields.
func DefaultConfig() Config {
	return Config{
		MaxEntries: DefaultMaxEntries,
		MaxBytes:   DefaultMaxBytes,
		MaxAge:     DefaultMaxAge,
	}
}

func (c Config) normalized() Config {
	d := DefaultConfig()
	if c.MaxEntries == 0 {
		c.MaxEntries = d.MaxEntries
	}
	if c.MaxBytes == 0 {
		c.MaxBytes = d.MaxBytes
	}
	if c.MaxAge == 0 {
		c.MaxAge = d.MaxAge
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c
}

var (
	// ErrNotFound is returned when an entry ID does not exist.
	ErrNotFound = errors.New("rewind: entry not found")
	// ErrTooLarge is returned when a single entry exceeds MaxBytes and
	// could never satisfy retention.
	ErrTooLarge = errors.New("rewind: entry exceeds MaxBytes")
	// ErrEmptyQuery is returned for a search with no query text.
	ErrEmptyQuery = errors.New("rewind: empty search query")
)
