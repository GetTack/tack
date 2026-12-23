package engine

import (
	"context"
	"fmt"

	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// DownOptions règle l'arrêt d'un projet.
type DownOptions struct {
	Options
	// Confirm demande confirmation, comme dans RollbackOptions.
	Confirm func(ctx context.Context, question string) bool
}

// Down arrête ce que le projet a déployé et renvoie le code de sortie : 0 si
// tout est arrêté, 1 si une étape échoue.
func Down(opts DownOptions) int {
	s, code := start(opts.Options)
	if s == nil {
		return code
	}
	defer s.close()
	if len(s.proj.Down) == 0 {
		s.con.printf("✗ %s ne dit pas comment arrêter le projet. Ajoutez par exemple :\n\n  down:\n    steps:\n      - name: stop\n        run: systemctl stop %s\n\n", opts.ConfigPath, s.proj.Name)
		return ExitConfig
	}
	history, err := s.store.List()
	if err != nil {
		s.con.printf("✗ historique illisible : %v\n", err)
		return ExitInternal
	}
	// Pas la version en production : un déploiement raté a pu laisser tourner
	// quelque chose sans qu'aucune version ne soit en ligne.
	if len(history) == 0 {
		s.con.printf("✗ %s n'a jamais été déployé par tack : rien à arrêter\n", s.proj.Name)
		return ExitFailed
	}
	if last := history[0]; last == state.Stopped(history) {
		s.con.printf("✓ %s est déjà arrêté, depuis le %s\n", s.proj.Name, last.StartedAt.Local().Format("02/01 15:04"))
		return ExitSucceeded
	}
	stopped := history[0]
	if _, id := state.LiveVersion(history); id != "" {
		if live := state.Find(history, id); live != nil {
			stopped = live
		}
	}
	s.con.printf("Arrêt de %s :\n", s.proj.Name)
	planSteps(s.con, s.proj.Down, nil, false)
	if opts.Confirm != nil && !opts.Confirm(s.intr.ctx, fmt.Sprintf("Arrêter %s (%s) ? Il ne répondra plus jusqu'au prochain déploiement.", s.proj.Name, stopped.Tag)) {
		if s.intr.ctx.Err() != nil {
			s.con.printf("✗ interrompu\n")
			return ExitAborted
		}
		s.con.printf("arrêt annulé\n")
		return ExitFailed
	}

	d := &deployment{session: s, steps: s.proj.Down}
	rec := s.newRecord(state.KindDown, stopped.SHA, stopped.Tag, stopped.Branch)
	rec.PreviousTag, _ = state.LiveVersion(history)
	rec.Steps = pending(d.steps)
	d.vars = baseVars(s.proj).with(builtins(rec, state.KindDown, rec.Tag, rec.PreviousTag))
	if err := s.begin(rec, d.vars); err != nil {
		s.con.printf("✗ %v\n", err)
		return ExitInternal
	}
	d.runDown()
	return s.finish()
}

func (d *deployment) runDown() {
	rec := d.rec
	globalTimeout := fmt.Errorf("délai global dépassé (timeout: %s)", logx.FormatDuration(d.proj.Timeout))
	ctx, cancel := context.WithTimeoutCause(d.intr.ctx, d.proj.Timeout, globalTimeout)
	defer cancel()
	f := d.runSteps(ctx, globalTimeout)
	if f == nil {
		rec.Status = state.StatusSucceeded
		return
	}
	rec.Status = state.StatusFailed
	if f.reason != state.ReasonStepFailed {
		rec.Status = state.StatusAborted
	}
	rec.Reason = f.reason
	rec.FailedStep = f.step
	rec.Error = f.err.Error()
	if f.step != "" {
		rec.Error = f.step + " : " + rec.Error
	}
	d.addWarning("arrêt inachevé : une partie du projet peut encore tourner, relancez tack down")
}
