package tui

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/state"
)

func (m *model) drawHome(c *canvas) {
	x, split := m.divider(), 16
	if m.compact() {
		split = 14
	}
	for y := 1; y < c.h-3; y++ {
		c.put(x, y, "│", edge)
	}
	c.put(x, 0, "┬", edge)
	c.put(0, c.h-3, "├"+strings.Repeat("─", x-1)+"┴"+strings.Repeat("─", c.w-x-2)+"┤", edge)
	c.put(x+2, 0, " Projects ", bold)
	p := m.current()
	if p == nil {
		m.drawEmptyHome(c, x)
		return
	}
	c.put(0, split, "├"+strings.Repeat("─", x-1)+"┤", edge)
	m.drawList(c, x)
	if p.Missing {
		m.drawMissing(c, p, x, split)
	} else {
		m.drawDetail(c, p, x, split)
	}
	m.drawLower(c, p, x, split)
	if p.Missing {
		drawKeys(c, hint{"↑↓", "choose"}, hint{"x", "remove"}, hint{"↵", "open"}, hint{"←→", "bottom view"}, hint{"?", "help"}, hint{"q", "quit"}, hint{"s", "find"})
		return
	}
	drawKeys(c, hint{"↑↓", "choose"}, hint{"↵", "open"}, hint{"←→", "bottom view"}, hint{"d", "deploy"}, hint{"?", "help"}, hint{"q", "quit"}, hint{"s", "find"})
}

func (m *model) drawEmptyHome(c *canvas, x int) {
	switch {
	case m.loadErr != nil:
		c.put(2, 2, cut("! "+m.loadErr.Error(), x-4), warn)
	case !m.loaded:
		c.put(2, 2, m.spin()+" reading projects", dim)
	default:
		c.put(2, 2, "No projects yet", bold)
		c.put(2, 4, "s to look for tack.yml files in a directory,", plain)
		c.put(2, 5, "or tack init in a project's repository.", plain)
	}
	drawRelief(c, x+1, 1, c.w-1, c.h-3, m.tick)
	drawKeys(c, hint{"s", "find"}, hint{"?", "help"}, hint{"q", "quit"})
}

func (m *model) drawList(c *canvas, x int) {
	visible := m.visibleProjects()
	end := min(len(m.projects), m.first+visible)
	drawRelief(c, x+1, listTop+(end-m.first)*listHeight, c.w-1, c.h-3, m.tick)
	for i := m.first; i < end; i++ {
		p, y := m.projects[i], listTop+(i-m.first)*listHeight
		if i == m.selected {
			c.highlight(y, x+1, c.w-1)
			c.highlight(y+1, x+1, c.w-1)
		}
		sign, s := m.projectSign(p)
		c.put(x+2, y, sign, s)
		c.put(x+4, y, cut(p.Name, c.w-x-15), bold)
		if p.LiveTag != "" {
			c.right(y, shortTag(p.LiveTag), blue)
		}
		text, ts := projectSummary(p)
		if p.Missing {
			ts = bad
		}
		c.put(x+4, y+1, cut(text, c.w-x-6), ts)
	}
	if hidden := len(m.projects) - end; hidden > 0 {
		c.right(c.h-3, fmt.Sprintf(" %d more ↓ ", hidden), dim)
	}
}

func (m *model) projectSign(p *inventory.Project) (string, style) {
	switch short, _ := problem(p); {
	case p.Last != nil && p.Last.Running():
		return m.spin(), blue
	case p.Missing:
		return "✗", bad
	case short != "":
		return "!", warn
	case p.LiveTag != "":
		return "●", good
	}
	return "·", dim
}

func projectSummary(p *inventory.Project) (string, style) {
	short, _ := problem(p)
	switch {
	case p.Last != nil && p.Last.Running():
		if p.Last.Kind == state.KindDown {
			return "stopping", blue
		}
		return "deploying", blue
	case short != "":
		return short, warn
	case state.Stopped(p.Records) != nil:
		return "stopped", dim
	case p.LiveTag == "":
		return "never deployed", dim
	case p.AheadTotal > 0:
		return count(p.AheadTotal, "commit") + " to deploy", dim
	case p.SourceErr != nil:
		return "unknown Git state", dim
	case p.Source.SHA == "":
		return "live", dim
	case !p.AheadKnown:
		return "to compare", dim
	}
	return "up to date", dim
}

