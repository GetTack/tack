package tui

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/gettack/tack/internal/config"
)

// Template est un point de départ pour un nouveau tack.yml.
type Template struct {
	Name, Description string
	Content           func() (string, error)
}

// CreateOptions règle l'éditeur de tack.yml.
type CreateOptions struct {
	// Path est le fichier à écrire, qu'il existe ou non.
	Path string
	// Templates est proposé si le fichier n'existe pas, le plus adapté d'abord.
	Templates []Template
}

// creator est l'éditeur de tack.yml. Chaque page liste des lignes ; ouvrir une
// ligne modifie un champ ou empile une page.
type creator struct {
	path string
	doc  *config.Document
	// onDisk est le contenu lu ou enregistré en dernier, nil s'il n'y a pas
	// de fichier.
	onDisk []byte
	// data est le document tel qu'il serait enregistré.
	data     []byte
	history  [][]byte
	problems []config.Issue
	warnings []config.Issue

	pages []*page
	edit  *editBox
	menu  *menu
	note  string

	palette palette
	w, h    int
	saved   bool
	leaving bool
	err     error
}

// page est un écran de l'éditeur : une section, une étape, un check…
type page struct {
	title  string
	rows   func() []row
	cursor int
}

// menu est un choix affiché par-dessus la page.
type menu struct {
	title   string
	options []option
	cursor  int
}

type option struct {
	label, help string
	apply       func()
}

// Create ouvre l'éditeur jusqu'à ce que l'utilisateur le quitte. saved indique
// que le fichier a été écrit, et problems ce qui l'empêche encore d'être déployé.
func Create(opts CreateOptions) (saved bool, problems []config.Issue, err error) {
	c, err := newCreator(opts)
	if err != nil {
		return false, nil, err
	}
	if _, err := tea.NewProgram(c).Run(); err != nil {
		return false, nil, err
	}
	return c.saved, c.problems, c.err
}

func newCreator(opts CreateOptions) (*creator, error) {
	c := &creator{path: opts.Path, palette: darkPalette}
	data, err := os.ReadFile(opts.Path)
	if errors.Is(err, fs.ErrNotExist) {
		c.menu = c.templateMenu(opts.Templates)
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	c.onDisk = data
	return c, c.open(data)
}

func (c *creator) templateMenu(templates []Template) *menu {
	m := &menu{title: "How does this project run?"}
	for _, t := range templates {
		m.options = append(m.options, option{t.Name, t.Description, func() {
			text, err := t.Content()
			if err == nil {
				err = c.open([]byte(text))
			}
			c.err = err
		}})
	}
	return m
}

// open affiche data, sans toucher au fichier.
func (c *creator) open(data []byte) error {
	doc, err := config.NewDocument(c.path, data)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(c.path), err)
	}
	c.doc, c.data = doc, data
	if len(c.pages) == 0 {
		c.pages = []*page{{rows: c.sections}}
	}
	return c.check()
}

func (c *creator) check() (err error) {
	c.problems, c.warnings, err = c.doc.Check()
	// Le fichier de secrets vit sur le serveur : son absence sur le poste où
	// l'on écrit tack.yml est normale.
	path := c.doc.Text(config.Path{"env_file"})
	if _, statErr := os.Stat(path); path != "" && errors.Is(statErr, fs.ErrNotExist) {
		c.problems = slices.DeleteFunc(c.problems, func(i config.Issue) bool {
			if i.Path != "env_file" || i.File != c.path {
				return false
			}
			i.Msg = "not on this machine: it must exist on the server"
			c.warnings = append(c.warnings, i)
			return true
		})
	}
	return err
}

// change applique une modification et la rend annulable.
func (c *creator) change(apply func()) {
	before := c.data
	apply()
	data, err := c.doc.Bytes()
	if err == nil {
		c.data = data
		err = c.check()
	}
	if err != nil {
		c.note = err.Error()
	}
	if !bytes.Equal(before, c.data) {
		c.history = append(c.history, before)
		c.note = ""
	}
}

func (c *creator) undo() {
	if len(c.history) == 0 {
		c.note = "nothing to undo"
		return
	}
	last := c.history[len(c.history)-1]
	c.history = c.history[:len(c.history)-1]
	if err := c.open(last); err != nil {
		c.note = err.Error()
		return
	}
	// La page ouverte décrit peut-être un élément qui n'existe plus.
	c.pages, c.note = c.pages[:1], "undone"
}

func (c *creator) dirty() bool { return c.doc != nil && !bytes.Equal(c.data, c.onDisk) }

// save écrit le fichier d'un coup : une coupure ne le laisse pas à moitié écrit.
func (c *creator) save() error {
	target, mode := c.path, fs.FileMode(0o644)
	current, err := os.ReadFile(c.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		current = nil
	case err != nil:
		return err
	}
	if !bytes.Equal(current, c.onDisk) {
		return fmt.Errorf("%s changed since you opened it: quit and open it again", filepath.Base(c.path))
	}
	if current != nil {
		// Un lien symbolique doit garder sa place.
		if target, err = filepath.EvalSymlinks(c.path); err != nil {
			return err
		}
		info, err := os.Stat(target)
		if err != nil {
			return err
		}
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".tack-*.yml")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(c.data)
	if err = errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		return err
	}
	c.onDisk, c.saved = c.data, true
	return nil
}

