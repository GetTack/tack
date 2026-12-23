package tui

import (
	"slices"
	"strings"
)

// editBox est la saisie d'un champ, sur une ou plusieurs lignes.
type editBox struct {
	title, hint string
	multiline   bool
	lines       [][]rune
	x, y        int
	// accept enregistre la valeur ; son erreur garde la saisie ouverte.
	accept func(value string) error
	err    error
}

func newEditBox(title, hint, value string, multiline bool, accept func(string) error) *editBox {
	b := &editBox{title: title, hint: hint, multiline: multiline, accept: accept}
	for _, line := range strings.Split(strings.TrimRight(value, "\n"), "\n") {
		b.lines = append(b.lines, []rune(clean(line)))
	}
	b.y = len(b.lines) - 1
	b.x = len(b.lines[b.y])
	return b
}

func (b *editBox) value() string {
	lines := make([]string, len(b.lines))
	for i, l := range b.lines {
		lines[i] = strings.TrimRight(string(l), " ")
	}
	text := strings.TrimRight(strings.Join(lines, "\n"), "\n")
	if strings.Contains(text, "\n") {
		return text + "\n"
	}
	return strings.TrimSpace(text)
}

// insert ajoute text au curseur ; sur une seule ligne, un retour devient une
// espace.
func (b *editBox) insert(text string) {
	parts := []string{text}
	if b.multiline {
		parts = strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n")
	}
	for i, part := range parts {
		if i > 0 {
			b.breakLine()
		}
		added := []rune(clean(part))
		b.lines[b.y] = slices.Insert(b.lines[b.y], b.x, added...)
		b.x += len(added)
	}
	b.err = nil
}

func (b *editBox) breakLine() {
	rest := slices.Clone(b.lines[b.y][b.x:])
	b.lines[b.y] = b.lines[b.y][:b.x]
	b.y++
	b.x = 0
	b.lines = slices.Insert(b.lines, b.y, rest)
}

func (b *editBox) backspace() {
	switch {
	case b.x > 0:
		b.lines[b.y] = slices.Delete(b.lines[b.y], b.x-1, b.x)
		b.x--
	case b.y > 0:
		previous := b.lines[b.y-1]
		b.x = len(previous)
		b.lines[b.y-1] = append(previous, b.lines[b.y]...)
		b.lines = slices.Delete(b.lines, b.y, b.y+1)
		b.y--
	}
	b.err = nil
}

// press traite une touche ; closed indique que la saisie est finie.
func (b *editBox) press(k, text string) (closed bool) {
	switch k {
	case "esc", "ctrl+c":
		return true
	case "enter":
		if b.multiline {
			b.breakLine()
			return false
		}
		b.err = b.accept(b.value())
		return b.err == nil
	case "tab", "ctrl+s":
		b.err = b.accept(b.value())
		return b.err == nil
	case "backspace":
		b.backspace()
	case "delete":
		if b.x < len(b.lines[b.y]) || b.y < len(b.lines)-1 {
			b.moveRight()
			b.backspace()
		}
	case "ctrl+u":
		b.lines[b.y], b.x = b.lines[b.y][b.x:], 0
	case "left":
		b.moveLeft()
	case "right":
		b.moveRight()
	case "up":
		b.y = max(0, b.y-1)
	case "down":
		b.y = min(len(b.lines)-1, b.y+1)
	case "home", "ctrl+a":
		b.x = 0
	case "end", "ctrl+e":
		b.x = len(b.lines[b.y])
	default:
		b.insert(text)
	}
	b.x = min(b.x, len(b.lines[b.y]))
	return false
}

func (b *editBox) moveLeft() {
	if b.x > 0 {
		b.x--
	} else if b.y > 0 {
		b.y--
		b.x = len(b.lines[b.y])
	}
}

func (b *editBox) moveRight() {
	if b.x < len(b.lines[b.y]) {
		b.x++
	} else if b.y < len(b.lines)-1 {
		b.y++
		b.x = 0
	}
}

func (b *editBox) draw(c *canvas) {
	high := 1
	if b.multiline {
		high = c.h - 14
	}
	w := c.w - 8
	y := (c.h - high - 6) / 2
	drawBox(c, 4, y, w, high+6)
	c.put(6, y+1, cut(b.title, w-4), bold)
	first, left := max(0, b.y-high+1), max(0, b.x-w+6)
	for i := range high {
		line := first + i
		if line >= len(b.lines) {
			break
		}
		text := b.lines[line]
		if left < len(text) {
			c.put(6, y+3+i, cut(string(text[left:]), w-4), plain)
		}
		if line == b.y {
			under := " "
			if b.x < len(text) {
				under = string(text[b.x])
			}
			c.put(6+width(string(text[min(left, len(text)):b.x])), y+3+i, under, key)
		}
	}
	if b.err != nil {
		c.put(6, y+4+high, cut("! "+b.err.Error(), w-4), bad)
		return
	}
	keys := "↵ keep   Esc cancel"
	if b.multiline {
		keys = "↵ new line   Tab keep   Esc cancel"
	}
	end := c.put(6, y+4+high, keys, dim)
	c.put(end+3, y+4+high, cut(b.hint, max(0, w+2-end-3)), blue)
}

// drawBox dessine un cadre vide par-dessus l'écran.
func drawBox(c *canvas, x, y, w, h int) {
	for j := range h {
		c.fill(x, y+j, w, " ", plain)
		for i := x; i < x+w; i++ {
			c.cells[y+j][i].selected = false
		}
		c.put(x, y+j, "│", blue)
		c.put(x+w-1, y+j, "│", blue)
	}
	c.put(x, y, "╭"+strings.Repeat("─", w-2)+"╮", blue)
	c.put(x, y+h-1, "╰"+strings.Repeat("─", w-2)+"╯", blue)
}
