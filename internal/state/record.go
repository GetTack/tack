// Package state conserve l'historique des déploiements d'un projet : un
// fichier JSON par déploiement, un log, et le verrou du projet.
package state

import (
	"errors"
	"syscall"
	"time"
)

// États d'un déploiement.
const (
	StatusRunning        = "RUNNING"
	StatusRollingBack    = "ROLLING_BACK"
	StatusSucceeded      = "SUCCEEDED"
	StatusFailed         = "FAILED"
	StatusRolledBack     = "ROLLED_BACK"
	StatusRollbackFailed = "ROLLBACK_FAILED"
	StatusAborted        = "ABORTED"
)

// IsFinal indique un état terminal.
func IsFinal(status string) bool {
	return status != StatusRunning && status != StatusRollingBack
}

// Types d'enregistrement.
const (
	KindDeploy   = "deploy"
	KindRollback = "rollback"
	KindDown     = "down"
)

// Causes d'un état final autre que SUCCEEDED.
const (
	ReasonStepFailed  = "step_failed"
	ReasonInterrupted = "interrupted"
	ReasonTimeout     = "timeout"
	ReasonProcessLost = "process_lost"
)

// États d'une étape.
const (
	StepPending  = "PENDING"
	StepRunning  = "RUNNING"
	StepChecking = "CHECKING"
	StepOK       = "OK"
	StepFailed   = "FAILED"
	StepSkipped  = "SKIPPED"
)

// Record est un déploiement (kind deploy), un rollback manuel (kind rollback)
// ou un arrêt du projet (kind down). Il est réécrit à chaque changement d'état, pour qu'un processus
// disparu laisse une trace exploitable.
type Record struct {
	ID      string `json:"id"`
	Project string `json:"project"`
	// ConfigPath est le chemin absolu de tack.yml. Vide dans les
	// enregistrements écrits avant l'ajout de ce champ.
	ConfigPath string `json:"config_path,omitempty"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	// SHA est vide pour un projet sans dépôt Git.
	SHA string `json:"sha"`
	// Tag est la version installée par cet enregistrement : le SHA court
	// pour un deploy (l'ID, donc la date, sans dépôt Git), le tag de la cible
	// pour un rollback manuel, la version arrêtée pour un down.
	Tag    string `json:"tag"`
	Branch string `json:"branch,omitempty"`
	Dirty  bool   `json:"dirty,omitempty"`
	// TriggeredBy est le compte Linux qui a lancé tack, Origin la façon dont il
	// l'a été. Sans Origin, l'enregistrement date d'avant ce champ et
	// TriggeredBy venait de l'environnement. Author les présente.
	TriggeredBy string `json:"triggered_by"`
	Origin      string `json:"origin,omitempty"`
	// RecoveredBy est le compte qui a marqué ABORTED un déploiement orphelin.
	RecoveredBy string `json:"recovered_by,omitempty"`
	Host        string `json:"host"`
	PID         int    `json:"pid"`
	// PreviousTag est la version en production au démarrage.
	PreviousTag string `json:"previous_tag,omitempty"`
	// Activated passe à true au démarrage de la première étape d'activation.
	Activated bool `json:"activated,omitempty"`
	// Slot est l'emplacement où la version est essayée, PreviousSlot celui de
	// la version en production au démarrage. Vides sans section release.
	Slot         string `json:"slot,omitempty"`
	PreviousSlot string `json:"previous_slot,omitempty"`
	// Confirmed passe à true quand la nouvelle version reste en production à
	// la fin de la surveillance : l'ancienne peut alors être arrêtée.
	Confirmed  bool         `json:"confirmed,omitempty"`
	Steps      []StepResult `json:"steps"`
	FailedStep string       `json:"failed_step,omitempty"`
	Error      string       `json:"error,omitempty"`
	Warnings   []string     `json:"warnings,omitempty"`
	Rollback   *Rollback    `json:"rollback,omitempty"`
	StartedAt  time.Time    `json:"started_at"`
	FinishedAt *time.Time   `json:"finished_at,omitempty"`

	// fileOwner est le propriétaire du fichier lu, "" avant toute relecture.
	fileOwner string
}

// Rollback décrit le retour arrière d'un déploiement, ou la cible d'un
// rollback manuel.
type Rollback struct {
	TargetID  string       `json:"target_id"`
	TargetTag string       `json:"target_tag"`
	Steps     []StepResult `json:"steps"`
}

// StepResult est l'état d'une étape exécutée ou prévue.
type StepResult struct {
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Reversible bool       `json:"reversible"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Error      string     `json:"error,omitempty"`
}

// Running indique un déploiement en cours, dont le processus existe encore.
func (r *Record) Running() bool { return !IsFinal(r.Status) && processAlive(r.PID) }

// processAlive indique si pid existe (EPERM : il existe, sous un autre compte).
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Duration renvoie la durée du déploiement, ou zéro s'il n'est pas fini.
func (r *Record) Duration() time.Duration {
	if r.FinishedAt == nil {
		return 0
	}
	return r.FinishedAt.Sub(r.StartedAt)
}

// Duration renvoie la durée de l'étape, ou zéro si elle n'a pas tourné.
func (s *StepResult) Duration() time.Duration {
	if s.StartedAt == nil || s.FinishedAt == nil {
		return 0
	}
	return s.FinishedAt.Sub(*s.StartedAt)
}
