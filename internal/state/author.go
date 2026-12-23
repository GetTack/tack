package state

// Origines d'un déploiement. Le compte est établi par le système ; l'origine
// ci n'est que déclarée par la variable $CI.
const (
	OriginUser = "user"
	OriginCI   = "ci"
)

// Author décrit qui a lancé le déploiement. Le @ désigne un compte de la machine. Un
// membre du groupe tack peut réécrire l'historique, mais pas donner son
// fichier à un autre compte : un propriétaire inattendu est donc signalé.
func (r *Record) Author() string {
	if r.Origin == "" {
		return r.TriggeredBy + " (unverified)"
	}
	author := "@" + r.TriggeredBy
	if r.Origin != OriginUser {
		author += " (" + r.Origin + ")"
	}
	if r.RecoveredBy != "" && r.RecoveredBy != r.TriggeredBy {
		author += " (closed by @" + r.RecoveredBy + ")"
	}
	if writer := r.UnexpectedWriter(); writer != "" {
		author += " (⚠ file written by @" + writer + ")"
	}
	return author
}

// UnexpectedWriter renvoie le propriétaire du fichier s'il n'est pas celui que
// l'enregistrement annonce, sinon "".
func (r *Record) UnexpectedWriter() string {
	expected := r.TriggeredBy
	if r.RecoveredBy != "" {
		expected = r.RecoveredBy
	}
	if r.Origin == "" || r.fileOwner == expected {
		return ""
	}
	return r.fileOwner
}
