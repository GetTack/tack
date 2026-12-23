// Package follow surveille la branche d'un projet et déploie chaque nouveau
// commit. Il ne retente jamais un commit déjà déployé, réussi ou non : un
// échec ne tourne pas en boucle, et un retour arrière manuel n'est pas défait.
package follow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/gitx"
	"github.com/gettack/tack/internal/state"
)

const (
	// remoteTimeout borne la lecture de la branche distante.
	remoteTimeout = time.Minute
	// pullTimeout borne la mise à jour du dépôt. Elle n'est pas coupée par
	// l'arrêt du suivi : Git laisserait son propre verrou derrière lui.
	pullTimeout = 5 * time.Minute
)

// Options règle le suivi d'une branche.
type Options struct {
	// ConfigPath est le chemin absolu de tack.yml.
	ConfigPath string
	// Every remplace git.check s'il n'est pas nul.
	Every time.Duration
	// Autodeploy ne suit la branche que tant que git.autodeploy est activé.
	Autodeploy bool
	// Announce signale un nouveau commit, une seule fois et sans attendre :
	// une notification ne retarde pas le déploiement.
	Announce func(p *config.Project, sha string)
	// Problem publie ce qui empêche de déployer, "" si tout va bien.
	Problem func(problem string)
	// Deploy déploie le commit courant du projet et attend la fin, ou celle
	// de ctx. Le résultat se lit dans l'historique.
	Deploy func(ctx context.Context) error
	// Logf écrit une ligne du journal.
	Logf func(format string, args ...any)
}

type follower struct {
	Options
	// proj est la dernière configuration valide : un commit qui casse tack.yml
	// ne doit pas empêcher de récupérer celui qui le répare.
	proj  *config.Project
	store *state.Store
	// problem est le dernier problème écrit : il n'est pas répété à chaque tour.
	problem string
	// announced est le dernier commit signalé.
	announced string
}

// urlCredentials repère un identifiant placé dans l'URL du dépôt distant.
var urlCredentials = regexp.MustCompile(`://[^/@\s]+@`)

// Run suit la branche de proj jusqu'à la fin de ctx.
func Run(ctx context.Context, proj *config.Project, opts Options) {
	f := &follower{Options: opts, proj: proj, store: state.New(state.Root(), proj.Name)}
	for {
		err := f.check(ctx)
		if ctx.Err() != nil {
			return
		}
		f.report(err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(f.interval()):
		}
	}
}

// interval suit git.check : il change sans redémarrer le suivi.
func (f *follower) interval() time.Duration {
	if f.Every > 0 {
		return f.Every
	}
	return f.proj.Git.CheckInterval()
}

func (f *follower) report(err error) {
	problem := ""
	if err != nil {
		problem = urlCredentials.ReplaceAllString(err.Error(), "://***@")
	}
	if problem == f.problem {
		return
	}
	f.problem = problem
	f.Problem(problem)
	if problem == "" {
		f.Logf("✓ following again")
		return
	}
	f.Logf("⚠ %s", problem)
}

// check déploie le dernier commit de la branche s'il est nouveau. Une erreur
// dit pourquoi le suivi n'avance pas ; le tour suivant réessaie.
func (f *follower) check(ctx context.Context) error {
	invalid := f.reload()
	if errors.Is(invalid, errRenamed) {
		return invalid
	}
	if f.Autodeploy && !f.proj.Git.Autodeploy {
		return errDisabled
	}
	records, err := f.store.List()
	if err != nil {
		return fmt.Errorf("cannot read the history: %w", err)
	}
	if err := paused(records); err != nil {
		return err
	}
	remoteCtx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	git := f.proj.Git
	tip, err := gitx.RemoteHead(remoteCtx, f.proj.Dir, git.Remote, git.Branch)
	if err != nil {
		return err
	}
	if state.Attempted(records, tip) {
		return nil
	}
	if f.announced != tip {
		f.announced = tip
		f.Logf("↓ %s/%s: new commit %s", git.Remote, git.Branch, tip[:min(7, len(tip))])
		f.Announce(f.proj, tip)
	}
	if err := f.pull(ctx, tip); err != nil {
		if errors.Is(err, state.ErrLocked) {
			return nil // un déploiement est en cours : au tour suivant
		}
		return err
	}
	if ctx.Err() != nil {
		return nil // le commit sera déployé à la reprise du suivi
	}
	if err := f.validate(); err != nil {
		return err
	}
	return f.Deploy(ctx)
}

// errRenamed arrête le suivi d'un projet renommé : son historique n'est plus
// le même, et l'ancien nom tourne peut-être encore.
var errRenamed = errors.New("the project name changed in tack.yml: deploy it by hand, then restart tack follow")

// errDisabled met en pause le service quand autodeploy est retiré de tack.yml.
var errDisabled = errors.New("paused: git.autodeploy is not true in tack.yml")

// reload relit tack.yml et garde la configuration précédente s'il est invalide.
func (f *follower) reload() error {
	p, _, err := config.Load(f.ConfigPath, config.Options{SkipDocker: true})
	if err != nil {
		return err
	}
	if p.Name != f.proj.Name {
		return errRenamed
	}
	f.proj = p
	return nil
}

// validate vérifie entièrement tack.yml, comme le fera le déploiement : un
// refus s'écrit ainsi une seule fois, et non à chaque tour.
func (f *follower) validate() error {
	if err := f.reload(); err != nil {
		return err
	}
	_, _, err := config.Load(f.ConfigPath, config.Options{})
	return err
}

// paused refuse de déployer là où quelqu'un doit décider.
func paused(records []*state.Record) error {
	if state.Stopped(records) != nil {
		return errors.New("paused: the project was stopped with tack down; tack deploy or tack rollback resumes")
	}
	if len(records) > 0 && records[0].Status == state.StatusRollbackFailed {
		return errors.New("paused: the last rollback failed, manual action required (see tack logs); a deployment by hand resumes")
	}
	return nil
}

// pull amène le dépôt au commit tip, en tenant le verrou du projet : le code
// ne doit pas changer pendant un déploiement lancé à la main.
func (f *follower) pull(ctx context.Context, tip string) error {
	if err := f.store.Init(); err != nil {
		return fmt.Errorf("cannot access the history: %w", err)
	}
	lock, err := f.store.TryLock()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()
	if err := lock.SetInfo(state.LockInfo{PID: os.Getpid(), StartedAt: time.Now()}); err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pullTimeout)
	defer cancel()
	git := f.proj.Git
	src, err := gitx.Inspect(ctx, f.proj.Dir)
	switch {
	case err != nil:
		return err
	case src.Dirty():
		return src.ModifiedError("commit them, or undo them with git restore")
	case src.SHA != tip && gitx.Contains(ctx, f.proj.Dir, tip):
		return fmt.Errorf("the local repository is ahead of %s/%s: push its commits", git.Remote, git.Branch)
	}
	_, err = gitx.Pull(ctx, f.proj.Dir, git.Remote, git.Branch)
	return err
}
