package notify

import (
	"encoding/json"
	"fmt"
	"mime"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

var testStart = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)

func runningRecord() *state.Record {
	return &state.Record{
		ID:          "20260301-100000-a1b2c3",
		Project:     "shop",
		Kind:        state.KindDeploy,
		Status:      state.StatusRunning,
		SHA:         "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
		Tag:         "a1b2c3d",
		TriggeredBy: "alice",
		Origin:      state.OriginUser,
		Host:        "prod-1",
		StartedAt:   testStart,
	}
}

// finishedRecord renvoie un déploiement de la branche main terminé en
// 1 min 05,25 s dans l'état status.
func finishedRecord(status string) *state.Record {
	rec := runningRecord()
	finished := testStart.Add(65*time.Second + 250*time.Millisecond)
	rec.Status = status
	rec.Branch = "main"
	rec.FinishedAt = &finished
	return rec
}

// rolledBackRecord renvoie un déploiement annulé après l'échec de smoke-test,
// avec des étapes non réversibles exécutées (db-migrate, cdn-purge) ou non.
func rolledBackRecord() *state.Record {
	rec := finishedRecord(state.StatusRolledBack)
	rec.Reason = state.ReasonStepFailed
	rec.FailedStep = "smoke-test"
	rec.Error = "check http : réponse 503"
	rec.Warnings = []string{"nettoyage des images incomplet"}
	rec.Rollback = &state.Rollback{TargetID: "20260228-090000-0a0b0c", TargetTag: "f9e8d7c"}
	rec.Steps = []state.StepResult{
		{Name: "db-migrate", Status: state.StepOK},
		{Name: "reversible-build", Status: state.StepOK, Reversible: true},
		{Name: "cdn-purge", Status: state.StepFailed},
		{Name: "smoke-test", Status: state.StepFailed, Reversible: true},
		{Name: "skipped-seed", Status: state.StepSkipped},
		{Name: "pending-mail", Status: state.StepPending},
	}
	return rec
}

// recordFor renvoie un enregistrement cohérent avec event.
func recordFor(t *testing.T, event string) *state.Record {
	t.Helper()
	switch event {
	case config.EventStarted:
		return runningRecord()
	case config.EventSucceeded:
		return finishedRecord(state.StatusSucceeded)
	case config.EventFailed:
		rec := finishedRecord(state.StatusFailed)
		rec.Reason = state.ReasonStepFailed
		rec.FailedStep = "smoke-test"
		rec.Error = "check http : réponse 503"
		return rec
	case config.EventRolledBack:
		return rolledBackRecord()
	case config.EventRollbackFailed:
		rec := rolledBackRecord()
		rec.Status = state.StatusRollbackFailed
		return rec
	case config.EventAborted:
		rec := finishedRecord(state.StatusAborted)
		rec.Reason = state.ReasonInterrupted
		return rec
	}
	t.Fatalf("événement %q inconnu", event)
	return nil
}

// withSecret place secret dans chaque champ texte libre de rec.
func withSecret(rec *state.Record, secret string) *state.Record {
	rec.Error = "connexion refusée pour " + secret + "@db"
	rec.Warnings = []string{"jeton " + secret + " expiré"}
	rec.FailedStep = "deploy-" + secret
	rec.Branch = "feature/" + secret
	rec.TriggeredBy = "ci-" + secret
	return rec
}

// pathsContaining renvoie, triés, les chemins des valeurs texte de v qui
// contiennent s.
func pathsContaining(v any, path, s string) []string {
	var paths []string
	switch v := v.(type) {
	case string:
		if strings.Contains(v, s) {
			paths = append(paths, path)
		}
	case []any:
		for i, e := range v {
			paths = append(paths, pathsContaining(e, fmt.Sprintf("%s[%d]", path, i), s)...)
		}
	case map[string]any:
		for k, e := range v {
			paths = append(paths, pathsContaining(e, strings.TrimPrefix(path+"."+k, "."), s)...)
		}
	}
	slices.Sort(paths)
	return paths
}

