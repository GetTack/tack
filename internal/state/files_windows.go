package state

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// lockOffset place le verrou bien après le contenu : sur Windows, un octet
// verrouillé devient illisible pour les autres processus.
const lockOffset = 1 << 30

// lockFile prend le verrou de f sans attendre, ou renvoie ErrLocked.
func lockFile(f *os.File) error {
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{Offset: lockOffset})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return ErrLocked
	}
	return err
}

// replaceFile renomme from en to. Windows ne sait pas synchroniser un dossier.
func replaceFile(from, to, _ string) error {
	return whileBusy(func() error { return os.Rename(from, to) })
}

func removeFile(path string) error {
	return whileBusy(func() error { return os.Remove(path) })
}

// busyTimeout borne l'attente d'un lecteur : Windows refuse de remplacer ou de
// supprimer un fichier ouvert, et l'interface relit l'historique sans arrêt.
const busyTimeout = 2 * time.Second

func whileBusy(operation func() error) error {
	for deadline := time.Now().Add(busyTimeout); ; time.Sleep(10 * time.Millisecond) {
		err := operation()
		busy := errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
		if !busy || time.Now().After(deadline) {
			return err
		}
	}
}

// ownerOf ne se prononce pas : l'historique est dans le profil du compte, que
// les autres ne peuvent pas ouvrir.
func ownerOf(fs.FileInfo) string { return "" }

// CurrentAccount renvoie le compte qui exécute tack, d'après le système.
func CurrentAccount() string {
	u, err := user.Current()
	if err != nil {
		return "unknown"
	}
	// « MACHINE\compte » : la machine est déjà dans l'enregistrement.
	return u.Username[strings.LastIndex(u.Username, `\`)+1:]
}
