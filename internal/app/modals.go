package app

import (
	"fmt"
	"net/url"
	"regexp"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/platform"
	"github.com/Kouroxsh/Terrat/internal/render"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

var urlRegex = regexp.MustCompile(`https?://[^\s<>"'()]+`)

func openURL(urlStr string) {
	parsed, err := url.ParseRequestURI(urlStr)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return
	}
	_ = platform.OpenURL(parsed.String())
}

func drainChannel(ch chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func findSearchMatches(term *terminal.Terminal, query string) []render.SearchMatch {
	if query == "" || term == nil {
		return nil
	}
	var matches []render.SearchMatch
	for _, m := range term.FindMatches(query) {
		matches = append(matches, render.SearchMatch{
			Row:      m.AbsRow,
			StartCol: m.StartCol,
			EndCol:   m.EndCol,
		})
	}
	return matches
}

func getSettingsItems(appConfig *config.Config, isSearchOpen bool) []render.PrefOption {
	themeDisplay := appConfig.Theme
	switch appConfig.Theme {
	case "auto":
		themeDisplay = "Auto"
	case "terrat":
		themeDisplay = "Terrat"
	case "terrat-light":
		themeDisplay = "Terrat Light"
	case "tokyo-night":
		themeDisplay = "Tokyo Night"
	case "catppuccin-mocha":
		themeDisplay = "Catppuccin"
	case "minecraft":
		themeDisplay = "Minecraft"
	case "tokyo-day":
		themeDisplay = "Tokyo Day"
	case "solarized-light":
		themeDisplay = "Solarized"
	}

	return []render.PrefOption{
		{ID: "rewind", Label: "Rewind (stores visible text)", IsToggle: true, Enabled: appConfig.Rewind},
		{ID: "layout", Label: "Restore tabs and panes", IsToggle: true, Enabled: appConfig.RestoreLayout},
		{ID: "confirm_prod", Label: "Confirm multiline prod paste", IsToggle: true, Enabled: appConfig.ConfirmProdPaste},
		{
			ID:       "diagnostics",
			Label:    "Command diagnostics",
			IsToggle: true,
			Enabled:  appConfig.Diagnostics,
		},
		{
			ID:       "ghost_text",
			Label:    "Inline suggestions",
			IsToggle: true,
			Enabled:  appConfig.GhostText,
		},
		{
			ID:       "sanitize_paste",
			Label:    "Clean pasted text",
			IsToggle: true,
			Enabled:  appConfig.SanitizePaste,
		},
		{
			ID:       "search",
			Label:    "Find in scrollback",
			IsToggle: true,
			Enabled:  isSearchOpen,
		},
		{
			ID:    "theme",
			Label: "Color theme",
			Value: themeDisplay,
		},
		{
			ID:    "font_size",
			Label: "Font size",
			Value: fmt.Sprintf("%.0fpt", appConfig.FontSize),
		},
		{
			ID:    "opacity",
			Label: "Window opacity",
			Value: fmt.Sprintf("%d%%", int(appConfig.Opacity*100)),
		},
	}
}
