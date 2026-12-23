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
		c.put(2, 2, "Rien à arrêter d'ici", bold)
		if canStopProject(p) {
			c.putWrapped(2, 4, c.w-4, 3, "tack.yml ne dit pas comment arrêter ce projet. Ajoutez-y une section down, avec par exemple la commande systemctl stop "+p.Name+".", plain)
		}
		drawKeys(c, hint{"Échap", "retour"})
		return
	}
	c.put(2, 2, "Arrêter "+cut(p.Name, 30)+" ?", bold)
	c.put(2, 3, "Il ne répondra plus jusqu'au prochain déploiement.", warn)
	c.put(2, 5, "Ce que tack va lancer", dim)
	steps := p.Config.Down
	room := max(1, c.h-14)
	for i, s := range steps[:min(room, len(steps))] {
		c.put(2, 6+i, cut(s.Name, 15), bold)
		c.put(18, 6+i, cut(firstLine(s.Run), c.w-20), plain)
	}
	y := 7 + min(room, len(steps))
	if hidden := len(steps) - room; hidden > 0 {
		c.put(2, y, fmt.Sprintf("et %s de plus", count(hidden, "étape")), dim)
		y++
	}
	c.put(2, y, "tack ne supprime rien de lui-même : images et volumes Docker restent en place.", dim)
	c.put(2, y+1, "Pour le remettre en ligne : d pour déployer, r pour reprendre une version.", dim)
	drawKeys(c, hint{"↵", "arrêter"}, hint{"Échap", "annuler"})
}
