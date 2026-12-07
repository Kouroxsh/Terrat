package terminal

import "testing"

func TestThemeResolution(t *testing.T) {
	if th := ResolveTheme("tokyo-night", false); th.ID != "tokyo-night" {
		t.Fatalf("expected tokyo-night, got %s", th.ID)
	}
	if th := ResolveTheme("catppuccin-mocha", false); th.ID != "catppuccin-mocha" {
		t.Fatalf("expected catppuccin-mocha, got %s", th.ID)
	}
	if th := ResolveTheme("minecraft", false); th.ID != "minecraft" {
		t.Fatalf("expected minecraft, got %s", th.ID)
	}
	if th := ResolveTheme("tokyo-day", true); th.ID != "tokyo-day" {
		t.Fatalf("expected tokyo-day, got %s", th.ID)
	}
	if th := ResolveTheme("solarized-light", true); th.ID != "solarized-light" {
		t.Fatalf("expected solarized-light, got %s", th.ID)
	}

	if th := ResolveTheme("terrat", false); th.ID != "terrat" {
		t.Fatalf("expected terrat, got %s", th.ID)
	}
	if th := ResolveTheme("terrat-light", true); th.ID != "terrat-light" {
		t.Fatalf("expected terrat-light, got %s", th.ID)
	}

	if th := ResolveTheme("auto", true); th.ID != "terrat" {
		t.Fatalf("expected auto dark to resolve to terrat, got %s", th.ID)
	}
	if th := ResolveTheme("auto", false); th.ID != "terrat-light" {
		t.Fatalf("expected auto light to resolve to terrat-light, got %s", th.ID)
	}
	if th := ResolveTheme("", true); th.ID != "terrat" {
		t.Fatalf("expected empty pref to resolve to terrat on dark, got %s", th.ID)
	}
}

func TestTerminalSetTheme(t *testing.T) {
	term := New(80, 24)
	if term.Theme().ID != "terrat" {
		t.Fatalf("expected default terrat, got %s", term.Theme().ID)
	}

	term.SetTheme(ThemeCatppuccinMocha)
	if term.Theme().ID != "catppuccin-mocha" {
		t.Fatalf("expected catppuccin-mocha, got %s", term.Theme().ID)
	}

	term.SetTheme(ThemeMinecraft)
	if term.Theme().ID != "minecraft" {
		t.Fatalf("expected minecraft, got %s", term.Theme().ID)
	}

	term.SetTheme(ThemeTokyoDay)
	if term.Theme().ID != "tokyo-day" {
		t.Fatalf("expected tokyo-day, got %s", term.Theme().ID)
	}
}

func TestClearWithLightTheme(t *testing.T) {
	term := New(80, 24)
	term.SetTheme(ThemeTokyoDay)

	_, _ = term.Write([]byte("terrat@terrat: ~/Documents/Terrat$ clear\r\n"))
	_, _ = term.Write([]byte("\x1b[H\x1b[2J\x1b[3J"))

	for y := 0; y < 24; y++ {
		for x := 0; x < 80; x++ {
			cell := term.GetCell(x, y)
			if cell.BG != ColorDefaultBG {
				t.Fatalf("cell (%d, %d) has non-default BG: 0x%08x (expected ColorDefaultBG)", x, y, cell.BG)
			}
		}
	}
}
