package engine_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
)

// appYML décrit une application dont la version servie est écrite dans
// $MARKS/current. Le check réussit si version.txt contient « good ».
const appYML = `
version: 1
name: app
steps:
  - name: build
    run: echo "build $TACK_TAG"
  - name: migrate
    run: echo "$TACK_TAG" >> "$MARKS/migrations"
    reversible: false
  - name: up
    run: echo "$TACK_TAG" > "$MARKS/current"
    check:
      command: { run: "grep -q good version.txt" }
      retries: 2
      interval: 10ms
    on_fail: rollback
  - name: cleanup
    run: echo cleanup
    on_fail: continue
rollback:
  steps:
    - name: up-previous
      run: echo "$TACK_TAG $TACK_KIND $TACK_PREVIOUS_TAG" > "$MARKS/rollback"; echo "$TACK_TAG" > "$MARKS/current"
` + notifyHook

func good() map[string]string   { return map[string]string{"version.txt": "good\n"} }
func broken() map[string]string { return map[string]string{"version.txt": "broken\n"} }

func TestDeploySucceedsWithHTTPCheck(t *testing.T) {
	hook := newWebhook(t)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer app.Close()
	t.Setenv("APP_URL", app.URL)
	h := newHarness(t, `
version: 1
name: app
steps:
  - name: build
    run: echo "build $TACK_TAG $TACK_KIND $TACK_BRANCH"
  - name: migrate
    run: "true"
    reversible: false
  - name: up
    run: echo "$TACK_TAG" > "$MARKS/current"
    check:
      http: { url: "${APP_URL}/health", status: 200, contains: ok }
    on_fail: rollback
  - name: cleanup
    run: "true"
rollback:
  steps:
    - name: up-previous
      run: "true"
`+notifyHook, nil)

	rec := h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	tag := h.tag()
	if rec.Kind != state.KindDeploy || rec.Tag != tag || rec.Branch != "main" || rec.FinishedAt == nil || !rec.Activated {
		t.Errorf("enregistrement : %+v", rec)
	}
	for _, s := range rec.Steps {
		if s.Status != state.StepOK {
			t.Errorf("étape %s : %s", s.Name, s.Status)
		}
	}
	if h.mark("current") != tag {
		t.Errorf("version servie %q, attendu %q", h.mark("current"), tag)
	}
	if log := h.logOf(rec.ID); !strings.Contains(log, "[build] out | build "+tag+" deploy main") || !strings.Contains(log, "check http : réussi") {
		t.Errorf("log incomplet :\n%s", log)
	}
	if got := strings.Join(hook.events(t), ","); got != "started,succeeded" {
		t.Errorf("notifications : %s", got)
	}
	if !strings.Contains(h.console.String(), "✓ SUCCEEDED en") {
		t.Errorf("console :\n%s", h.console.String())
	}
	h.assertUnlocked()
}

func TestFailedActivationRollsBackToPreviousVersion(t *testing.T) {
	hook := newWebhook(t)
	h := newHarness(t, appYML, good())
	h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	v1 := h.tag()

	v2 := h.commit(broken())
	rec := h.assertStatus(h.deploy(), engine.ExitRolledBack, state.StatusRolledBack, state.ReasonStepFailed)
	if h.mark("current") != v1 {
		t.Errorf("version servie %q, attendu le retour à %q", h.mark("current"), v1)
	}
	if h.mark("rollback") != v1+" rollback "+v2 {
		t.Errorf("variables du rollback : %q", h.mark("rollback"))
	}
	if rec.FailedStep != "up" || rec.PreviousTag != v1 || rec.Rollback == nil || rec.Rollback.TargetTag != v1 {
		t.Errorf("enregistrement : %+v", rec)
	}
	if rec.Steps[3].Status != state.StepSkipped || rec.Rollback.Steps[0].Status != state.StepOK {
		t.Errorf("étapes : %+v / %+v", rec.Steps, rec.Rollback.Steps)
	}
	if len(rec.Warnings) != 1 || !strings.Contains(rec.Warnings[0], "non réversibles déjà exécutées : migrate") {
		t.Errorf("avertissements : %v", rec.Warnings)
	}
	p := hook.payload(t, "rolled_back")
	if p["failed_step"] != "up" || p["rollback"].(map[string]any)["target_tag"] != v1 || p["status"] != "ROLLED_BACK" {
		t.Errorf("notification rolled_back : %v", p)
	}
	if live, _ := state.LiveVersion(h.records()); live != v1 {
		t.Errorf("version en prod d'après l'historique : %q", live)
	}
}

