//go:build unix

package runner

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// newShell prépare script pour /bin/sh, qui s'arrête au premier échec.
func newShell(script string) (cmd *exec.Cmd, cleanup func(), err error) {
	return exec.Command("/bin/sh", "-c", "set -e\n"+script), func() {}, nil
}

// processGroup est un script et tous ses descendants.
type processGroup struct{ pgid int }

func startGroup(cmd *exec.Cmd) (*processGroup, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &processGroup{pgid: cmd.Process.Pid}, nil
}

func (g *processGroup) close() {}

// terminate envoie SIGTERM au groupe, attend que tous ses membres aient
// disparu ou que grace soit écoulé, puis envoie SIGKILL aux restants.
func (g *processGroup) terminate(grace time.Duration) {
	_ = syscall.Kill(-g.pgid, syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !g.alive() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-g.pgid, syscall.SIGKILL)
}

func (g *processGroup) alive() bool {
	err := syscall.Kill(-g.pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
