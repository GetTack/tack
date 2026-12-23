package update

import (
	"errors"
	"io/fs"
	"os"
)

// binaryName est le nom du binaire dans l'archive.
const binaryName = "tack.exe"

// swap met la nouvelle version à la place de target. Windows interdit de
// remplacer un programme en cours, mais permet de le renommer : l'ancien reste
// à côté jusqu'à la mise à jour suivante.
func swap(binary, target string) error {
	old := target + ".old"
	if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(target, old); err != nil {
		return err
	}
	if err := os.Rename(binary, target); err != nil {
		return errors.Join(err, os.Rename(old, target))
	}
	return nil
}
