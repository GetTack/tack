// Package inventory rassemble les projets du serveur : ceux de l'historique,
// et ceux qu'un dossier contient sans avoir jamais été déployés.
package inventory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/door"
	"github.com/gettack/tack/internal/gitx"
	"github.com/gettack/tack/internal/state"
)

const (
	// inspectTimeout borne les appels à Git, à la porte et à Docker d'un projet.
	inspectTimeout = 15 * time.Second
	// maxAhead borne les commits décrits par projet.
	maxAhead = 20
	// maxInspections borne les appels simultanés à Docker.
	maxInspections = 4
)

// Sources dit où chercher les projets, en plus de l'historique Root.
type Sources struct {
	Root string
	// ConfigPaths liste des tack.yml à inclure.
	ConfigPaths []string
	// ScanDir est un dossier à explorer, "" pour s'en passer.
	ScanDir string
}

// Project est un projet connu de l'historique ou trouvé sur le disque.
type Project struct {
	Name string
	// ConfigPath est le chemin de tack.yml, "" si aucun enregistrement ne l'a
	// noté (déploiements antérieurs à ce champ).
	ConfigPath string
	// Config est la configuration résolue, nil si elle n'a pas pu être lue.
	Config *config.Project
	// Records est l'historique, du plus récent au plus ancien.
	Records []*state.Record
	// LiveTag est la version en production, "" s'il n'y en a pas.
	LiveTag string
	// Last est le dernier enregistrement, nil si le projet n'a jamais été déployé.
	Last *state.Record
	// Source est l'état du dépôt ; SourceErr dit pourquoi il est inconnu.
	Source    gitx.Source
	SourceErr error
	// Ahead liste les derniers commits pas encore en production, AheadTotal
	// les compte tous. Ils n'ont de sens que si AheadKnown : le projet et sa
	// version en production doivent venir de Git.
	Ahead      []gitx.Commit
	AheadTotal int
	AheadKnown bool
	// Autodeploys indique que chaque nouveau commit est déployé tout seul.
	Autodeploys bool
	// DoorErr est l'erreur de la porte, nil si elle répond ou n'est pas utilisée.
	DoorErr error
	// Containers est nil si le projet n'utilise pas la section compose, ou si
	// leur état n'a pas pu être lu.
	Containers *Containers
	// Missing indique que ConfigPath n'existe plus : projet supprimé ou déplacé.
	Missing bool
	// Leftovers liste les conteneurs qu'un projet disparu a laissés.
	Leftovers []string
	// Problems explique ce qui n'a pas pu être lu.
	Problems []string
}

// Containers compte les conteneurs des services versionnés.
type Containers struct {
	Running, Total int
	List           []docker.Container
}

// Healthy indique un conteneur qui tourne sans échouer à son healthcheck.
func Healthy(c docker.Container) bool {
	return c.State == config.StateRunning && c.Health != "unhealthy"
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
// l'état de leur dépôt et de leurs conteneurs. Un projet illisible n'empêche
// pas de voir les autres.
func Collect(ctx context.Context, src Sources) ([]*Project, error) {
	names, err := state.Projects(src.Root)
	if err != nil {
		return nil, err
	}
	var projects []*Project
	for _, name := range names {
		projects = append(projects, fromHistory(src.Root, name))
	}
	for _, path := range src.ConfigPaths {
		name, err := config.ReadName(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			// inspect dira ce qui ne va pas dans ce fichier.
			name = filepath.Base(filepath.Dir(path))
		}
		projects = merge(projects, []*Project{{Name: name, ConfigPath: path}})
	}
	if src.ScanDir != "" {
		found, err := scan(src.ScanDir)
		if err != nil {
			return nil, err
		}
		projects = merge(projects, found)
	}
	inspectAll(ctx, src.Root, projects)
	slices.SortStableFunc(projects, func(a, b *Project) int { return strings.Compare(a.Name, b.Name) })
	return projects, nil
}

func fromHistory(root, name string) *Project {
	p := &Project{Name: name}
	records, err := state.New(root, name).List()
	if err != nil {
		p.problemf("cannot read the history: %v", err)
		return p
	}
	p.SetRecords(records)
	p.ConfigPath = state.ConfigPath(records)
	if p.ConfigPath != "" {
		_, err := os.Stat(p.ConfigPath)
		p.Missing = errors.Is(err, fs.ErrNotExist)
	}
	return p
}

// SetRecords remplace l'historique et ce qui en découle.
func (p *Project) SetRecords(records []*state.Record) {
	p.Records = records
	p.LiveTag, _ = state.LiveVersion(records)
	p.Last = nil
	if len(records) > 0 {
		p.Last = records[0]
	}
}

// merge ajoute à known les projets trouvés sur le disque. L'historique étant
// rangé par nom, deux dossiers de même nom sont signalés.
func merge(known, found []*Project) []*Project {
	for _, f := range found {
		i := slices.IndexFunc(known, func(p *Project) bool { return p.Name == f.Name })
		switch {
		case i < 0:
			known = append(known, f)
		case known[i].ConfigPath == "", known[i].Missing:
			// Sans chemin connu, ou déplacé : c'est le même projet.
			known[i].ConfigPath, known[i].Missing = f.ConfigPath, false
		case known[i].ConfigPath != f.ConfigPath:
			known[i].problemf("%s has the same name: both would share the same history", f.ConfigPath)
		}
	}
	return known
}

func inspectAll(ctx context.Context, root string, projects []*Project) {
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
			p.inspect(ctx, root)
		}()
	}
	wg.Wait()
}

