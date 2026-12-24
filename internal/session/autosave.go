package session

import (
	"errors"
	"sync"
	"time"
)

// SnapshotFunc captures the app's current state. It is called from the
// Autosaver's goroutine, so it must be safe to call off the UI thread
// (or marshal to it and block briefly). Returning (nil, nil) skips a save,
// e.g. while the welcome screen owns the window.
type SnapshotFunc func() (*State, error)

// Autosaver periodically saves snapshots to a Store so a crash loses at
// most one interval of layout/scrollback changes.
//
// Usage:
//
//	auto := session.NewAutosaver(store, 5*time.Second, snapshot, onErr)
//	auto.Start()
//	... auto.Notify() after layout changes (optional; see below) ...
//	auto.Stop(true) // final save, then store.MarkCleanExit()
//
// The ticker saves unconditionally every interval; Store.Save deduplicates
// unchanged content, so an idle app costs one snapshot per interval and no
// disk writes. Notify is an optional hint that state just changed: it
// schedules a debounced save after NotifyDelay instead of waiting for the
// next tick. With a short interval (the default 5s) it is unnecessary.
type Autosaver struct {
	store    *Store
	interval time.Duration
	snapshot SnapshotFunc
	onError  func(error)

	// NotifyDelay is how long after Notify a save happens, coalescing
	// bursts (a drag-resize firing dozens of changes). Zero means 1s.
	// Set it before Start.
	NotifyDelay time.Duration

	mu      sync.Mutex
	started bool
	stopped bool
	notify  chan struct{}
	done    chan struct{}
	wg      sync.WaitGroup
}

// NewAutosaver builds an Autosaver. A non-positive interval uses
// DefaultAutosaveEvery. onError may be nil; errors are then dropped
// (the next tick retries anyway).
func NewAutosaver(store *Store, interval time.Duration, snapshot SnapshotFunc, onError func(error)) *Autosaver {
	if interval <= 0 {
		interval = DefaultAutosaveEvery
	}
	return &Autosaver{
		store:    store,
		interval: interval,
		snapshot: snapshot,
		onError:  onError,
		notify:   make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
}

// Start launches the autosave goroutine. Starting twice is a no-op.
func (a *Autosaver) Start() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started || a.stopped {
		return
	}
	a.started = true
	a.wg.Add(1)
	go a.loop()
}

// Notify hints that state changed and should be saved soon. It never
// blocks and coalesces bursts.
func (a *Autosaver) Notify() {
	select {
	case a.notify <- struct{}{}:
	default:
	}
}

// SaveNow takes a snapshot and saves it synchronously, reporting whether
// the file changed. Safe to call whether or not Start was called.
func (a *Autosaver) SaveNow() (bool, error) {
	state, err := a.snapshot()
	if err != nil {
		return false, err
	}
	if state == nil {
		return false, nil
	}
	return a.store.Save(state)
}

// Stop ends the autosave goroutine and waits for it. If finalSave is true
// one last snapshot is saved synchronously first (its error is returned).
// Stop is idempotent; an Autosaver cannot be restarted.
func (a *Autosaver) Stop(finalSave bool) error {
	a.mu.Lock()
	if a.stopped {
		a.mu.Unlock()
		return nil
	}
	a.stopped = true
	started := a.started
	a.mu.Unlock()

	if started {
		close(a.done)
		a.wg.Wait()
	}
	if finalSave {
		_, err := a.SaveNow()
		return err
	}
	return nil
}

func (a *Autosaver) loop() {
	defer a.wg.Done()
	ticker := time.NewTicker(a.interval)
	defer ticker.Stop()

	delay := a.NotifyDelay
	if delay <= 0 {
		delay = time.Second
	}
	// Debounce timer for Notify; created stopped.
	debounce := time.NewTimer(delay)
	if !debounce.Stop() {
		<-debounce.C
	}
	defer debounce.Stop()
	pending := false

	save := func() {
		if _, err := a.SaveNow(); err != nil && a.onError != nil && !errors.Is(err, ErrInvalidState) {
			// Invalid snapshots (e.g. zero tabs mid-teardown) are
			// transient and not worth surfacing every interval.
			a.onError(err)
		}
	}

	for {
		select {
		case <-a.done:
			return
		case <-ticker.C:
			save()
		case <-a.notify:
			if !pending {
				pending = true
				debounce.Reset(delay)
			}
		case <-debounce.C:
			pending = false
			save()
		}
	}
}
