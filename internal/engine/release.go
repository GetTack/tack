package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/gettack/tack/internal/check"
	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/door"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/runner"
	"github.com/gettack/tack/internal/state"
)

const (
	// portFreeTimeout laisse à une version arrêtée le temps de rendre son port.
	portFreeTimeout = 5 * time.Second
)

func otherSlot(slot string) string {
	if slot == config.SlotA {
		return config.SlotB
	}
	return config.SlotA
}

// trialSlot choisit l'emplacement du prochain essai : jamais celui que la porte
// ou le proxy vise encore, même si le projet a été arrêté depuis. Un essai qui
// n'est pas resté en production laisse sa place au suivant.
func trialSlot(history []*state.Record) string {
	for _, r := range history {
		switch {
		case r.Slot != "" && r.Installed():
			return otherSlot(r.Slot)
		case r.Slot != "":
			return r.Slot
		case r.Kind != state.KindDown && (r.Status == state.StatusSucceeded || r.Status == state.StatusRolledBack):
			// Version installée sans release : aucun emplacement n'est visé.
			return config.SlotA
		}
	}
	return config.SlotA
}

// prepareRelease choisit l'emplacement de l'essai et la version de retour.
func (d *deployment) prepareRelease(rec *state.Record, history []*state.Record) {
	rec.PreviousSlot = state.LiveSlot(history)
	rec.Slot = trialSlot(history)
	d.targetTag, d.targetID = state.ReleaseTarget(history)
	d.switchUncertain = state.SwitchUncertain(history)
	d.steps = stepsForSlots(d.steps, rec.PreviousSlot)
}

// stepsForSlots retire l'arrêt de l'ancienne version quand il n'y en a pas.
func stepsForSlots(steps []config.Step, liveSlot string) []config.Step {
	if liveSlot != "" {
		return steps
	}
	return slices.DeleteFunc(slices.Clone(steps), func(s config.Step) bool { return s.Uses == config.ReleaseStopOld })
}

// stepSlot renvoie l'emplacement visé par une étape de release, "" pour une
// autre étape.
func (d *deployment) stepSlot(step config.Step) string {
	switch step.Uses {
	case config.ReleaseTrial, config.ReleaseSwitch, config.ReleaseWatch:
		return d.rec.Slot
	case config.ReleaseStopOld, config.ReleaseSwitchBack:
		return d.rec.PreviousSlot
	case config.ReleaseStopA:
		return config.SlotA
	case config.ReleaseStopB:
		return config.SlotB
	default:
		return ""
	}
}

// slotVars renvoie les variables de slot ; vide si slot est vide.
func (d *deployment) slotVars(slot string) map[string]string {
	if slot == "" {
		return nil
	}
	v := map[string]string{config.VarSlot: slot}
	if port := d.proj.Release.Ports[slot]; port != 0 {
		v[config.VarPort] = strconv.Itoa(port)
	}
	return v
}

// slotCheck complète un check tcp sans port avec celui de l'emplacement.
func (d *deployment) slotCheck(c config.Check, slot string) config.Check {
	if slot != "" && c.TCP != nil && c.TCP.Port == 0 {
		tcp := *c.TCP
		tcp.Port = d.proj.Release.Ports[slot]
		c.TCP = &tcp
	}
	return c
}

// releaseAction exécute la partie « faire » d'une étape de release.
func (d *deployment) releaseAction(ctx context.Context, step config.Step, v vars, out *logx.Output) error {
	switch step.Uses {
	case config.ReleaseTrial:
		return d.startTrial(ctx, step, v, out)
	case config.ReleaseSwitch, config.ReleaseSwitchBack:
		return d.switchTo(ctx, d.stepSlot(step), v, out)
	case config.ReleaseWatch:
		return d.watch(ctx, step, v, out)
	case config.ReleaseStopOld:
		return d.stopSlot(ctx, v, out)
	case config.ReleaseStopA, config.ReleaseStopB:
		// Sans prévenir la porte : un projet doit pouvoir s'arrêter sans elle.
		return d.runScript(ctx, step.Run, step.Workdir, v, out)
	default:
		return fmt.Errorf("étape de release inconnue : %s", step.Uses)
	}
}

