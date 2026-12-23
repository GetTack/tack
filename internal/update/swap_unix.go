//go:build unix

package update

import "os"

// binaryName est le nom du binaire dans l'archive.
const binaryName = "tack"

// swap met la nouvelle version à la place de target. Un tack en cours garde
// l'ancien binaire.
func swap(binary, target string) error { return os.Rename(binary, target) }