// problem décrit ce qui demande une action, en bref et en entier. Vides si
// tout va bien.
func problem(p *inventory.Project) (short, long string) {
	switch {
	case p.Missing:
		return "PROJECT NOT FOUND", p.ConfigPath + " no longer exists. Press x to remove the project from tack."
	case len(p.Problems) > 0:
		// Le chemin complet est déjà affiché : place au message.
		return "needs a look", strings.ReplaceAll(p.Problems[0], p.ConfigPath, filepath.Base(p.ConfigPath))
	case p.DoorErr != nil && p.LiveTag != "":
		return "door unreachable", p.DoorErr.Error()
	case p.LiveTag != "" && p.Containers != nil && p.Containers.Running < p.Containers.Total:
		var down []string
		for _, ct := range p.Containers.List {
			if !inventory.Healthy(ct) {
				down = append(down, ct.Service)
			}
		}
		return count(len(down), "container") + " unhealthy", "unhealthy: " + strings.Join(down, ", ")
	}
	r := p.Last
	if r == nil || r.Status == state.StatusSucceeded || r.Running() {
		return "", ""
	}
	_, word, _ := outcome(r)
	long = r.Error
	if long == "" {
		long = "last deployment: " + word
	}
	return "last: " + word, long
}

func (m *model) drawDetail(c *canvas, p *inventory.Project, x, bottom int) {
	c.put(2, 2, cut(p.Name, 30), bold)
	path := cutPath(p.Dir(), x-36)
	c.put(x-2-width(path), 2, path, dim)
	_, long := problem(p)
	if p.LiveTag == "" {
		y := 4
		if long != "" {
			y = c.putWrapped(2, y, x-4, 4, "! "+long, warn) + 1
		}
		if p.Config != nil {
			text := "tack.yml is valid, no version is live."
			if stopped := state.Stopped(p.Records); stopped != nil {
				text = "Project stopped " + formatAge(m.now.Sub(stopped.StartedAt)) + " ago."
			}
			c.put(2, y, text, plain)
			if p.SourceErr != nil {
				c.putWrapped(2, y+2, x-4, 4, "! "+p.SourceErr.Error(), warn)
			} else {
				c.put(2, y+1, "d to see the plan and deploy.", dim)
			}
		}
		return
	}
	end := c.put(2, 3, p.LiveTag, blue)
	end = c.put(end, 3, "  live for "+formatAge(m.now.Sub(state.LiveSince(p.Records))), plain)
	if p.Autodeploys {
		c.put(end, 3, " · autodeploy on", good)
	}
	drawListening(c, 2, 4, x-4, p)

	y := 5
	if long != "" {
		y = c.putWrapped(2, y, x-4, 2, "! "+long, warn)
	} else {
		drawRoute(c, 2, y, p)
		y++
	}
	y = m.drawContainers(c, p, 2, y+1, min(5, bottom-9), x-2, [3]int{18, 30, 39}) + 1
	switch {
	case y >= bottom:
	case p.SourceErr != nil:
		c.putWrapped(2, y, x-4, bottom-y, "! "+p.SourceErr.Error(), warn)
	case !p.AheadKnown:
		c.put(2, y, syncStatus(p), dim)
	case p.AheadTotal == 0:
		c.put(2, y, "everything is live", dim)
	default:
		if !m.compact() {
			c.put(2, y, "Not live yet", dim)
			y++
		}
		drawCommits(c, p, y, bottom-y, x-2)
	}
}

// drawRoute montre par où passent les visiteurs.
func drawRoute(c *canvas, x, y int, p *inventory.Project) {
	if p.Config == nil || p.Config.Release == nil {
		c.put(x, y, "a single slot", dim)
		return
	}
	r, slot := p.Config.Release, state.LiveSlot(p.Records)
	x = c.put(x, y, "visitors ", plain)
	x = c.put(x, y, "──▶ ", blue)
	if r.Door != nil {
		x = c.put(x, y, "door "+portOf(r.Door.Listen)+" ", plain)
		x = c.put(x, y, "──▶ ", blue)
	}
	if slot == "" {
		c.put(x, y, "version installed without release", dim)
		return
	}
	c.put(x, y, slot+portSuffix(r.Ports[slot]), good)
}

func portOf(listen string) string { return listen[strings.LastIndex(listen, ":"):] }

func portSuffix(port int) string {
	if port == 0 {
		return ""
	}
	return fmt.Sprintf(", port %d", port)
}

// drawContainers liste au plus room conteneurs et renvoie la ligne suivante.
// columns place l'état, le CPU et la mémoire ; end borne un message.
func (m *model) drawContainers(c *canvas, p *inventory.Project, x, y, room, end int, columns [3]int) int {
	if p.Containers == nil {
		return m.drawApp(c, p, x, y, room, end, columns)
	}
	list := p.Containers.List
	if len(list) == 0 {
		c.put(x, y, "no containers", dim)
		return y + 1
	}
	shown := list
	if len(list) > room {
		shown = list[:max(0, room-1)]
	}
	for _, ct := range shown {
		c.put(x, y, cut(ct.Service, columns[0]-x-1), plain)
		word, s := containerState(ct)
		if ct.State == "exited" && state.Stopped(p.Records) != nil {
			// L'arrêt est voulu : ce n'est pas une alerte.
			s = dim
		}
		c.put(columns[0], y, word, s)
		for _, u := range m.measured[p.Name] {
			// La dernière mesure d'un conteneur arrêté ne vaut plus rien.
			if u.Name == ct.Name && inventory.Healthy(ct) {
				c.put(columns[1], y, formatCPU(u.CPU), plain)
				c.put(columns[2], y, formatBytes(u.Memory), plain)
			}
		}
		y++
	}
	if hidden := len(list) - len(shown); hidden > 0 {
		c.put(x, y, fmt.Sprintf("and %d more", hidden), dim)
		y++
	}
	return y
}

