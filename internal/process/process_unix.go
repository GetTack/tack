//go:build unix

package process

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// SuperuserName est le nom du compte qui a tous les droits.
const SuperuserName = "root"

// Superuser indique si tack a tous les droits sur la machine.
func Superuser() bool { return os.Geteuid() == 0 }

// Alive indique si pid existe (EPERM : il existe, sous un autre compte).
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Detach donne à cmd sa propre session : la fin du terminal ne l'arrête pas.
func Detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// Interrupt demande à un autre tack de s'arrêter, comme Ctrl+C.
func Interrupt(p *os.Process) error { return p.Signal(syscall.SIGINT) }

// ListenInterrupt n'a rien à faire ici : Interrupt envoie un vrai signal.
func ListenInterrupt(chan<- os.Signal) error { return nil }
