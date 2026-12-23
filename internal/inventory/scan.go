package inventory

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gettack/tack/internal/config"
)

// maxScanDepth est le nombre de niveaux explorés sous le dossier demandé.
const maxScanDepth = 4

var skippedDirs = []string{"node_modules", "vendor"}

// scan cherche les tack.yml sous dir. Il ne suit pas les liens symboliques et
// ignore les dossiers cachés ou illisibles.
func scan(dir string) ([]*Project, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	var found []*Project
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return fmt.Errorf("exploration de %s : %w", dir, err)
			}
			return fs.SkipDir
		}
		if entry.IsDir() {
			if path != root && (depth(root, path) > maxScanDepth || strings.HasPrefix(entry.Name(), ".") || slices.Contains(skippedDirs, entry.Name())) {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Name() != config.DefaultFile || !entry.Type().IsRegular() {
			return nil
		}
		// Un tack.yml sans nom valide n'est pas un projet de tack.
		if name, err := config.ReadName(path); err == nil {
			found = append(found, &Project{Name: name, ConfigPath: path})
		}
		return nil
	})
	return found, err
}

func depth(root, path string) int {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return 0
	}
	return strings.Count(rel, string(filepath.Separator)) + 1
}
