//go:build unix

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/testutil"
)

const draft = "version: 1\nname: shop # the shop\nsteps:\n  - name: build\n    run: REPLACE_ME # e.g. make\n"

type editor struct {
	*creator
	t *testing.T
}

func edit(t *testing.T, content string) *editor {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tack.yml")
	testutil.WriteFile(t, path, content)
	c, err := newCreator(CreateOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	c.w, c.h = 100, 30
	return &editor{c, t}
}

// keys envoie des touches ; un texte de plusieurs lettres inconnu est tapé.
func (e *editor) keys(keys ...string) (quit bool) {
	for _, k := range keys {
		var cmd tea.Cmd
		switch k {
		case "enter", "esc", "down", "up", "tab", "ctrl+u", "backspace":
			cmd = e.press(k, "")
		default:
			for _, r := range k {
				cmd = e.press(string(r), string(r))
			}
		}
		quit = cmd != nil
	}
	return quit
}

// open choisit la ligne qui commence par label et l'ouvre.
func (e *editor) open(label string) {
	e.t.Helper()
	p := e.pages[len(e.pages)-1]
	for i, r := range p.rows() {
		if strings.HasPrefix(r.label, label) {
			p.cursor = i
			e.keys("enter")
			return
		}
	}
	e.t.Fatalf("pas de ligne « %s » :\n%s", label, text(e.draw()))
}

func (e *editor) pick(label string) {
	e.t.Helper()
	if e.menu == nil {
		e.t.Fatal("pas de menu ouvert")
	}
	for i, o := range e.menu.options {
		if strings.HasPrefix(o.label, label) {
			e.menu.cursor = i
			e.keys("enter")
			return
		}
	}
	e.t.Fatalf("pas de choix « %s »", label)
}

func (e *editor) file() string {
	e.t.Helper()
	data, err := os.ReadFile(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(data)
}

func (e *editor) expect(wants ...string) {
	e.t.Helper()
	got := text(e.draw())
	for _, want := range wants {
		if !strings.Contains(got, want) {
			e.t.Errorf("« %s » absent de l'écran :\n%s", want, got)
		}
	}
}

func TestCreateFillsAndExtendsAFile(t *testing.T) {
	e := edit(t, draft)
	e.expect("shop", "1 problem to fix")
	e.open("Steps")
	e.expect("! 1. build", "to fill in")
	e.open("1. build")
	e.open("Command")
	e.keys("set -x", "enter", "make build", "tab")
	e.keys("esc")
	e.open("+ Add")
	e.pick("Start and check")
	e.open("2. start")
	e.open("Command")
	e.keys("./start", "tab")
	e.open("Check")
	e.open("Address")
	e.keys("ctrl+u", "http://127.0.0.1:3000/", "enter", "esc", "esc", "esc")
	e.expect("on_fail: rollback needs a rollback block")
	e.open("Rollback")
	e.open("1. start-previous")
	e.open("Command")
	e.keys("./start", "tab")
	e.expect("✓ valid", "not saved")
	if e.file() != draft {
		t.Fatal("rien ne s'écrit avant s")
	}
	e.keys("s")
	want := `version: 1
name: shop # the shop
steps:
  - name: build
    run: |
      set -x
      make build
  - name: start
    run: ./start
    check:
      http:
        url: http://127.0.0.1:3000/
    on_fail: rollback

rollback:
  steps:
    - name: start-previous
      run: ./start
`
	if got := e.file(); got != want {
		t.Errorf("fichier :\n%s", got)
	}
	if _, _, err := config.Load(e.path, config.Options{SkipDocker: true}); err != nil {
		t.Error(err)
	}
	if !e.keys("q") {
		t.Error("rien à enregistrer : q quitte")
	}
}

func TestCreateKeepsAnInvalidValueOutOfTheFile(t *testing.T) {
	e := edit(t, draft)
	e.open("Project")
	e.open("Time limit")
	e.keys("soon", "enter")
	e.expect("not a duration")
	e.keys("esc")
	e.open("Name")
	e.keys("ctrl+u", "enter")
	e.expect("this field is required")
	e.keys("esc")
	if e.dirty() {
		t.Errorf("fichier modifié :\n%s", e.data)
	}
}

func TestZeroDowntimeBringsItsStepAndTakesItAway(t *testing.T) {
	e := edit(t, draft+"rollback:\n  steps: [{name: back, run: x}]\n")
	e.open("Zero downtime")
	if got := string(e.data); !strings.Contains(got, "- uses: release") || strings.Contains(got, "rollback:") {
		t.Errorf("ajout :\n%s", got)
	}
	e.open("Traffic")
	e.pick("my script")
	if got := string(e.data); strings.Contains(got, "door:") || !strings.Contains(got, "switch: REPLACE_ME") {
		t.Errorf("bascule :\n%s", got)
	}
	e.keys("esc")
	e.open("Rollback")
	e.expect("already provides it")
	e.pages[0].cursor = 4
	e.keys("x")
	e.pick("Remove")
	if got := string(e.data); strings.Contains(got, "release") {
		t.Errorf("retrait :\n%s", got)
	}
	e.keys("u")
	if !strings.Contains(string(e.data), "uses: release") {
		t.Error("u rend ce qui a été retiré")
	}
}

func TestCreateNeverOverwritesAnotherEdit(t *testing.T) {
	e := edit(t, draft)
	e.open("Git")
	e.open("Autodeploy")
	testutil.WriteFile(t, e.path, "changed: elsewhere\n")
	e.keys("s")
	e.expect("not saved: tack.yml changed since you opened it")
	if e.file() != "changed: elsewhere\n" {
		t.Error("fichier écrasé")
	}
	if e.keys("q") {
		t.Error("q doit demander avant de perdre des modifications")
	}
	e.pick("Quit without saving")
	if !e.leaving {
		t.Error("l'éditeur doit se fermer")
	}
}

func TestCreateKeepsModeAndSymlink(t *testing.T) {
	e := edit(t, draft)
	link := filepath.Join(t.TempDir(), "tack.yml")
	if err := os.Symlink(e.path, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(e.path, 0o640); err != nil {
		t.Fatal(err)
	}
	target := e.path
	e.path = link
	e.open("Git")
	e.open("Pull first")
	e.keys("s")
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("lien remplacé : %v, %v", info, err)
	}
	if info, err = os.Stat(target); err != nil || info.Mode().Perm() != 0o640 || !strings.Contains(e.file(), "pull: true") {
		t.Errorf("fichier : %v, %v", info, err)
	}
}

func TestCreateHidesVariableValuesAndExplainsAMissingSecretsFile(t *testing.T) {
	e := edit(t, "version: 1\nname: shop\nenv_file: /nonexistent/shop.env\nsteps: [{name: a, run: b, env: {TOKEN: hush}}]\n")
	e.expect("✓ valid", "not on this machine")
	e.open("Steps")
	e.open("1. a")
	for _, r := range e.pages[2].rows() {
		if strings.Contains(r.value, "hush") {
			t.Error("la valeur d'une variable ne s'affiche pas dans la liste")
		}
	}
	e.open("Variables")
	e.keys("enter", "nope", "tab")
	e.expect(`"nope" is not NAME=value`)
}

func TestCreateStartsFromATemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tack.yml")
	c, err := newCreator(CreateOptions{Path: path, Templates: []Template{{Name: "Mine", Content: func() (string, error) { return draft, nil }}}})
	if err != nil {
		t.Fatal(err)
	}
	c.w, c.h = 80, 24
	e := &editor{c, t}
	e.expect("How does this project run?", "Mine")
	e.keys("enter", "s")
	if e.file() != draft {
		t.Errorf("fichier :\n%s", e.file())
	}
	e.expect("tack will not deploy before you fix 1 problem")
}

// Chaque page doit s'ouvrir et se dessiner, quel que soit le contenu.
func TestEveryCreatePageOpens(t *testing.T) {
	e := edit(t, `version: 1
name: shop
compose: {services: [api]}
steps:
  - uses: compose/up
    check: {compose: {services: all}}
  - {name: b, run: x, check: {tcp: {port: 1}}}
  - {name: c, run: x, check: {container: {name: y}}}
  - {name: d, check: {command: {run: "true"}}}
down: {steps: [{uses: compose/stop}]}
notify: {channels: [{type: telegram, bot_token: x, chat_id: "1"}, {type: ntfy, topic: t}]}
`)
	seen := 0
	var walk func(depth int)
	walk = func(depth int) {
		p := e.pages[len(e.pages)-1]
		for i := range p.rows() {
			p.cursor = i
			e.draw()
			pages, before := len(e.pages), string(e.data)
			e.keys("enter")
			e.draw()
			seen++
			e.edit, e.menu = nil, nil
			if len(e.pages) > pages {
				if depth < 4 {
					walk(depth + 1)
				}
				e.pages = e.pages[:pages]
			}
			if string(e.data) != before {
				at := e.pages
				e.undo()
				e.pages = at
			}
		}
	}
	walk(0)
	if seen < 60 {
		t.Errorf("%d lignes ouvertes", seen)
	}
}
