package tui

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gettack/tack/internal/config"
)

// row est une ligne d'une page de l'éditeur.
type row struct {
	label, value string
	style        style
	// path situe le champ dans le fichier, nil pour une action.
	path config.Path
	// also liste d'autres champs que la ligne ouvre.
	also          []config.Path
	help, example string
	enter         func()
	// remove et move sont nil si la ligne ne se retire ou ne se déplace pas.
	remove func()
	move   func(delta int)
}

type fieldKind int

const (
	textField fieldKind = iota
	// scriptField est un texte sur plusieurs lignes.
	scriptField
	durationField
	numberField
	flagField
	listField
	numbersField
	// pairsField est une suite de CLÉ=valeur.
	pairsField
)

// field décrit un champ de tack.yml.
type field struct {
	key, label    string
	kind          fieldKind
	help, example string
	// byDefault est la valeur appliquée quand le champ n'est pas écrit.
	byDefault string
	// choices limite les valeurs possibles.
	choices []choice
	// required empêche de retirer le champ.
	required bool
}

type choice struct{ value, help string }

func at(p config.Path, segments ...any) config.Path {
	return append(p[:len(p):len(p)], segments...)
}

// field construit la ligne d'un champ de base.
func (c *creator) field(base config.Path, f field) row {
	p := at(base, f.key)
	r := row{label: f.label, path: p, help: f.help, example: f.example, style: plain}
	r.value = c.shown(p, f.kind)
	if !c.doc.Has(p) {
		r.style, r.value = dim, "–"
		if f.byDefault != "" {
			r.value = f.byDefault + " (default)"
		}
	} else if !f.required {
		r.remove = func() { c.change(func() { c.doc.Delete(p) }) }
	}
	switch {
	case f.kind == flagField:
		r.enter = func() {
			value := c.doc.Text(p)
			if value == "" {
				value = f.byDefault
			}
			c.change(func() { c.doc.SetRaw(p, strconv.FormatBool(value != "true")) })
		}
	case f.choices != nil:
		r.enter = func() { c.menu = c.choiceMenu(p, f) }
	default:
		r.enter = func() { c.editField(p, f) }
	}
	return r
}

// shown renvoie la valeur d'un champ telle que la liste l'affiche.
func (c *creator) shown(p config.Path, kind fieldKind) string {
	switch kind {
	case listField, numbersField:
		return strings.Join(c.doc.List(p), ", ")
	case pairsField:
		// Les valeurs peuvent être secrètes : seuls les noms s'affichent.
		var names []string
		for _, pair := range c.doc.Pairs(p) {
			names = append(names, pair.Key)
		}
		return strings.Join(names, ", ")
	}
	text := c.doc.Text(p)
	if first, rest, _ := strings.Cut(text, "\n"); rest != "" {
		return first + " …"
	}
	return strings.TrimSpace(text)
}

func (c *creator) choiceMenu(p config.Path, f field) *menu {
	m := &menu{title: f.label}
	current := c.doc.Text(p)
	if current == "" {
		current = f.byDefault
	}
	for i, ch := range f.choices {
		if ch.value == current {
			m.cursor = i
		}
		m.options = append(m.options, option{ch.value, ch.help, func() { c.change(func() { c.doc.SetText(p, ch.value) }) }})
	}
	return m
}

var pairRe = regexp.MustCompile(`^\s*([^=\s]+)=(.*)$`)

func (c *creator) editField(p config.Path, f field) {
	value := c.shown(p, f.kind)
	switch f.kind {
	case textField, scriptField:
		value = c.doc.Text(p)
	case pairsField:
		var lines []string
		for _, pair := range c.doc.Pairs(p) {
			lines = append(lines, pair.Key+"="+pair.Value)
		}
		value = strings.Join(lines, "\n")
	}
	if value == config.Placeholder {
		value = ""
	}
	hint := f.example
	if f.kind == pairsField {
		hint = "one NAME=value per line"
	}
	multiline := f.kind == scriptField || f.kind == pairsField
	if hint != "" && f.kind != pairsField {
		hint = "e.g. " + hint
	}
	c.edit = newEditBox(f.label, hint, value, multiline, func(value string) error {
		if value == "" {
			if f.required {
				return errors.New("this field is required")
			}
			c.change(func() { c.doc.Delete(p) })
			return nil
		}
		write, err := c.writer(p, f.kind, value)
		if err != nil {
			return err
		}
		c.change(write)
		return nil
	})
}

// writer vérifie la forme de value et renvoie son écriture.
func (c *creator) writer(p config.Path, kind fieldKind, value string) (func(), error) {
	switch kind {
	case durationField:
		if d, err := time.ParseDuration(value); err != nil || d < 0 {
			return nil, errors.New("not a duration: write 30s, 10m or 1h")
		}
	case numberField:
		if _, err := strconv.Atoi(value); err != nil {
			return nil, errors.New("not a whole number")
		}
		return func() { c.doc.SetRaw(p, value) }, nil
	case listField, numbersField:
		items := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' })
		for _, item := range items {
			if _, err := strconv.Atoi(item); err != nil && kind == numbersField {
				return nil, fmt.Errorf("%s is not a whole number", item)
			}
		}
		return func() { c.doc.SetList(p, items, kind == numbersField) }, nil
	case pairsField:
		var pairs []config.Pair
		seen := map[string]bool{}
		for line := range strings.Lines(value) {
			line = strings.TrimRight(line, "\n")
			if strings.TrimSpace(line) == "" {
				continue
			}
			m := pairRe.FindStringSubmatch(line)
			if m == nil {
				return nil, fmt.Errorf("\"%s\" is not NAME=value", strings.TrimSpace(line))
			}
			if seen[m[1]] {
				return nil, fmt.Errorf("%s is written twice", m[1])
			}
			seen[m[1]] = true
			pairs = append(pairs, config.Pair{Key: m[1], Value: m[2]})
		}
		return func() { c.doc.SetPairs(p, pairs) }, nil
	}
	return func() { c.doc.SetText(p, value) }, nil
}

// fields construit les lignes de plusieurs champs de base.
func (c *creator) fields(base config.Path, list ...field) []row {
	rows := make([]row, 0, len(list))
	for _, f := range list {
		rows = append(rows, c.field(base, f))
	}
	return rows
}

// confirm demande avant de retirer un bloc entier.
func (c *creator) confirm(question string, apply func()) {
	c.menu = &menu{title: question, options: []option{
		{"Remove", "u brings it back", func() { c.change(apply) }}, {"Cancel", "", func() {}},
	}}
}
