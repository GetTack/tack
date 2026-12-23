package tui

import (
	"context"

	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/procusage"
)

// measurable indique que tack sait où trouver ce que le projet fait tourner.
func measurable(p *inventory.Project) bool { return len(running(p)) > 0 || p.LivePort() != 0 }

// measure mesure des conteneurs connus ou, à défaut, ce qui répond sur port :
// le conteneur qui le publie, sinon l'app qui écoute.
func measure(ctx context.Context, containers []string, port int) ([]docker.Usage, error) {
	if len(containers) == 0 {
		// Sans Docker, il n'y a pas de conteneur à trouver : l'erreur
		// n'apprendrait rien.
		containers, _ = docker.PublishedOn(ctx, port)
	}
	if len(containers) > 0 {
		return docker.Stats(ctx, containers)
	}
	app, err := procusage.Measure(ctx, port)
	if err != nil {
		return nil, err
	}
	return []docker.Usage{{Name: app.Name, CPU: app.CPU, Memory: app.Memory}}, nil
}

// drawApp montre la charge d'un projet sans conteneurs connus et renvoie la
// ligne suivante.
func (m *model) drawApp(c *canvas, p *inventory.Project, x, y, room, end int, columns [3]int) int {
	text, s := "", dim
	switch {
	case p.LiveTag == "":
		text = "nothing is live"
	case p.Config != nil && p.Config.Compose != nil:
		text = "containers not read"
	case p.LivePort() == 0:
		text = "no container or local port to measure"
	case m.usageErrs[p.Name] != nil:
		text, s = m.usageErrs[p.Name].Error(), warn
	case len(m.measured[p.Name]) == 0:
		text = m.spin() + " first measurement"
	}
	if text != "" {
		c.put(x, y, cut(text, end-x), s)
		return y + 1
	}
	for _, u := range m.measured[p.Name][:min(room, len(m.measured[p.Name]))] {
		c.put(x, y, cut(u.Name, columns[0]-x-1), plain)
		c.put(columns[0], y, "running", good)
		c.put(columns[1], y, formatCPU(u.CPU), plain)
		c.put(columns[2], y, formatBytes(u.Memory), plain)
		y++
	}
	return y
}
