package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeConfig replaces the file and bumps mtime so Poll cannot miss the
// edit on a filesystem with coarse timestamps.
func writeConfig(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
}

func newTestReloader(t *testing.T, initial string) (*Reloader, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if initial != "" {
		writeConfig(t, path, initial)
	}
	r, err := NewReloader(Load())
	if err != nil {
		t.Fatal(err)
	}
	return r, path
}

func TestReloaderUnchanged(t *testing.T) {
	r, path := newTestReloader(t, `{"theme":"tokyo-night"}`)
	for i := 0; i < 3; i++ {
		changed, err := r.Poll()
		if changed || err != nil {
			t.Fatalf("Poll %d = %v, %v; want no change", i, changed, err)
		}
	}
	// Rewriting identical content (a touch, or an editor save) is not a
	// change either.
	writeConfig(t, path, `{"theme":"tokyo-night"}`)
	changed, err := r.Poll()
	if changed || err != nil {
		t.Fatalf("Poll after identical rewrite = %v, %v", changed, err)
	}
	if r.Config().Theme != "tokyo-night" {
		t.Fatalf("theme = %q", r.Config().Theme)
	}
}

func TestReloaderValidEdit(t *testing.T) {
	r, path := newTestReloader(t, `{"theme":"tokyo-night"}`)
	writeConfig(t, path, `{"theme":"minecraft","font_size":15,"keybindings":{"new_tab":"ctrl+alt+t","search":"none"}}`)
	changed, err := r.Poll()
	if err != nil || !changed {
		t.Fatalf("Poll = %v, %v; want change", changed, err)
	}
	if r.Config().Theme != "minecraft" || r.Config().FontSize != 15 {
		t.Fatalf("reloaded config = %+v", r.Config())
	}
	if got := r.Bindings().Chords("new_tab"); len(got) != 1 || got[0].String() != "ctrl+alt+t" {
		t.Fatalf("reloaded new_tab = %v", got)
	}
	if got := r.Bindings().Chords("search"); len(got) != 0 {
		t.Fatalf("reloaded search = %v, want unbound", got)
	}
	changed, err = r.Poll()
	if changed || err != nil {
		t.Fatalf("second Poll = %v, %v", changed, err)
	}
}

func TestReloaderInvalidEditKeepsLastGood(t *testing.T) {
	r, path := newTestReloader(t, `{"theme":"tokyo-night","keybindings":{"new_tab":"ctrl+alt+t"}}`)
	good := r.Config()

	for _, bad := range []string{
		`{"theme":`,                                     // syntax
		`{"theme":"no-such-theme"}`,                     // unknown theme
		`{"font_size":"big"}`,                           // wrong type
		`{"keybinding":{"new_tab":"ctrl+alt+t"}}`,       // unknown field (typo)
		`{"keybindings":{"new_tab":"ctrl+shift+f"}}`,    // conflict with search
		`{"keybindings":{"explode":"ctrl+e"}}`,          // unknown action
		`{"theme":"minecraft"} {"theme":"tokyo-night"}`, // trailing data
		``, // empty file
	} {
		writeConfig(t, path, bad)
		changed, err := r.Poll()
		if changed || err == nil {
			t.Fatalf("Poll(%q) = %v, %v; want error, no change", bad, changed, err)
		}
		if r.Config() != good {
			t.Fatalf("Poll(%q) replaced the last good config", bad)
		}
		if got := r.Bindings().Chords("new_tab"); len(got) != 1 || got[0].String() != "ctrl+alt+t" {
			t.Fatalf("Poll(%q) changed bindings: %v", bad, got)
		}
		// The same bad file is not reported again on the next poll.
		changed, err = r.Poll()
		if changed || err != nil {
			t.Fatalf("second Poll(%q) = %v, %v; want quiet", bad, changed, err)
		}
	}

	// Fixing the file is picked up.
	writeConfig(t, path, `{"theme":"minecraft"}`)
	changed, err := r.Poll()
	if err != nil || !changed || r.Config().Theme != "minecraft" {
		t.Fatalf("Poll after fix = %v, %v, theme %q", changed, err, r.Config().Theme)
	}
}

func TestReloaderDeletedAndRecreated(t *testing.T) {
	r, path := newTestReloader(t, `{"theme":"tokyo-night"}`)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	changed, err := r.Poll()
	if changed || !errors.Is(err, ErrConfigDeleted) {
		t.Fatalf("Poll after delete = %v, %v", changed, err)
	}
	if r.Config().Theme != "tokyo-night" {
		t.Fatal("deletion dropped the last good config")
	}
	changed, err = r.Poll()
	if changed || err != nil {
		t.Fatalf("second Poll after delete = %v, %v; want quiet", changed, err)
	}
	writeConfig(t, path, `{"theme":"minecraft"}`)
	changed, err = r.Poll()
	if err != nil || !changed || r.Config().Theme != "minecraft" {
		t.Fatalf("Poll after recreate = %v, %v, theme %q", changed, err, r.Config().Theme)
	}
}

func TestReloaderAppSaveIsNotAnExternalEdit(t *testing.T) {
	r, _ := newTestReloader(t, `{"theme":"tokyo-night"}`)
	cfg := r.Config()
	cfg.Theme = "minecraft"
	cfg.Keybindings = map[string]string{"new_tab": "ctrl+alt+t"}
	if err := r.Save(cfg); err != nil {
		t.Fatal(err)
	}
	changed, err := r.Poll()
	if changed || err != nil {
		t.Fatalf("Poll after own Save = %v, %v", changed, err)
	}
	if got := r.Bindings().Chords("new_tab"); len(got) != 1 || got[0].String() != "ctrl+alt+t" {
		t.Fatalf("bindings after own Save = %v", got)
	}

	// A direct config.Save followed by MarkSaved is also ignored.
	cfg.Theme = "tokyo-night"
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := r.MarkSaved(cfg); err != nil {
		t.Fatal(err)
	}
	changed, err = r.Poll()
	if changed || err != nil {
		t.Fatalf("Poll after Save+MarkSaved = %v, %v", changed, err)
	}
}

func TestReloaderStartsWithInvalidBindings(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, path, `{"keybindings":{"new_tab":"ctrl+shift+f"}}`)
	r, err := NewReloader(Load())
	if err == nil {
		t.Fatal("expected error for conflicting initial bindings")
	}
	if r == nil {
		t.Fatal("Reloader must still be usable")
	}
	if got := r.Bindings().Chords("new_tab"); len(got) != 1 || got[0].String() != "ctrl+shift+t" {
		t.Fatalf("fallback bindings = %v, want defaults", got)
	}
	// Fixing the file recovers through Poll.
	writeConfig(t, path, `{"keybindings":{"new_tab":"ctrl+alt+t"}}`)
	changed, err := r.Poll()
	if err != nil || !changed {
		t.Fatalf("Poll after fix = %v, %v", changed, err)
	}
	if got := r.Bindings().Chords("new_tab"); len(got) != 1 || got[0].String() != "ctrl+alt+t" {
		t.Fatalf("recovered bindings = %v", got)
	}
}