func (c *creator) saveAndTell() {
	if err := c.save(); err != nil {
		c.note = "not saved: " + err.Error()
		return
	}
	c.note = "saved"
	if n := len(c.problems); n > 0 {
		c.note = "saved, but tack will not deploy before you fix " + count(n, "problem")
	}
}

func (c *creator) Init() tea.Cmd { return tea.RequestBackgroundColor }

func (c *creator) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.w, c.h = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		if !msg.IsDark() {
			c.palette = lightPalette
		}
	case tea.PasteMsg:
		if c.edit != nil {
			c.edit.insert(msg.Content)
		}
	case tea.KeyPressMsg:
		return c, c.press(msg.String(), msg.Key().Text)
	}
	return c, nil
}

func (c *creator) press(k, text string) tea.Cmd {
	switch {
	case c.edit != nil:
		// accept peut ouvrir une autre saisie : ne fermer que celle-ci.
		if box := c.edit; box.press(k, text) && c.edit == box {
			c.edit = nil
		}
		return nil
	case c.menu != nil:
		return c.pressMenu(k)
	}
	p := c.pages[len(c.pages)-1]
	rows := p.rows()
	p.cursor = clamp(p.cursor, len(rows))
	c.note = ""
	switch k {
	case "down", "j":
		p.cursor = clamp(p.cursor+1, len(rows))
	case "up", "k":
		p.cursor = clamp(p.cursor-1, len(rows))
	case "home", "g":
		p.cursor = 0
	case "end", "G":
		p.cursor = len(rows) - 1
	case "enter", "right":
		rows[p.cursor].enter()
	case "x", "delete":
		if remove := rows[p.cursor].remove; remove != nil {
			remove()
		}
	case "shift+up", "K":
		c.moveRow(p, rows, -1)
	case "shift+down", "J":
		c.moveRow(p, rows, 1)
	case "u":
		c.undo()
	case "s", "ctrl+s":
		c.saveAndTell()
	case "esc", "left":
		if len(c.pages) > 1 {
			c.pages = c.pages[:len(c.pages)-1]
		} else if k == "esc" {
			return c.quit()
		}
	case "q", "ctrl+c":
		return c.quit()
	}
	return nil
}

func (c *creator) moveRow(p *page, rows []row, delta int) {
	r, to := rows[p.cursor], p.cursor+delta
	// Seules deux lignes déplaçables s'échangent.
	if r.move != nil && to >= 0 && to < len(rows) && rows[to].move != nil {
		r.move(delta)
		p.cursor = to
	}
}

func (c *creator) pressMenu(k string) tea.Cmd {
	m := c.menu
	switch k {
	case "down", "j":
		m.cursor = clamp(m.cursor+1, len(m.options))
	case "up", "k":
		m.cursor = clamp(m.cursor-1, len(m.options))
	case "enter":
		c.menu = nil
		m.options[m.cursor].apply()
	case "esc", "q", "ctrl+c":
		c.menu = nil
	}
	if c.leaving || c.err != nil || c.menu == nil && c.doc == nil {
		return tea.Quit
	}
	return nil
}

// quit demande quoi faire de ce qui n'est pas enregistré.
func (c *creator) quit() tea.Cmd {
	if !c.dirty() {
		return tea.Quit
	}
	c.menu = &menu{title: "Save " + filepath.Base(c.path) + " before leaving?", options: []option{
		{"Save and quit", "", func() { c.saveAndTell(); c.leaving = !c.dirty() }},
		{"Quit without saving", "your changes are lost", func() { c.leaving = true }},
		{"Keep editing", "", func() {}},
	}}
	return nil
}

func (c *creator) View() tea.View {
	v := tea.NewView(c.draw().render(c.palette))
	v.AltScreen = true
	v.WindowTitle = "tack create"
	return v
}

// openPage empile une page.
func (c *creator) openPage(title string, rows func() []row) {
	c.pages = append(c.pages, &page{title: title, rows: rows})
}

// issue renvoie le premier message de issues qui concerne la ligne.
func (r row) issue(issues []config.Issue) string {
	for _, p := range append([]config.Path{r.path}, r.also...) {
		if p == nil {
			continue
		}
		if msg := issueAt(issues, p); msg != "" {
			return msg
		}
	}
	return ""
}

// issueAt renvoie le premier problème d'un champ ou de ce qu'il contient.
func issueAt(issues []config.Issue, p config.Path) string {
	at := p.String()
	for _, issue := range issues {
		rest, ok := strings.CutPrefix(issue.Path, at)
		if ok && (rest == "" || rest[0] == '.' || rest[0] == '[') {
			return issue.Msg
		}
	}
	return ""
}
