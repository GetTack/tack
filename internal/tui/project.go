package tui

import (
	"fmt"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

func (m *model) drawProject(c *canvas) {
	p := m.current()
	if p.LiveTag == "" {
		text := "no version is live"
		if stopped := state.Stopped(p.Records); stopped != nil {
			text = "stopped " + formatAge(m.now.Sub(stopped.StartedAt)) + " ago"
		}
		c.put(2, 2, text, bold)
	} else {
		x := c.put(2, 2, p.LiveTag, bold)
		c.put(x, 2, "  live for "+formatAge(m.now.Sub(state.LiveSince(p.Records))), plain)
		drawListening(c, 2, 3, c.w-4, p)
	}
	c.right(2, cutPath(p.Dir(), c.w-50), dim)
	m.drawSlots(c, p)
	title := "Containers"
	if p.Containers == nil {
		title = "App"
	}
	c.put(2, 7, title, dim)
	c.put(26, 7, "State", dim)
	c.put(42, 7, "CPU", dim)
	c.put(52, 7, "Memory", dim)
	y := m.drawContainers(c, p, 2, 8, max(3, c.h/6), c.w-2, [3]int{26, 42, 52}) + 1

	c.put(2, y, "Latest deployments", dim)
	c.put(63, y, "Started by", dim)
	y++
	// Les commits en attente gardent au moins quatre lignes.
	room := max(1, c.h-3-y-5)
	first := max(0, m.cursor-room+1)
	shown := p.Records[first:min(len(p.Records), first+room)]
	for i, r := range shown {
		m.drawRecord(c, y+i, r)
		if first+i == m.cursor {
			c.highlight(y+i, 1, c.w-1)
		}
	}
	y += len(shown) + 1
	switch {
	case p.SourceErr != nil:
		c.putWrapped(2, y, c.w-4, max(1, c.h-3-y), "! "+p.SourceErr.Error(), warn)
	case p.LiveTag == "":
	case !p.AheadKnown:
		c.put(2, y, syncStatus(p), dim)
	case p.AheadTotal == 0:
		c.put(2, y, "Everything is live", dim)
	default:
		c.put(2, y, "Not live yet", dim)
		drawCommits(c, p, y+1, c.h-3-y, c.w-2)
	}
	drawKeys(c, hint{"d", "deploy"}, hint{"r", "roll back"}, hint{"↵", "log"}, hint{"s", "stats"}, hint{"x", stopLabel(p)}, hint{"Esc", "projects"}, hint{"?", "help"})
}

// drawRecord écrit un déploiement sur la ligne y.
func (m *model) drawRecord(c *canvas, y int, r *state.Record) {
	sign, word, s := outcome(r)
	if r.FailedStep != "" {
		word += " at " + r.FailedStep
	}
	c.put(2, y, sign, s)
	c.put(4, y, shortTag(r.Tag), blue)
	c.put(13, y, cut(word, 26), plain)
	c.put(40, y, formatDate(r.StartedAt, m.now), dim)
	if d := r.Duration(); d > 0 {
		c.put(55, y, cut(logx.FormatDuration(d), 7), dim)
	}
	putAuthor(c, 63, y, c.w-65, r)
}

// drawSlots montre les deux emplacements, ou le problème en cours.
func (m *model) drawSlots(c *canvas, p *inventory.Project) {
	if _, long := problem(p); long != "" {
		c.putWrapped(2, 4, c.w-4, 2, "! "+long, warn)
		return
	}
	if p.Config == nil || p.Config.Release == nil {
		c.put(2, 4, "a single slot: the new version replaces the old one", dim)
		return
	}
	r, live := p.Config.Release, state.LiveSlot(p.Records)
	if live == "" {
		if p.LiveTag != "" {
			drawRoute(c, 2, 4, p)
		}
		return
	}
	c.put(2, 4, "visitors", plain)
	c.put(12, 4, "────▶", blue)
	if r.Door != nil {
		c.put(18, 4, "door "+portOf(r.Door.Listen), plain)
	} else {
		c.put(18, 4, "switch", plain)
	}
	c.put(30, 4, "──┬─▶", blue)
	c.put(32, 5, "└──", dim)
	x := c.put(36, 4, live+"  "+p.LiveTag, bold)
	c.put(max(48, x+2), 4, "live"+portSuffix(r.Ports[live]), good)
	free := config.SlotA
	if live == config.SlotA {
		free = config.SlotB
	}
	c.put(36, 5, free+"  free", dim)
}

func (m *model) drawRollback(c *canvas) {
	p := m.current()
	c.put(2, 2, "Choose the version to bring back", bold)
	live := p.LiveTag
	if live == "" {
		live = "nothing"
	}
	c.put(2, 3, "live: "+live, dim)
	choices := state.RollbackChoices(p.Records)
	switch {
	case len(p.Config.Rollback) == 0:
		c.put(2, 5, "tack.yml describes no rollback: no rollback, release or compose section.", warn)
	case len(choices) == 0:
		c.put(2, 5, "No other version was deployed successfully.", plain)
	}
	if len(p.Config.Rollback) == 0 || len(choices) == 0 {
		drawKeys(c, hint{"Esc", "back"})
		return
	}
	room := max(1, c.h-17)
	first := max(0, m.cursor-room+1)
	shown := choices[first:min(len(choices), first+room)]
	for i, r := range shown {
		y := 5 + i
		c.put(2, y, shortTag(r.Tag), blue)
		c.put(13, y, formatDate(r.StartedAt, m.now), plain)
		putAuthor(c, 30, y, 24, r)
		if first+i == 0 {
			c.put(56, y, "the previous one", good)
		}
		if first+i == m.cursor {
			c.highlight(y, 1, c.w-1)
		}
	}
	y := 6 + len(shown)
	target := choices[m.cursor]
	x := c.put(2, y, live, plain)
	x = c.put(x, y, "  ──▶  ", blue)
	c.put(x, y, target.Tag, bold)
	for i, line := range rollbackSteps(p, target.Tag) {
		c.put(2, y+2+i, cut(fmt.Sprintf("%d. %s", i+1, line), c.w-4), plain)
	}
	x = c.put(2, y+6, "! ", warn)
	c.put(x, y+6, "the database does not go back", plain)
	drawKeys(c, hint{"↑↓", "choose"}, hint{"↵", "go back to this version"}, hint{"Esc", "cancel"})
}

// rollbackSteps décrit en trois lignes au plus un retour manuel vers tag.
func rollbackSteps(p *inventory.Project, tag string) []string {
	r := p.Config.Release
	if r == nil {
		var lines []string
		for _, s := range p.Config.Rollback[:min(3, len(p.Config.Rollback))] {
			lines = append(lines, s.Name+": "+firstLine(s.Run))
		}
		return lines
	}
	slot := engine.NewPreview(p.Config, p.Records, tag).TrialSlot
	lines := []string{
		tag + " starts alongside, slot " + slot + portSuffix(r.Ports[slot]),
		"tack tests it, then switches",
		"it watches it for " + logx.FormatDuration(r.Watch),
	}
	if state.LiveSlot(p.Records) != "" {
		lines[2] += ", then stops the other one"
	}
	return lines
}

func stopLabel(p *inventory.Project) string {
	if p.Missing {
		return "remove"
	}
	return "stop"
}