func TestEventForMapsFinalStatus(t *testing.T) {
	cases := []struct{ status, event string }{
		{state.StatusSucceeded, config.EventSucceeded},
		{state.StatusFailed, config.EventFailed},
		{state.StatusRolledBack, config.EventRolledBack},
		{state.StatusRollbackFailed, config.EventRollbackFailed},
		{state.StatusAborted, config.EventAborted},
	}
	for _, c := range cases {
		if got := EventFor(c.status); got != c.event {
			t.Errorf("EventFor(%s) = %q, %q attendu", c.status, got, c.event)
		}
	}
}

func TestHumanTextStartsWithEventPrefix(t *testing.T) {
	cases := []struct{ event, prefix string }{
		{config.EventStarted, "[STARTED]"},
		{config.EventSucceeded, "[OK]"},
		{config.EventFailed, "[FAILED]"},
		{config.EventRolledBack, "[ROLLBACK]"},
		{config.EventRollbackFailed, "[CRITICAL]"},
		{config.EventAborted, "[ABORTED]"},
	}
	for _, c := range cases {
		t.Run(c.event, func(t *testing.T) {
			req := deliverOne(t, config.ChannelSpec{Type: "slack"}, c.event, recordFor(t, c.event), noSecrets)
			if text := stringField(t, req.body, "text"); !strings.HasPrefix(text, c.prefix+" ") {
				t.Errorf("texte ne commençant pas par %s :\n%s", c.prefix, text)
			}
		})
	}
}

func TestHumanTextDescribesRolledBackDeployment(t *testing.T) {
	rec := rolledBackRecord()
	req := deliverOne(t, config.ChannelSpec{Type: "slack"}, config.EventRolledBack, rec, noSecrets)
	text := stringField(t, req.body, "text")

	for _, want := range []struct{ what, value string }{
		{"étape fautive", "smoke-test"},
		{"version restaurée", "f9e8d7c"},
		{"étape non réversible réussie", "db-migrate"},
		{"étape non réversible en échec", "cdn-purge"},
		{"durée", "1m05s"},
		{"déclencheur", "alice"},
		{"id", rec.ID},
	} {
		if !strings.Contains(text, want.value) {
			t.Errorf("%s « %s » absent(e) du texte :\n%s", want.what, want.value, text)
		}
	}
	for _, name := range []string{"reversible-build", "skipped-seed", "pending-mail"} {
		if strings.Contains(text, name) {
			t.Errorf("étape %s citée alors qu'elle est réversible ou non exécutée :\n%s", name, text)
		}
	}
}

func TestHumanTextMasksSecrets(t *testing.T) {
	const secret = "hunter2-very-secret"
	mask := logx.NewMasker([]string{secret})
	slackReq := deliverOne(t, config.ChannelSpec{Type: "slack"}, config.EventFailed, withSecret(recordFor(t, config.EventFailed), secret), mask)
	ntfyReq := deliverOne(t, config.ChannelSpec{Type: "ntfy", Topic: "deploys"}, config.EventFailed, withSecret(recordFor(t, config.EventFailed), secret), mask)
	title, err := new(mime.WordDecoder).DecodeHeader(ntfyReq.header.Get("Title"))
	if err != nil {
		t.Fatalf("Title non décodable : %v", err)
	}

	texts := []struct{ where, text string }{
		{"slack", stringField(t, slackReq.body, "text")},
		{"corps ntfy", string(ntfyReq.body)},
		{"Title ntfy", title},
	}
	for _, c := range texts {
		if strings.Contains(c.text, secret) || !strings.Contains(c.text, "***") {
			t.Errorf("%s non masqué :\n%s", c.where, c.text)
		}
	}
}

func TestNtfyPriorityByEvent(t *testing.T) {
	cases := []struct{ event, priority string }{
		{config.EventStarted, "default"},
		{config.EventSucceeded, "default"},
		{config.EventFailed, "high"},
		{config.EventRolledBack, "high"},
		{config.EventAborted, "high"},
		{config.EventRollbackFailed, "max"},
	}
	for _, c := range cases {
		t.Run(c.event, func(t *testing.T) {
			req := deliverOne(t, config.ChannelSpec{Type: "ntfy", Topic: "deploys"}, c.event, recordFor(t, c.event), noSecrets)
			if got := req.header.Get("Priority"); got != c.priority {
				t.Errorf("Priority = %q, %q attendu", got, c.priority)
			}
		})
	}
}

