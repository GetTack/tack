package state

// Les fonctions de ce fichier lisent un historique trié du plus récent au
// plus ancien, tel que le renvoie Store.List. Elles ne concernent que les
// projets qui ont une section release.

// Installed indique que la version de r a remplacé la précédente. Une
// release confirmée compte même si son processus a disparu ensuite :
// l'ancienne version a pu être arrêtée.
func (r *Record) Installed() bool {
	return r.Status == StatusSucceeded || r.Confirmed
}

// LiveSlot renvoie l'emplacement de la version en production, "" si elle
// n'en occupe aucun (premier déploiement, ou version installée sans release).
func LiveSlot(records []*Record) string {
	for _, r := range records {
		switch {
		case r.Slot == "" && (r.Status == StatusSucceeded || r.Status == StatusRolledBack):
			return ""
		case r.Slot == "":
			continue
		case r.Installed():
			return r.Slot
		default:
			return r.PreviousSlot
		}
	}
	return ""
}

// ReleaseTarget renvoie la version vers laquelle une release peut revenir :
// celle en production, puisqu'elle tourne encore. Vide s'il n'y en a pas.
func ReleaseTarget(records []*Record) (tag, id string) {
	if LiveSlot(records) == "" {
		return "", ""
	}
	return LiveVersion(records)
}

// SwitchUncertain indique que la dernière release s'est arrêtée après le
// début de la bascule sans la confirmer ni revenir en arrière : le trafic
// peut encore aller vers l'essai.
func SwitchUncertain(records []*Record) bool {
	for _, r := range records {
		if r.Kind == KindDown && r.Status == StatusSucceeded {
			return false
		}
		if r.Slot != "" {
			return r.Activated && !r.Installed() && r.Status != StatusRolledBack
		}
	}
	return false
}
