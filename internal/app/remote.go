package app

import (
	"strconv"
	"strings"

	"github.com/Kouroxsh/Terrat/internal/config"
	"github.com/Kouroxsh/Terrat/internal/render"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

type remote struct {
	dest, label string
	color       terminal.Color
	prod        bool
}

func classifySSH(dest string, rules map[string]config.HostStyle) remote {
	if dest == "" {
		return remote{}
	}
	host := strings.ToLower(dest)
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	if strings.Count(host, ":") == 1 {
		host, _, _ = strings.Cut(host, ":")
	}
	style := rules[host]
	name := strings.ToUpper(style.Environment)
	if name == "" {
		for _, part := range strings.FieldsFunc(host, func(r rune) bool { return strings.ContainsRune(".-_", r) }) {
			switch part {
			case "production", "prod", "prd":
				name = "PROD"
			case "stage", "staging", "stg":
				if name == "" {
					name = "STAGING"
				}
			case "dev", "development":
				if name == "" {
					name = "DEV"
				}
			}
		}
	}
	c := terminal.Color(0x7dcfff)
	prod := false
	switch name {
	case "PROD", "PRODUCTION":
		name = "PROD"
		prod = true
		c = 0xff786e
	case "STAGING", "STAGE":
		name = "STAGING"
		c = 0xffbc56
	case "DEV", "DEVELOPMENT":
		name = "DEV"
		c = 0x75dfaa
	default:
		name = "SSH"
	}
	if v, err := strconv.ParseUint(strings.TrimPrefix(style.Color, "#"), 16, 24); err == nil {
		c = terminal.Color(v)
	}
	return remote{dest, name + "  " + dest, c, prod}
}

func (a *App) refreshHosts() {
	changed := false
	for _, p := range a.paneByID {
		dest := p.PTY.ForegroundSSH()
		if dest != p.remote.dest {
			p.remote = classifySSH(dest, a.config.SSHHosts)
			changed = true
			if p == a.activePane() {
				if dest != a.pasteHost {
					a.pendingPaste = ""
				}
				a.currentInputBuffer = ""
				a.activeDiag = nil
				a.activeGhostText = ""
			}
		}
	}
	if changed {
		a.relayout()
		a.triggerRedraw()
	}
}

// Reserve space above each remote grid so the badge never hides the prompt.
// layoutIn honours a zoomed pane: hidden panes get no rect and keep
// their size until the zoom ends.
func (a *App) paneLayout(t *Tab, area Rect) (map[*Pane]Rect, []Rect) {
	rects, gaps := t.layoutIn(area, a.charW, a.charH)
	for p, r := range rects {
		p.badge = Rect{}
		h := a.charH + 4
		if p.remote.dest != "" && r.H >= h+a.charH {
			p.badge = Rect{r.X, r.Y, r.W, h}
			r.Y += h
			r.H -= h
			rects[p] = r
		}
	}
	return rects, gaps
}

func (a *App) paintRemote(p *Pane) {
	if p.remote.dest == "" {
		return
	}
	r := a.rects[p]
	b := p.badge
	c := a.canvas
	render.DrawRectBorder(c.Pixels, c.Stride, r.X-3, r.Y-3, r.W+6, r.H+6, p.remote.color.ToPixel())
	if b.H > 0 {
		c.HostBadge(b.X, b.Y, b.W, b.H, p.remote.label, p.remote.color)
	}
}
