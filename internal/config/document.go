package config

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Path désigne un champ de tack.yml : clés (string) et indices (int).
type Path = fieldPath

// sectionOrder est l'ordre des sections d'un fichier écrit par tack.
var sectionOrder = []string{"version", "name", "env_file", "timeout", "git", "compose", "release", "steps", "rollback", "down", "notify", "history"}

// Document est un tack.yml en cours de modification. Il change l'arbre YAML et
// non les types de config : les commentaires et l'ordre restent en place.
type Document struct {
	path string
	root *yaml.Node
	// spaced marque les clés et éléments précédés d'une ligne vide, que
	// l'arbre YAML ne retient pas.
	spaced map[*yaml.Node]bool
}

// NewDocument lit data, le contenu de path. Le fichier peut être invalide pour
// tack, mais doit être du YAML que l'on sait réécrire.
func NewDocument(path string, data []byte) (*Document, error) {
	var root, second yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, &ValidationError{File: path, Issues: decodeIssues(err)}
	}
	if err := dec.Decode(&second); !errors.Is(err, io.EOF) {
		return nil, errors.New("the file holds several YAML documents: edit it by hand")
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the file is not a list of keys and values: edit it by hand")
	}
	if hasAlias(&root) {
		return nil, errors.New("the file uses YAML anchors (& and *): edit it by hand")
	}
	d := &Document{path: path, root: &root, spaced: map[*yaml.Node]bool{}}
	lines := strings.Split(string(data), "\n")
	eachItem(&root, func(n *yaml.Node) {
		if above := aboveComments(lines, n.Line-1); above > 0 && strings.TrimSpace(lines[above-1]) == "" {
			d.spaced[n] = true
		}
	})
	return d, nil
}

func hasAlias(n *yaml.Node) bool {
	return n.Kind == yaml.AliasNode || slices.ContainsFunc(n.Content, hasAlias)
}

// eachItem visite les clés et les éléments de liste, dans l'ordre du fichier.
func eachItem(n *yaml.Node, visit func(*yaml.Node)) {
	for i, child := range n.Content {
		if n.Kind == yaml.SequenceNode || n.Kind == yaml.MappingNode && i%2 == 0 {
			visit(child)
		}
		eachItem(child, visit)
	}
}

// aboveComments remonte de la ligne d'indice i au premier des commentaires qui
// la précèdent.
func aboveComments(lines []string, i int) int {
	for i > 0 && strings.HasPrefix(strings.TrimSpace(lines[i-1]), "#") {
		i--
	}
	return i
}

