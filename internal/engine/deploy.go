package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gettack/tack/internal/check"
	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/gitx"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// DeployOptions règle un déploiement.
type DeployOptions struct {
	Options
	// Pull met à jour la branche avant de déployer (en plus de git.pull).
	Pull bool
	// AllowDirty accepte des fichiers suivis modifiés.
	AllowDirty bool
}

// Deploy déploie le commit courant du projet et renvoie le code de sortie.
func Deploy(opts DeployOptions) int {
	s, code := start(opts.Options)
	if s == nil {
		return code
	}
	defer s.close()

	src, code := s.resolveSource(opts)
	if code != 0 {
		return code
	}
	history, err := s.store.List()
	if err != nil {
		s.con.printf("✗ historique illisible : %v\n", err)
		return ExitInternal
	}
	d := &deployment{session: s, steps: s.proj.Steps}
	rec := s.newRecord(state.KindDeploy, src.SHA, src.ShortSHA(), src.Branch)
	rec.Dirty = src.Dirty
	rec.PreviousTag, _ = state.LiveVersion(history)
	if s.proj.Release != nil {
		d.prepareRelease(rec, history)
	} else {
		d.targetTag, d.targetID = state.RollbackTarget(history, rec.Tag)
	}
	rec.Steps = pending(d.steps)
	d.vars = baseVars(s.proj).with(builtins(rec, state.KindDeploy, rec.Tag, rec.PreviousTag))
	if err := s.begin(rec, d.vars); err != nil {
		s.con.printf("✗ %v\n", err)
		return ExitInternal
	}
	s.con.header(rec)
	d.run()
	return s.finish()
}

var errPullWithoutGit = errors.New("--pull et git.pull demandent un dépôt Git : le projet n'est pas dans un dépôt")

