package tui

import (
	"path/filepath"
	"strings"

	"github.com/gettack/tack/internal/config"
)

func (c *creator) draw() *canvas {
	cv := newCanvas(c.w, c.h)
	if c.w < minWidth || c.h < minHeight {
		cv.put(0, 0, "Make the terminal larger: at least 80 × 24.", plain)
		return cv
	}
	cv.put(0, 0, "╭"+strings.Repeat("─", c.w-2)+"╮", edge)
	cv.put(0, c.h-1, "╰"+strings.Repeat("─", c.w-2)+"╯", edge)
	for y := 1; y < c.h-1; y++ {
		cv.put(0, y, "│", edge)
		cv.put(c.w-1, y, "│", edge)
	}
	x := cv.put(2, 0, " tack create", bold)
	for i, p := range c.pages {
		title := p.title
		if i == 0 {
			title = filepath.Base(c.path)
		}
		x = cv.put(x, 0, " › ", dim)
		x = cv.put(x, 0, cut(title, 24), plain)
	}
	cv.put(x, 0, " ", plain)
	if c.dirty() {
		cv.right(0, " not saved ", warn)
	}
	if c.doc != nil {
		c.drawPage(cv)
	}
	switch {
	case c.edit != nil:
		c.edit.draw(cv)
	case c.menu != nil:
		c.menu.draw(cv)
	}
	return cv
}

func (c *creator) drawPage(cv *canvas) {
	p := c.pages[len(c.pages)-1]
	rows := p.rows()
	p.cursor = clamp(p.cursor, len(rows))
	x := c.w/2 + 1
	for y := 1; y < c.h-4; y++ {
		cv.put(x, y, "│", edge)
	}
	cv.put(0, c.h-4, "├"+strings.Repeat("─", c.w-2)+"┤", edge)

	labels := 0
	for _, r := range rows {
		labels = max(labels, width(r.label))
	}
	labels = min(labels, x/2)
	room := c.h - 6
	first := max(0, p.cursor-room+1)
	for i, r := range rows[first:min(len(rows), first+room)] {
		y := 2 + i
		sign, s := " ", plain
		if r.issue(c.problems) != "" {
			sign, s = "!", bad
		}
		cv.put(2, y, sign, s)
		if first+i == p.cursor {
			cv.highlight(y, 1, x)
			cv.put(2, y, sign, s)
		}
		cv.put(4, y, cut(r.label, labels), bold)
		if r.value == config.Placeholder {
			cv.put(6+labels, y, cut("to fill in", x-7-labels), warn)
		} else {
			cv.put(6+labels, y, cut(r.value, x-7-labels), r.style)
		}
	}
	r := rows[p.cursor]
	y := c.drawHelp(cv, r, x+2)
	c.drawPreview(cv, r, x+2, y+1)
	c.drawStatus(cv, r)
}

// drawHelp explique le champ choisi et renvoie la ligne suivante.
func (c *creator) drawHelp(cv *canvas, r row, x int) int {
	n := c.w - x - 2
	y := cv.putWrapped(x, 2, n, 5, r.help, plain)
	if r.example != "" {
		y = cv.putWrapped(x, y, n, 2, "e.g. "+r.example, blue)
	}
	if problem := r.issue(c.problems); problem != "" {
		return cv.putWrapped(x, y, n, 4, "! "+problem, bad)
	}
	if warning := r.issue(c.warnings); warning != "" {
		return cv.putWrapped(x, y, n, 4, "! "+warning, warn)
	}
	return y
}

// drawPreview montre le fichier autour du champ choisi.
func (c *creator) drawPreview(cv *canvas, r row, x, y int) {
	room := c.h - 4 - y
	if room < 2 {
		return
	}
	cv.put(x, y, filepath.Base(c.path), dim)
	y, room = y+1, room-1
	first, last := -1, -1
	if len(r.path) > 0 {
		first, last = config.Lines(c.data, r.path)
	}
	lines := strings.Split(strings.TrimRight(string(c.data), "\n"), "\n")
	top := min(max(0, first-room/3), max(0, len(lines)-room))
	for i, line := range lines[top:min(len(lines), top+room)] {
		s := dim
		if at := top + i; at >= first && at < last {
			s = plain
			cv.put(x, y+i, "▌", blue)
		}
		cv.put(x+2, y+i, cut(line, c.w-x-4), s)
	}
}

func (c *creator) drawStatus(cv *canvas, r row) {
	switch {
	case c.note != "":
		cv.put(2, c.h-3, cut(c.note, c.w-4), blue)
	case len(c.problems) > 0:
		cv.put(2, c.h-3, cut(count(len(c.problems), "problem")+" to fix before deploying: "+c.problems[0].Path+": "+c.problems[0].Msg, c.w-4), warn)
	default:
		cv.put(2, c.h-3, "✓ valid", good)
	}
	hints := []hint{{"↵", "edit"}}
	if len(c.pages) > 1 {
		hints = append(hints, hint{"Esc", "back"})
	}
	if r.remove != nil {
		hints = append(hints, hint{"x", "remove"})
	}
	if r.move != nil {
		hints = append(hints, hint{"K J", "move"})
	}
	drawKeys(cv, append(hints, hint{"u", "undo"}, hint{"s", "save"}, hint{"q", "quit"})...)
}

func (m *menu) draw(c *canvas) {
	w := min(c.w-8, 76)
	h := len(m.options) + 6
	x, y := (c.w-w)/2, max(1, (c.h-h)/2)
	drawBox(c, x, y, w, h)
	c.put(x+2, y+1, cut(m.title, w-4), bold)
	labels := 0
	for _, o := range m.options {
		labels = max(labels, width(o.label))
	}
	for i, o := range m.options {
		if i == m.cursor {
			c.highlight(y+3+i, x+1, x+w-1)
		}
		c.put(x+3, y+3+i, o.label, bold)
		c.put(x+5+labels, y+3+i, cut(o.help, w-labels-7), dim)
	}
	c.put(x+2, y+h-2, "↑↓ choose   ↵ confirm   Esc cancel", dim)
}
