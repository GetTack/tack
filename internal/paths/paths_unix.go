//go:build unix && !linux

package paths

import (
	"os/user"
	"path/filepath"
)

// dataDir est court à dessein : macOS limite à 103 octets le chemin de la
// socket de la porte. Le dossier vient du compte et non de $HOME, que sudo
// conserve : root écrirait sinon chez l'utilisateur.
func dataDir() string {
	home := "/"
	if u, err := user.Current(); err == nil {
		home = u.HomeDir
	}
	return filepath.Join(home, ".tack")
}
