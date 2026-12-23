package engine

import (
	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/state"
)

// Preview est ce que ferait un déploiement, d'après l'historique.
type Preview struct {
	// Steps liste les étapes qui s'exécuteraient.
	Steps []config.Step
	// LiveTag est la version en production, TargetTag celle où revenir après
	// un échec d'activation. Vides s'il n'y en a pas.
	LiveTag, LiveID     string
	TargetTag, TargetID string
	// LiveSlot est l'emplacement de la production ("" si elle n'en occupe
	// aucun), TrialSlot celui de l'essai ("" sans section release).
	LiveSlot, TrialSlot string
}

// NewPreview prévoit le déploiement de tag. history est trié comme Store.List.
func NewPreview(p *config.Project, history []*state.Record, tag string) Preview {
	pv := Preview{Steps: p.Steps, LiveSlot: state.LiveSlot(history)}
	pv.LiveTag, pv.LiveID = state.LiveVersion(history)
	if p.Release == nil {
		pv.TargetTag, pv.TargetID = state.RollbackTarget(history, tag)
		return pv
	}
	pv.TargetTag, pv.TargetID = state.ReleaseTarget(history)
	pv.TrialSlot = otherSlot(pv.LiveSlot)
	pv.Steps = stepsForSlots(p.Steps, pv.LiveSlot)
	return pv
}
