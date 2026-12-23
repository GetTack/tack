package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// SuperuserName est le nom du compte qui a tous les droits.
const SuperuserName = "administrator"

// Superuser indique si tack a tous les droits sur la machine.
func Superuser() bool { return windows.GetCurrentProcessToken().IsElevated() }

// Alive indique si pid existe.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid)) //nolint:gosec // numéro de processus
	if err != nil {
		// Il existe, sous un autre compte.
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	// Un processus terminé reste ouvrable tant que quelqu'un le tient.
	event, err := windows.WaitForSingleObject(h, 0)
	return err == nil && event == uint32(windows.WAIT_TIMEOUT)
}

// Detach donne à cmd sa propre console, invisible : la fin du terminal ne
// l'arrête pas, et ses étapes n'ouvrent pas de fenêtre.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
}

// Windows ne sait pas envoyer Ctrl+C à un processus d'une autre console :
// chaque tack attend donc un événement qui porte son numéro.
func interruptEvent(pid int) (*uint16, error) {
	return windows.UTF16PtrFromString(fmt.Sprintf(`Local\tack-interrupt-%d`, pid))
}

// Interrupt demande à un autre tack de s'arrêter, comme Ctrl+C.
func Interrupt(p *os.Process) error {
	name, err := interruptEvent(p.Pid)
	if err != nil {
		return err
	}
	event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		return fmt.Errorf("interrupting process %d: %w", p.Pid, err)
	}
	defer func() { _ = windows.CloseHandle(event) }()
	return windows.SetEvent(event)
}

// ListenInterrupt transmet à ch les demandes d'Interrupt, jusqu'à la fin du
// processus.
func ListenInterrupt(ch chan<- os.Signal) error {
	name, err := interruptEvent(os.Getpid())
	if err != nil {
		return err
	}
	event, err := windows.CreateEvent(nil, 0, 0, name)
	if err != nil {
		return err
	}
	go func() {
		for {
			if _, err := windows.WaitForSingleObject(event, windows.INFINITE); err != nil {
				return
			}
			ch <- os.Interrupt
		}
	}()
	return nil
}
