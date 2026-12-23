package state

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Les fonctions de ce fichier lisent un historique trié du plus récent au
// plus ancien, tel que le renvoie Store.List.

// LiveVersion renvoie la version réellement en production d'après
// l'historique, et l'enregistrement du deploy qui l'a construite : le
// dernier deploy SUCCEEDED, la cible d'un deploy ROLLED_BACK ou celle d'un
// rollback manuel réussi, selon le plus récent. Les états FAILED, ABORTED et
// ROLLBACK_FAILED sont ignorés, sauf une release déjà confirmée. Vide si le
// projet a été arrêté depuis.
func LiveVersion(records []*Record) (tag, id string) {
	r := lastChange(records)
	switch {
	case r == nil || r.Kind == KindDown:
		return "", ""
	case r.Kind == KindDeploy && r.Installed():
		return r.Tag, r.ID
	}
	return r.Rollback.TargetTag, r.Rollback.TargetID
}

// lastChange renvoie le dernier enregistrement qui a changé la version en
// production, nil s'il n'y en a pas.
func lastChange(records []*Record) *Record {
	for _, r := range records {
		switch {
		case r.Kind == KindDeploy && r.Installed(),
			r.Kind == KindDeploy && r.Status == StatusRolledBack && r.Rollback != nil,
			r.Kind == KindRollback && r.Installed() && r.Rollback != nil,
			r.Kind == KindDown && r.Status == StatusSucceeded:
			return r
		}
	}
	return nil
}

// Stopped renvoie l'arrêt qui a retiré le projet de la production, nil s'il
// n'a pas été arrêté ou s'il a été remis en ligne depuis.
func Stopped(records []*Record) *Record {
	if r := lastChange(records); r != nil && r.Kind == KindDown {
		return r
	}
	return nil
}

// Attempted indique si le commit sha a déjà été déployé, avec ou sans succès.
func Attempted(records []*Record, sha string) bool {
	return slices.ContainsFunc(records, func(r *Record) bool { return r.Kind == KindDeploy && r.SHA == sha })
}

// RollbackTarget renvoie la cible du rollback automatique d'un déploiement
// du tag current : la version en production si elle diffère de current,
// sinon le dernier deploy SUCCEEDED d'un autre tag. Vide s'il n'y en a pas, ou
// si le projet était arrêté : un échec ne doit pas relancer ce qui ne tournait pas.
func RollbackTarget(records []*Record, current string) (tag, id string) {
	if Stopped(records) != nil {
		return "", ""
	}
	if tag, id := LiveVersion(records); tag != "" && tag != current {
		return tag, id
	}
	if r := lastSucceededDeploy(records, current); r != nil {
		return r.Tag, r.ID
	}
	return "", ""
}

// lastSucceededDeploy renvoie le dernier deploy SUCCEEDED dont le tag
// diffère de excludeTag ("" n'exclut rien).
func lastSucceededDeploy(records []*Record, excludeTag string) *Record {
	for _, r := range records {
		if r.Kind == KindDeploy && r.Status == StatusSucceeded && (excludeTag == "" || r.Tag != excludeTag) {
			return r
		}
	}
	return nil
}

// RollbackChoices liste les versions qu'un rollback manuel peut restaurer, une
// fois chacune, sans celle en production. La première est la cible par défaut.
func RollbackChoices(records []*Record) []*Record {
	live, _ := LiveVersion(records)
	seen := map[string]bool{live: true}
	var choices []*Record
	for _, r := range records {
		if r.Kind == KindDeploy && r.Status == StatusSucceeded && !seen[r.Tag] {
			seen[r.Tag] = true
			choices = append(choices, r)
		}
	}
	return choices
}

// LiveSince renvoie la date depuis laquelle la version en production l'est
// sans interruption, zéro s'il n'y en a pas.
func LiveSince(records []*Record) time.Time {
	live, _ := LiveVersion(records)
	var since time.Time
	for i, r := range records {
		tag, _ := LiveVersion(records[i:])
		if tag == "" || tag != live {
			break
		}
		if since = r.StartedAt; r.FinishedAt != nil {
			since = *r.FinishedAt
		}
	}
	return since
}

// FindRollbackTarget renvoie la cible d'un rollback manuel : le deploy
// SUCCEEDED désigné par ref (ID, préfixe de SHA d'au moins 4 caractères ou
// tag), ou sans ref le dernier deploy SUCCEEDED différent de la version en
// production.
func FindRollbackTarget(records []*Record, ref string) (*Record, error) {
	if ref == "" {
		live, _ := LiveVersion(records)
		if r := lastSucceededDeploy(records, live); r != nil {
			return r, nil
		}
		return nil, fmt.Errorf("no successful deployment other than the live version: use tack rollback <id|sha>")
	}
	var other *Record
	for _, r := range records {
		if !matches(r, ref) {
			continue
		}
		if r.Kind == KindDeploy && r.Status == StatusSucceeded {
			return r, nil
		}
		if other == nil {
			other = r
		}
	}
	if other != nil {
		return nil, fmt.Errorf("%s (%s %s) is not a SUCCEEDED deploy: only a version that was deployed successfully can be restored", other.ID, other.Kind, other.Status)
	}
	return nil, fmt.Errorf("no deployment matches \"%s\" (see tack history)", ref)
}

// Find renvoie l'enregistrement d'ID ref, sinon le plus récent dont l'ID ou
// le SHA commence par ref (au moins 4 caractères), ou nil.
func Find(records []*Record, ref string) *Record {
	for _, r := range records {
		if r.ID == ref {
			return r
		}
	}
	for _, r := range records {
		if matches(r, ref) || (len(ref) >= 4 && strings.HasPrefix(r.ID, ref)) {
			return r
		}
	}
	return nil
}

func matches(r *Record, ref string) bool {
	return r.ID == ref || r.Tag == ref || (len(ref) >= 4 && strings.HasPrefix(r.SHA, ref))
}

// ToPrune renvoie les IDs à supprimer pour ne garder que les keep
// enregistrements les plus récents. Ne supprime jamais la version en
// production, l'enregistrement qui l'établit, le dernier deploy SUCCEEDED, ni
// la cible par défaut d'un rollback manuel.
func ToPrune(records []*Record, keep int) []string {
	liveTag, liveID := LiveVersion(records)
	protected := []string{liveID}
	if r := lastChange(records); r != nil {
		protected = append(protected, r.ID)
	}
	if r := lastSucceededDeploy(records, ""); r != nil {
		protected = append(protected, r.ID)
	}
	if r := lastSucceededDeploy(records, liveTag); r != nil {
		protected = append(protected, r.ID)
	}
	var ids []string
	for i, r := range records {
		if i < keep || slices.Contains(protected, r.ID) {
			continue
		}
		ids = append(ids, r.ID)
	}
	return ids
}

// DeployedTags renvoie les tags construits par des deploys, du plus récent
// au plus ancien, sans doublon : ce sont les seuls que compose/prune peut
// supprimer.
func DeployedTags(records []*Record) []string {
	var tags []string
	for _, r := range records {
		if r.Kind == KindDeploy && r.Tag != "" && !slices.Contains(tags, r.Tag) {
			tags = append(tags, r.Tag)
		}
	}
	return tags
}
