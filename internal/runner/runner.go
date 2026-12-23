// Package runner exécute les scripts des étapes avec /bin/sh, chacun dans
// son propre groupe de processus pour pouvoir arrêter tous ses descendants.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"syscall"
	"time"
)

// DefaultGrace est le délai entre SIGTERM et SIGKILL lors d'un arrêt.
const DefaultGrace = 10 * time.Second

// ioWaitDelay borne l'attente de la fermeture de stdout/stderr une fois le
// shell terminé : un processus lancé en arrière-plan (« serveur & ») peut
// les garder ouverts indéfiniment.
const ioWaitDelay = 5 * time.Second

// Command est un script à exécuter.
type Command struct {
	// Script est lancé par /bin/sh -c, précédé de « set -e ».
	Script string
	Dir    string
	// Env est l'environnement complet du shell (CLE=valeur).
	Env    []string
	Stdout io.Writer
	Stderr io.Writer
	// Grace remplace DefaultGrace si non nul.
	Grace time.Duration
}

// ExitError signale un script sorti avec un code non nul.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string {
	if e.Code < 0 {
		return "tué par un signal"
	}
	return fmt.Sprintf("code de sortie %d", e.Code)
}

// Run exécute c et attend sa fin. Si ctx se termine avant, tout le groupe de
// processus reçoit SIGTERM, puis SIGKILL après le délai de grâce, et Run
// renvoie context.Cause(ctx). L'entrée standard est /dev/null.
func Run(ctx context.Context, c Command) error {
	cmd := exec.Command("/bin/sh", "-c", "set -e\n"+c.Script)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = ioWaitDelay
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("démarrage de /bin/sh : %w", err)
	}
	var waitErr error
	done := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()

	select {
	case <-done:
		return exitError(waitErr)
	case <-ctx.Done():
	}
	grace := c.Grace
	if grace == 0 {
		grace = DefaultGrace
	}
	terminateGroup(cmd.Process.Pid, grace)
	// Le code de sortie d'un processus arrêté n'a pas de sens : seule la
	// cause de l'arrêt compte.
	<-done
	return context.Cause(ctx)
}

func exitError(err error) error {
	var exitErr *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// ErrWaitDelay : le shell a réussi, mais un processus d'arrière-plan
		// garde la sortie ouverte. L'étape est terminée.
		return nil
	case errors.As(err, &exitErr):
		return &ExitError{Code: exitErr.ExitCode()}
	default:
		return err
	}
}

// terminateGroup envoie SIGTERM au groupe pgid, attend que tous ses membres
// aient disparu ou que grace soit écoulé, puis envoie SIGKILL aux restants.
func terminateGroup(pgid int, grace time.Duration) {
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !groupAlive(pgid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}

func groupAlive(pgid int) bool {
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