// stopSlot arrête la version de l'emplacement décrit par v, qui n'est pas
// celui de la production.
func (d *deployment) stopSlot(ctx context.Context, v vars, out *logx.Output) error {
	rel := d.proj.Release
	if err := d.runScript(ctx, rel.Stop, d.proj.Dir, v, out); err != nil {
		return err
	}
	if rel.Door != nil {
		return door.ForgetOthers(ctx, d.store.DoorSocket())
	}
	return nil
}

func (d *deployment) runScript(ctx context.Context, script, dir string, v vars, out *logx.Output) error {
	return runner.Run(ctx, runner.Command{Script: script, Dir: dir, Env: v.list(), Stdout: out.Stdout, Stderr: out.Stderr})
}

// startTrial démarre la nouvelle version dans l'emplacement libre. Il
// s'assure d'abord que rien n'y tourne : un reste d'essai répondrait au
// check à la place de la nouvelle version.
func (d *deployment) startTrial(ctx context.Context, step config.Step, v vars, out *logx.Output) error {
	rel := d.proj.Release
	if rel.Door != nil {
		if err := door.Check(ctx, d.store.DoorSocket(), rel.Door.Listen, rel.Door.Protocols); err != nil {
			return err
		}
	}
	live := d.rec.PreviousSlot
	if d.switchUncertain && live != "" {
		d.log.Note(step.Name, "bascule précédente inachevée : trafic renvoyé vers l'emplacement "+live)
		if err := d.switchTo(ctx, live, v.with(d.slotVars(live)), out); err != nil {
			return fmt.Errorf("retour vers la version en production : %w", err)
		}
	}
	if err := d.stopSlot(ctx, v, out); err != nil {
		return fmt.Errorf("nettoyage de l'emplacement %s par stop (il doit réussir même si rien ne tourne) : %w", d.rec.Slot, err)
	}
	if port := rel.Ports[d.rec.Slot]; port != 0 {
		if err := waitPortFree(ctx, port); err != nil {
			return err
		}
	}
	d.trialStarted = true
	return d.runScript(ctx, rel.Start, step.Workdir, v, out)
}

func waitPortFree(ctx context.Context, port int) error {
	deadline := time.Now().Add(portFreeTimeout)
	for portUsed(port) {
		if time.Now().After(deadline) {
			return fmt.Errorf("le port %d de l'essai est déjà utilisé par un autre programme", port)
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(100 * time.Millisecond):
		}
	}
	return nil
}

// portUsed teste TCP par connexion (sur macOS, écouter un port déjà pris
// peut réussir) et UDP, qui n'a pas de connexion, par écoute.
func portUsed(port int) bool {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		_ = conn.Close()
		return true
	}
	conn, err := net.ListenPacket("udp", addr)
	if err != nil {
		return errors.Is(err, syscall.EADDRINUSE)
	}
	_ = conn.Close()
	return false
}

// switchTo envoie le trafic vers slot, par la porte ou le script switch.
func (d *deployment) switchTo(ctx context.Context, slot string, v vars, out *logx.Output) error {
	rel := d.proj.Release
	if rel.Door != nil {
		return door.Switch(ctx, d.store.DoorSocket(), rel.Ports[slot])
	}
	return d.runScript(ctx, rel.Switch, d.proj.Dir, v, out)
}

// sharedFailureError signale que la nouvelle et l'ancienne version échouent
// toutes les deux : revenir en arrière n'aiderait pas.
type sharedFailureError struct {
	current, previous error
}

