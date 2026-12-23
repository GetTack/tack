package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// cell est une case de l'écran. Un caractère large occupe deux cases : la
// seconde est vide (text == "").
type cell struct {
	text     string
	style    style
	selected bool
}

// canvas est une grille de w × h cases. Tout le texte y passe par put, qui le
// nettoie : logs, messages de commit et noms viennent de l'extérieur.
type canvas struct {
	w, h  int
	cells [][]cell
}

func newCanvas(w, h int) *canvas {
	c := &canvas{w: w, h: h, cells: make([][]cell, h)}
	for y := range c.cells {
		c.cells[y] = make([]cell, w)
		for x := range c.cells[y] {
			c.cells[y][x].text = " "
		}
	}
	return c
}

// put écrit text à partir de (x, y) et renvoie la colonne suivante. Ce qui
// dépasse de l'écran est ignoré.
func (c *canvas) put(x, y int, text string, s style) int {
	for _, r := range clean(text) {
		w := ansi.StringWidth(string(r))
		if w == 0 {
			continue
		}
		if y >= 0 && y < c.h && x >= 0 && x+w <= c.w {
			c.cells[y][x].text, c.cells[y][x].style = string(r), s
			if w == 2 {
				c.cells[y][x+1].text, c.cells[y][x+1].style = "", s
			}
		}
		x += w
	}
	return x
}

// right écrit text aligné sur la marge droite.
func (c *canvas) right(y int, text string, s style) {
	c.put(c.w-2-width(text), y, text, s)
}

// highlight marque les colonnes [from, to) de la ligne y comme choisies. La
// barre les distingue aussi sans couleurs.
func (c *canvas) highlight(y, from, to int) {
	for x := from; x < to; x++ {
		c.cells[y][x].selected = true
	}
	c.put(from, y, "▌", blue)
}

func (c *canvas) fill(x, y, n int, text string, s style) {
	c.put(x, y, strings.Repeat(text, max(0, n)), s)
}

// render produit le texte affiché, avec les couleurs de p.
func (c *canvas) render(p palette) string {
	var b strings.Builder
	for y, row := range c.cells {
		if y > 0 {
			b.WriteByte('\n')
		}
		current := ""
		for _, cell := range row {
			if sgr := p.sgr(cell.style, cell.selected); sgr != current {
				b.WriteString("\x1b[m" + sgr)
				current = sgr
			}
			b.WriteString(cell.text)
		}
		b.WriteString("\x1b[m")
	}
	return b.String()
}

// clean retire les séquences d'échappement et les caractères invisibles : un
// log ne doit pas pouvoir piloter le terminal ni masquer du texte.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t', r == '\n':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, ansi.Strip(text))
}

func width(text string) int {
	w := 0
	for _, r := range clean(text) {
		w += ansi.StringWidth(string(r))
	}
	return w
}

// putWrapped écrit text sur room lignes au plus, larges de n colonnes, et
// renvoie la ligne suivante.
func (c *canvas) putWrapped(x, y, n, room int, text string, s style) int {
	words := strings.Fields(clean(text))
	for line := 1; len(words) > 0; line++ {
		if line == room {
			c.put(x, y, cut(strings.Join(words, " "), n), s)
			return y + 1
		}
		end := 1
		for end < len(words) && width(strings.Join(words[:end+1], " ")) <= n {
			end++
		}
		c.put(x, y, cut(strings.Join(words[:end], " "), n), s)
		words = words[end:]
		y++
	}
	return y
}

// cutPath raccourcit un chemin par la gauche : sa fin le distingue.
func cutPath(path string, n int) string {
	runes := []rune(clean(path))
	if width(string(runes)) <= n {
		return string(runes)
	}
	for len(runes) > 0 && width(string(runes)) > n-1 {
		runes = runes[1:]
	}
	return "…" + string(runes)
}

// cut raccourcit text à n colonnes au plus.
func cut(text string, n int) string {
	text = clean(text)
	if width(text) <= n {
		return text
	}
	var b strings.Builder
	used := 0
	for _, r := range text {
		w := ansi.StringWidth(string(r))
		if used+w > n-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	if n < 1 {
		return ""
	}
	return b.String() + "…"
}
