package tui

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/gettack/tack/internal/state"
)

// press traite une touche. Les lettres valent la même chose partout où elles
// ont un sens ; Échap revient toujours en arrière.
func (m *model) press(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if m.input != nil {
		return m.typeInput(k, msg.Key().Text)
	}
	if m.pending != nil {
		if k == "esc" || k == "ctrl+c" || k == "q" {
			m.pending = nil
			return m.show(m.parent())
		}
		return nil
	}
	if m.help {
		m.help = false
		return nil
	}
	switch {
	case k == "?":
		m.help = true
		return nil
	case k == "ctrl+c" && m.screen == screenDeploy && m.ownsRun():
		m.confirmStop = m.canStop()
		return nil
	case k == "ctrl+c", k == "q" && m.screen != screenDeploy:
		return tea.Quit
	}
	if k == "u" && m.screen == screenHome && m.latest != "" {
		m.wantsUpdate = true
		return tea.Quit
	}
	if m.current() == nil {
		if k == "s" {
			m.askScanDir()
		}
		return nil
	}
	switch m.screen {
	case screenHome:
		return m.pressHome(k)
	case screenProject:
		return m.pressProject(k)
	case screenPlan:
		return m.pressPlan(k)
	case screenDeploy:
		return m.pressDeploy(k)
	case screenRollback:
		return m.pressRollback(k)
	case screenDown:
		return m.pressDown(k)
	case screenForget:
		return m.pressForget(k)
	case screenLogs:
		return m.pressLogs(k)
	case screenStats:
		if k == "l" {
			return m.openLogs(0)
		}
		if k == "esc" {
			return m.show(screenProject)
		}
	}
	return nil
}

func (m *model) show(s screen) tea.Cmd {
	m.screen = s
	m.cursor, m.scroll, m.filter, m.confirmStop = 0, 0, "", false
	return m.refresh()
}

// move traduit une touche de déplacement en nombre de lignes, 0 sinon.
func (m *model) move(k string) int {
	switch k {
	case "down", "j":
		return 1
	case "up", "k":
		return -1
	case "pgdown", "space":
		return m.h - 10
	case "pgup":
		return 10 - m.h
	case "end", "G":
		return 1 << 30
	case "home", "g":
		return -(1 << 30)
	}
	return 0
}

func clamp(v, length int) int { return max(0, min(v, length-1)) }

// clampPositions garde les positions valides quand les listes changent.
func (m *model) clampPositions() {
	p := m.current()
	if p == nil {
		m.screen = screenHome
		return
	}
	m.showSelected()
	switch m.screen {
	case screenProject:
		m.cursor = clamp(m.cursor, len(p.Records))
	case screenRollback:
		m.cursor = clamp(m.cursor, len(state.RollbackChoices(p.Records)))
	case screenLogs:
		m.logIndex = clamp(m.logIndex, len(p.Records))
		m.scroll = clamp(m.scroll, m.maxScroll()+1)
	}
}

func (m *model) choose(i int) tea.Cmd {
	if i == m.selected {
		return nil
	}
	m.selected = i
	m.showSelected()
	m.followed, m.historyAt = "", m.now.Add(-historyInterval)
	return m.refresh()
}

func (m *model) openProject() tea.Cmd {
	if m.current().Last == nil {
		return nil
	}
	return m.show(screenProject)
}

func (m *model) pressHome(k string) tea.Cmd {
	if d := m.move(k); d != 0 {
		return m.choose(clamp(m.selected+d, len(m.projects)))
	}
	switch k {
	case "right", "tab":
		m.view = (m.view + 1) % len(viewNames)
		return m.refresh()
	case "left", "shift+tab":
		m.view = (m.view + len(viewNames) - 1) % len(viewNames)
		return m.refresh()
	case "enter":
		return m.openProject()
	case "s":
		m.askScanDir()
	default:
		return m.pressAction(k)
	}
	return nil
}

func (m *model) pressProject(k string) tea.Cmd {
	if d := m.move(k); d != 0 {
		m.cursor = clamp(m.cursor+d, len(m.current().Records))
		return nil
	}
	switch k {
	case "enter":
		return m.openLogs(m.cursor)
	case "s":
		return m.show(screenStats)
	case "esc":
		return m.show(screenHome)
	}
	return m.pressAction(k)
}

// pressAction traite les actions communes à l'accueil et au projet.
func (m *model) pressAction(k string) tea.Cmd {
	p := m.current()
	switch k {
	case "d", "p":
		if p.Last != nil && p.Last.Running() {
			return m.follow(p.Last.ID)
		}
		if p.Config == nil {
			return nil
		}
		m.withPull = p.Config.Git.Pull
		// Le plan doit décrire le dépôt de maintenant.
		m.inventoryAt = time.Time{}
		return m.show(screenPlan)
	case "r":
		if p.Last == nil || p.Last.Running() || p.Config == nil {
			return nil
		}
		return m.show(screenRollback)
	case "x":
		if p.Missing {
			m.forgetError = ""
			return m.show(screenForget)
		}
		if !canStopProject(p) {
			return nil
		}
		return m.show(screenDown)
	case "l":
		return m.openLogs(0)
	}
	return nil
}

func (m *model) openLogs(index int) tea.Cmd {
	if len(m.current().Records) == 0 {
		return nil
	}
	if m.screen != screenLogs {
		m.back = m.screen
		if m.back == screenDeploy {
			m.back = screenProject
		}
	}
	m.logIndex = index
	return m.show(screenLogs)
}