// Bytes renvoie le fichier tel qu'il serait enregistré.
func (d *Document) Bytes() ([]byte, error) {
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := errors.Join(enc.Encode(d.root), enc.Close()); err != nil {
		return nil, err
	}
	// Les lignes vides se replacent d'après les lignes du texte produit, dont
	// l'arbre a les mêmes éléments dans le même ordre.
	var written yaml.Node
	if err := yaml.Unmarshal(out.Bytes(), &written); err != nil {
		return nil, err
	}
	var positions []int
	eachItem(&written, func(n *yaml.Node) { positions = append(positions, n.Line-1) })
	lines, blank, i := strings.Split(out.String(), "\n"), map[int]bool{}, 0
	eachItem(d.root, func(n *yaml.Node) {
		if d.spaced[n] && i < len(positions) {
			blank[aboveComments(lines, positions[i])] = true
		}
		i++
	})
	var b strings.Builder
	for i, line := range lines {
		if blank[i] && i > 0 && lines[i-1] != "" {
			b.WriteByte('\n')
		}
		b.WriteString(line)
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return []byte(b.String()), nil
}

// Check valide le fichier tel qu'il serait enregistré, sans interroger Docker.
func (d *Document) Check() (problems, warnings []Issue, err error) {
	data, err := d.Bytes()
	if err != nil {
		return nil, nil, err
	}
	_, warnings, err = parse(d.path, data, Options{SkipDocker: true})
	var invalid *ValidationError
	if errors.As(err, &invalid) {
		return invalid.Issues, warnings, nil
	}
	return nil, warnings, err
}

func (d *Document) node(p Path) *yaml.Node {
	n := d.root.Content[0]
	for _, seg := range p {
		switch s := seg.(type) {
		case string:
			kv := mappingValue(n, s)
			if kv == nil {
				return nil
			}
			n = kv.value
		case int:
			if n.Kind != yaml.SequenceNode || s < 0 || s >= len(n.Content) {
				return nil
			}
			n = n.Content[s]
		}
	}
	return n
}

// Has indique si le champ est écrit dans le fichier.
func (d *Document) Has(p Path) bool { return d.node(p) != nil }

// Len renvoie le nombre d'éléments d'une liste, 0 si elle n'existe pas.
func (d *Document) Len(p Path) int {
	if n := d.node(p); n != nil && n.Kind == yaml.SequenceNode {
		return len(n.Content)
	}
	return 0
}

// Text renvoie la valeur d'un champ simple, "" s'il n'existe pas.
func (d *Document) Text(p Path) string {
	if n := d.node(p); n != nil && n.Kind == yaml.ScalarNode && n.Tag != "!!null" {
		return n.Value
	}
	return ""
}

// List renvoie les valeurs d'une liste ; une valeur seule en est une aussi.
func (d *Document) List(p Path) []string {
	n := d.node(p)
	if n == nil || n.Kind != yaml.SequenceNode {
		if text := d.Text(p); text != "" {
			return []string{text}
		}
		return nil
	}
	var values []string
	for _, item := range n.Content {
		values = append(values, item.Value)
	}
	return values
}

// Pair est une clé et sa valeur.
type Pair struct{ Key, Value string }

// Pairs renvoie le contenu d'un champ comme env ou headers.
func (d *Document) Pairs(p Path) []Pair {
	n := d.node(p)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	var pairs []Pair
	for i := 0; i+1 < len(n.Content); i += 2 {
		pairs = append(pairs, Pair{n.Content[i].Value, n.Content[i+1].Value})
	}
	return pairs
}

func scalar(value string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	if strings.Contains(value, "\n") {
		n.Style = yaml.LiteralStyle
	}
	return n
}

// SetText écrit un texte, entre guillemets si YAML y lirait autre chose.
func (d *Document) SetText(p Path, value string) { d.set(p, scalar(value)) }

// SetRaw écrit une valeur telle quelle : nombre ou booléen.
func (d *Document) SetRaw(p Path, value string) {
	d.set(p, &yaml.Node{Kind: yaml.ScalarNode, Value: value})
}

// SetList écrit une liste sur une ligne ; raw pour des nombres.
func (d *Document) SetList(p Path, values []string, raw bool) {
	n := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	for _, v := range values {
		item := scalar(v)
		if raw {
			item.Tag = ""
		}
		n.Content = append(n.Content, item)
	}
	d.set(p, n)
}

// SetPairs écrit un champ comme env ou headers.
func (d *Document) SetPairs(p Path, pairs []Pair) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, pair := range pairs {
		n.Content = append(n.Content, scalar(pair.Key), scalar(pair.Value))
	}
	d.set(p, n)
}

// SetYAML remplace un champ par un morceau de YAML écrit par tack.
func (d *Document) SetYAML(p Path, text string) error {
	n, err := fragment(text)
	if err != nil {
		return err
	}
	d.set(p, n)
	return nil
}

// Append ajoute à la liste p un élément écrit en YAML et renvoie son indice.
func (d *Document) Append(p Path, text string) (int, error) {
	item, err := fragment(text)
	if err != nil {
		return 0, err
	}
	list := d.node(p)
	if list == nil || list.Kind != yaml.SequenceNode {
		list = &yaml.Node{Kind: yaml.SequenceNode}
		d.set(p, list)
		list = d.node(p)
	}
	// Une liste écrite [a, b] ne saurait contenir une étape lisible.
	list.Style = 0
	if len(list.Content) > 0 {
		d.spaced[item] = d.spaced[list.Content[len(list.Content)-1]]
	}
	list.Content = append(list.Content, item)
	return len(list.Content) - 1, nil
}

