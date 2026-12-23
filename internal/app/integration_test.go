package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/platform"
)

func waitForScreen(t *testing.T, p *Pane, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.HasSuffix(p.Term.ScreenText(), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("want suffix %q, got %q", want, p.Term.ScreenText())
}

func TestShellHistoryAndReview(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PS1", "demo$ ")
	t.Setenv("PROMPT_COMMAND", "")
	a := newHeadlessApp(t, 1040, 620)
	if err := a.openTab("", "/bin/bash", "--noprofile", "--norc", "-i"); err != nil {
		t.Fatal(err)
	}
	p := a.activePane()
	a.setRewind(true)
	waitForScreen(t, p, "demo$")
	key := func(k uint32, b string, state uint16) {
		a.handleEvent(platform.KeyPressEvent{KeySym: k, Bytes: []byte(b), State: state}, nil, nil)
	}
	for _, word := range []string{"before", "after"} {
		cmd := "echo " + word
		writePTY(p.PTY, []byte(cmd))
		waitForScreen(t, p, cmd)
		key(0xff0d, "\r", 0)
		waitForScreen(t, p, word+"\ndemo$")
	}
	prev, last := p.Term.Outputs()
	if prev != "before" || last != "after" {
		t.Fatalf("pair %q %q", prev, last)
	}
	key('G', "\x07", platform.ModCtrl|platform.ModShift)
	if a.review == nil || a.review.selected() != "- before\n+ after" {
		t.Fatal("diff shortcut failed")
	}
	key(0xff1b, "\x1b", 0)
	key('R', "\x12", platform.ModCtrl|platform.ModShift)
	if a.review == nil {
		t.Fatal("rewind shortcut failed")
	}
	writePTY(p.PTY, []byte("echo live\r"))
	waitForScreen(t, p, "live\ndemo$")
	if strings.Contains(a.review.selected(), "live") {
		t.Fatal("review changed")
	}
	key(0xff1b, "\x1b", 0)
	if a.review != nil {
		t.Fatal("not back to live")
	}
}

// A local shell process named ssh exercises foreground process discovery
// without making any network connection.
func TestRemotePaste(t *testing.T) {
	a := newHeadlessApp(t, 1040, 620)
	dir := t.TempDir()
	bin := filepath.Join(dir, "ssh")
	// Use a local test process with an ssh-like argv and a predictable lifetime.
	if err := os.Symlink("/bin/sh", bin); err != nil {
		t.Fatal(err)
	}
	if err := a.openTab("", bin, "-c", "echo ready; read first; read second; echo received; read done", "test-box"); err != nil {
		t.Fatal(err)
	}
	p := a.activePane()
	waitForScreen(t, p, "ready")
	a.config.ConfirmProdPaste = true
	a.config.SSHHosts = map[string]config.HostStyle{"test-box": {Environment: "prod"}}
	a.refreshHosts()
	if !p.remote.prod || p.badge.H == 0 {
		t.Fatal("foreground session not detected", p.remote)
	}
	a.handlePastedData([]byte("hello\nworld\n"))
	if a.pendingPaste == "" {
		t.Fatal("missing confirmation")
	}
	a.composeScreen(false)
	a.handleEvent(platform.KeyPressEvent{KeySym: 0xff1b}, nil, nil)
	if a.pendingPaste != "" {
		t.Fatal("cancel failed")
	}
	a.handlePastedData([]byte("hello\nworld\n"))
	a.handleEvent(platform.KeyPressEvent{KeySym: 0xff0d}, nil, nil)
	waitForScreen(t, p, "received")
}
