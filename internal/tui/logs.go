package tui

import (
	"fmt"
	"strings"
)

func (m *model) logRoom() int { return m.h - 8 }

// shownLines renvoie les lignes du log qui contiennent le filtre.
func (m *model) shownLines() []logLine {
	if m.filter == "" {
		return m.log.lines
	}
	needle := strings.ToLower(m.filter)
	var lines []logLine
	for _, l := range m.log.lines {
		if strings.Contains(strings.ToLower(l.step+" "+l.text), needle) {
			lines = append(lines, l)
		}
	}
	return lines
}

func (m *model) maxScroll() int { return max(0, len(m.shownLines())-m.logRoom()) }

func (m *model) drawLogs(c *canvas) {
	records := m.current().Records
	if m.logIndex >= len(records) {
		return
	}
	r := records[m.logIndex]
	sign, word, s := outcome(r)
	x := c.put(2, 2, cut(r.Tag, 20), bold)
	x = c.put(x+2, 2, sign+" ", s)
	x = c.put(x, 2, word+", "+formatDate(r.StartedAt, m.now)+", ", plain)
	position := fmt.Sprintf("%d sur %d", m.logIndex+1, len(records))
	putAuthor(c, x, 2, c.w-x-width(position)-4, r)
	c.right(2, position, dim)
	if m.filter != "" {
		x = c.put(2, 3, "/ ", blue)
		c.put(x, 3, m.filter, plain)
	} else if m.log.truncated {
		c.put(2, 3, "début du log omis : tack logs l'affiche en entier", dim)
	}

	lines := m.shownLines()
	switch {
	case m.log.id != r.ID:
		c.put(2, 5, "lecture du log", dim)
	case m.log.err != nil:
		c.put(2, 5, cut(m.log.err.Error(), c.w-4), warn)
	case len(lines) == 0 && m.filter != "":
		c.put(2, 5, cut("aucune ligne ne contient « "+m.filter+" »", c.w-4), dim)
	case len(lines) == 0:
		c.put(2, 5, "log vide", dim)
	default:
		first := min(m.scroll, m.maxScroll())
		drawLogLines(c, lines[first:min(len(lines), first+m.logRoom())], 5, c.w-2)
	}
	if m.input == nil {
		drawKeys(c, hint{"↑↓", "défiler"}, hint{"←→", "autre déploiement"}, hint{"/", "filtrer"}, hint{"Échap", "retour"}, hint{"?", "aide"})
	}
}

// drawLogLines écrit des lignes de log à partir de y, jusqu'à la colonne end.
func drawLogLines(c *canvas, lines []logLine, y, end int) {
	for i, l := range lines {
		if l.at.IsZero() {
			c.put(2, y+i, cut(l.text, end-2), plain)
			continue
		}
		c.put(2, y+i, l.at.Local().Format("15:04:05"), dim)
		c.put(12, y+i, cut(l.step, 9), blue)
		c.put(22, y+i, cut(l.text, end-22), lineStyle(l))
	}
}

func lineStyle(l logLine) style {
	if !l.fromTack() {
		return plain
	}
	switch ok, isCheck := checkResult(l); {
	case isCheck && ok, strings.HasPrefix(l.text, "OK "), strings.HasPrefix(l.text, "SUCCEEDED"):
		return good
	case isCheck, strings.HasPrefix(l.text, "avertissement"), strings.HasPrefix(l.text, "ROLLED_BACK"):
		return warn
	case strings.HasPrefix(l.text, "FAILED"), strings.HasPrefix(l.text, "ROLLBACK_FAILED"), strings.HasPrefix(l.text, "ABORTED"):
		return bad
	}
	return plain
}
