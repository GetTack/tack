package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/state"
)

// canStopProject indique que tack a pu laisser tourner quelque chose.
func canStopProject(p *inventory.Project) bool {
	return p.Config != nil && p.Last != nil && !p.Last.Running() && p.Last != state.Stopped(p.Records)
}

func (m *model) pressDown(k string) tea.Cmd {
	p := m.current()
	switch k {
	case "enter":
		if canStopProject(p) && len(p.Config.Down) > 0 {
			return m.start("down", "--yes", "-f", p.ConfigPath)
		}
	case "esc":
		return m.show(m.parent())
	}
	return nil
}

func (m *model) drawDown(c *canvas) {
	p := m.current()
	c.right(2, cutPath(p.ConfigPath, c.w-50), dim)
	if !canStopProject(p) || len(p.Config.Down) == 0 {
		c.put(2, 2, "Nothing to stop from here", bold)
		if canStopProject(p) {
			c.putWrapped(2, 4, c.w-4, 3, "tack.yml does not say how to stop this project. Add a down section to it, for example with the command systemctl stop "+p.Name+".", plain)
		}
		drawKeys(c, hint{"Esc", "back"})
		return
	}
	c.put(2, 2, "Stop "+cut(p.Name, 30)+"?", bold)
	c.put(2, 3, "It will not respond until the next deployment.", warn)
	c.put(2, 5, "What tack will run", dim)
	steps := p.Config.Down
	room := max(1, c.h-14)
	for i, s := range steps[:min(room, len(steps))] {
		c.put(2, 6+i, cut(s.Name, 15), bold)
		c.put(18, 6+i, cut(firstLine(s.Run), c.w-20), plain)
	}
	y := 7 + min(room, len(steps))
	if hidden := len(steps) - room; hidden > 0 {
		c.put(2, y, fmt.Sprintf("and %s more", count(hidden, "step")), dim)
		y++
	}
	c.put(2, y, "tack deletes nothing by itself: Docker images and volumes stay in place.", dim)
	c.put(2, y+1, "To bring it back: d to deploy, r to restore a version.", dim)
	drawKeys(c, hint{"↵", "stop"}, hint{"Esc", "cancel"})
}
