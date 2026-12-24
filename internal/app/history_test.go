package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/platform"
)

func TestBoundedHistory(t *testing.T) {
	h := timeline{}
	for i := 0; i < 800; i++ {
		h.add(time.Now(), string(rune(i)))
	}
	if len(h.frames) != 600 {
		t.Fatal(len(h.frames))
	}
	h.add(time.Now(), strings.Repeat("x", historyLimit))
	if len(h.frames) != 1 || h.size != historyLimit {
		t.Fatal("byte cap failed")
	}
	h.add(time.Now(), h.frames[0].text)
	if len(h.frames) != 1 {
		t.Fatal("duplicate")
	}
}

func TestReviewFlow(t *testing.T) {
	a := newHeadlessApp(t, 1040, 650)
	p := a.activePane()
	a.setRewind(true)
	p.Term.Write([]byte("build\r\nerror E42"))
	a.capture(p, time.Now(), true)
	p.Term.Write([]byte("\x1b[2J\x1b[Hbuild\r\nsuccess"))
	a.openReview(false)
	key := func(k uint32, b string) {
		t.Helper()
		if !a.reviewEvent(platform.KeyPressEvent{KeySym: k, Bytes: []byte(b)}) {
			t.Fatal("key leaked")
		}
	}
	key('/', "/")
	key('e', "E42")
	if !strings.Contains(a.review.selected(), "error") {
		t.Fatal("missing past text")
	}
	key(0xff1b, "")
	key('d', "d")
	key(0xff53, "")
	if a.review.selected() != "  build\n- error E42\n+ success" {
		t.Fatal(a.review.selected())
	}
	if !a.composeScreen(false) {
		t.Fatal("render failed")
	}
	if !a.reviewEvent(platform.PasteNotifyEvent{Text: "test"}) {
		t.Fatal("paste leaked")
	}
	key(0xffff, "")
	if a.review != nil || len(p.history.frames) != 0 {
		t.Fatal("clear")
	}
	if !strings.Contains(p.Term.ScreenText(), "success") {
		t.Fatal("live pane changed")
	}
}

func TestHostStyles(t *testing.T) {
	if !classifySSH("ada@api-prod-01:22", nil).prod || classifySSH("product", nil).prod {
		t.Fatal("environment")
	}
	r := classifySSH("user@db", map[string]config.HostStyle{"db": {Environment: "production", Color: "#f07621"}})
	if !r.prod || r.color != 0xf07621 || r.label != "PROD  user@db" {
		t.Fatal(r)
	}
}

func TestSessionLayoutRoundTrip(t *testing.T) {
	dir := t.TempDir()
	statePath := dir + "/session.json"
	a := newHeadlessApp(t, 1050, 680)
	a.splitOrFail(t, SplitVertical)
	a.splitOrFail(t, SplitHorizontal)
	if err := a.openTab("", "sleep", "60"); err != nil {
		t.Fatal(err)
	}
	a.switchTab(0)
	a.config.RestoreLayout = true
	a.sessionState().pathOverride = statePath
	a.sessionState().legacyOverride = dir + "/layout.json"
	if _, err := a.sessionBegin(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.sessionSaveNow(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"command"`) {
		t.Fatal("saved command")
	}
	if strings.Contains(string(data), "scrollback") {
		t.Fatal("scrollback saved without restore_scrollback")
	}
	stat, _ := os.Stat(statePath)
	if stat.Mode().Perm() != 0600 {
		t.Fatal("insecure file")
	}
	if err := a.sessionShutdown(); err != nil {
		t.Fatal(err)
	}
	b := newHeadlessApp(t, 1050, 680)
	old := b.tabs[0]
	b.tabs = nil
	defer func() { b.config.RestoreLayout = false; b.tabs = append(b.tabs, old) }()
	b.config.RestoreLayout = true
	b.sessionState().pathOverride = statePath
	b.sessionState().legacyOverride = dir + "/layout.json"
	restored, _, _, err := b.sessionStartup()
	if err != nil || !restored || len(b.tabs) != 2 || b.activePane() != b.tabs[0].root.second.second.pane || len(b.rects) != 3 {
		t.Fatalf("restore focus or splits: restored=%v err=%v tabs=%d", restored, err, len(b.tabs))
	}
	b.customCmd = []string{"sleep", "60"}
	if b.sessionEnabled() {
		t.Fatal("custom command must bypass session restore")
	}
}

func TestRewindPrivacy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := newHeadlessApp(t, 1040, 650)
	a.config = config.DefaultConfig()
	a.setRewind(true)
	a.splitOrFail(t, SplitVertical)
	for _, p := range a.paneByID {
		p.Term.Write([]byte("\x1b]133;C\aprivate\x1b]133;D;0\a"))
		a.capture(p, time.Now(), true)
	}
	a.openReview(false)
	p := a.activePane()
	p.Term.Write([]byte("\x1b[2J\x1b[3J"))
	a.capture(p, time.Now(), true)
	if a.review != nil {
		t.Fatal("stale frozen review")
	}
	for _, frame := range p.history.frames {
		if strings.Contains(frame.text, "private") {
			t.Fatal("saved screen survived erase")
		}
	}
	a.openReview(false)
	a.handleEvent(platform.KeyPressEvent{KeySym: 0xffff, State: platform.ModCtrl | platform.ModShift}, nil, nil)
	if a.review != nil || a.config.Rewind || config.Load().Rewind {
		t.Fatal("emergency disable failed")
	}
	for _, p := range a.paneByID {
		p.Term.Write([]byte("\x1b]133;C\aafter\x1b]133;D;0\a"))
		a.capture(p, time.Now(), true)
		if old, last := p.Term.Outputs(); old != "" || last != "" || len(p.history.frames) != 0 {
			t.Fatal("history retained")
		}
	}
}
