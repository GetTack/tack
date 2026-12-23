package tui

import (
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/gettack/tack/internal/inventory"
)

type forgetMsg struct {
	project, output string
	err             error
}

// drawMissing remplace le détail d'un projet dont le tack.yml a disparu : rien
// d'autre n'est possible que le retirer, ou le retrouver.
func (m *model) drawMissing(c *canvas, p *inventory.Project, right, bottom int) {
	c.put(2, 2, cut(p.Name, 30), bold)
	c.put(2, 4, " PROJECT NOT FOUND ", alert)
	y := c.putWrapped(2, 6, right-4, 3, p.ConfigPath+" no longer exists: the project was deleted or moved.", plain)
	if len(p.Leftovers) > 0 {
		y = c.putWrapped(2, y, right-4, 2, "! still running: "+strings.Join(p.Leftovers, ", "), warn)
	}
	y++
	if y+1 >= bottom {
		return
	}
	x := c.put(2, y, " x ", key)
	c.put(x, y, " remove it from tack", bold)
	c.put(2, y+1, cut("Moved? Deploy it from there: its history follows.", right-4), dim)
}

func (m *model) pressForget(k string) tea.Cmd {
	switch k {
	case "enter":
		p := m.current()
		if !p.Missing || m.forgetting {
			return nil
		}
		m.forgetting, m.forgetError = true, ""
		exe, name := m.opts.Executable, p.Name
		return func() tea.Msg {
			out, err := exec.Command(exe, "forget", "--yes", "--", name).CombinedOutput()
			return forgetMsg{project: name, output: strings.TrimSpace(string(out)), err: err}
		}
	case "esc":
		m.forgetError = ""
		return m.show(screenHome)
	}
	return nil
}

func (m *model) setForgotten(msg forgetMsg) tea.Cmd {
	m.forgetting = false
	if msg.err != nil {
		m.forgetError = msg.output
		if m.forgetError == "" {
			m.forgetError = msg.err.Error()
		}
		return nil
	}
	m.projects = slices.DeleteFunc(m.projects, func(p *inventory.Project) bool { return p.Name == msg.project })
	m.selected = clamp(m.selected, len(m.projects))
	m.inventoryAt = time.Time{}
	return m.show(screenHome)
}

func (m *model) drawForget(c *canvas) {
	p := m.current()
	c.right(2, cutPath(p.ConfigPath, c.w-50), dim)
	if !p.Missing {
		c.put(2, 2, "This project exists again", bold)
		drawKeys(c, hint{"Esc", "back"})
		return
	}
	c.put(2, 2, "Remove "+cut(p.Name, 30)+" from tack?", bold)
	c.put(2, 4, "This deletes its history: "+count(len(p.Records), "deployment")+" and their logs. It cannot be undone.", warn)
	y := 6
	if len(p.Leftovers) > 0 {
		y = c.putWrapped(2, y, c.w-4, 3, "! These containers keep running: "+strings.Join(p.Leftovers, ", ")+". To delete them: docker rm -f "+strings.Join(p.Leftovers, " "), warn) + 1
	}
	c.put(2, y, "tack stops nothing that the project left running, and keeps its secrets file.", dim)
	if m.forgetError != "" {
		c.putWrapped(2, y+2, c.w-4, 4, m.forgetError, bad)
	}
	if m.forgetting {
		c.put(2, y+2, m.spin()+" removing", blue)
	}
	drawKeys(c, hint{"↵", "remove"}, hint{"Esc", "cancel"})
}
