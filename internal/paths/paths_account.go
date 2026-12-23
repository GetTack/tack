//go:build !linux

package paths

import "path/filepath"

// PerAccount indique un historique propre à chaque compte, que tack crée
// lui-même.
const PerAccount = true

// StateRoot est la racine de l'historique.
func StateRoot() string { return filepath.Join(dataDir(), "state") }

// SecretsDir est le dossier conseillé pour les fichiers de secrets.
func SecretsDir() string { return dataDir() }

// Data liste les dossiers que tack uninstall --purge supprime.
func Data() []string { return []string{dataDir()} }
