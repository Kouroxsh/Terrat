package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseChord(t *testing.T) {
	tests := []struct {
		in      string
		want    Chord
		wantStr string
	}{
		{"ctrl+shift+t", Chord{Ctrl: true, Shift: true, Key: "t"}, "ctrl+shift+t"},
		{"Ctrl+Shift+T", Chord{Ctrl: true, Shift: true, Key: "t"}, "ctrl+shift+t"},
		{"control+alt+delete", Chord{Ctrl: true, Alt: true, Key: "delete"}, "ctrl+alt+delete"},
		{"alt+1", Chord{Alt: true, Key: "1"}, "alt+1"},
		{"shift+insert", Chord{Shift: true, Key: "insert"}, "shift+insert"},
		{"ctrl+tab", Chord{Ctrl: true, Key: "tab"}, "ctrl+tab"},
		{"ctrl+comma", Chord{Ctrl: true, Key: ","}, "ctrl+comma"},
		{"ctrl+,", Chord{Ctrl: true, Key: ","}, "ctrl+comma"},
		{"ctrl+<", Chord{Ctrl: true, Shift: true, Key: ","}, "ctrl+shift+comma"},
		{"ctrl+shift+comma", Chord{Ctrl: true, Shift: true, Key: ","}, "ctrl+shift+comma"},
		{"ctrl+=", Chord{Ctrl: true, Key: "="}, "ctrl+="},
		{"ctrl+equal", Chord{Ctrl: true, Key: "="}, "ctrl+="},
		{"ctrl++", Chord{Ctrl: true, Shift: true, Key: "="}, "ctrl+shift+="},
		{"ctrl+plus", Chord{Ctrl: true, Shift: true, Key: "="}, "ctrl+shift+="},
		{"ctrl+shift+=", Chord{Ctrl: true, Shift: true, Key: "="}, "ctrl+shift+="},
		{"ctrl+_", Chord{Ctrl: true, Shift: true, Key: "-"}, "ctrl+shift+-"},
		{"ctrl+shift+minus", Chord{Ctrl: true, Shift: true, Key: "-"}, "ctrl+shift+-"},
		{"alt+!", Chord{Alt: true, Shift: true, Key: "1"}, "alt+shift+1"},
		{"super+t", Chord{Super: true, Key: "t"}, "super+t"},
		{"cmd+shift+p", Chord{Super: true, Shift: true, Key: "p"}, "shift+super+p"},
		{"f5", Chord{Key: "f5"}, "f5"},
		{"ctrl+f12", Chord{Ctrl: true, Key: "f12"}, "ctrl+f12"},
		{"ctrl+shift+pageup", Chord{Ctrl: true, Shift: true, Key: "pageup"}, "ctrl+shift+pageup"},
		{"ctrl+pgdn", Chord{Ctrl: true, Key: "pagedown"}, "ctrl+pagedown"},
		{"esc", Chord{Key: "escape"}, "escape"},
		{"ctrl+space", Chord{Ctrl: true, Key: "space"}, "ctrl+space"},
		{"ctrl+;", Chord{Ctrl: true, Key: ";"}, "ctrl+semicolon"},
		{"ctrl+\\", Chord{Ctrl: true, Key: "\\"}, "ctrl+backslash"},
		{"ctrl+kp_add", Chord{Ctrl: true, Key: "kp_add"}, "ctrl+kp_add"},
		{"  ctrl + shift + t  ", Chord{Ctrl: true, Shift: true, Key: "t"}, "ctrl+shift+t"},
	}
	for _, tc := range tests {
		got, err := ParseChord(tc.in)
		if err != nil {
			t.Errorf("ParseChord(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseChord(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
		if got.String() != tc.wantStr {
			t.Errorf("ParseChord(%q).String() = %q, want %q", tc.in, got.String(), tc.wantStr)
		}
		roundTrip, err := ParseChord(got.String())
		if err != nil || roundTrip != got {
			t.Errorf("ParseChord(%q) does not round-trip: %v %+v", tc.in, err, roundTrip)
		}
	}
}

func TestParseChordErrors(t *testing.T) {
	for _, in := range []string{
		"", "  ", "ctrl", "ctrl+shift", "ctrl+", "+t", "ctrl++t",
		"ctrl+ctrl+t", "hyper+t", "ctrl+banana", "t+ctrl", "ctrl+f25",
		"ctrl+shift+shift+t",
	} {
		if _, err := ParseChord(in); err == nil {
			t.Errorf("ParseChord(%q) succeeded, want error", in)
		}
	}
}

func TestDefaultsPreservedWhenAbsent(t *testing.T) {
	bindings, warnings, err := ResolveBindings(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	want := map[string][]string{
		"new_tab":            {"ctrl+shift+t"},
		"close_pane":         {"ctrl+shift+w"},
		"split_vertical":     {"ctrl+shift+e"},
		"split_horizontal":   {"ctrl+shift+o"},
		"focus_left":         {"ctrl+shift+left"},
		"focus_right":        {"ctrl+shift+right"},
		"focus_up":           {"ctrl+shift+up"},
		"focus_down":         {"ctrl+shift+down"},
		"next_tab":           {"ctrl+tab", "ctrl+pagedown", "ctrl+shift+pagedown"},
		"prev_tab":           {"ctrl+shift+tab", "ctrl+pageup", "ctrl+shift+pageup"},
		"switch_tab_1":       {"alt+1"},
		"switch_tab_9":       {"alt+9"},
		"search":             {"ctrl+shift+f"},
		"preferences":        {"ctrl+comma", "ctrl+shift+p"},
		"copy":               {"ctrl+shift+c"},
		"paste":              {"ctrl+shift+v", "shift+insert"},
		"select_all":         {"ctrl+shift+a"},
		"zoom_in":            {"ctrl+=", "ctrl+shift+="},
		"zoom_out":           {"ctrl+-", "ctrl+shift+-"},
		"zoom_reset":         {"ctrl+0"},
		"scroll_up":          {"shift+pageup"},
		"scroll_down":        {"shift+pagedown"},
		"scroll_top":         {"shift+home"},
		"scroll_bottom":      {"shift+end"},
		"toggle_diagnostics": {"ctrl+shift+d"},
		"rewind_toggle":      {"ctrl+shift+delete"},
		"rewind_review":      {"ctrl+shift+r"},
		"rewind_review_all":  {"ctrl+shift+g"},
		"copy_last_output":   {"ctrl+shift+y"},
		// Pane/tab management defaults are the chords these operations
		// had when they were hardcoded in the app layer.
		"zoom_pane":             {"ctrl+shift+z"},
		"reopen_tab":            {"ctrl+shift+u"},
		"break_pane":            {"ctrl+shift+b"},
		"join_tab":              {"ctrl+shift+j"},
		"equalize_panes":        {"ctrl+shift+l"},
		"flip_split":            {"ctrl+shift+q"},
		"rotate_panes_forward":  {"ctrl+shift+n"},
		"rotate_panes_backward": {"ctrl+shift+m"},
		"swap_pane_next":        {"ctrl+shift+s"},
		"move_tab_left":         {"ctrl+shift+comma"},
		"move_tab_right":        {"ctrl+shift+."},
		"resize_pane_left":      {"ctrl+alt+left"},
		"resize_pane_right":     {"ctrl+alt+right"},
		"resize_pane_up":        {"ctrl+alt+up"},
		"resize_pane_down":      {"ctrl+alt+down"},
		"swap_pane_left":        {"ctrl+alt+shift+left"},
		"swap_pane_right":       {"ctrl+alt+shift+right"},
		"swap_pane_up":          {"ctrl+alt+shift+up"},
		"swap_pane_down":        {"ctrl+alt+shift+down"},
	}
	if len(Actions()) != len(want)+7 { // switch_tab_2..8 not listed above
		t.Fatalf("registry has %d actions, test covers %d", len(Actions()), len(want)+7)
	}
	for action, chords := range want {
		got := bindings.Chords(action)
		if len(got) != len(chords) {
			t.Errorf("%s: got %v, want %v", action, got, chords)
			continue
		}
		for i, chord := range chords {
			if got[i].String() != chord {
				t.Errorf("%s[%d] = %s, want %s", action, i, got[i], chord)
			}
			if owner, ok := bindings.ActionFor(got[i]); !ok || owner != action {
				t.Errorf("ActionFor(%s) = %q,%v, want %s", got[i], owner, ok, action)
			}
		}
	}
}

func TestPartialOverrideKeepsOtherDefaults(t *testing.T) {
	bindings, _, err := ResolveBindings(map[string]string{"new_tab": "ctrl+alt+t"})
	if err != nil {
		t.Fatal(err)
	}
	if got := bindings.Chords("new_tab"); len(got) != 1 || got[0].String() != "ctrl+alt+t" {
		t.Fatalf("new_tab = %v", got)
	}
	if _, ok := bindings.ActionFor(Chord{Ctrl: true, Shift: true, Key: "t"}); ok {
		t.Fatal("old new_tab chord still bound after override")
	}
	if got := bindings.Chords("search"); len(got) != 1 || got[0].String() != "ctrl+shift+f" {
		t.Fatalf("unmentioned search lost its default: %v", got)
	}
	// An override replaces all defaults of its action, not just the first.
	bindings, _, err = ResolveBindings(map[string]string{"paste": "ctrl+alt+v"})
	if err != nil {
		t.Fatal(err)
	}
	if got := bindings.Chords("paste"); len(got) != 1 {
		t.Fatalf("paste = %v, want only the override", got)
	}
	// Several chords may be listed with ';'.
	bindings, _, err = ResolveBindings(map[string]string{"paste": "ctrl+alt+v; shift+insert"})
	if err != nil {
		t.Fatal(err)
	}
	if got := bindings.Chords("paste"); len(got) != 2 {
		t.Fatalf("paste = %v, want two chords", got)
	}
}

func TestUnbind(t *testing.T) {
	for _, value := range []string{"none", "", " NONE "} {
		bindings, _, err := ResolveBindings(map[string]string{"search": value})
		if err != nil {
			t.Fatalf("unbind %q: %v", value, err)
		}
		if got := bindings.Chords("search"); len(got) != 0 {
			t.Fatalf("unbind %q: search still bound to %v", value, got)
		}
		if _, ok := bindings.ActionFor(Chord{Ctrl: true, Shift: true, Key: "f"}); ok {
			t.Fatalf("unbind %q: chord still resolves", value)
		}
	}
	// Unbinding frees the chord for another action.
	bindings, _, err := ResolveBindings(map[string]string{
		"search":  "none",
		"new_tab": "ctrl+shift+f",
	})
	if err != nil {
		t.Fatal(err)
	}
	if owner, _ := bindings.ActionFor(Chord{Ctrl: true, Shift: true, Key: "f"}); owner != "new_tab" {
		t.Fatalf("freed chord owner = %q", owner)
	}
	if _, _, err := ResolveBindings(map[string]string{"search": "none;ctrl+f"}); err == nil {
		t.Fatal("mixing none with a chord should fail")
	}
}

func TestBindingConflicts(t *testing.T) {
	tests := []struct {
		name      string
		overrides map[string]string
		wantInErr string
	}{
		{
			"against unmoved default",
			map[string]string{"new_tab": "ctrl+shift+f"},
			"search",
		},
		{
			"two overrides",
			map[string]string{"new_tab": "ctrl+alt+t", "search": "ctrl+alt+t"},
			"ctrl+alt+t",
		},
		{
			"shift-symbol spelling of a default",
			map[string]string{"new_tab": "ctrl++"},
			"zoom_in",
		},
		{
			"uppercase spelling of a default",
			map[string]string{"search": "ctrl+T"},
			"new_tab",
		},
		{
			"pane op against unmoved default",
			map[string]string{"zoom_pane": "ctrl+shift+t"},
			"new_tab",
		},
		{
			"default against unmoved pane op",
			map[string]string{"new_tab": "ctrl+shift+z"},
			"zoom_pane",
		},
		{
			// ctrl+shift+comma belonged to preferences before
			// move_tab_left existed; it is move_tab_left's now.
			"preferences reclaiming move_tab_left chord",
			map[string]string{"preferences": "ctrl+shift+comma"},
			"move_tab_left",
		},
		{
			"resize against focus arrow default",
			map[string]string{"resize_pane_left": "ctrl+shift+left"},
			"focus_left",
		},
		{
			"unknown action",
			map[string]string{"explode": "ctrl+e"},
			"unknown action",
		},
		{
			"bad chord",
			map[string]string{"search": "ctrl+banana"},
			"search",
		},
	}
	for _, tc := range tests {
		_, _, err := ResolveBindings(tc.overrides)
		if err == nil {
			t.Errorf("%s: ResolveBindings succeeded, want conflict", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.wantInErr) {
			t.Errorf("%s: error %q does not mention %q", tc.name, err, tc.wantInErr)
		}
	}
	// Moving both sides of a swap is fine.
	if _, _, err := ResolveBindings(map[string]string{
		"new_tab": "ctrl+shift+f",
		"search":  "ctrl+shift+t",
	}); err != nil {
		t.Fatalf("swap should resolve: %v", err)
	}
}

func TestPaneOpOverrideAndUnbind(t *testing.T) {
	bindings, _, err := ResolveBindings(map[string]string{
		"zoom_pane":     "ctrl+alt+z",
		"move_tab_left": "none",
		// Unbinding frees ctrl+shift+comma, so preferences may take
		// its old chord back.
		"preferences": "ctrl+comma;ctrl+shift+comma;ctrl+shift+p",
	})
	if err != nil {
		t.Fatal(err)
	}
	if owner, ok := bindings.ActionFor(Chord{Ctrl: true, Alt: true, Key: "z"}); !ok || owner != "zoom_pane" {
		t.Fatalf("rebound zoom_pane owner = %q,%v", owner, ok)
	}
	if _, ok := bindings.ActionFor(Chord{Ctrl: true, Shift: true, Key: "z"}); ok {
		t.Fatal("old zoom_pane chord still bound after override")
	}
	if got := bindings.Chords("move_tab_left"); len(got) != 0 {
		t.Fatalf("move_tab_left still bound to %v after unbind", got)
	}
	if owner, _ := bindings.ActionFor(Chord{Ctrl: true, Shift: true, Key: ","}); owner != "preferences" {
		t.Fatalf("freed comma chord owner = %q, want preferences", owner)
	}
}

func TestSuperChordResolvesWithoutWarning(t *testing.T) {
	bindings, warnings, err := ResolveBindings(map[string]string{"new_tab": "super+t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if owner, ok := bindings.ActionFor(Chord{Super: true, Key: "t"}); !ok || owner != "new_tab" {
		t.Fatalf("super chord owner = %q,%v", owner, ok)
	}
	warnings, err = ValidateKeybindings(map[string]string{"new_tab": "super+t"})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("ValidateKeybindings = %v, %v", warnings, err)
	}
}

func TestKeybindingsRoundTripThroughSaveAndLoad(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"theme":"tokyo-night","keybindings":{"new_tab":"ctrl+alt+t","search":"none"}}`)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	cfg := Load()
	if cfg.Keybindings["new_tab"] != "ctrl+alt+t" || cfg.Keybindings["search"] != "none" {
		t.Fatalf("loaded keybindings = %v", cfg.Keybindings)
	}
	cfg.Theme = "minecraft"
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	reloaded := Load()
	if reloaded.Keybindings["new_tab"] != "ctrl+alt+t" || reloaded.Keybindings["search"] != "none" {
		t.Fatalf("keybindings lost across Save: %v", reloaded.Keybindings)
	}

	// Invalid bindings are kept verbatim so Save does not eat the user's
	// edit, but they do not resolve.
	if err := os.WriteFile(path, []byte(`{"keybindings":{"new_tab":"ctrl+shift+f"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	cfg = Load()
	if cfg.Keybindings["new_tab"] != "ctrl+shift+f" {
		t.Fatalf("invalid keybindings dropped on Load: %v", cfg.Keybindings)
	}
	if _, _, err := ResolveBindings(cfg.Keybindings); err == nil {
		t.Fatal("conflicting bindings resolved")
	}
}