func containerState(ct docker.Container) (string, style) {
	switch {
	case inventory.Healthy(ct):
		return "running", good
	case ct.Health == "unhealthy":
		return "unhealthy", bad
	case ct.State == "exited":
		return "stopped", bad
	}
	return cut(ct.State, 10), warn
}

func drawCommits(c *canvas, p *inventory.Project, y, room, end int) {
	for i, commit := range p.Ahead[:min(len(p.Ahead), max(0, room))] {
		if i == room-1 && p.AheadTotal > room {
			c.put(2, y+i, fmt.Sprintf("and %d more", p.AheadTotal-i), dim)
			return
		}
		c.put(2, y+i, commit.ShortSHA(), blue)
		c.put(11, y+i, cut(commit.Subject, end-11), plain)
	}
}

func (m *model) drawLower(c *canvas, p *inventory.Project, x, top int) {
	at := 2
	for i, name := range viewNames {
		s := dim
		if i == m.view {
			s = bold
		}
		at = c.put(at, top, " "+name+" ", s) + 1
	}
	y := top + 2
	if m.compact() {
		y = top + 1
	}
	room := c.h - 3 - y
	if len(p.Records) == 0 {
		c.put(2, y, "nothing yet", dim)
		return
	}
	switch m.view {
	case viewDeployments:
		for i, r := range p.Records[:min(room, len(p.Records))] {
			sign, word, s := outcome(r)
			date := formatDate(r.StartedAt, m.now)
			c.put(2, y+i, sign, s)
			c.put(4, y+i, shortTag(r.Tag), blue)
			c.put(13, y+i, word, plain)
			c.put(x-2-width(date), y+i, date, dim)
			if !m.compact() {
				putAuthor(c, 32, y+i, x-3-width(date)-32, r)
			}
		}
	case viewLogs:
		if m.log.project != p.Name || m.log.id != p.Last.ID {
			c.put(2, y, "reading the log", dim)
			return
		}
		if m.log.err != nil {
			c.put(2, y, cut(m.log.err.Error(), x-4), warn)
			return
		}
		lines := m.log.lines
		drawLogLines(c, lines[max(0, len(lines)-room):], y, x-2)
	case viewUsage:
		m.drawUsage(c, p, x, y, room)
	}
}

// drawUsage trace le CPU et la mémoire mesurés depuis l'ouverture.
func (m *model) drawUsage(c *canvas, p *inventory.Project, x, y, room int) {
	history := m.usages[p.Name]
	switch {
	case !measurable(p):
		if p.Containers == nil && p.LiveTag != "" && p.Config != nil && p.Config.Compose == nil {
			c.putWrapped(2, y, x-4, room, "tack does not know where this app listens: add a tcp or http check on 127.0.0.1 to its steps to measure it.", dim)
			return
		}
		c.put(2, y, "nothing running to measure", dim)
		return
	case (len(history) == 0 || p.Containers == nil) && m.usageErrs[p.Name] != nil:
		c.put(2, y, cut(m.usageErrs[p.Name].Error(), x-4), warn)
		return
	case len(history) == 0:
		c.put(2, y, m.spin()+" first measurement", dim)
		return
	}
	high := max(1, (room-1)/2)
	columns := x - 14
	history = history[max(0, len(history)-columns):]
	last := history[len(history)-1]
	cpu, memory := make([]float64, len(history)), make([]float64, len(history))
	for i, u := range history {
		cpu[i], memory[i] = u.cpu, float64(u.memory)
	}
	drawGraph(c, y, high, "CPU", formatCPU(last.cpu), cpu, blue)
	drawGraph(c, y+high+1, high, "Memory", formatBytes(last.memory), memory, relief2)
}

func drawGraph(c *canvas, y, high int, name, now string, values []float64, s style) {
	c.put(2, y, name, plain)
	if high > 1 {
		c.put(2, y+1, now, dim)
	}
	// L'échelle part de zéro : une charge stable reste une ligne stable.
	top := 1.0
	for _, v := range values {
		top = max(top, v*1.2)
	}
	for i, v := range values {
		eighths := max(1, int(math.Round(v/top*float64(high*8))))
		for h := range high {
			if part := min(8, eighths-h*8); part > 0 {
				c.put(12+i, y+high-1-h, string([]rune("▁▂▃▄▅▆▇█")[part-1]), s)
			}
		}
	}
}
