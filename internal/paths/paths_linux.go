package paths

// PerAccount indique un historique propre à chaque compte, que tack crée
// lui-même. Sur Linux, c'est install.sh qui le crée, avec le groupe tack.
const PerAccount = false

// StateRoot est la racine de l'historique.
func StateRoot() string { return "/var/lib/tack" }

// SecretsDir est le dossier conseillé pour les fichiers de secrets.
func SecretsDir() string { return "/etc/tack" }

// Data liste les dossiers que tack uninstall --purge supprime.
func Data() []string { return []string{SecretsDir(), StateRoot()} }
