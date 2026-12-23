//go:build unix

package state_test

import (
	"io/fs"
	"os"
	"syscall"
	"testing"
)

// setUmask applique mask le temps du test : les droits attendus ne doivent
// pas dépendre du umask de l'utilisateur.
func setUmask(t *testing.T, mask int) {
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

func assertPerm(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("droits de %s = %#o, attendu %#o", path, got, want)
	}
}
