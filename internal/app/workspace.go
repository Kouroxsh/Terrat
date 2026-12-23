package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Kouroxsh/Terrat/internal/config"
)

// A workspace deliberately has no field for commands, environment or output.
type savedNode struct {
	Dir   string     `json:"dir,omitempty"`
	Split SplitDir   `json:"split,omitempty"`
	A, B  *savedNode `json:",omitempty"`
	Focus bool       `json:"focus,omitempty"`
}

type workspace struct {
	Version int
	Active  int
	Tabs    []*savedNode
}

func snapshotNode(n *node, focus *Pane) *savedNode {
	if n.pane != nil {
		return &savedNode{Dir: n.pane.PTY.GetCwd(), Focus: n.pane == focus}
	}
	return &savedNode{Split: n.dir, A: snapshotNode(n.first, focus), B: snapshotNode(n.second, focus)}
}

func (a *App) workspacePath() string {
	if !a.config.RestoreLayout || len(a.customCmd) > 0 {
		return ""
	}
	path, err := config.ConfigPath()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(path), "layout.json")
}

func (a *App) saveLayout() {
	path := a.workspacePath()
	if path == "" || len(a.tabs) == 0 || len(a.paneByID) > 64 {
		return
	}
	w := workspace{Version: 1, Active: a.activeTabIdx}
	for _, t := range a.tabs {
		w.Tabs = append(w.Tabs, snapshotNode(t.root, t.focused))
	}
	data, err := json.Marshal(w)
	if err != nil || !w.valid() || string(data) == a.savedLayout {
		return
	}
	if err = writeLayout(path, data); err != nil {
		a.showNotice("Couldn't save layout")
		return
	}
	a.savedLayout = string(data)
}

func writeLayout(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".layout-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func (w workspace) valid() bool {
	if w.Version != 1 || w.Active < 0 || w.Active >= len(w.Tabs) {
		return false
	}
	count := 0
	var valid func(*savedNode, int) bool
	valid = func(n *savedNode, depth int) bool {
		if n == nil || depth > 32 {
			return false
		}
		if n.A == nil && n.B == nil {
			count++
			return count <= 64 && (n.Dir == "" || filepath.IsAbs(n.Dir))
		}
		return (n.Split == SplitVertical || n.Split == SplitHorizontal) && valid(n.A, depth+1) && valid(n.B, depth+1)
	}
	for _, root := range w.Tabs {
		if !valid(root, 0) {
			return false
		}
	}
	return true
}

func (a *App) restoreLayout() bool {
	path := a.workspacePath()
	if path == "" {
		return false
	}
	stat, err := os.Stat(path)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 1<<20 {
		return false
	}
	data, err := os.ReadFile(path)
	var w workspace
	if err != nil || json.Unmarshal(data, &w) != nil || !w.valid() {
		a.showNotice("Invalid saved layout")
		return false
	}
	var created []*Pane
	for _, root := range w.Tabs {
		t := &Tab{ID: a.nextTabID}
		a.nextTabID++
		var build func(*savedNode, *node) (*node, error)
		build = func(s *savedNode, parent *node) (*node, error) {
			n := &node{parent: parent, dir: s.Split}
			if s.A == nil {
				p, err := a.createPane(a.contentRect(), s.Dir)
				if err != nil {
					return nil, err
				}
				created = append(created, p)
				a.paneTab[p] = t
				n.pane = p
				if t.focused == nil || s.Focus {
					t.focused = p
				}
				return n, nil
			}
			var err error
			if n.first, err = build(s.A, n); err != nil {
				return nil, err
			}
			n.second, err = build(s.B, n)
			return n, err
		}
		t.root, err = build(root, nil)
		if err != nil {
			for _, p := range created {
				p.Close()
				delete(a.paneTab, p)
				delete(a.paneByID, p.ID)
			}
			a.tabs = nil
			a.showNotice(fmt.Sprintf("Restore failed: %v", err))
			return false
		}
		a.tabs = append(a.tabs, t)
	}
	a.activeTabIdx = w.Active
	a.relayout()
	a.switchTab(w.Active)
	return true
}
