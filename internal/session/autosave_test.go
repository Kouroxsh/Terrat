package session

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestAutosaverIntervalAndFinalSave(t *testing.T) {
	store := testStore(t)
	var saves atomic.Int32
	snapshot := func() (*State, error) {
		n := saves.Add(1)
		st := sampleState()
		st.Workspaces[0].Tabs[0].Root.First.Pane.Scrollback = fmt.Sprintf("snapshot %d", n)
		return st, nil
	}
	auto := NewAutosaver(store, 20*time.Millisecond, snapshot, nil)
	auto.Start()
	auto.Start() // no-op

	waitFor(t, "autosaved state on disk", func() bool {
		st, info, err := store.Load()
		return err == nil && info.Source == SourceMain && st != nil
	})

	if err := auto.Stop(true); err != nil {
		t.Fatal(err)
	}
	if err := auto.Stop(true); err != nil { // idempotent
		t.Fatal(err)
	}
	before := saves.Load()
	time.Sleep(60 * time.Millisecond)
	if saves.Load() != before {
		t.Error("snapshot called after Stop")
	}
}

func TestAutosaverNotifyDebounce(t *testing.T) {
	store := testStore(t)
	var saves atomic.Int32
	snapshot := func() (*State, error) {
		saves.Add(1)
		return sampleState(), nil
	}
	// Long interval: only Notify should trigger a save.
	auto := NewAutosaver(store, time.Hour, snapshot, nil)
	auto.NotifyDelay = 20 * time.Millisecond
	auto.Start()
	defer auto.Stop(false)

	for i := 0; i < 10; i++ {
		auto.Notify()
	}
	waitFor(t, "notify-triggered save", func() bool { return saves.Load() >= 1 })
	// Burst coalesced: exactly one save, not ten.
	time.Sleep(60 * time.Millisecond)
	if got := saves.Load(); got != 1 {
		t.Errorf("saves = %d, want 1 coalesced save", got)
	}
	if _, info, err := store.Load(); err != nil || info.Source != SourceMain {
		t.Errorf("state not on disk: %+v %v", info, err)
	}
}

func TestAutosaverNilSnapshotSkips(t *testing.T) {
	store := testStore(t)
	auto := NewAutosaver(store, time.Hour, func() (*State, error) { return nil, nil }, nil)
	changed, err := auto.SaveNow()
	if changed || err != nil {
		t.Errorf("SaveNow = %v, %v; want skipped", changed, err)
	}
	if _, info, _ := store.Load(); info.Source != SourceNone {
		t.Errorf("file written for nil snapshot: %+v", info)
	}
}