// resolveSource vérifie le dépôt Git et, avec --pull ou git.pull, le met à
// jour en avance rapide. Si HEAD a changé, tack.yml est relu : c'est la
// version du commit déployé qui fait foi.
func (s *session) resolveSource(opts DeployOptions) (gitx.Source, int) {
	ctx := s.intr.ctx
	fail := func(err error) (gitx.Source, int) {
		if ctx.Err() != nil {
			s.con.printf("✗ interrompu avant le déploiement\n")
			return gitx.Source{}, ExitAborted
		}
		s.con.printf("✗ %v\n", err)
		return gitx.Source{}, ExitFailed
	}
	src, err := gitx.Inspect(ctx, s.proj.Dir)
	if err != nil {
		return fail(err)
	}
	if src.Dirty && !opts.AllowDirty {
		return fail(errors.New("des fichiers suivis par Git sont modifiés : commitez-les, ou relancez avec --allow-dirty"))
	}
	if opts.Pull || s.proj.Git.Pull {
		if src.SHA == "" {
			return fail(errPullWithoutGit)
		}
		changed, err := gitx.Pull(ctx, s.proj.Dir, s.proj.Git.Remote, s.proj.Git.Branch)
		if err != nil {
			return fail(err)
		}
		if changed {
			before := src.ShortSHA()
			if src, err = gitx.Inspect(ctx, s.proj.Dir); err != nil {
				return fail(err)
			}
			s.con.printf("↓ %s/%s : %s → %s\n", s.proj.Git.Remote, s.proj.Git.Branch, before, src.ShortSHA())
			if code := s.reloadConfig(); code != 0 {
				return src, code
			}
		}
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	return src, 0
}

func (s *session) reloadConfig() int {
	name := s.proj.Name
	if code := s.loadConfig(config.Options{}); code != 0 {
		return code
	}
	if s.proj.Name != name {
		s.con.printf("✗ le nom du projet a changé (%s → %s) avec la mise à jour : relancez tack deploy\n", name, s.proj.Name)
		return ExitConfig
	}
	return 0
}

// deployment est un déploiement en cours.
type deployment struct {
	*session
	steps []config.Step
	// vars est l'environnement des étapes principales.
	vars vars
	// targetTag et targetID désignent la version à restaurer en cas de
	// rollback ; vides s'il n'y en a pas.
	targetTag, targetID string
	// switchUncertain et trialStarted ne servent qu'avec une section release.
	switchUncertain, trialStarted bool
}

// failure décrit l'arrêt des étapes principales.
type failure struct {
	step   string
	err    error
	onFail string
	reason string
}

// run exécute les étapes, fixe l'état final de l'enregistrement et retire
// l'essai d'une release qui n'est pas restée en production.
func (d *deployment) run() {
	d.runToStatus()
	if d.trialStarted && !d.rec.Confirmed && (!d.rec.Activated || d.rec.Status == state.StatusRolledBack) {
		d.discardTrial()
	}
}

func (d *deployment) runToStatus() {
	rec := d.rec
	globalTimeout := fmt.Errorf("délai global dépassé (timeout: %s)", logx.FormatDuration(d.proj.Timeout))
	ctx, cancel := context.WithTimeoutCause(d.intr.ctx, d.proj.Timeout, globalTimeout)
	defer cancel()

	f := d.runSteps(ctx, globalTimeout)
	if f == nil {
		rec.Status = state.StatusSucceeded
		return
	}
	var shared *sharedFailureError
	bothFail := errors.As(f.err, &shared)
	if rec.Confirmed && !bothFail {
		// L'ancienne version a pu être arrêtée : revenir en arrière couperait
		// la production.
		rec.Status = state.StatusSucceeded
		d.addWarning(fmt.Sprintf("%v après la confirmation de la nouvelle version, qui reste en production : les étapes suivantes n'ont pas été terminées, l'ancienne version peut encore tourner", f.err))
		return
	}
	rec.Reason = f.reason
	rec.FailedStep = f.step
	rec.Error = f.err.Error()
	if f.step != "" {
		rec.Error = f.step + " : " + rec.Error
	}
	interrupted := f.reason != state.ReasonStepFailed
	switch {
	case bothFail:
		rec.Status = state.StatusFailed
		d.addWarning(fmt.Sprintf("les deux versions échouent : le trafic reste sur %s, et la version précédente tourne encore (emplacement %s)", rec.Tag, rec.PreviousSlot))
	case interrupted && !rec.Activated:
		rec.Status = state.StatusAborted
	case interrupted && d.targetTag == "":
		rec.Status = state.StatusAborted
		d.addWarning("interrompu après le début de l'activation, sans version précédente à restaurer : état de la production incertain")
	case interrupted:
		d.rollback()
	case f.onFail != config.OnFailRollback:
		rec.Status = state.StatusFailed
		if rec.Activated {
			d.addWarning("une étape d'activation a été exécutée avant l'échec : la production peut tourner sur la nouvelle version")
		}
	case d.targetTag == "":
		rec.Status = state.StatusFailed
		rec.Error += " ; aucune version précédente : rollback impossible"
	default:
		d.rollback()
	}
}

func (d *deployment) runSteps(ctx context.Context, globalTimeout error) *failure {
	results := d.rec.Steps
	for i, step := range d.steps {
		if ctx.Err() != nil {
			skipPending(results)
			return &failure{err: context.Cause(ctx), reason: interruptionReason(ctx, globalTimeout)}
		}
		if step.Activates() {
			d.rec.Activated = true
		}
		err := d.execStep(ctx, "", &results[i], step, d.vars)
		switch {
		case err == nil:
			continue
		case ctx.Err() != nil:
			skipPending(results)
			return &failure{step: step.Name, err: err, reason: interruptionReason(ctx, globalTimeout)}
		case step.OnFail == config.OnFailContinue:
			d.addWarning(fmt.Sprintf("étape %s en échec, ignoré (on_fail: continue) : %v", step.Name, err))
			continue
		}
		skipPending(results)
		return &failure{step: step.Name, err: err, onFail: step.OnFail, reason: state.ReasonStepFailed}
	}
	return nil
}

// execStep exécute une étape (run puis check) et tient res à jour. L'erreur
// renvoyée est celle enregistrée dans res, masquée.
func (d *deployment) execStep(ctx context.Context, indent string, res *state.StepResult, step config.Step, v vars) error {
	started := time.Now()
	res.Status = state.StepRunning
	res.StartedAt = &started
	d.save()
	d.con.stepStart(indent, step.Name)
	d.log.Event(step.Name, "début")

	stepTimeout := fmt.Errorf("délai de l'étape dépassé (timeout: %s)", logx.FormatDuration(step.Timeout))
	ctx, cancel := context.WithTimeoutCause(ctx, step.Timeout, stepTimeout)
	defer cancel()
	slot := d.stepSlot(step)
	stepVars := v.with(step.Env).with(d.slotVars(slot))
	out := d.log.Output(step.Name)
	err := d.action(ctx, step, stepVars, out)
	if err == nil && step.Check != nil {
		res.Status = state.StepChecking
		d.save()
		kind := step.Check.Kind()
		err = check.Run(ctx, d.slotCheck(*step.Check, slot), check.Env{
			Dir:    step.Workdir,
			Vars:   stepVars.list(),
			Lookup: stepVars.lookup,
			Output: out.Stdout,
		}, func(attempt int, err error) {
			if err == nil {
				d.log.Note(step.Name, fmt.Sprintf("check %s : réussi (tentative %d/%d)", kind, attempt, step.Check.Retries))
			} else {
				d.log.Note(step.Name, fmt.Sprintf("check %s : tentative %d/%d : %v", kind, attempt, step.Check.Retries, err))
			}
		})
	}
	out.Close()

	finished := time.Now()
	res.FinishedAt = &finished
	res.Status = state.StepOK
	if err != nil {
		res.Status = state.StepFailed
		res.Error = d.log.Mask(err.Error())
		err = &maskedError{msg: res.Error, err: err}
	}
	d.save()
	summary := fmt.Sprintf("%s en %s", res.Status, logx.FormatDuration(res.Duration()))
	if res.Error != "" {
		summary += " : " + res.Error
	}
	d.log.Event(step.Name, summary)
	d.con.stepEnd(indent, res, out.Tail())
	return err
}

// action exécute la partie « faire » d'une étape : son script, ou le
// raccourci compose/prune ou release, implémentés par tack.
func (d *deployment) action(ctx context.Context, step config.Step, v vars, out *logx.Output) error {
	switch {
	case d.stepSlot(step) != "":
		return d.releaseAction(ctx, step, v, out)
	case step.Uses == config.UsesPrune:
		return d.composePrune(ctx, v, out)
	case step.Run != "":
		return d.runScript(ctx, step.Run, step.Workdir, v, out)
	default:
		return nil
	}
}

// maskedError porte le message masqué d'une erreur tout en gardant sa
// chaîne pour errors.Is.
type maskedError struct {
	msg string
	err error
}

func (e *maskedError) Error() string { return e.msg }
func (e *maskedError) Unwrap() error { return e.err }