func (m *model) pressPlan(k string) tea.Cmd {
	switch k {
	case "enter":
		if m.current().SourceErr != nil {
			return nil
		}
		args := []string{"deploy", "-f", m.current().ConfigPath}
		if m.withPull {
			args = append(args, "--pull")
		}
		return m.start(args...)
	case "g":
		if !m.current().Config.Git.Pull && m.current().Source.SHA != "" {
			m.withPull = !m.withPull
		}
	case "esc":
		return m.show(m.parent())
	}
	return nil
}

// parent est l'écran d'où l'on déploie : un projet jamais déployé n'a pas
// encore le sien.
func (m *model) parent() screen {
	if m.current().Last == nil {
		return screenHome
	}
	return screenProject
}

// start lance tack args... et suit son déroulement.
func (m *model) start(args ...string) tea.Cmd {
	p := m.current()
	if m.opts.AllowRoot {
		// Juste après la sous-commande : « -- » termine les options.
		args = slices.Insert(args, 1, "--allow-root")
	}
	m.pending = &pendingRun{project: p.Name, dir: p.Dir(), args: args, at: m.now}
	if m.opts.WarnRoot {
		m.pending.at = time.Now().Add(rootDelay)
		return m.show(screenDeploy)
	}
	return tea.Batch(m.launchPending(), m.show(screenDeploy))
}

// launchPending lance la commande en attente quand son délai est passé.
func (m *model) launchPending() tea.Cmd {
	next := m.pending
	if next == nil || m.now.Before(next.at) {
		return nil
	}
	m.pending = nil
	if p := m.current(); p == nil || p.Name != next.project {
		// Le projet a disparu de l'écran : l'utilisateur ne le voit plus partir.
		return nil
	}
	r, err := launch(m.opts.Executable, next.project, next.dir, next.args...)
	m.followed, m.launchErr = "", err
	if err != nil {
		return nil
	}
	m.runs[next.project] = r
	return r.wait
}

func (m *model) follow(id string) tea.Cmd {
	m.followed, m.launchErr = id, nil
	return m.show(screenDeploy)
}

// ownsRun indique que le déploiement affiché a été lancé d'ici et tourne encore.
func (m *model) ownsRun() bool {
	r := m.runs[m.current().Name]
	if r == nil || r.done {
		return false
	}
	rec := m.record()
	return rec == nil || rec.PID == r.pid()
}

// canStop refuse une seconde interruption, ou une interruption pendant le
// retour en arrière : elle laisserait la production dans un état incertain.
func (m *model) canStop() bool {
	rec := m.record()
	return m.ownsRun() && !m.runs[m.current().Name].interrupted && (rec == nil || rec.Status == state.StatusRunning)
}

func (m *model) deployFinished() bool {
	if rec := m.record(); rec != nil {
		return !rec.Running()
	}
	r := m.runs[m.current().Name]
	return m.launchErr != nil || r == nil || r.done
}

func (m *model) pressDeploy(k string) tea.Cmd {
	if m.confirmStop {
		m.confirmStop = false
		if k == "enter" && m.canStop() {
			m.launchErr = m.runs[m.current().Name].interrupt()
		}
		return nil
	}
	switch {
	case k == "esc", k == "enter" && m.deployFinished():
		return m.show(m.parent())
	case k == "l" && m.record() != nil:
		i := slices.Index(m.current().Records, m.record())
		return m.openLogs(i)
	}
	return nil
}

func (m *model) pressRollback(k string) tea.Cmd {
	targets := state.RollbackChoices(m.current().Records)
	if d := m.move(k); d != 0 {
		m.cursor = clamp(m.cursor+d, len(targets))
		return nil
	}
	switch k {
	case "enter":
		if m.cursor < len(targets) && len(m.current().Config.Rollback) > 0 {
			return m.start("rollback", "--yes", "-f", m.current().ConfigPath, "--", targets[m.cursor].ID)
		}
	case "esc":
		return m.show(screenProject)
	}
	return nil
}

func (m *model) pressLogs(k string) tea.Cmd {
	if d := m.move(k); d != 0 {
		m.scroll = clamp(m.scroll+d, m.maxScroll()+1)
		return nil
	}
	switch k {
	case "right", "left":
		step := 1
		if k == "left" {
			step = -1
		}
		filter := m.filter
		cmd := m.openLogs(clamp(m.logIndex+step, len(m.current().Records)))
		m.filter = filter
		return cmd
	case "/":
		m.input = &input{
			label:  "Filter: ",
			value:  m.filter,
			change: func(v string) { m.filter, m.scroll = v, 0 },
			accept: func(string) tea.Cmd { return nil },
			cancel: func() { m.filter, m.scroll = "", 0 },
		}
	case "esc":
		return m.show(m.back)
	}
	return nil
}

func (m *model) askScanDir() {
	m.input = &input{
		label: "Look for tack.yml files in: ",
		value: m.defaultScanDir(),
		accept: func(dir string) tea.Cmd {
			if dir == "" || m.loadingInventory {
				return nil
			}
			return m.loadInventory(dir)
		},
	}
}

func (i *input) append(text string) {
	i.value += clean(text)
	if i.change != nil {
		i.change(i.value)
	}
}

func (m *model) typeInput(k, text string) tea.Cmd {
	in := m.input
	switch k {
	case "enter":
		m.input = nil
		return in.accept(strings.TrimSpace(in.value))
	case "esc", "ctrl+c":
		m.input = nil
		if in.cancel != nil {
			in.cancel()
		}
	case "backspace":
		runes := []rune(in.value)
		in.value = string(runes[:max(0, len(runes)-1)])
		in.append("")
	case "ctrl+u":
		in.value = ""
		in.append("")
	default:
		in.append(text)
	}
	return nil
}