func TestWebhookPayloadDescribesDeployment(t *testing.T) {
	rec := rolledBackRecord()
	req := deliverOne(t, config.ChannelSpec{Type: "webhook"}, config.EventRolledBack, rec, noSecrets)
	got := decodeJSON(t, req.body)

	want := map[string]any{
		"event":         config.EventRolledBack,
		"project":       "shop",
		"deployment_id": rec.ID,
		"kind":          state.KindDeploy,
		"status":        state.StatusRolledBack,
		"reason":        state.ReasonStepFailed,
		"host":          "prod-1",
		"sha":           rec.SHA,
		"branch":        "main",
		"triggered_by":  "alice",
		"origin":        "user",
		"failed_step":   "smoke-test",
		"error":         rec.Error,
		"warnings":      []any{rec.Warnings[0]},
		"rollback":      map[string]any{"target_id": rec.Rollback.TargetID, "target_tag": "f9e8d7c"},
		"duration_ms":   float64(65250),
	}
	for key, value := range want {
		if !reflect.DeepEqual(got[key], value) {
			t.Errorf("%s = %#v, %#v attendu", key, got[key], value)
		}
	}
	times := []struct {
		key  string
		want time.Time
	}{{"started_at", rec.StartedAt}, {"finished_at", *rec.FinishedAt}}
	for _, c := range times {
		s, _ := got[c.key].(string)
		if at, err := time.Parse(time.RFC3339Nano, s); err != nil || !at.Equal(c.want) {
			t.Errorf("%s = %#v, %s attendu", c.key, got[c.key], c.want.Format(time.RFC3339Nano))
		}
	}
}

func TestWebhookPayloadUsesNullForIrrelevantFields(t *testing.T) {
	req := deliverOne(t, config.ChannelSpec{Type: "webhook"}, config.EventStarted, runningRecord(), noSecrets)
	var got map[string]json.RawMessage
	if err := json.Unmarshal(req.body, &got); err != nil {
		t.Fatalf("corps JSON invalide : %v", err)
	}

	for _, key := range []string{"reason", "branch", "failed_step", "error", "rollback", "finished_at", "duration_ms"} {
		raw, ok := got[key]
		if !ok {
			t.Errorf("champ %s absent, null attendu", key)
		} else if string(raw) != "null" {
			t.Errorf("%s = %s, null attendu", key, raw)
		}
	}
	if raw := got["warnings"]; string(raw) != "[]" {
		t.Errorf("warnings = %s, [] attendu", raw)
	}
}

func TestWebhookPayloadMasksSecrets(t *testing.T) {
	const secret = "hunter2-very-secret"
	rec := withSecret(recordFor(t, config.EventFailed), secret)
	req := deliverOne(t, config.ChannelSpec{Type: "webhook"}, config.EventFailed, rec, logx.NewMasker([]string{secret}))

	for _, path := range pathsContaining(decodeJSON(t, req.body), "", secret) {
		t.Errorf("secret non masqué dans le champ %s du JSON", path)
	}
}

func TestPushMessageNamesTheCommitAndMasksSecrets(t *testing.T) {
	msg, err := pushMessage(Push{Project: "shop", Remote: "origin", Branch: "s3cret-branch", SHA: "a1b2c3d4e5f6", Host: "prod-1"}, logx.NewMasker([]string{"s3cret"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(msg.text, "[PUSH] shop · new commit a1b2c3d (***-branch)") {
		t.Errorf("texte : %s", msg.text)
	}
	var body map[string]string
	if err := json.Unmarshal(msg.payload, &body); err != nil || body["sha"] != "a1b2c3d4e5f6" || body["branch"] != "***-branch" {
		t.Errorf("corps : %v, %v", body, err)
	}
}
