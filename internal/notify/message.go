package notify

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// EventTest est l'événement des messages envoyés par tack notify test.
const EventTest = "test"

// EventFor renvoie l'événement final correspondant à un état final.
func EventFor(status string) string {
	switch status {
	case state.StatusSucceeded:
		return config.EventSucceeded
	case state.StatusFailed:
		return config.EventFailed
	case state.StatusRolledBack:
		return config.EventRolledBack
	case state.StatusRollbackFailed:
		return config.EventRollbackFailed
	default:
		return config.EventAborted
	}
}

// message est le contenu d'une notification, prêt pour tous les canaux.
type message struct {
	event string
	title string
	// text est le message humain complet, première ligne = title.
	text string
	// payload est le corps JSON du canal webhook.
	payload []byte
	// priority est la priorité ntfy.
	priority string
}

var prefixes = map[string]string{
	config.EventStarted:        "[DÉMARRAGE]",
	config.EventSucceeded:      "[OK]",
	config.EventFailed:         "[ÉCHEC]",
	config.EventRolledBack:     "[ROLLBACK]",
	config.EventRollbackFailed: "[CRITIQUE]",
	config.EventAborted:        "[INTERROMPU]",
	EventTest:                  "[TEST]",
}

var reasons = map[string]string{
	state.ReasonStepFailed:  "échec d'une étape",
	state.ReasonInterrupted: "interrompu",
	state.ReasonTimeout:     "délai global dépassé",
	state.ReasonProcessLost: "processus tack disparu",
}

func priority(event string) string {
	switch event {
	case config.EventRollbackFailed:
		return "max"
	case config.EventFailed, config.EventRolledBack, config.EventAborted:
		return "high"
	default:
		return "default"
	}
}

func buildMessage(event string, rec *state.Record, mask *logx.Masker) (message, error) {
	title := fmt.Sprintf("%s %s · %s %s", prefixes[event], rec.Project, rec.Kind, rec.Tag)
	if rec.Branch != "" {
		title += " (" + rec.Branch + ")"
	}
	lines := []string{title}
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }

	if event != config.EventStarted {
		status := rec.Status
		if r, ok := reasons[rec.Reason]; ok {
			status += " : " + r
		}
		add("Statut : %s", status)
	}
	if rec.FailedStep != "" {
		add("Étape fautive : %s", rec.FailedStep)
	}
	if rec.Error != "" {
		add("Erreur : %s", rec.Error)
	}
	if rb := rec.Rollback; rb != nil && rec.Kind == state.KindDeploy {
		switch rec.Status {
		case state.StatusRolledBack:
			add("Version restaurée : %s", rb.TargetTag)
		case state.StatusRollbackFailed:
			add("Rollback vers %s en échec : intervention manuelle requise", rb.TargetTag)
		}
	}
	if steps := irreversibleSteps(rec); len(steps) > 0 {
		add("Étapes non réversibles exécutées : %s", strings.Join(steps, ", "))
	}
	for _, w := range rec.Warnings {
		add("Avertissement : %s", w)
	}
	who := fmt.Sprintf("déclenché par %s sur %s", rec.Author(), rec.Host)
	if rec.FinishedAt != nil {
		who = fmt.Sprintf("Durée %s · %s", logx.FormatDuration(rec.Duration()), who)
	}
	add("%s · id %s", who, rec.ID)

	body, err := json.Marshal(newPayload(event, rec, mask))
	if err != nil {
		return message{}, err
	}
	return message{
		event:    event,
		title:    mask.Mask(title),
		text:     mask.Mask(strings.Join(lines, "\n")),
		payload:  body,
		priority: priority(event),
	}, nil
}

func irreversibleSteps(rec *state.Record) []string {
	var names []string
	for _, s := range rec.Steps {
		if !s.Reversible && (s.Status == state.StepOK || s.Status == state.StepFailed) {
			names = append(names, s.Name)
		}
	}
	return names
}

// payload est le corps JSON du webhook générique. Un champ non pertinent
// vaut null.
type payload struct {
	Event        string           `json:"event"`
	Project      string           `json:"project"`
	DeploymentID string           `json:"deployment_id"`
	Kind         string           `json:"kind"`
	Status       string           `json:"status"`
	Reason       *string          `json:"reason"`
	Host         string           `json:"host"`
	SHA          string           `json:"sha"`
	Branch       *string          `json:"branch"`
	TriggeredBy  string           `json:"triggered_by"`
	Origin       *string          `json:"origin"`
	FailedStep   *string          `json:"failed_step"`
	Error        *string          `json:"error"`
	Warnings     []string         `json:"warnings"`
	Rollback     *payloadRollback `json:"rollback"`
	StartedAt    time.Time        `json:"started_at"`
	FinishedAt   *time.Time       `json:"finished_at"`
	DurationMS   *int64           `json:"duration_ms"`
}

type payloadRollback struct {
	TargetID  string `json:"target_id"`
	TargetTag string `json:"target_tag"`
}

// newPayload construit le corps du webhook. Tous les champs texte sont
// masqués, comme le texte humain : le masquage porte sur les valeurs, avant
// l'encodage JSON qui pourrait en échapper des caractères.
func newPayload(event string, rec *state.Record, mask *logx.Masker) payload {
	m := mask.Mask
	p := payload{
		Event:        event,
		Project:      m(rec.Project),
		DeploymentID: m(rec.ID),
		Kind:         rec.Kind,
		Status:       rec.Status,
		Reason:       optional(rec.Reason),
		Host:         m(rec.Host),
		SHA:          m(rec.SHA),
		Branch:       optional(m(rec.Branch)),
		TriggeredBy:  m(rec.TriggeredBy),
		Origin:       optional(rec.Origin),
		FailedStep:   optional(m(rec.FailedStep)),
		Error:        optional(m(rec.Error)),
		Warnings:     []string{},
		StartedAt:    rec.StartedAt,
		FinishedAt:   rec.FinishedAt,
	}
	for _, w := range rec.Warnings {
		p.Warnings = append(p.Warnings, m(w))
	}
	if rec.Rollback != nil {
		p.Rollback = &payloadRollback{TargetID: m(rec.Rollback.TargetID), TargetTag: m(rec.Rollback.TargetTag)}
	}
	if rec.FinishedAt != nil {
		ms := rec.Duration().Milliseconds()
		p.DurationMS = &ms
	}
	return p
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// testMessage est le message de tack notify test.
func testMessage(project, host string) (message, error) {
	title := fmt.Sprintf("%s %s · notification de test", prefixes[EventTest], project)
	body, err := json.Marshal(map[string]string{"event": EventTest, "project": project, "host": host})
	if err != nil {
		return message{}, err
	}
	return message{
		event:    EventTest,
		title:    title,
		text:     title + "\nEnvoyée par tack notify test depuis " + host,
		payload:  body,
		priority: "default",
	}, nil
}
