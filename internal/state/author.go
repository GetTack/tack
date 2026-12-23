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
	if r.RecoveredBy != "" && r.RecoveredBy != r.TriggeredBy {
		author += " (clos par @" + r.RecoveredBy + ")"
	}
	if writer := r.UnexpectedWriter(); writer != "" {
		author += " (⚠ fichier écrit par @" + writer + ")"
	}
	return author
}

// UnexpectedWriter renvoie le propriétaire du fichier s'il n'est pas celui que
// l'enregistrement annonce, sinon "".
func (r *Record) UnexpectedWriter() string {
	expected := r.TriggeredBy
	if r.RecoveredBy != "" {
		expected = r.RecoveredBy
	}
	if r.Origin == "" || r.fileOwner == expected {
		return ""
	}
	return r.fileOwner
}
