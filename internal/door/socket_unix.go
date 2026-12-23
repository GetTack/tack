//go:build unix

package door

import "os"

// restrictSocket réserve la commande de la porte au groupe tack.
func restrictSocket(path string) error { return os.Chmod(path, 0o660) } //nolint:gosec // groupe tack
