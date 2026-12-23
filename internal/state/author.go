package state

import (
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"strconv"
	"sync"
	"syscall"
)

// Origines d'un déploiement. Le compte est établi par le système ; l'origine
// ci n'est que déclarée par la variable $CI.
const (
	OriginUser = "user"
	OriginCI   = "ci"
)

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

// CurrentAccount renvoie le compte qui exécute tack, d'après le système.
func CurrentAccount() string { return accountName(os.Geteuid()) }

// accountName renvoie le nom du compte uid, ou « uid:N » s'il est inconnu.
func accountName(uid int) string {
	ignoreUserEnv()
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		return u.Username
	}
	return fmt.Sprintf("uid:%d", uid)
}

func ownerOf(info fs.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return accountName(int(stat.Uid))
}

// Author décrit qui a lancé le déploiement. Le @ désigne un compte Linux. Un
// membre du groupe tack peut réécrire l'historique, mais pas donner son
// fichier à un autre compte : un propriétaire inattendu est donc signalé.
func (r *Record) Author() string {
	if r.Origin == "" {
		return r.TriggeredBy + " (non vérifié)"
	}
	author := "@" + r.TriggeredBy
	if r.Origin != OriginUser {
		author += " (" + r.Origin + ")"
	}
	writer := r.TriggeredBy
	if r.RecoveredBy != "" {
		writer = r.RecoveredBy
		if writer != r.TriggeredBy {
			author += " (clos par @" + writer + ")"
		}
	}
	if r.fileOwner != "" && r.fileOwner != writer {
		author += " (⚠ fichier écrit par @" + r.fileOwner + ")"
	}
	return author
}
