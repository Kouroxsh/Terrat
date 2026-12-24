package session

import (
	"strings"
	"testing"
)

func sampleState() *State {
	return &State{
		Window: WindowSize{WidthPx: 1280, HeightPx: 800, Cols: 120, Rows: 32},
		Workspaces: []*Workspace{{
			ID: 1, Name: "main", ActiveTab: 1,
			Tabs: []*Tab{
				{
					ID: 1, FocusedPaneID: 2,
					Root: &Node{
						Dir: SplitVertical, Ratio: 0.6,
						First:  &Node{Pane: &Pane{ID: 1, Cwd: "/home/user", Command: []string{"/bin/zsh", "-l"}, Title: "zsh", Scrollback: "ls\nfile.txt", Cols: 72, Rows: 32}},
						Second: &Node{Pane: &Pane{ID: 2, Cwd: "/home/user/project", Scrollback: "make\nok"}},
					},
				},
				{
					ID: 2, FocusedPaneID: 3,
					Root: &Node{Pane: &Pane{ID: 3, Cwd: "/tmp", Command: []string{"ssh", "example.com"}}},
				},
			},
		}},
	}
}

func TestNormalizeRepairsAndBounds(t *testing.T) {
	st := sampleState()
	st.ActiveWorkspace = 99
	st.Workspaces[0].ActiveTab = -3
	st.Workspaces[0].Tabs[0].FocusedPaneID = 777 // not in tab
	st.Workspaces[0].Tabs[0].Root.Ratio = 0      // means even split
	p := st.Workspaces[0].Tabs[0].Root.First.Pane
	p.Scrollback = "keep\x1b[31mred\x1b]52;c;evil\a\nnext\x00line"
	p.Title = "ti\x1btle\n"
	p.Cwd = "relative/path"
	st.Normalize()

	if st.ActiveWorkspace != 0 || st.Workspaces[0].ActiveTab != 0 {
		t.Errorf("active indices not clamped: %d %d", st.ActiveWorkspace, st.Workspaces[0].ActiveTab)
	}
	if got := st.Workspaces[0].Tabs[0].FocusedPaneID; got != 1 {
		t.Errorf("focus fallback = %d, want first pane 1", got)
	}
	if got := st.Workspaces[0].Tabs[0].Root.Ratio; got != 0.5 {
		t.Errorf("ratio = %v, want 0.5", got)
	}
	if strings.ContainsAny(p.Scrollback, "\x1b\x07\x00") {
		t.Errorf("scrollback still has control chars: %q", p.Scrollback)
	}
	if !strings.Contains(p.Scrollback, "keep[31mred]52;c;evil") {
		t.Errorf("scrollback text mangled: %q", p.Scrollback)
	}
	if p.Title != "title" {
		t.Errorf("title = %q, want sanitized single line", p.Title)
	}
	if p.Cwd != "" {
		t.Errorf("relative cwd kept: %q", p.Cwd)
	}
	if err := st.Validate(); err != nil {
		t.Errorf("normalized state invalid: %v", err)
	}
}

func TestScrollbackBounds(t *testing.T) {
	var b strings.Builder
	for i := 0; i < MaxScrollbackLines+500; i++ {
		b.WriteString("line\n")
	}
	out := boundScrollback(b.String())
	if got := strings.Count(out, "\n") + 1; got != MaxScrollbackLines {
		t.Errorf("lines = %d, want %d", got, MaxScrollbackLines)
	}

	long := strings.Repeat("x", MaxScrollbackBytes*2)
	out = boundScrollback("old\n" + long)
	if len(out) > MaxScrollbackBytes {
		t.Errorf("bytes = %d, want <= %d", len(out), MaxScrollbackBytes)
	}
	if strings.Contains(out, "old") {
		t.Error("oldest line not dropped first")
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]func(*State){
		"no workspaces":  func(s *State) { s.Workspaces = nil },
		"empty tab":      func(s *State) { s.Workspaces[0].Tabs[0].Root = nil },
		"duplicate pane": func(s *State) { s.Workspaces[0].Tabs[1].Root.Pane.ID = 1 },
		"bad split dir":  func(s *State) { s.Workspaces[0].Tabs[0].Root.Dir = "diagonal" },
		"bad ratio":      func(s *State) { s.Workspaces[0].Tabs[0].Root.Ratio = 1.5 },
		"relative cwd":   func(s *State) { s.Workspaces[0].Tabs[1].Root.Pane.Cwd = "tmp" },
		"focus outside":  func(s *State) { s.Workspaces[0].Tabs[0].FocusedPaneID = 3 },
		"one-child split": func(s *State) {
			s.Workspaces[0].Tabs[0].Root.Second = nil
		},
	}
	for name, mutate := range cases {
		st := sampleState()
		st.Normalize()
		mutate(st)
		if err := st.Validate(); err == nil {
			t.Errorf("%s: Validate passed, want error", name)
		}
	}
}