func fragment(text string) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, errors.New("empty YAML")
	}
	return doc.Content[0], nil
}

// Move déplace un élément de la liste p.
func (d *Document) Move(p Path, from, to int) {
	list := d.node(p)
	if list == nil || from < 0 || to < 0 || from >= len(list.Content) || to >= len(list.Content) {
		return
	}
	item := list.Content[from]
	list.Content = slices.Insert(slices.Delete(list.Content, from, from+1), to, item)
}

// Delete retire un champ ou un élément. Une section qu'il laisse vide part avec
// lui.
func (d *Document) Delete(p Path) {
	parent := d.node(p[:len(p)-1])
	if parent == nil {
		return
	}
	switch last := p[len(p)-1].(type) {
	case int:
		if parent.Kind == yaml.SequenceNode && last < len(parent.Content) {
			parent.Content = slices.Delete(parent.Content, last, last+1)
		}
	case string:
		for i := 0; parent.Kind == yaml.MappingNode && i+1 < len(parent.Content); i += 2 {
			if parent.Content[i].Value == last {
				parent.Content = slices.Delete(parent.Content, i, i+2)
				break
			}
		}
	}
	if len(p) == 2 && len(parent.Content) == 0 {
		d.Delete(p[:1])
	}
}

// set écrit value en p et crée les sections manquantes.
func (d *Document) set(p Path, value *yaml.Node) {
	if old := d.node(p); old != nil {
		value.HeadComment, value.FootComment = old.HeadComment, old.FootComment
		if !strings.Contains(old.Value, Placeholder) {
			value.LineComment = old.LineComment
		}
		*old = *value
		return
	}
	parent := d.node(p[:len(p)-1])
	if parent == nil || parent.Kind != yaml.MappingNode {
		d.set(p[:len(p)-1], &yaml.Node{Kind: yaml.MappingNode})
		parent = d.node(p[:len(p)-1])
	}
	name, isKey := p[len(p)-1].(string)
	if !isKey {
		return // un élément s'ajoute par Append
	}
	// Une section écrite {a: 1} s'étend sur plusieurs lignes en grandissant.
	parent.Style = 0
	key, at := scalar(name), len(parent.Content)
	if len(p) == 1 {
		at = sectionPosition(parent, name)
		d.spaced[key] = value.Kind != yaml.ScalarNode
	}
	parent.Content = slices.Insert(parent.Content, at, key, value)
}

// sectionPosition renvoie la place d'une nouvelle section, avant la première
// qui la suit dans sectionOrder.
func sectionPosition(root *yaml.Node, name string) int {
	rank := slices.Index(sectionOrder, name)
	for i := 0; i < len(root.Content); i += 2 {
		if slices.Index(sectionOrder, root.Content[i].Value) > rank {
			return i
		}
	}
	return len(root.Content)
}

// Lines renvoie les lignes [first, last) qu'occupe un champ dans data, issu de
// Bytes ; first vaut -1 s'il n'est pas écrit.
func Lines(data []byte, p Path) (first, last int) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || len(root.Content) == 0 {
		return -1, -1
	}
	d := Document{root: &root}
	n := d.node(p)
	if n == nil {
		return -1, -1
	}
	first = lineOf(&root, p) - 1
	last = max(first, lastLine(n)-1) + 1
	return first, last
}

func lastLine(n *yaml.Node) int {
	last := n.Line
	if n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		last += strings.Count(strings.TrimRight(n.Value, "\n"), "\n") + 1
	}
	for _, child := range n.Content {
		last = max(last, lastLine(child))
	}
	return last
}
