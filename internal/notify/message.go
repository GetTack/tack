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
	config.EventPush:           "[PUSH]",
	config.EventStarted:        "[STARTED]",
	config.EventSucceeded:      "[OK]",
	config.EventFailed:         "[FAILED]",
	config.EventRolledBack:     "[ROLLBACK]",
	config.EventRollbackFailed: "[CRITICAL]",
	config.EventAborted:        "[ABORTED]",
	EventTest:                  "[TEST]",
}

var reasons = map[string]string{
	state.ReasonStepFailed:  "a step failed",
	state.ReasonInterrupted: "interrupted",
	state.ReasonTimeout:     "overall time limit exceeded",
	state.ReasonProcessLost: "the tack process is gone",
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
			status += ": " + r
		}
		add("Status: %s", status)
	}
	if rec.FailedStep != "" {
		add("Failed step: %s", rec.FailedStep)
	}
	if rec.Error != "" {
		add("Error: %s", rec.Error)
	}
	if rb := rec.Rollback; rb != nil && rec.Kind == state.KindDeploy {
		switch rec.Status {
		case state.StatusRolledBack:
			add("Restored version: %s", rb.TargetTag)
		case state.StatusRollbackFailed:
			add("Rollback to %s failed: manual action required", rb.TargetTag)
		}
	}
	if steps := irreversibleSteps(rec); len(steps) > 0 {
		add("Irreversible steps that ran: %s", strings.Join(steps, ", "))
	}
	for _, w := range rec.Warnings {
		add("Warning: %s", w)
	}
	who := fmt.Sprintf("started by %s on %s", rec.Author(), rec.Host)
	if rec.FinishedAt != nil {
		who = fmt.Sprintf("Took %s · %s", logx.FormatDuration(rec.Duration()), who)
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

// Push est un nouveau commit vu sur la branche suivie.
type Push struct {
	Project, Remote, Branch, SHA, Host string
}

// pushMessage n'a pas d'enregistrement à décrire : le déploiement n'a pas
// commencé, et peut encore être refusé.
func pushMessage(p Push, mask *logx.Masker) (message, error) {
	m := mask.Mask
	title := fmt.Sprintf("%s %s · new commit %s (%s)", prefixes[config.EventPush], p.Project, p.SHA[:min(7, len(p.SHA))], p.Branch)
	body, err := json.Marshal(map[string]string{
		"event": config.EventPush, "project": m(p.Project), "host": m(p.Host),
		"remote": m(p.Remote), "branch": m(p.Branch), "sha": m(p.SHA),
	})
	if err != nil {
		return message{}, err
	}
	return message{
		event:    config.EventPush,
		title:    m(title),
		text:     m(fmt.Sprintf("%s\nSeen on %s by %s: tack will deploy it", title, p.Remote, p.Host)),
		payload:  body,
		priority: priority(config.EventPush),
	}, nil
}

// testMessage est le message de tack notify test.
func testMessage(project, host string) (message, error) {
	title := fmt.Sprintf("%s %s · test notification", prefixes[EventTest], project)
	body, err := json.Marshal(map[string]string{"event": EventTest, "project": project, "host": host})
	if err != nil {
		return message{}, err
	}
	return message{
		event:    EventTest,
		title:    title,
		text:     title + "\nSent by tack notify test from " + host,
		payload:  body,
		priority: "default",
	}, nil
}
