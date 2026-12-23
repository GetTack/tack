//go:build unix

package tui

import "os"

// createOutput crée un fichier accessible par son seul descripteur, qui
// disparaît avec lui.
func createOutput() (*os.File, error) {
	f, err := os.CreateTemp("", "tack-*.log")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
