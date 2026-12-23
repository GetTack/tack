// Package tui est l'interface en plein écran de tack. Elle lit l'historique,
// Git et Docker, et délègue tout déploiement à la commande tack, lancée à
// part : l'interface n'a pas de logique de déploiement à elle.
package tui

import (
	"context"
	"fmt"
	"io"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/update"
)

// Taille minimale du terminal.
const (
	minWidth  = 80
	minHeight = 24
)

const (
	tickInterval      = 250 * time.Millisecond
	historyInterval   = 500 * time.Millisecond
	rootDelay         = 5 * time.Second
	inventoryInterval = 10 * time.Second
	usageInterval     = 3 * time.Second
	// maxUsages borne les mesures gardées par projet, soit un quart d'heure.
	maxUsages = 300
)

type screen int

const (
	screenHome screen = iota
	screenProject
	screenPlan
	screenDeploy
	screenRollback
	screenDown
	screenForget
	screenLogs
	screenStats
)

// Vues du bas de l'accueil.
const (
	viewDeployments = iota
	viewLogs
	viewUsage
)

var viewNames = []string{"Deployments", "Logs", "Usage"}

// Options règle l'interface.
type Options struct {
	// Root est la racine de l'historique.
	Root string
	// ConfigPath est le tack.yml du dossier courant, "" s'il n'y en a pas.
	ConfigPath string
	// Executable est le chemin de tack, relancé pour déployer.
	Executable string
	Version    string
	// AllowRoot transmet --allow-root aux déploiements.
	AllowRoot bool
	// WarnRoot fait attendre avant un déploiement, le temps d'annuler.
	WarnRoot bool
	// Latest cherche la dernière version publiée, nil pour ne pas chercher.
	Latest func(context.Context) (string, error)
	// Identity est « compte@machine ».
	Identity string
}

// usage est la charge d'un projet à un instant.
type usage struct {
	cpu    float64
	memory int64
}

// openLog est le log chargé.
type openLog struct {
	project, id string
	lines       []logLine
	truncated   bool
	err         error
	// final indique que le déploiement était terminé à la lecture : le log ne
	// changera plus.
	final bool
}

type model struct {
	opts    Options
	palette palette
	w, h    int
	tick    int
	now     time.Time

	screen screen
	// back est l'écran où mène Échap depuis les logs.
	back screen
	help bool

	// latest est la version publiée plus récente que celle-ci, "" sinon.
	latest string
	// wantsUpdate indique que l'utilisateur a quitté pour mettre tack à jour.
	wantsUpdate bool

	projects []*inventory.Project
	loaded   bool
	loadErr  error
	// extra liste les tack.yml jamais déployés trouvés pendant la session.
	extra    []string
	selected int
	// first est le premier projet visible de la liste.
	first int

	view   int
	cursor int
	scroll int

	// withPull ajoute --pull au prochain déploiement.
	withPull bool
	// runs associe à un projet la dernière commande lancée d'ici.
	runs map[string]*run
	// followed est l'enregistrement suivi par l'écran de déploiement, "" tant
	// que la commande ne l'a pas créé.
	followed string
	// pending est la commande qui attend la fin du délai d'annulation en root.
	pending   *pendingRun
	launchErr error
	// confirmStop indique que l'interruption attend une confirmation.
	confirmStop bool
	// forgetting indique qu'un projet est en cours de retrait ; forgetError dit
	// pourquoi le dernier essai a échoué.
	forgetting  bool
	forgetError string

	logIndex int
	log      openLog
	filter   string
	// input est la saisie en cours, nil s'il n'y en a pas.
	input *input

	usages    map[string][]usage
	measured  map[string][]docker.Usage
	usageErrs map[string]error

	// Une lecture de chaque sorte à la fois.
	loadingInventory, loadingHistory, loadingLog, loadingUsage bool
	inventoryAt, historyAt, logAt, usageAt                     time.Time
}

// pendingRun est une commande qui partira à l'instant at.
type pendingRun struct {
	project, dir string
	args         []string
	at           time.Time
}

// input est une saisie d'une ligne, en bas de l'écran.
type input struct {
	label  string
	value  string
	accept func(value string) tea.Cmd
	change func(value string)
	cancel func()
}

