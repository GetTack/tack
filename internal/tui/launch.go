package tui

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
)

// run est une commande tack lancée depuis l'interface. Elle a sa propre
// session : fermer l'interface ou la connexion SSH ne l'arrête pas. Son
// déroulement se lit dans l'historique ; output ne sert qu'aux erreurs
// survenues avant la création de l'enregistrement.
type run struct {
	project     string
	cmd         *exec.Cmd
	output      *os.File
	started     time.Time
	done        bool
	interrupted bool
}

// launch démarre « exe args... » dans dir.
func launch(exe, project, dir string, args ...string) (*run, error) {
	output, err := os.CreateTemp("", "tack-*.log")
	if err != nil {
		return nil, err
	}
	// Le fichier reste accessible par son descripteur, et disparaît avec lui.
	if err := os.Remove(output.Name()); err != nil {
		output.Close()
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = output, output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		output.Close()
		return nil, err
	}
	return &run{project: project, cmd: cmd, output: output, started: time.Now()}, nil
}

func (r *run) pid() int { return r.cmd.Process.Pid }

// wait signale la fin de la commande.
func (r *run) wait() tea.Msg {
	// Le résultat est dans l'enregistrement, ou dans output s'il n'y en a pas.
	_ = r.cmd.Wait()
	return runDoneMsg{r}
}

// console renvoie la fin de ce que la commande a affiché.
func (r *run) console() string {
	text, _, err := readTail(r.output, 8<<10)
	if err != nil {
		return err.Error()
	}
	return text
}

// interrupt demande l'arrêt, comme Ctrl+C dans un terminal.
func (r *run) interrupt() error {
	r.interrupted = true
	return r.cmd.Process.Signal(syscall.SIGINT)
}
