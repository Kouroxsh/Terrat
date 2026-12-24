package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

type HostStyle struct {
	Environment string `json:"environment"`
	Color       string `json:"color,omitempty"`
}
type Config struct {
	Rewind        bool `json:"rewind"`
	RestoreLayout bool `json:"restore_layout"`
	// RestoreScrollback additionally persists pane scrollback text in
	// the session state. It is separate from RestoreLayout (which only
	// restores tabs, panes and working directories) and off by default:
	// scrollback is terminal output, and storing it is its own opt-in.
	RestoreScrollback bool `json:"restore_scrollback"`
	// Rewind retention limits; zero means the built-in default
	// (5000 entries, 64 MiB, 30 days). Bookmarks are exempt.
	RewindMaxEntries int                  `json:"rewind_max_entries,omitempty"`
	RewindMaxBytes   int64                `json:"rewind_max_bytes,omitempty"`
	RewindMaxAgeDays int                  `json:"rewind_max_age_days,omitempty"`
	ConfirmProdPaste bool                 `json:"confirm_prod_paste"`
	SSHHosts         map[string]HostStyle `json:"ssh_hosts,omitempty"`

	Shell          string  `json:"shell"`
	DefaultShell   string  `json:"default_shell,omitempty"`
	Theme          string  `json:"theme"`
	FontSize       float64 `json:"font_size"`
	Opacity        float64 `json:"opacity"`
	GhostText      bool    `json:"ghost_text"`
	Diagnostics    bool    `json:"diagnostics"`
	SanitizePaste  bool    `json:"sanitize_paste"`
	BracketedPaste bool    `json:"bracketed_paste"`
	// Welcomed is set once the first-run welcome has been completed.
	Welcomed bool `json:"welcomed"`
	// Keybindings overrides default shortcuts, action name to chord.
	// See keybindings.go. Kept verbatim even when invalid so a Save does
	// not silently drop what the user wrote; ResolveBindings judges it.
	Keybindings map[string]string `json:"keybindings,omitempty"`

	path string
}

// Path returns the file this config was loaded from or will be saved to,
// or "" if it has not been associated with one yet.
func (c *Config) Path() string {
	if c == nil {
		return ""
	}
	return c.path
}

func DefaultConfig() *Config {
	return &Config{
		Rewind:           false,
		ConfirmProdPaste: true,
		Shell:            "",
		Theme:            "auto",
		FontSize:         13.0,
		Opacity:          0.95,
		GhostText:        true,
		Diagnostics:      true,
		SanitizePaste:    true,
		BracketedPaste:   true,
	}
}

func ConfigPath() (string, error) {
	exe, _ := os.Executable()
	configDir, _ := os.UserConfigDir()
	return configPath(exe, os.Getenv("XDG_CONFIG_HOME"), configDir)
}

func configPath(executable, xdgConfigHome, userConfigDir string) (string, error) {
	if executable != "" {
		portableCfg := filepath.Join(filepath.Dir(executable), "config.json")
		if fi, err := os.Stat(portableCfg); err == nil && !fi.IsDir() {
			if f, err := os.Open(portableCfg); err == nil {
				_ = f.Close()
				return portableCfg, nil
			}
		}
	}
	if xdgConfigHome != "" {
		if filepath.IsAbs(xdgConfigHome) {
			return filepath.Join(xdgConfigHome, "terrat", "config.json"), nil
		}
		fmt.Fprintf(os.Stderr, "terrat: ignoring relative XDG_CONFIG_HOME %q (must be absolute)\n", xdgConfigHome)
	}
	if userConfigDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		userConfigDir = filepath.Join(home, ".config")
	}
	return filepath.Join(userConfigDir, "terrat", "config.json"), nil
}

func backupCorruptConfig(path string) {
	bak := path + ".bak"
	if err := os.Rename(path, bak); err != nil {
		fmt.Fprintf(os.Stderr, "terrat: config %s is corrupt and could not be backed up: %v\n", path, err)
		return
	}
	fmt.Fprintf(os.Stderr, "terrat: config %s is corrupt; backed up to %s, using defaults\n", path, bak)
}

