// Package runner exécute les scripts des étapes, avec /bin/sh ou PowerShell sur
// Windows, chacun dans son propre groupe de processus pour pouvoir arrêter tous
// ses descendants.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"
)

// DefaultGrace est le délai entre SIGTERM et SIGKILL lors d'un arrêt. Windows
// arrête sans délai.
const DefaultGrace = 10 * time.Second

// ioWaitDelay borne l'attente de la fermeture de stdout/stderr une fois le
// shell terminé : un processus lancé en arrière-plan (« serveur & ») peut
// les garder ouverts indéfiniment.
const ioWaitDelay = 5 * time.Second

// Command est un script à exécuter.
type Command struct {
	// Script s'arrête à la première commande qui échoue.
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
		return "killed by a signal"
	}
	return fmt.Sprintf("exit code %d", e.Code)
}

// Run exécute c et attend sa fin. Si ctx se termine avant, tout le groupe de
// processus est arrêté, et Run renvoie context.Cause(ctx). L'entrée standard
// est vide.
func Run(ctx context.Context, c Command) error {
	cmd, cleanup, err := newShell(c.Script)
	if err != nil {
		return fmt.Errorf("preparing the script: %w", err)
	}
	defer cleanup()
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	cmd.WaitDelay = ioWaitDelay
	group, err := startGroup(cmd)
	if err != nil {
		return fmt.Errorf("starting %s: %w", cmd.Path, err)
	}
	defer group.close()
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
	group.terminate(grace)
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
