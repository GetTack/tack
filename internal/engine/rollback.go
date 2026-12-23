package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// rollback restaure la version cible après un échec ou une interruption
// survenus après l'activation.
func (d *deployment) rollback() {
	rec := d.rec
	rec.Status = state.StatusRollingBack
	rec.Rollback = &state.Rollback{TargetID: d.targetID, TargetTag: d.targetTag, Steps: pending(d.proj.Rollback)}
	d.save()
	if names := executedIrreversible(rec.Steps); len(names) > 0 {
		d.addWarning(fmt.Sprintf("le rollback n'annule pas les étapes non réversibles déjà exécutées : %s", strings.Join(names, ", ")))
	}
	d.con.printf("↺ rollback vers %s\n", d.targetTag)
	d.log.Event("", "rollback vers "+d.targetTag)
	v := baseVars(d.proj).with(builtins(rec, state.KindRollback, d.targetTag, rec.Tag))
	if err := d.runRollbackSteps(rec.Rollback.Steps, v); err != nil {
		rec.Status = state.StatusRollbackFailed
		rec.Error += " ; rollback en échec : " + err.Error()
		return
	}
	rec.Status = state.StatusRolledBack
}

// runRollbackSteps exécute les étapes du bloc rollback. Leur on_fail est
// ignoré : le premier échec arrête le rollback. Le rollback a son propre
// budget (timeout du projet), indépendant du délai global déjà consommé.
func (d *deployment) runRollbackSteps(results []state.StepResult, v vars) error {
	ctx, cancel := d.intr.enterRollback(d.proj.Timeout, &rollbackTimeoutError{d.proj.Timeout})
	defer cancel()
	for i, step := range d.proj.Rollback {
		if ctx.Err() != nil {
			skipPending(results)
			return context.Cause(ctx)
		}
		if err := d.execStep(ctx, "  ", &results[i], step, v); err != nil {
			skipPending(results)
			return fmt.Errorf("%s : %w", step.Name, err)
		}
	}
	return nil
}

// rollbackTimeoutError est la cause d'un rollback qui dépasse son budget.
type rollbackTimeoutError struct {
	budget time.Duration
}

func (e *rollbackTimeoutError) Error() string {
	return fmt.Sprintf("délai du rollback dépassé (timeout: %s)", logx.FormatDuration(e.budget))
}

func executedIrreversible(results []state.StepResult) []string {
	var names []string
	for _, r := range results {
		if !r.Reversible && (r.Status == state.StepOK || r.Status == state.StepFailed) {
			names = append(names, r.Name)
		}
	}
	return names
}

// RollbackOptions règle un rollback manuel.
type RollbackOptions struct {
	Options
	// Ref désigne la cible (ID, SHA ou tag) ; vide : le dernier deploy
	// réussi différent de la version en production.
	Ref string
	// Confirm demande confirmation ; nil pour ne pas demander (--yes). Il
	// doit rendre la main quand ctx se termine.
	Confirm func(ctx context.Context, question string) bool
}

// Rollback restaure une version déployée avec succès et renvoie le code de
// sortie : 0 si le rollback réussit, 1 sinon. Avec une section release, les
// codes sont ceux d'un déploiement.
func Rollback(opts RollbackOptions) int {
	s, code := start(opts.Options)
	if s == nil {
		return code
	}
	defer s.close()
	if s.proj.Rollback == nil {
		s.con.printf("✗ aucun bloc rollback ni section compose dans %s : rien à exécuter\n", opts.ConfigPath)
		return ExitConfig
	}
	history, err := s.store.List()
	if err != nil {
		s.con.printf("✗ historique illisible : %v\n", err)
		return ExitInternal
	}
	target, err := state.FindRollbackTarget(history, opts.Ref)
	if err != nil {
		s.con.printf("✗ %v\n", err)
		return ExitFailed
	}
	liveTag, _ := state.LiveVersion(history)
	question := fmt.Sprintf("Revenir à %s (deploy %s du %s) ?", target.Tag, target.ID, target.StartedAt.Local().Format("02/01 15:04"))
	if target.Tag == liveTag {
		question = fmt.Sprintf("%s est déjà la version en production. Réappliquer %s ?", target.Tag, target.ID)
	}
	if opts.Confirm != nil && !opts.Confirm(s.intr.ctx, question) {
		if s.intr.ctx.Err() != nil {
			s.con.printf("✗ interrompu\n")
			return ExitAborted
		}
		s.con.printf("rollback annulé\n")
		return ExitFailed
	}

	d := &deployment{session: s, steps: s.proj.ReleaseSteps(), targetTag: target.Tag, targetID: target.ID}
	rec := s.newRecord(state.KindRollback, target.SHA, target.Tag, target.Branch)
	rec.PreviousTag = liveTag
	rec.Rollback = &state.Rollback{TargetID: target.ID, TargetTag: target.Tag, Steps: pending(s.proj.Rollback)}
	if s.proj.Release != nil {
		// La version cible ne tourne plus : elle est essayée puis mise en
		// production comme une nouvelle version.
		d.prepareRelease(rec, history)
		rec.Steps = pending(d.steps)
		rec.Rollback.Steps = []state.StepResult{}
	}
	d.vars = baseVars(s.proj).with(builtins(rec, state.KindRollback, target.Tag, liveTag))
	if err := s.begin(rec, d.vars); err != nil {
		s.con.printf("✗ %v\n", err)
		return ExitInternal
	}
	s.con.printf("%s · rollback manuel vers %s (%s) · %s\n", rec.Project, target.Tag, target.ID, rec.Host)
	if s.proj.Release != nil {
		d.run()
		return s.finish()
	}
	rec.Status = state.StatusSucceeded
	if err := d.runRollbackSteps(rec.Rollback.Steps, d.vars); err != nil {
		rec.Status = state.StatusFailed
		rec.Error = err.Error()
		var budget *rollbackTimeoutError
		switch {
		case errors.Is(err, errForced):
			rec.Reason = state.ReasonInterrupted
		case errors.As(err, &budget):
			rec.Reason = state.ReasonTimeout
		default:
			rec.Reason = state.ReasonStepFailed
		}
	}
	return s.finish()
}