func Load() *Config {
	path, err := ConfigPath()
	if err != nil {
		return DefaultConfig()
	}

	cfg := DefaultConfig()
	cfg.path = path

	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "terrat: cannot read config %s: %v; using defaults\n", path, err)
		}
		return cfg
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		backupCorruptConfig(path)
		return cfg
	}
	for key, target := range map[string]any{"rewind": &cfg.Rewind, "restore_layout": &cfg.RestoreLayout, "restore_scrollback": &cfg.RestoreScrollback, "rewind_max_entries": &cfg.RewindMaxEntries, "rewind_max_bytes": &cfg.RewindMaxBytes, "rewind_max_age_days": &cfg.RewindMaxAgeDays, "confirm_prod_paste": &cfg.ConfirmProdPaste, "ssh_hosts": &cfg.SSHHosts} {
		if v, ok := raw[key]; ok {
			_ = json.Unmarshal(v, target)
		}
	}
	var str string
	var num float64
	var boolean bool
	if v, ok := raw["shell"]; ok {
		if json.Unmarshal(v, &str) == nil {
			cfg.Shell = str
		}
	}
	if v, ok := raw["default_shell"]; ok {
		if json.Unmarshal(v, &str) == nil {
			cfg.DefaultShell = str
		}
	}
	if v, ok := raw["theme"]; ok {
		if json.Unmarshal(v, &str) == nil {
			cfg.Theme = str
		}
	}
	if v, ok := raw["font_size"]; ok {
		if json.Unmarshal(v, &num) == nil {
			cfg.FontSize = num
		}
	}
	if v, ok := raw["opacity"]; ok {
		if json.Unmarshal(v, &num) == nil {
			cfg.Opacity = num
		}
	}
	if v, ok := raw["ghost_text"]; ok {
		if json.Unmarshal(v, &boolean) == nil {
			cfg.GhostText = boolean
		}
	}
	if v, ok := raw["diagnostics"]; ok {
		if json.Unmarshal(v, &boolean) == nil {
			cfg.Diagnostics = boolean
		}
	}
	if v, ok := raw["sanitize_paste"]; ok {
		if json.Unmarshal(v, &boolean) == nil {
			cfg.SanitizePaste = boolean
		}
	}
	if v, ok := raw["bracketed_paste"]; ok {
		if json.Unmarshal(v, &boolean) == nil {
			cfg.BracketedPaste = boolean
		}
	}
	if v, ok := raw["welcomed"]; ok {
		if json.Unmarshal(v, &boolean) == nil {
			cfg.Welcomed = boolean
		}
	}
	if v, ok := raw["keybindings"]; ok {
		var bindings map[string]string
		if err := json.Unmarshal(v, &bindings); err != nil {
			fmt.Fprintf(os.Stderr, "terrat: ignoring keybindings in %s: %v\n", path, err)
		} else {
			cfg.Keybindings = bindings
			if warnings, err := ValidateKeybindings(bindings); err != nil {
				fmt.Fprintf(os.Stderr, "terrat: invalid keybindings in %s: %v\n", path, err)
			} else {
				for _, warning := range warnings {
					fmt.Fprintf(os.Stderr, "terrat: %s\n", warning)
				}
			}
		}
	}

	if cfg.Shell == "" && cfg.DefaultShell != "" {
		cfg.Shell = cfg.DefaultShell
	}
	cfg.DefaultShell = ""

	if cfg.Theme == "" {
		cfg.Theme = "auto"
	}

	if !terminal.IsValidThemePreference(cfg.Theme) {
		fmt.Fprintf(os.Stderr, "terrat: unknown theme %q, falling back to \"auto\"\n", cfg.Theme)
		cfg.Theme = "auto"
	}
	if cfg.FontSize < 7.0 || cfg.FontSize > 36.0 {
		cfg.FontSize = 13.0
	}
	if cfg.Opacity < 0.2 || cfg.Opacity > 1.0 {
		cfg.Opacity = 0.95
	}
	if cfg.RewindMaxEntries < 0 || cfg.RewindMaxBytes < 0 || cfg.RewindMaxAgeDays < 0 {
		fmt.Fprintf(os.Stderr, "terrat: negative rewind retention limit in %s, using defaults\n", path)
		if cfg.RewindMaxEntries < 0 {
			cfg.RewindMaxEntries = 0
		}
		if cfg.RewindMaxBytes < 0 {
			cfg.RewindMaxBytes = 0
		}
		if cfg.RewindMaxAgeDays < 0 {
			cfg.RewindMaxAgeDays = 0
		}
	}

	return cfg
}

func Save(cfg *Config) error {
	path := cfg.path
	if path == "" {
		var err error
		path, err = ConfigPath()
		if err != nil {
			return err
		}
	}

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
