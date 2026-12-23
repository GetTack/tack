//go:build unix

package config

import (
	"fmt"
	"io/fs"
)

// checkPrivate refuse un fichier de secrets que tout le monde peut lire.
func checkPrivate(path string, info fs.FileInfo) error {
	if info.Mode().Perm()&0o004 != 0 {
		return fmt.Errorf("%s is readable by everyone: chmod 640 %s", path, path)
	}
	return nil
}
