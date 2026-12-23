package paths_test

import (
	"path/filepath"
	"testing"

	"github.com/gettack/tack/internal/paths"
)

func TestPlacesAreAbsolute(t *testing.T) {
	for _, path := range append(paths.Data(), paths.StateRoot(), paths.SecretsFile("demo")) {
		if !filepath.IsAbs(path) {
			t.Errorf("%q n'est pas absolu", path)
		}
	}
}

// macOS limite à 103 octets le chemin de la socket de la porte. Le plus long
// nom de projet a 40 caractères ; « /Users/ » en laisse donc une trentaine au
// compte.
func TestDoorSocketFitsInAPath(t *testing.T) {
	const project, socket = 40, len("/door.sock")
	if length := len(paths.StateRoot()) + 1 + project + socket; length > 103 {
		t.Errorf("socket de %d octets", length)
	}
}
