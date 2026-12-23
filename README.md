<h1 align="center">Terrat</h1>

<p align="center">
  <b>A Linux terminal with opt-in screen history, SSH labels and command suggestions.</b>
  <br>
  <sub>Pure Go, no CGO.</sub>
</p>

<p align="center">
  <a href="https://github.com/Kouroxsh/Terrat/releases/latest"><img src="https://img.shields.io/github/v/release/Kouroxsh/Terrat" alt="Latest release"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/Kouroxsh/Terrat" alt="Go version">
  <img src="https://img.shields.io/badge/platform-Linux%20(X11%20%2F%20XWayland)-blue" alt="Platform: Linux, X11 or XWayland">
  <a href="LICENSE"><img src="https://img.shields.io/github/license/Kouroxsh/Terrat" alt="License"></a>
</p>

<p align="center">
  <img src="assets/demo.gif" alt="Terrat in action: ghost text, typo fixes, Persian and Arabic text, tabs" width="850">
</p>

Try it from source (needs Go 1.23+):

```bash
git clone https://github.com/Kouroxsh/Terrat.git && cd Terrat && make install
```

This installs `terrat` to `~/go/bin` with a desktop entry. Or grab a `.deb`, `.rpm`, Arch package or tarball from [Releases](https://github.com/Kouroxsh/Terrat/releases/latest). More options under [Install](#install).

---

## Why another terminal?

When you quit a full-screen program, the shell usually comes back and its last screen disappears. With Rewind enabled, Terrat lets you search recent screens and copy text from them. Try it with a disposable Vim buffer. Type a line, wait a moment, then exit with `:q!`. Search for the line in Rewind.

## What it does

### Rewind and compare

**Off by default.** Open Preferences with **Ctrl+,** and enable **Rewind (stores visible text)** before running the program. This preference also enables command output capture. It applies to all panes in this window and is saved for future launches.

Press **Ctrl+Shift+R** to inspect recent text screens in the current pane. Drag the timeline or use Left and Right to step through changes. Hold Shift to step ten at a time. Home and End jump to the first and last saved screen. The program continues running while you review a frozen timeline.

- Press `/` to search saved screens. Enter goes back to another matching screen and Shift+Enter goes forward. Esc finishes the search.
- Press D to pin the current screen, then step to another one. Removed lines start with `-` and additions with `+`. Press D again to leave comparison.
- Drag over lines and press C to copy them. With no selection, C copies the whole view. Use the wheel or Page Up and Page Down to scroll.
- Esc returns to the live session. Delete clears the pane's saved screens and command outputs. Normal shell history and scrollback have separate lifetimes.

#### What you can recover

Like [iTerm2 Instant Replay on macOS](https://iterm2.com/documentation-highlights.html#instant-replay), Rewind lets you step back through earlier terminal screens. Terrat runs on Linux (X11 or XWayland). It keeps **plain text** from the main and alternate screen and lets you search, copy lines and compare two samples. It does not preserve colors, cursor movement, exact formatting, process state or file contents outside the captured view.

Screens are sampled after output roughly every 65–80 ms during continuous redraws. Brief changes can be missed. Rewind cannot undo a command, restore a file or recover anything after the pane closes. Keep saving your work.

**Ctrl+Shift+Y** copies the last command output. **Ctrl+Shift+G** compares the last two outputs without rerunning anything. Use them at a fresh prompt. Shells emitting OSC 133 provide explicit command boundaries. For other local shells, Terrat estimates boundaries from Enter and the cursor row. Multiline prompts, resizing, redraws and missing trailing newlines can affect the result.

#### Privacy and memory

- When disabled, Rewind keeps neither screen samples nor the separate command output history. Ordinary scrollback, shell history, suggestions and the clipboard are separate.
- When enabled, **any visible text can be captured**, including tokens, SSH output and text already on screen. There is no automatic secret detection. Disable it before sensitive work.
- **Ctrl+Shift+Delete** turns Rewind off and discards its history across all panes in this window, including an open review. Other running windows are independent. In review, **Delete** clears only the current pane and leaves recording on. Visible text may be captured again.
- An erase-saved-lines request (`CSI 3 J`) discards the pane's previous snapshots and command outputs. Clearing the visible screen alone may leave history intact. Do not rely on `clear` for privacy.
- Terrat writes no Rewind text to disk. Removing history releases references without guaranteed memory zeroing. OS swap, crash dumps and copies made to the clipboard can retain data.
- Each pane retains up to 600 snapshots or 4 MiB of snapshot text, whichever comes first, plus up to two outputs of 1 MiB each. Larger outputs can be omitted. An open review can hold an earlier set of frames while new ones arrive. These limits exclude normal scrollback, rendering, diff data and allocator overhead. [CPU and memory measurements](benchmarks/README.md).

### SSH indicators

On Linux, Terrat checks the foreground process of each pane for a direct OpenSSH client. The tab and pane show the requested destination, including the user when supplied explicitly. Host names containing a separate `prod`, `staging` or `dev` component get distinct labels and colors. Other hosts use a blue SSH label. The optional multiline production paste prompt accepts Enter to confirm and Esc to cancel.

Use lowercase SSH destinations as keys in the `ssh_hosts` configuration object. For example, to mark the local alias `accounts` as production, add this field to config.json:

```json
{
 "ssh_hosts": {
  "accounts": { "environment": "prod", "color": "#ff786e" },
  "qa": { "environment": "staging" },
  "sandbox": { "environment": "dev" }
 }
}
```

This is a visual hint based on local process information. It cannot verify the server, resolve all SSH configuration, or follow nested connections inside a remote shell or multiplexer. Check the actual host before making changes.

### Restore the workspace

Enable **Restore tabs and panes** in Preferences (Ctrl+,). Terrat saves the current tab, split tree, focus and local working directories in a private `layout.json` beside the config every three seconds and on window close. The next normal launch starts fresh shells in that layout. Close the window while your panes are open to retain them. Missing directories fall back to the launch directory. Multiple windows share the last saved layout. Custom `-e` launches bypass this feature. Commands, SSH connections, terminal contents and running processes are never restored.

### Typo fixes and suggestions

Type `gti` and Terrat quietly offers `git`. Type `git puch` and it offers `git push`. It checks commands, subcommands, quotes, and separators (`&&`, `||`, `;`, `|`), and it will flag a command that probably wants `sudo` before you run it. File paths are left alone.

`Alt+Enter` applies the fix. `Ctrl+Shift+D` turns it off.

History and path suggestions come from your own shell history (`~/.bash_history` or `~/.zsh_history`). `Tab` or `Right Arrow` accepts one. Paths with spaces, quotes, and `~` complete correctly.

### Tabs

Every tab is its own PTY with its own shell. The tab title shows what's running (`bash`, `nvim`, `htop`), so you can tell them apart. Close the last tab and the window goes with it. Drag any edge to resize; the running program gets a `SIGWINCH` and redraws.

### Split panes

Split a tab into several shells: `Ctrl+Shift+E` puts a new pane beside the current one, `Ctrl+Shift+O` puts one below. The new shell starts in the same directory. Move between panes with `Ctrl+Shift+Arrow` or by clicking; the focused pane has a coloured frame. Each pane has its own scrollback and scrollbar, and the mouse wheel scrolls the pane under the pointer. `Ctrl+Shift+W` closes the focused pane; when the last one goes, so does the tab.

### Search the scrollback

`Ctrl+Shift+F` searches the whole scrollback, not just the visible screen. Matches are highlighted; `Enter` and `Shift+Enter` jump between them.

### Copy and paste

Double-click a word, triple-click a line, drag to select. `Ctrl+Shift+C` copies, `Ctrl+Shift+V` pastes, `Ctrl+Shift+A` selects everything. Middle-click pastes from the X11 primary selection, like it always has.

Paste is bracketed, so pasted text can't run commands on its own. With sanitizing on, escape sequences and bidirectional override characters are stripped from pastes. These are the tricks used for pastejacking and for hiding malicious text. The zero-width non-joiner (`U+200C`) is preserved, so Persian text pastes intact.

Large copies and pastes (around a megabyte) go through the X11 INCR protocol instead of being cut off.

### Character width

CJK characters and emoji take two cells. Combining marks and the ZWNJ take zero. The prompt doesn't shift after an emoji, and `vim` keeps the cursor where it should be.

### Themes

`Ctrl+,` or `Ctrl+Shift+P` opens Preferences: Terrat, Terrat Light, Tokyo Night, Catppuccin Mocha, Minecraft (with blocky titlebar buttons), Tokyo Day, and Solarized Light. Auto, the default, picks Terrat or Terrat Light to match your desktop when it can tell which one it uses.

### Mouse and keyboard

The scrollbar drags, and clicking the track jumps where you click. Dead keys and AltGr work on international layouts. On us-intl, `´` + `e` gives `é` and `AltGr` + `5` gives `€`. Font size is `Ctrl+=` / `Ctrl+-`, reset with `Ctrl+0`, or hold `Ctrl` and scroll. `Shift+PageUp` / `Shift+PageDown` scroll the viewport.

---

## Keyboard shortcuts

### Navigation & tabs
| Shortcut | Action |
| :--- | :--- |
| `Ctrl + Shift + T` | Open new tab |
| `Ctrl + Shift + W` | Close active pane (and the tab with its last pane) |
| `Ctrl + Tab` / `Ctrl + PageDown` | Switch to next tab |
| `Ctrl + Shift + Tab` / `Ctrl + PageUp` | Switch to previous tab |
| `Alt + 1` .. `Alt + 9` | Jump directly to tabs 1 through 9 |

### Panes
| Shortcut | Action |
| :--- | :--- |
| `Ctrl + Shift + E` | Split side by side |
| `Ctrl + Shift + O` | Split top and bottom |
| `Ctrl + Shift + Arrow` | Focus the pane in that direction |
| `Left Click` | Focus the clicked pane |

### Clipboard & selection
| Shortcut | Action |
| :--- | :--- |
| `Ctrl + Shift + C` *(or `Ctrl + C` with selection)* | Copy selected text to clipboard |
| `Ctrl + Shift + V` / `Shift + Insert` | Paste text from clipboard |
| `Ctrl + Shift + A` | Select entire terminal buffer |
| `Middle Click` | Paste from X11 `PRIMARY` selection |

### Diagnostics & search
| Shortcut | Action |
| :--- | :--- |
| `Alt + Enter` | Apply a command suggestion |
| `Ctrl + Shift + D` | Toggle command diagnostics |
| `Tab` / `Right Arrow` | Accept the completion suggestion |
| `Ctrl + Shift + R` | Rewind the active pane |
| `Ctrl + Shift + Delete` | Disable Rewind and clear it across this window |
| `Ctrl + Shift + Y` | Copy the last command output |
| `Ctrl + Shift + G` | Compare the last two command outputs |
| `Ctrl + Shift + F` | Toggle in-buffer search bar |
| `Enter` / `Shift + Enter` | Next / previous search match |
| `Esc` | Close search bar or preferences modal |
| `Ctrl + Left Click` | Open hovered URL in default browser |

### View & font zoom
| Shortcut | Action |
| :--- | :--- |
| `Ctrl + =` / `Ctrl + +` | Increase font size by 1pt |
| `Ctrl + -` / `Ctrl + _` | Decrease font size by 1pt |
| `Ctrl + 0` | Reset font size to default (13pt) |
| `Ctrl + Wheel Up / Down` | Zoom in / out with mouse wheel |
| `Shift + PageUp / PageDown` | Scroll terminal viewport up / down |
| `Ctrl + ,` / `Ctrl + Shift + P` | Open / close Preferences modal |

---

## Usage

```bash
terrat [flags] [-e command [args...]]
```

### Options
| Flag | Description | Default |
| :--- | :--- | :--- |
| `-v`, `-version` | Print version information and exit | `false` |
| `-title <string>` | Set initial window title | `TerraTerminal` |
| `-font-size <float>` | Override font size in points | *(config)* |
| `-theme <string>` | Color theme (`terrat`, `terrat-light`, `tokyo-night`, `catppuccin-mocha`, `minecraft`, `tokyo-day`, `solarized-light`) | *(config)* |
| `-shell <path>` | Override default shell binary (e.g. `bash`, `zsh`) | *(system)* |
| `-e <cmd...>` | Execute a custom command directly instead of the default shell | &mdash; |

### Examples
```bash
# Set the font size and theme
terrat -font-size 15 -theme catppuccin-mocha

# Run a command instead of a shell
terrat -e htop
terrat -e nvim /path/to/file
```

---

## Configuration

Settings are saved automatically to `$XDG_CONFIG_HOME/terrat/config.json`, usually `~/.config/terrat/config.json`. For a portable install, place `config.json` beside the executable; that file takes precedence over the user configuration.

Default settings:

```json
{
  "shell": "",
  "theme": "auto",
  "font_size": 13.0,
  "opacity": 0.95,
  "ghost_text": true,
  "diagnostics": true,
  "sanitize_paste": true,
  "rewind": false,
  "restore_layout": false,
  "confirm_prod_paste": true,
  "ssh_hosts": {},
  "bracketed_paste": true
}
```

---

## Install

### Packages

Grab the latest release — `.deb`, `.rpm`, `.pkg.tar.zst`, and `.tar.gz` for amd64 and arm64, plus plain binaries:

https://github.com/Kouroxsh/Terrat/releases/latest

Then install the one for your distro:

```bash
# Debian / Ubuntu
sudo apt install ./terrat_*.deb

# Fedora / openSUSE
sudo dnf install ./terrat-*.rpm

# Arch Linux
sudo pacman -U ./terrat-*.pkg.tar.zst
```

Remove it with your package manager as usual (`sudo apt remove terrat`, `sudo dnf remove terrat`, `sudo pacman -R terrat`).

### Portable tarball

No root needed. The tarball installs into your home directory: the binary to `~/.local/bin`, plus a desktop entry and icon.

```bash
tar -xzf terrat-v*-linux-amd64.tar.gz
cd terrat-v*-linux-amd64
./install.sh

# To remove it later
./install.sh --uninstall
```

### From source

```bash
# Clone the repository
git clone https://github.com/Kouroxsh/Terrat.git
cd Terrat

# Build the binary
make build

# Install to ~/go/bin, with a desktop entry and icon
make install

# Uninstall what make install added
./packaging/install.sh --uninstall

# Build Linux release packages (.deb, .rpm, .pkg.tar.zst, .tar.gz) via nfpm
make package
```

You need Go 1.23 or newer, and X11 or Wayland with XWayland. `make package` needs `nfpm` installed separately.

### Tests & static analysis

```bash
# Run unit and race detection test suite
go test -race -count=1 ./...

# Run static analysis
go vet ./...
```

---

## Benchmarks

Median of five runs · AMD EPYC 9D25 (cloud VM) · Linux/amd64 · Go 1.23.0.

| Operation | Result | Allocations |
| :--- | ---: | ---: |
| Write 128 plain terminal lines | 150.5 µs | 0 B/op |
| Write 128 ANSI-colored terminal lines | 183.2 µs | 2 KB/op |
| Write 128 alternate-screen lines | 146.6 µs | 0 B/op |
| Render a 1024 × 640 frame | 989.9 µs | 32 B/op |
| Render a 1024 × 640 frame with search matches | 2.21 ms | 32 B/op |
| Fill a 1024 × 640 canvas | 57.3 µs | 0 B/op |
| Create and close the font engine | 1.53 ms | 703 KB/op |
| Add an entry to shell history | 0.1 µs | 0 B/op |

The write benchmarks send 128 lines after warming up the terminal. The render benchmarks measure drawing to an in-memory CPU canvas; X11 presentation and window composition are excluded. These measurements do not cover shell startup, whole-app latency, or resident memory use.

To run the benchmarks:

```bash
go test ./internal/terminal ./internal/render ./internal/autosuggest -run '^$' -bench . -benchmem -benchtime=500ms -count=5
```

---

## What it doesn't do (yet)

- No native Wayland backend — it runs through XWayland.
- Panes split in half; dividers can't be dragged yet, and there is no pane zoom.

---

## License

[MIT](LICENSE).
