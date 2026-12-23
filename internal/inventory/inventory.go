// Package inventory rassemble les projets du serveur : ceux de l'historique,
// et ceux qu'un dossier contient sans avoir jamais été déployés.
package inventory

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/state"
)

const (
	dockerTimeout = 15 * time.Second
	// maxInspections borne les appels simultanés à Docker.
	maxInspections = 4
)

// Project est un projet connu de l'historique ou trouvé sur le disque.
type Project struct {
	Name string
	// ConfigPath est le chemin de tack.yml, "" si aucun enregistrement ne l'a
	// noté (déploiements antérieurs à ce champ).
	ConfigPath string
	// LiveTag est la version en production, "" s'il n'y en a pas.
	LiveTag string
	// Last est le dernier enregistrement, nil si le projet n'a jamais été déployé.
	Last *state.Record
	// Containers est nil si le projet n'utilise pas la section compose, ou si
	// leur état n'a pas pu être lu.
	Containers *Containers
	// Problems explique ce qui n'a pas pu être lu.
	Problems []string
}

// Containers compte les conteneurs des services versionnés.
type Containers struct {
	Running, Total int
}

// Dir renvoie le dossier du projet, "" s'il est inconnu.
func (p *Project) Dir() string {
	if p.ConfigPath == "" {
		return ""
	}
	return filepath.Dir(p.ConfigPath)
}

func (p *Project) problemf(format string, args ...any) {
	p.Problems = append(p.Problems, fmt.Sprintf(format, args...))
}

// Collect renvoie les projets de l'historique root, triés par nom, avec
// l'état de leurs conteneurs. Si scanDir n'est pas vide, les tack.yml de ce
// dossier les complètent. Un projet illisible n'empêche pas de voir les autres.
func Collect(ctx context.Context, root, scanDir string) ([]*Project, error) {
	names, err := state.Projects(root)
	if err != nil {
		return nil, err
	}
	var projects []*Project
	for _, name := range names {
		projects = append(projects, fromHistory(root, name))
	}
	if scanDir != "" {
		found, err := scan(scanDir)
		if err != nil {
			return nil, err
		}
		projects = merge(projects, found)
	}
	inspectAll(ctx, projects)
	slices.SortStableFunc(projects, func(a, b *Project) int { return strings.Compare(a.Name, b.Name) })
	return projects, nil
}

func fromHistory(root, name string) *Project {
	p := &Project{Name: name}
	records, err := state.New(root, name).List()
	if err != nil {
		p.problemf("historique illisible : %v", err)
		return p
	}
	p.LiveTag, _ = state.LiveVersion(records)
	if len(records) > 0 {
		p.Last = records[0]
	}
	for _, r := range records {
		if r.ConfigPath != "" {
			p.ConfigPath = r.ConfigPath
			break
		}
	}
	return p
}

// merge ajoute à known les projets trouvés sur le disque. L'historique étant
// rangé par nom, deux dossiers de même nom sont signalés.
func merge(known, found []*Project) []*Project {
	for _, f := range found {
		i := slices.IndexFunc(known, func(p *Project) bool { return p.Name == f.Name })
		switch {
		case i < 0:
			known = append(known, f)
		case known[i].ConfigPath == "":
			known[i].ConfigPath = f.ConfigPath
		case known[i].ConfigPath != f.ConfigPath:
			known[i].problemf("%s porte le même nom : les deux partageraient le même historique", f.ConfigPath)
		}
	}
	return known
}

func inspectAll(ctx context.Context, projects []*Project) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, maxInspections)
	for _, p := range projects {
		if p.ConfigPath == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			p.inspect(ctx)
		}()
	}
	wg.Wait()
}

// inspect lit tack.yml, puis l'état des conteneurs s'il décrit un projet Compose.
func (p *Project) inspect(ctx context.Context) {
	cfg, _, err := config.Load(p.ConfigPath, config.Options{SkipDocker: true})
	if err != nil {
		p.problemf("%v", err)
		return
	}
	if cfg.Name != p.Name {
		p.problemf("%s décrit maintenant le projet %s", p.ConfigPath, cfg.Name)
		return
	}
	if cfg.Compose == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	list, err := docker.ComposePS(ctx, cfg.Dir, cfg.Compose.File, cfg.ComposeEnv(p.LiveTag), cfg.Compose.Services)
	if err != nil {
		p.problemf("conteneurs : %v", err)
		return
	}
	p.Containers = &Containers{Total: len(list)}
	for _, c := range list {
		if c.State == config.StateRunning && c.Health != "unhealthy" {
			p.Containers.Running++
		}
	}
}