func newModel(opts Options) *model {
	m := &model{
		opts: opts, palette: darkPalette, now: time.Now(),
		runs: map[string]*run{}, usages: map[string][]usage{}, measured: map[string][]docker.Usage{}, usageErrs: map[string]error{},
	}
	if opts.ConfigPath != "" {
		m.extra = []string{opts.ConfigPath}
	}
	return m
}

// Run ouvre l'interface jusqu'à ce que l'utilisateur la quitte. wantsUpdate
// indique qu'il l'a fait pour mettre tack à jour.
func Run(opts Options, stdout io.Writer) (wantsUpdate bool, err error) {
	m := newModel(opts)
	if _, err := tea.NewProgram(m).Run(); err != nil {
		return false, err
	}
	for name, r := range m.runs {
		if !r.done {
			fmt.Fprintf(stdout, "%s: the command keeps running without the interface. Open tack again to follow it.\n", name)
		}
	}
	return m.wantsUpdate, nil
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.loadInventory(""), m.loadLatest(), nextTick())
}

func (m *model) current() *inventory.Project {
	if m.selected >= len(m.projects) {
		return nil
	}
	return m.projects[m.selected]
}

// record renvoie l'enregistrement suivi, nil s'il n'existe pas encore.
func (m *model) record() *state.Record {
	p := m.current()
	if p == nil || m.followed == "" {
		return nil
	}
	i := slices.IndexFunc(p.Records, func(r *state.Record) bool { return r.ID == m.followed })
	if i < 0 {
		return nil
	}
	return p.Records[i]
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.clampPositions()
	case tea.BackgroundColorMsg:
		if !msg.IsDark() {
			m.palette = lightPalette
		}
	case tickMsg:
		m.tick++
		m.now = time.Time(msg)
		return m, tea.Batch(nextTick(), m.launchPending(), m.refresh())
	case tea.KeyPressMsg:
		return m, m.press(msg)
	case tea.PasteMsg:
		if m.input != nil {
			m.input.append(msg.Content)
		}
	case tea.MouseMotionMsg:
		if i := m.pointed(msg.Mouse()); i >= 0 {
			return m, m.choose(i)
		}
	case tea.MouseClickMsg:
		if i := m.pointed(msg.Mouse()); i >= 0 {
			return m, tea.Batch(m.choose(i), m.openProject())
		}
	case inventoryMsg:
		m.setInventory(msg)
		return m, m.refresh()
	case historyMsg:
		m.setHistory(msg)
		return m, m.refresh()
	case logMsg:
		m.setLog(msg)
	case latestMsg:
		if update.Newer(m.opts.Version, string(msg)) {
			m.latest = string(msg)
		}
	case usageMsg:
		m.setUsage(msg)
	case forgetMsg:
		return m, m.setForgotten(msg)
	case runDoneMsg:
		msg.run.done = true
		m.confirmStop = false
		m.inventoryAt, m.historyAt = time.Time{}, time.Time{}
		return m, m.refresh()
	}
	return m, nil
}

func (m *model) View() tea.View {
	v := tea.NewView(m.draw().render(m.palette))
	v.AltScreen = true
	v.WindowTitle = "tack"
	// Ailleurs, la souris reste au terminal, pour sélectionner du texte.
	if m.screen == screenHome {
		v.MouseMode = tea.MouseModeAllMotion
	}
	return v
}

func (m *model) draw() *canvas {
	c := newCanvas(m.w, m.h)
	if m.w < minWidth || m.h < minHeight {
		c.put(0, 0, fmt.Sprintf("Make the terminal larger: at least %d × %d.", minWidth, minHeight), plain)
		return c
	}
	m.drawFrame(c)
	switch {
	case m.screen == screenHome:
		m.drawHome(c)
	case m.current() == nil:
	case m.screen == screenProject:
		m.drawProject(c)
	case m.screen == screenPlan:
		m.drawPlan(c)
	case m.screen == screenDeploy:
		m.drawDeploy(c)
	case m.screen == screenRollback:
		m.drawRollback(c)
	case m.screen == screenDown:
		m.drawDown(c)
	case m.screen == screenForget:
		m.drawForget(c)
	case m.screen == screenLogs:
		m.drawLogs(c)
	case m.screen == screenStats:
		m.drawStats(c)
	}
	if m.input != nil {
		m.drawInput(c)
	}
	if m.help {
		drawHelp(c)
	}
	return c
}
