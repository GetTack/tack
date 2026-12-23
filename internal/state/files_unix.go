//go:build unix

package state

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"strconv"
	"sync"
	"syscall"
)

// lockFile prend le verrou de f sans attendre, ou renvoie ErrLocked.
func lockFile(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}

// replaceFile renomme from en to, puis rend le renommage durable.
func replaceFile(from, to, dir string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func removeFile(path string) error { return os.Remove(path) }

func ownerOf(info fs.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return accountName(int(stat.Uid))
}

// CurrentAccount renvoie le compte qui exécute tack, d'après le système.
func CurrentAccount() string { return accountName(os.Geteuid()) }

// ignoreUserEnv fait mémoriser à os/user le compte courant sans $USER. Sans
// cgo, le paquet se rabat sur cette variable quand le compte n'est pas dans
// /etc/passwd (LDAP) : n'importe qui pourrait alors choisir son nom.
var ignoreUserEnv = sync.OnceFunc(func() {
	if name, ok := os.LookupEnv("USER"); ok {
		_ = os.Unsetenv("USER")
		defer func() { _ = os.Setenv("USER", name) }()
	}
	_, _ = user.Current()
})

// accountName renvoie le nom du compte uid, ou « uid:N » s'il est inconnu.
func accountName(uid int) string {
	ignoreUserEnv()
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		return u.Username
	}
	return fmt.Sprintf("uid:%d", uid)
}
