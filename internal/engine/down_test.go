//go:build unix

package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

const downYML = `version: 1
name: app
steps:
  - name: up
    run: echo "$TACK_TAG" > "$MARKS/live"
down:
  steps:
    - name: stop
      run: test ! -e "$MARKS/stuck" && echo "$TACK_KIND $TACK_TAG" > "$MARKS/stopped" && rm "$MARKS/live"
`

func (h *harness) down() int {
	h.t.Helper()
	return engine.Down(engine.DownOptions{Options: h.options()})
}

func TestDownStopsTheLiveVersion(t *testing.T) {
	h := newHarness(t, downYML, nil)
	if code := h.down(); code != engine.ExitFailed || !strings.Contains(h.console.String(), "never deployed") {
		t.Errorf("avant tout déploiement : code %d\n%s", code, h.console.String())
	}
	h.deploy()
	rec := h.assertStatus(h.down(), engine.ExitSucceeded, state.StatusSucceeded, "")
	if rec.Kind != state.KindDown || h.mark("stopped") != "down "+h.tag() || h.mark("live") != "" {
		t.Errorf("enregistrement %+v, marque %q", rec, h.mark("stopped"))
	}
	if tag, _ := state.LiveVersion(h.records()); tag != "" {
		t.Errorf("%s est encore donnée en ligne", tag)
	}
	if code := h.down(); code != engine.ExitSucceeded || len(h.records()) != 2 || !strings.Contains(h.console.String(), "already stopped") {
		t.Errorf("second arrêt : code %d, %d enregistrements", code, len(h.records()))
	}
	h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	if tag, _ := state.LiveVersion(h.records()); tag != h.tag() {
		t.Errorf("après un nouveau déploiement : %q en ligne", tag)
	}
}

func TestFailedDownKeepsTheVersionLive(t *testing.T) {
	h := newHarness(t, downYML, nil)
	h.deploy()
	testutil.WriteFile(t, filepath.Join(h.marks, "stuck"), "")
	rec := h.assertStatus(h.down(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	if tag, _ := state.LiveVersion(h.records()); tag != h.tag() || rec.FailedStep != "stop" || len(rec.Warnings) != 1 {
		t.Errorf("en ligne %q, enregistrement %+v", tag, rec)
	}
}

func TestDownWithoutInstructionsExplainsWhatToWrite(t *testing.T) {
	h := newHarness(t, markConfig("v1"), nil)
	if code := h.down(); code != engine.ExitConfig || !strings.Contains(h.console.String(), "down:\n    steps:") {
		t.Errorf("code %d\n%s", code, h.console.String())
	}
}

func TestComposeDownStopsWithoutRemoving(t *testing.T) {
	docker := testutil.FakeDocker(t, fakeCompose)
	h := newHarness(t, composeAppYML, map[string]string{"compose.yml": "services: {}\n"})
	h.deploy()
	h.assertStatus(h.down(), engine.ExitSucceeded, state.StatusSucceeded, "")
	calls := testutil.DockerCalls(t, docker)
	if !slices.ContainsFunc(calls, func(c string) bool { return strings.HasSuffix(c, "compose.yml stop") }) {
		t.Errorf("docker compose stop absent : %v", calls)
	}
	if slices.ContainsFunc(calls, func(c string) bool { return strings.HasSuffix(c, " down") || strings.Contains(c, "--volumes") }) {
		t.Errorf("rien ne doit être supprimé : %v", calls)
	}
}

func TestReleaseDownThenDeployTriesAwayFromTheDoor(t *testing.T) {
	r := newReleaseHarness(t, "0s")
	r.deploy()
	v1 := r.tag()
	r.assertServing(v1)
	r.assertStatus(r.down(), engine.ExitSucceeded, state.StatusSucceeded, "")
	r.assertStopped(0)
	if _, err := r.get(); err == nil {
		t.Error("le projet arrêté répond encore")
	}

	// La porte vise toujours l'emplacement a : un essai raté ne doit pas y
	// être visible, ni relancer la version arrêtée.
	v2 := r.commit(map[string]string{"n.txt": "2"})
	testutil.WriteFile(t, filepath.Join(r.marks, "broken-"+v2), "")
	rec := r.assertStatus(r.deploy(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	if rec.Slot != "b" || rec.PreviousSlot != "" || rec.Activated {
		t.Errorf("essai : %+v", rec)
	}
	r.assertStopped(0)
	if err := os.Remove(filepath.Join(r.marks, "broken-"+v2)); err != nil {
		t.Fatal(err)
	}
	rec = r.assertStatus(r.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	if rec.Slot != "b" {
		t.Errorf("emplacement %s", rec.Slot)
	}
	r.assertServing(v2)
}