func (e *sharedFailureError) Error() string {
	return fmt.Sprintf("%v ; la version précédente échoue aussi (%v) : pas de retour en arrière, la cause est sans doute ailleurs", e.current, e.previous)
}

// watch surveille la nouvelle version une fois en production, puis la
// confirme. Elle renvoie l'échec de la nouvelle version si la précédente,
// elle, répond. Si les deux échouent, la surveillance continue : une panne
// commune (base, réseau) peut se terminer avant la fin.
func (d *deployment) watch(ctx context.Context, step config.Step, v vars, out *logx.Output) error {
	rel := d.proj.Release
	probe := func(c config.Check, slot string, attempts int) error {
		c = d.slotCheck(c, slot)
		c.Retries = attempts
		c.StartPeriod = 0
		slotVars := v.with(d.slotVars(slot))
		env := check.Env{Dir: step.Workdir, Vars: slotVars.list(), Lookup: slotVars.lookup, Output: out.Stdout}
		return check.Run(ctx, c, env, func(_ int, err error) {
			if err != nil {
				d.log.Note(step.Name, fmt.Sprintf("surveillance (emplacement %s) : %v", slot, err))
			}
		})
	}
	for end := time.Now().Add(rel.Watch); ; {
		err := probe(rel.LiveCheck, d.rec.Slot, rel.WatchFailures)
		if err != nil {
			if ctx.Err() != nil || d.rec.PreviousSlot == "" {
				return err
			}
			// Check et non LiveCheck : celui-ci peut viser l'adresse publique,
			// donc la nouvelle version.
			previousErr := probe(rel.Check, d.rec.PreviousSlot, rel.WatchFailures)
			switch {
			case ctx.Err() != nil:
				return err
			case previousErr != nil:
				d.log.Note(step.Name, "les deux versions échouent : pas de retour en arrière")
				err = &sharedFailureError{current: err, previous: previousErr}
			case probe(rel.LiveCheck, d.rec.Slot, 1) != nil:
				return err
			default:
				// Une panne commune vient de se terminer entre les deux tests.
				d.log.Note(step.Name, "la nouvelle version répond à nouveau : pas de retour en arrière")
				err = nil
			}
		}
		if !time.Now().Before(end) {
			if confirmErr := d.confirm(ctx, v, out); confirmErr != nil {
				return confirmErr
			}
			return err
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(rel.LiveCheck.Interval):
		}
	}
}

// confirm enregistre que la nouvelle version reste en production. C'est le
// point de non-retour : l'ancienne peut ensuite être arrêtée.
func (d *deployment) confirm(ctx context.Context, v vars, out *logx.Output) error {
	if d.proj.Release.Door != nil {
		// Une porte redémarrée pendant la surveillance vise l'ancienne version.
		if err := d.switchTo(ctx, d.rec.Slot, v, out); err != nil {
			return err
		}
	}
	d.rec.Confirmed = true
	d.save()
	if d.saveErr != nil {
		d.rec.Confirmed = false
		return fmt.Errorf("confirmation non enregistrée : %w", d.saveErr)
	}
	return nil
}

// discardTrial retire la version essayée. Un échec ne touche pas la
// production : c'est un avertissement.
func (d *deployment) discardTrial() {
	const name = "stop-trial"
	budget := fmt.Errorf("délai de l'arrêt de l'essai dépassé")
	ctx, cancel := d.intr.enterRollback(d.proj.Timeout, budget)
	defer cancel()
	out := d.log.Output(name)
	err := d.stopSlot(ctx, d.vars.with(d.slotVars(d.rec.Slot)), out)
	out.Close()
	if err != nil {
		d.addWarning(fmt.Sprintf("l'essai n'a pas pu être retiré de l'emplacement %s : %v", d.rec.Slot, err))
		return
	}
	d.log.Event(name, "essai retiré de l'emplacement "+d.rec.Slot)
	d.con.printf("↺ essai retiré (emplacement %s)\n", d.rec.Slot)
}
