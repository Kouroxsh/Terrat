package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Kouroxsh/Terrat/internal/app"
	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/pty"
	"github.com/Kouroxsh/Terrat/internal/session"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

const (
	AppName = "TerraTerminal"
)

var (
	Version   = "3.0.0"
	AppBanner = "TerraTerminal (Terrat) v" + Version + " - Blazing fast minimalist terminal for Linux"
)

func main() {
	var customCmd []string
	var remainingArgs []string

	valueFlags := map[string]bool{
		"-title": true, "--title": true,
		"-font-size": true, "--font-size": true,
		"-theme": true, "--theme": true,
		"-shell": true, "--shell": true,
	}
	for i := 1; i < len(os.Args); i++ {
		arg := os.Args[i]
		if arg == "--" {
			remainingArgs = append(remainingArgs, os.Args[i:]...)
			break
		}
		if valueFlags[arg] {
			remainingArgs = append(remainingArgs, arg)
			if i+1 < len(os.Args) {
				i++
				remainingArgs = append(remainingArgs, os.Args[i])
			}
			continue
		}
		if arg == "-e" {
			if i+1 >= len(os.Args) {
				fmt.Fprintln(os.Stderr, "terrat: -e requires a command")
				os.Exit(2)
			}
			customCmd = os.Args[i+1:]
			break
		}
		remainingArgs = append(remainingArgs, arg)
	}

	fs := flag.NewFlagSet("terrat", flag.ContinueOnError)
	verFlag := fs.Bool("v", false, "Print version and exit")
	versionFlag := fs.Bool("version", false, "Print version and exit")
	titleFlag := fs.String("title", app.AppName, "Set initial window title")
	fontSizeFlag := fs.Float64("font-size", 0.0, "Font size in points (defaults to config)")
	themeFlag := fs.String("theme", "", "Color theme override (terrat, terrat-light, tokyo-night, catppuccin-mocha, minecraft, tokyo-day, solarized-light)")
	shellFlag := fs.String("shell", "", "Default shell override (e.g., bash, zsh)")
	welcomeFlag := fs.Bool("welcome", false, "Show the first-run welcome again")
	sessionServerFlag := fs.Bool("session-server", false, "Run the detach/reattach session server in the foreground (experimental; the window does not use it unless started separately)")

	if err := fs.Parse(remainingArgs); err != nil {
		if err == flag.ErrHelp {
			return
		}
		os.Exit(2)
	}

	if *verFlag || *versionFlag {
		fmt.Println(AppBanner)
		return
	}

	if *sessionServerFlag {
		os.Exit(runSessionServer())
	}

	appConfig := config.Load()
	if *shellFlag != "" {
		appConfig.Shell = *shellFlag
	}
	pty.SetDefaultShell(appConfig.Shell)
	if *fontSizeFlag > 0 {
		size := *fontSizeFlag
		if size < 7.0 {
			size = 7.0
		}
		if size > 36.0 {
			size = 36.0
		}
		appConfig.FontSize = size
	}
	if *themeFlag != "" {
		if !terminal.IsValidThemePreference(*themeFlag) {
			fmt.Fprintf(os.Stderr, "terrat: unknown theme %q, falling back to \"auto\"\n", *themeFlag)
			appConfig.Theme = "auto"
		} else {
			appConfig.Theme = *themeFlag
		}
	}

	a, err := app.NewApp(appConfig, *titleFlag, customCmd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing TerraTerminal: %v\n", err)
		os.Exit(1)
	}
	defer a.Close()

	if !appConfig.Welcomed || *welcomeFlag {
		a.StartWelcome()
	}

	if err := a.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error running TerraTerminal: %v\n", err)
		os.Exit(1)
	}

	os.Exit(a.ExitCode())
}

// runSessionServer runs the session server in the foreground until
// interrupted. It is opt-in and experimental: nothing starts it
// automatically, and the terminal window does not attach to it yet.
// It exists so the server can be run and tested on its own; shells it
// holds survive client disconnects, and stopping it (Ctrl+C, SIGTERM)
// ends those shells.
func runSessionServer() int {
	path := session.DefaultSocketPath()
	srv := session.NewServer(path)
	if err := srv.Listen(); err != nil {
		fmt.Fprintf(os.Stderr, "terrat: session server: %v\n", err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "terrat: session server listening on %s (Ctrl+C to stop)\n", path)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		_ = srv.Close()
	}()
	if err := srv.Serve(); err != nil {
		fmt.Fprintf(os.Stderr, "terrat: session server: %v\n", err)
		return 1
	}
	return 0
}
