package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/gettack/tack/internal/update"
)

const spinner = "⠋⠙⠹⠸⠼⠴⠦⠧"

func (m *model) spin() string { return string([]rune(spinner)[m.tick%8]) }

// compact indique un terminal étroit, où l'on retire le secondaire.
func (m *model) compact() bool { return m.w < 96 }

// drawFrame dessine le contour, le chemin de l'écran et la version.
func (m *model) drawFrame(c *canvas) {
	c.put(0, 0, "╭"+strings.Repeat("─", c.w-2)+"╮", edge)
	c.put(0, c.h-1, "╰"+strings.Repeat("─", c.w-2)+"╯", edge)
	for y := 1; y < c.h-1; y++ {
		c.put(0, y, "│", edge)
		c.put(c.w-1, y, "│", edge)
	}
	m.drawVersion(c)
	identity := " " + cut(m.opts.Identity, 40) + " "
	c.put(c.w-2-width(identity), c.h-1, identity, dim)

	x := c.put(2, 0, " tack", bold)
	path := []string{}
	if p := m.current(); p != nil && m.screen != screenHome {
		path = append(path, cut(p.Name, 30))
	}
	if title := screenTitles[m.screen]; title != "" {
		path = append(path, title)
	}
	for _, part := range path {
		x = c.put(x, 0, " › ", dim)
		x = c.put(x, 0, part, plain)
	}
	c.put(x, 0, " ", plain)
}

// drawVersion écrit la version, suivie de la nouvelle s'il y en a une.
func (m *model) drawVersion(c *canvas) {
	current := cut(m.opts.Version, 24)
	if update.Comparable(m.opts.Version) {
		current = "v" + current
	}
	if m.latest == "" {
		c.put(2, c.h-1, " "+current+" ", blue)
		return
	}
	x := c.put(2, c.h-1, " "+current, bad)
	x = c.put(x, c.h-1, " → ", white)
	x = c.put(x, c.h-1, "v"+m.latest+" ", good)
	if m.screen == screenHome {
		x = c.put(x, c.h-1, " u ", key)
		c.put(x, c.h-1, " mettre à jour ", plain)
	}
}

var screenTitles = map[screen]string{
	screenPlan: "déployer", screenDeploy: "déroulement", screenRollback: "revenir en arrière", screenDown: "arrêter",
	screenLogs: "logs", screenStats: "stats",
}

type hint struct{ key, label string }

// drawKeys dessine la barre des touches ; celles qui ne tiennent pas sont omises.
func drawKeys(c *canvas, hints ...hint) {
	x := 2
	for _, h := range hints {
		if x+width(h.key)+width(h.label)+5 > c.w {
			break
		}
		x = c.put(x, c.h-2, " "+h.key+" ", key)
		x = c.put(x, c.h-2, " "+h.label+"  ", plain)
	}
}

// drawInput remplace la barre des touches par la saisie en cours.
func (m *model) drawInput(c *canvas) {
	c.fill(1, c.h-2, c.w-2, " ", plain)
	x := c.put(2, c.h-2, m.input.label, dim)
	room := c.w - x - 3
	value := []rune(m.input.value)
	for width(string(value)) > room {
		value = value[1:]
	}
	x = c.put(x, c.h-2, string(value), bold)
	if m.tick%4 < 2 {
		c.put(x, c.h-2, "█", blue)
	}
}

func drawHelp(c *canvas) {
	lines := []hint{
		{"↑ ↓  ou  j k", "se déplacer"}, {"← →", "changer la vue du bas"}, {"↵", "ouvrir, confirmer"}, {"Échap", "revenir"},
		{"d", "déployer (plan, puis confirmation)"}, {"r", "revenir en arrière"}, {"x", "arrêter le projet"}, {"l", "logs"},
		{"s", "chercher un projet, ou ses stats"}, {"/", "filtrer les logs"}, {"u", "mettre tack à jour, s'il y a une nouvelle version"}, {"q", "quitter"},
	}
	const w = 72
	x, y := (c.w-w)/2, (c.h-len(lines)-4)/2
	for j := range len(lines) + 4 {
		c.fill(x, y+j, w, " ", plain)
		for i := x; i < x+w; i++ {
			c.cells[y+j][i].selected = true
		}
	}
	c.put(x+3, y+1, "Touches", bold)
	for i, l := range lines {
		c.put(x+3, y+3+i, l.key, blue)
		c.put(x+20, y+3+i, l.label, plain)
	}
}

// divider est la colonne qui sépare le détail de la liste des projets.
func (m *model) divider() int {
	if m.compact() {
		return m.w - 30
	}
	return m.w - 36
}

// Chaque projet occupe trois lignes de la liste, à partir de listTop.
const (
	listTop    = 2
	listHeight = 3
)

func (m *model) visibleProjects() int { return max(1, (m.h-3-listTop)/listHeight) }

// showSelected fait défiler la liste jusqu'au projet choisi.
func (m *model) showSelected() {
	m.first = max(min(m.first, m.selected), m.selected-m.visibleProjects()+1)
}

// pointed renvoie l'indice du projet sous la souris, -1 s'il n'y en a pas.
func (m *model) pointed(mouse tea.Mouse) int {
	row := mouse.Y - listTop
	if m.screen != screenHome || m.help || m.input != nil || mouse.X <= m.divider() || mouse.X >= m.w-1 || row < 0 || row%listHeight == listHeight-1 {
		return -1
	}
	i := row / listHeight
	if i >= m.visibleProjects() || m.first+i >= len(m.projects) {
		return -1
	}
	return m.first + i
}
