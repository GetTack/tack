package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
)

const (
	updateCommand  = "tack update"
	permissionHint = " (run again as administrator)"
	startExample   = `.\deploy\start.ps1 ${TACK_TAG}`
	stopExample    = `.\deploy\stop.ps1`
	secretsAdvice  = "readable only by your account"
)

// elevated : tack est installé dans le dossier du compte, sans droits
// particuliers.
func elevated(exe string, args ...string) *exec.Cmd { return exec.Command(exe, args...) }

// removeBinary retire le binaire de tack. Windows interdit de supprimer un
// programme en cours : il part dans le dossier temporaire. La version gardée
// par la dernière mise à jour est supprimée avec lui.
func removeBinary(path string) error {
	if err := os.Remove(path + ".old"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(path, filepath.Join(os.TempDir(), fmt.Sprintf("tack-removed-%d.exe", os.Getpid())))
}
