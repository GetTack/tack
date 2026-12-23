package tui

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/state"
)

const (
	inventoryTimeout = 30 * time.Second
	usageTimeout     = 10 * time.Second
	latestTimeout    = 10 * time.Second
)

type (
	tickMsg      time.Time
	inventoryMsg struct {
		projects []*inventory.Project
		scanned  string
		err      error
	}
	historyMsg struct {
		project string
		records []*state.Record
		err     error
	}
	logMsg   struct{ openLog }
	usageMsg struct {
		project string
		usages  []docker.Usage
		err     error
	}
	latestMsg  string
	runDoneMsg struct{ run *run }
)

func nextTick() tea.Cmd {
	return tea.Tick(tickInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// loadLatest cherche une nouvelle version, une fois par ouverture.
func (m *model) loadLatest() tea.Cmd {
	if m.opts.Latest == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), latestTimeout)
		defer cancel()
		version, err := m.opts.Latest(ctx)
		if err != nil {
			// Un serveur sans accès à GitHub est normal ; tack update le dirait.
			return nil
		}
		return latestMsg(version)
	}
}

// refresh relance les lectures dont le résultat a trop vieilli.
func (m *model) refresh() tea.Cmd {
	var cmds []tea.Cmd
	if !m.loadingInventory && time.Since(m.inventoryAt) > inventoryInterval {
		cmds = append(cmds, m.loadInventory(""))
	}
	p := m.current()
	if p == nil {
		return tea.Batch(cmds...)
	}
	if !m.loadingHistory && time.Since(m.historyAt) > historyInterval {
		cmds = append(cmds, m.loadHistory(p.Name))
	}
	if r := m.wantedLog(); r != nil && !m.loadingLog {
		same := m.log.project == p.Name && m.log.id == r.ID
		if !same || !m.log.final && time.Since(m.logAt) > historyInterval {
			cmds = append(cmds, m.loadLog(p.Name, r))
		}
	}
	if !m.loadingUsage && m.showsUsage() && time.Since(m.usageAt) > usageInterval {
		cmds = append(cmds, m.loadUsage(p))
	}
	return tea.Batch(cmds...)
}

// wantedLog renvoie l'enregistrement dont l'écran courant montre le log.
func (m *model) wantedLog() *state.Record {
	p := m.current()
	switch {
	case m.screen == screenHome && m.view == viewLogs:
		return p.Last
	case m.screen == screenDeploy:
		return m.record()
	case m.screen == screenLogs && m.logIndex < len(p.Records):
		return p.Records[m.logIndex]
	}
	return nil
}

func (m *model) showsUsage() bool {
	return (m.screen == screenHome || m.screen == screenProject) && measurable(m.current())
}

// running renvoie les noms des conteneurs de p qui tournent.
func running(p *inventory.Project) []string {
	if p.Containers == nil {
		return nil
	}
	var names []string
	for _, c := range p.Containers.List {
		if inventory.Healthy(c) {
			names = append(names, c.Name)
		}
	}
	return names
}

func (m *model) loadInventory(scanDir string) tea.Cmd {
	m.loadingInventory = true
	src := inventory.Sources{Root: m.opts.Root, ConfigPaths: slices.Clone(m.extra), ScanDir: scanDir}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), inventoryTimeout)
		defer cancel()
		projects, err := inventory.Collect(ctx, src)
		return inventoryMsg{projects: projects, scanned: scanDir, err: err}
	}
}

func (m *model) setInventory(msg inventoryMsg) {
	m.loadingInventory, m.inventoryAt = false, time.Now()
	m.loadErr = msg.err
	if msg.err != nil {
		return
	}
	previous := m.current()
	known := map[string]bool{}
	for _, p := range m.projects {
		known[p.Name] = true
	}
	first := !m.loaded
	m.projects, m.loaded = msg.projects, true
	m.selected = min(m.selected, max(0, len(m.projects)-1))
	for i, p := range m.projects {
		found := msg.scanned != "" && !known[p.Name]
		if p.Last == nil && p.ConfigPath != "" && !slices.Contains(m.extra, p.ConfigPath) {
			m.extra = append(m.extra, p.ConfigPath)
		}
		if previous != nil && p.Name == previous.Name || first && p.ConfigPath != "" && p.ConfigPath == m.opts.ConfigPath {
			m.selected = i
		}
		if found && m.screen == screenHome {
			// Montrer ce que la recherche vient de trouver.
			m.selected, previous = i, nil
		}
	}
	m.clampPositions()
}

func (m *model) loadHistory(project string) tea.Cmd {
	m.loadingHistory = true
	store := state.New(m.opts.Root, project)
	return func() tea.Msg {
		records, err := store.List()
		return historyMsg{project: project, records: records, err: err}
	}
}

func (m *model) setHistory(msg historyMsg) {
	m.loadingHistory, m.historyAt = false, time.Now()
	i := slices.IndexFunc(m.projects, func(p *inventory.Project) bool { return p.Name == msg.project })
	if msg.err != nil || i < 0 {
		// L'inventaire décrit l'erreur.
		return
	}
	p := m.projects[i]
	live := p.LiveTag
	p.SetRecords(msg.records)
	if p.LiveTag != live {
		// Les commits en attente et les conteneurs ont changé aussi.
		m.inventoryAt = time.Time{}
	}
	if r := m.runs[p.Name]; r != nil && m.followed == "" && i == m.selected {
		for _, rec := range p.Records {
			if rec.PID == r.pid() && rec.StartedAt.After(r.started) {
				m.followed = rec.ID
				break
			}
		}
	}
	m.clampPositions()
}

func (m *model) loadLog(project string, r *state.Record) tea.Cmd {
	m.loadingLog = true
	path := state.New(m.opts.Root, project).LogPath(r.ID)
	log := openLog{project: project, id: r.ID, final: !r.Running()}
	return func() tea.Msg {
		log.lines, log.truncated, log.err = readLog(path)
		return logMsg{log}
	}
}

func (m *model) setLog(msg logMsg) {
	m.loadingLog, m.logAt = false, time.Now()
	atEnd := m.scroll >= m.maxScroll()
	grown := m.log.id == msg.id && len(msg.lines) > len(m.log.lines)
	m.log = msg.openLog
	if m.screen == screenLogs && (grown && atEnd || !m.log.final && m.scroll == 0) {
		m.scroll = m.maxScroll()
	}
}

func (m *model) loadUsage(p *inventory.Project) tea.Cmd {
	m.loadingUsage = true
	name, containers, port := p.Name, running(p), p.LivePort()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), usageTimeout)
		defer cancel()
		usages, err := measure(ctx, containers, port)
		return usageMsg{project: name, usages: usages, err: err}
	}
}

func (m *model) setUsage(msg usageMsg) {
	m.loadingUsage, m.usageAt = false, time.Now()
	m.usageErrs[msg.project] = msg.err
	if msg.err != nil {
		return
	}
	var total usage
	for _, u := range msg.usages {
		total.cpu += u.CPU
		total.memory += u.Memory
	}
	m.measured[msg.project] = msg.usages
	history := append(m.usages[msg.project], total)
	m.usages[msg.project] = history[max(0, len(history)-maxUsages):]
}

// defaultScanDir propose le dossier qui contient le projet choisi.
func (m *model) defaultScanDir() string {
	if p := m.current(); p != nil && p.Dir() != "" {
		return filepath.Dir(p.Dir())
	}
	return "/srv"
}
