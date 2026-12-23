package tui

import (
	"crypto/rand"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// createOutput crée un fichier que Windows supprime quand plus personne ne le
// tient ouvert.
func createOutput() (*os.File, error) {
	path := filepath.Join(os.TempDir(), "tack-"+rand.Text()+".log")
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL|windows.FILE_FLAG_DELETE_ON_CLOSE, 0o600)
}