// inspect lit tack.yml, puis l'état du dépôt, de la porte et des conteneurs.
func (p *Project) inspect(ctx context.Context, root string) {
	if p.Missing {
		p.inspectMissing(ctx)
		return
	}
	cfg, _, err := config.Load(p.ConfigPath, config.Options{SkipDocker: true})
	if err != nil {
		p.problemf("%v", err)
		return
	}
	if cfg.Name != p.Name {
		p.problemf("%s now describes the project %s", p.ConfigPath, cfg.Name)
		return
	}
	p.Config = cfg
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	p.inspectSource(ctx)
	p.inspectAutodeploy(root)
	if cfg.Release != nil && cfg.Release.Door != nil {
		p.DoorErr = door.Check(ctx, state.New(root, p.Name).DoorSocket(), cfg.Release.Door.Listen, cfg.Release.Door.Protocols)
	}
	if cfg.Compose == nil {
		return
	}
	list, err := docker.ComposePS(ctx, cfg.Dir, cfg.Compose.File, cfg.ComposeEnv(p.LiveTag), cfg.Compose.Services)
	if err != nil {
		p.problemf("containers: %v", cfg.ExplainCompose(err))
		return
	}
	p.Containers = &Containers{Total: len(list), List: list}
	for _, c := range list {
		if Healthy(c) {
			p.Containers.Running++
		}
	}
}

// inspectMissing cherche ce qu'un projet disparu a laissé tourner. Sans Docker,
// il n'y a pas de conteneur à trouver : l'erreur n'apprendrait rien.
func (p *Project) inspectMissing(ctx context.Context) {
	p.problemf("project not found: %s no longer exists (to remove it: tack forget %s)", p.ConfigPath, p.Name)
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	p.Leftovers, _ = docker.Leftovers(ctx, p.Dir())
	if len(p.Leftovers) > 0 {
		p.problemf("still running: %s", strings.Join(p.Leftovers, ", "))
	}
}

// inspectAutodeploy signale un suivi demandé mais absent ou bloqué. Un projet
// sans version en production n'a pas encore de suivi, ou l'a mis en pause.
func (p *Project) inspectAutodeploy(root string) {
	if !p.Config.Git.Autodeploy || p.LiveTag == "" {
		return
	}
	followed, err := state.New(root, p.Name).FollowStatus()
	switch {
	case err != nil:
		p.problemf("autodeploy: %v", err)
	case followed == nil:
		p.problemf("autodeploy: nothing follows the branch, run tack deploy again")
	case followed.Problem != "":
		p.problemf("autodeploy: %s", followed.Problem)
	default:
		p.Autodeploys = true
	}
}

// inspectSource compare le dépôt à la version en production.
func (p *Project) inspectSource(ctx context.Context) {
	p.Source, p.SourceErr = gitx.Inspect(ctx, p.Config.Dir)
	if p.SourceErr != nil || p.Source.SHA == "" {
		return
	}
	_, id := state.LiveVersion(p.Records)
	if live := state.Find(p.Records, id); live != nil && live.SHA != "" {
		p.Ahead, p.AheadTotal, p.SourceErr = gitx.Since(ctx, p.Config.Dir, live.SHA, maxAhead)
		p.AheadKnown = p.SourceErr == nil
	}
}
