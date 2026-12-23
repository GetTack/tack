//go:build unix

package engine_test

import (
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
)

// signalYML a une étape build longue (avant activation) et une étape up
// longue (après activation), selon le contenu de slow.txt.
const signalYML = `
version: 1
name: app
steps:
  - name: build
    run: |
      if grep -q build slow.txt; then
        sleep 30 &
        echo $! > "$MARKS/child"
        touch "$MARKS/build"
        wait
      fi
  - name: up
    run: |
      echo "$TACK_TAG" > "$MARKS/current"
      if grep -q up slow.txt; then touch "$MARKS/up"; sleep 30; fi
    on_fail: rollback
rollback:
  steps:
    - name: up-previous
      run: |
        if grep -q rollback slow.txt; then touch "$MARKS/rollback"; sleep 1; fi
        if grep -q stuck slow.txt; then sleep 30; fi
        echo "$TACK_TAG" > "$MARKS/current"
` + notifyHook

func TestInterruptBeforeActivationAborts(t *testing.T) {
	hook := newWebhook(t)
	h := newHarness(t, signalYML, map[string]string{"slow.txt": "build\n"})
	h.interruptWhen("build")
	rec := h.assertStatus(h.deploy(), engine.ExitAborted, state.StatusAborted, state.ReasonInterrupted)
	if rec.Steps[0].Status != state.StepFailed || rec.Steps[1].Status != state.StepSkipped || rec.Activated {
		t.Errorf("étapes : %+v", rec.Steps)
	}
	pid, err := strconv.Atoi(h.mark("child"))
	if err != nil {
		t.Fatal(err)
	}
	if syscall.Kill(pid, 0) == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Errorf("le processus enfant %d de l'étape a survécu", pid)
	}
	if h.mark("current") != "" {
		t.Error("l'étape up n'aurait pas dû démarrer")
	}
	if got := strings.Join(hook.events(t), ","); got != "started,aborted" {
		t.Errorf("notifications : %s", got)
	}
	h.assertUnlocked()
}

func TestInterruptAfterActivationRollsBack(t *testing.T) {
	newWebhook(t)
	h := newHarness(t, signalYML, map[string]string{"slow.txt": "\n"})
	h.deploy()
	v1 := h.tag()
	h.commit(map[string]string{"slow.txt": "up\n"})
	h.interruptWhen("up")
	rec := h.assertStatus(h.deploy(), engine.ExitRolledBack, state.StatusRolledBack, state.ReasonInterrupted)
	if h.mark("current") != v1 || rec.FailedStep != "up" {
		t.Errorf("version servie %q, attendu %q ; enregistrement %+v", h.mark("current"), v1, rec)
	}
}

func TestInterruptAfterActivationWithoutPreviousVersion(t *testing.T) {
	newWebhook(t)
	h := newHarness(t, signalYML, map[string]string{"slow.txt": "up\n"})
	h.interruptWhen("up")
	rec := h.assertStatus(h.deploy(), engine.ExitAborted, state.StatusAborted, state.ReasonInterrupted)
	if len(rec.Warnings) != 1 || !strings.Contains(rec.Warnings[0], "the state of production is uncertain") {
		t.Errorf("avertissements : %v", rec.Warnings)
	}
}

func TestSignalDuringRollbackOnlyWarns(t *testing.T) {
	newWebhook(t)
	h := newHarness(t, signalYML, map[string]string{"slow.txt": "\n"})
	h.deploy()
	v1 := h.tag()
	h.commit(map[string]string{"slow.txt": "up rollback\n"})
	h.interruptWhen("up")
	h.interruptWhen("rollback")
	h.assertStatus(h.deploy(), engine.ExitRolledBack, state.StatusRolledBack, state.ReasonInterrupted)
	if h.mark("current") != v1 || !strings.Contains(h.console.String(), "interrupt again to force it to stop") {
		t.Errorf("version servie %q, console :\n%s", h.mark("current"), h.console.String())
	}
}

func TestSecondSignalDuringRollbackForcesStop(t *testing.T) {
	hook := newWebhook(t)
	h := newHarness(t, signalYML, map[string]string{"slow.txt": "\n"})
	h.deploy()
	h.commit(map[string]string{"slow.txt": "up rollback stuck\n"})
	go func() {
		h.waitMark("up")
		h.signals <- syscall.SIGINT
		h.waitMark("rollback")
		h.signals <- syscall.SIGINT
		time.Sleep(100 * time.Millisecond)
		h.signals <- syscall.SIGINT
	}()
	start := time.Now()
	rec := h.assertStatus(h.deploy(), engine.ExitRollbackFailed, state.StatusRollbackFailed, state.ReasonInterrupted)
	if time.Since(start) > 15*time.Second || !strings.Contains(rec.Error, "rollback forced to stop") {
		t.Errorf("arrêt forcé attendu, obtenu en %s : %s", time.Since(start), rec.Error)
	}
	if p := hook.payload(t, "rollback_failed"); p["reason"] != "interrupted" {
		t.Errorf("notification : %v", p)
	}
	h.assertUnlocked()
}