func TestFirstDeployWithFailedActivationFails(t *testing.T) {
	newWebhook(t)
	h := newHarness(t, appYML, broken())
	rec := h.assertStatus(h.deploy(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	if rec.Rollback != nil || !strings.Contains(rec.Error, "aucune version précédente") || h.mark("rollback") != "" {
		t.Errorf("aucun rollback attendu : %+v", rec)
	}
}

func TestFailingRollbackNeedsManualIntervention(t *testing.T) {
	hook := newWebhook(t)
	h := newHarness(t, appYML, good())
	h.deploy()
	h.commit(map[string]string{
		"version.txt": "broken\n",
		"tack.yml":    strings.Replace(appYML, `run: echo "$TACK_TAG $TACK_KIND`, `run: exit 7; echo "$TACK_TAG $TACK_KIND`, 1),
	})
	rec := h.assertStatus(h.deploy(), engine.ExitRollbackFailed, state.StatusRollbackFailed, state.ReasonStepFailed)
	if rec.Rollback.Steps[0].Status != state.StepFailed || !strings.Contains(rec.Error, "rollback en échec : up-previous : code de sortie 7") {
		t.Errorf("enregistrement : %+v", rec)
	}
	if p := hook.payload(t, "rollback_failed"); p["status"] != "ROLLBACK_FAILED" {
		t.Errorf("notification : %v", p)
	}
	if !strings.Contains(h.console.String(), "intervention manuelle requise") {
		t.Errorf("console :\n%s", h.console.String())
	}
}

func TestOnFailContinueAndAbort(t *testing.T) {
	newWebhook(t)
	h := newHarness(t, `
version: 1
name: app
steps:
  - name: optional
    run: exit 1
    on_fail: continue
  - name: required
    run: "true"
`, nil)
	rec := h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	if len(rec.Warnings) != 1 || !strings.Contains(rec.Warnings[0], "étape optional en échec, ignoré (on_fail: continue)") {
		t.Errorf("avertissements : %v", rec.Warnings)
	}

	h.commit(map[string]string{"tack.yml": `
version: 1
name: app
steps:
  - name: up
    run: "true"
    on_fail: rollback
  - name: smoke
    run: exit 1
  - name: never
    run: touch "$MARKS/never"
rollback:
  steps: [{name: back, run: "true"}]
`})
	rec = h.assertStatus(h.deploy(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	if rec.FailedStep != "smoke" || rec.Steps[2].Status != state.StepSkipped || h.mark("never") != "" || rec.Rollback != nil {
		t.Errorf("on_fail: abort doit arrêter sans rollback : %+v", rec)
	}
	if len(rec.Warnings) != 1 || !strings.Contains(rec.Warnings[0], "une étape d'activation a été exécutée") {
		t.Errorf("avertissements : %v", rec.Warnings)
	}
}

func TestStepTimeoutFailsTheStep(t *testing.T) {
	h := newHarness(t, "version: 1\nname: app\nsteps:\n  - name: slow\n    run: sleep 10\n    timeout: 1s\n", nil)
	start := time.Now()
	rec := h.assertStatus(h.deploy(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	if rec.Steps[0].Error != "délai de l'étape dépassé (timeout: 1s)" || time.Since(start) > 8*time.Second {
		t.Errorf("étape : %+v en %s", rec.Steps[0], time.Since(start))
	}
}

func TestGlobalTimeoutBeforeActivationAborts(t *testing.T) {
	h := newHarness(t, "version: 1\nname: app\ntimeout: 1s\nsteps:\n  - name: slow\n    run: sleep 10\n  - name: next\n    run: \"true\"\n", nil)
	rec := h.assertStatus(h.deploy(), engine.ExitAborted, state.StatusAborted, state.ReasonTimeout)
	if !strings.Contains(rec.Error, "délai global dépassé") || rec.Steps[1].Status != state.StepSkipped {
		t.Errorf("enregistrement : %+v", rec)
	}
}

func TestConcurrentDeployIsRefusedOrWaits(t *testing.T) {
	h := newHarness(t, "version: 1\nname: app\nsteps: [{name: a, run: \"true\"}]\n", nil)
	store := h.store()
	if err := store.Init(); err != nil {
		t.Fatal(err)
	}
	lock, err := store.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.SetInfo(state.LockInfo{PID: 4242, ID: "autre", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if code := h.deploy(); code != engine.ExitLocked {
		t.Fatalf("code %d, attendu %d", code, engine.ExitLocked)
	}
	if len(h.records()) != 0 || !strings.Contains(h.console.String(), "pid 4242") || !strings.Contains(h.console.String(), "--wait") {
		t.Errorf("aucun enregistrement attendu, message explicite :\n%s", h.console.String())
	}

	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = lock.Release()
	}()
	h.assertStatus(h.deploy(func(o *engine.DeployOptions) { o.Wait = 5 * time.Second }), engine.ExitSucceeded, state.StatusSucceeded, "")
}

func TestOrphanIsAbortedOnNextRun(t *testing.T) {
	hook := newWebhook(t)
	h := newHarness(t, "version: 1\nname: app\nsteps: [{name: a, run: \"true\"}]\n"+notifyHook, nil)
	store := h.store()
	if err := store.Init(); err != nil {
		t.Fatal(err)
	}
	orphan := &state.Record{
		ID: "20261201-000000-dead000", Project: "app", Kind: state.KindDeploy, Status: state.StatusRunning,
		Tag: "dead000", Activated: true, StartedAt: time.Now().Add(-time.Hour),
		Steps: []state.StepResult{{Name: "a", Status: state.StepRunning}},
	}
	if err := store.Save(orphan); err != nil {
		t.Fatal(err)
	}
	h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	recovered, err := store.Load(orphan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.Status != state.StatusAborted || recovered.Reason != state.ReasonProcessLost || recovered.Steps[0].Status != state.StepFailed {
		t.Errorf("orphelin : %+v", recovered)
	}
	if p := hook.payload(t, "aborted"); p["deployment_id"] != orphan.ID || p["reason"] != "process_lost" {
		t.Errorf("notification de l'orphelin : %v", p)
	}
	if !strings.Contains(h.console.String(), "état de la production incertain") {
		t.Errorf("console :\n%s", h.console.String())
	}
}

func TestSecretsAreMaskedEverywhere(t *testing.T) {
	const secret = "supersecret-value-42"
	hook := newWebhook(t)
	envPath := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(envPath, []byte("SECRET="+secret+"\nSHORT=abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer app.Close()
	t.Setenv("APP_URL", app.URL)
	h := newHarness(t, `
version: 1
name: app
env_file: `+envPath+`
steps:
  - name: leak
    run: |
      echo "le secret est $SECRET"
      echo "$SECRET" >&2
      echo "court : $SHORT"
  - name: check
    check:
      http: { url: "${APP_URL}", contains: "${SECRET}" }
      retries: 1
`+notifyHook, nil)
	h.assertStatus(h.deploy(func(o *engine.DeployOptions) { o.Verbose = true }), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	rec := h.last()
	raw, err := os.ReadFile(filepath.Join(h.root, "app", "deployments", rec.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	log := h.logOf(rec.ID)
	for name, text := range map[string]string{"console": h.console.String(), "log": log, "enregistrement": string(raw), "notifications": hook.all()} {
		if strings.Contains(text, secret) {
			t.Errorf("le secret apparaît dans %s :\n%s", name, text)
		}
	}
	if !strings.Contains(log, "le secret est ***") || !strings.Contains(log, "court : abc") || !strings.Contains(rec.Error, "« *** »") {
		t.Errorf("masquage attendu dans le log et l'erreur :\n%s\n%s", log, rec.Error)
	}
}

func TestUnreachableNotificationDoesNotChangeOutcome(t *testing.T) {
	t.Setenv("HOOK", "http://127.0.0.1:1/hook")
	h := newHarness(t, "version: 1\nname: app\nsteps: [{name: a, run: \"true\"}]\n"+notifyHook, nil)
	start := time.Now()
	h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("délai ajouté par les notifications : %s", elapsed)
	}
	if !strings.Contains(h.console.String(), "⚠ notification succeeded non envoyée (canal 1 (webhook))") {
		t.Errorf("avertissement attendu :\n%s", h.console.String())
	}
}

func TestManualRollbackRestoresVersion(t *testing.T) {
	hook := newWebhook(t)
	h := newHarness(t, appYML, good())
	h.deploy()
	v1 := h.tag()
	v2 := h.commit(map[string]string{"other.txt": "x"})
	h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")

	declined := engine.Rollback(engine.RollbackOptions{Options: h.options(), Confirm: func(_ context.Context, q string) bool {
		if !strings.Contains(q, "Revenir à "+v1) {
			t.Errorf("question : %s", q)
		}
		return false
	}})
	if declined != engine.ExitFailed || len(h.records()) != 2 {
		t.Fatalf("un refus ne doit rien exécuter : code %d", declined)
	}

	code := engine.Rollback(engine.RollbackOptions{Options: h.options()})
	rec := h.assertStatus(code, engine.ExitSucceeded, state.StatusSucceeded, "")
	if rec.Kind != state.KindRollback || rec.Tag != v1 || rec.PreviousTag != v2 || h.mark("current") != v1 {
		t.Errorf("rollback manuel : %+v, version servie %q", rec, h.mark("current"))
	}
	if live, _ := state.LiveVersion(h.records()); live != v1 {
		t.Errorf("version en prod : %q", live)
	}
	if p := hook.payload(t, "succeeded"); p["kind"] != "deploy" {
		t.Errorf("première notification succeeded : %v", p)
	}
	if !strings.Contains(hook.all(), `"kind":"rollback"`) {
		t.Errorf("notification du rollback manuel absente :\n%s", hook.all())
	}

	code = engine.Rollback(engine.RollbackOptions{Options: h.options(), Ref: "nope"})
	if code != engine.ExitFailed || !strings.Contains(h.console.String(), "aucun déploiement ne correspond à « nope »") {
		t.Errorf("référence inconnue : code %d", code)
	}
}

func TestHistoryRetentionKeepsLatestAndLiveVersion(t *testing.T) {
	h := newHarness(t, "version: 1\nname: app\nhistory: {keep: 2}\nsteps: [{name: a, run: \"true\"}]\n", nil)
	var ids []string
	for i := range 4 {
		if i > 0 {
			h.commit(map[string]string{"n.txt": string(rune('a' + i))})
		}
		h.deploy()
		ids = append(ids, h.last().ID)
	}
	records := h.records()
	if len(records) != 2 || records[0].ID != ids[3] || records[1].ID != ids[2] {
		t.Errorf("historique gardé : %d enregistrements", len(records))
	}
	if _, err := os.Stat(h.store().LogPath(ids[0])); !os.IsNotExist(err) {
		t.Errorf("le log d'un enregistrement supprimé doit l'être aussi : %v", err)
	}
}
