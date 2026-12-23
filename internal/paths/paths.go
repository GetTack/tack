// Package paths dit où tack range ses fichiers sur chaque système.
//
// Sur Linux, l'historique et les secrets sont partagés par les membres du
// groupe tack. Sur macOS et Windows, ils appartiennent au compte qui déploie.
package paths

import "path/filepath"

// SecretsFile est l'emplacement conseillé pour l'env_file d'un projet.
func SecretsFile(project string) string { return filepath.Join(SecretsDir(), project+".env") }
