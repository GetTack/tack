package runner

import (
	_ "embed"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

//go:embed step.ps1
var stepScript []byte

// newShell prépare script pour le PowerShell fourni avec Windows. step.ps1
// l'arrête au premier échec, ce que PowerShell 5.1 ne sait pas faire seul
// avec les programmes. Passer par des fichiers évite la limite de longueur
// d'une ligne de commande et ses règles de guillemets.
func newShell(script string) (cmd *exec.Cmd, cleanup func(), err error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp("", "tack-step-*")
	if err != nil {
		return nil, nil, err
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	launcher, target := filepath.Join(dir, "step.ps1"), filepath.Join(dir, "run.ps1")
	if err := errors.Join(os.WriteFile(launcher, stepScript, 0o600), os.WriteFile(target, []byte(script), 0o600)); err != nil {
		cleanup()
		return nil, nil, err
	}
	powershell := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	return exec.Command(powershell, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", launcher, target), cleanup, nil
}

// processGroup est un script et tous ses descendants, réunis dans un job.
type processGroup struct{ job windows.Handle }

func startGroup(cmd *exec.Cmd) (*processGroup, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	g := &processGroup{job: job}
	// Nouveau groupe : Ctrl+C n'atteint que tack, qui décide de la suite.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	if err := cmd.Start(); err != nil {
		g.close()
		return nil, err
	}
	// PowerShell met bien plus de temps à démarrer un programme que tack à le
	// placer dans le job : aucun descendant n'y échappe.
	if err := g.add(cmd.Process.Pid); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		g.close()
		return nil, err
	}
	return g, nil
}

func (g *processGroup) add(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid)) //nolint:gosec // numéro de processus
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return windows.AssignProcessToJobObject(g.job, h)
}

// close oublie le job sans arrêter ses processus : une étape peut laisser
// tourner l'application qu'elle a lancée.
func (g *processGroup) close() { _ = windows.CloseHandle(g.job) }

// terminate arrête tout de suite : Windows n'a pas d'équivalent de SIGTERM
// que tous les programmes comprennent.
func (g *processGroup) terminate(time.Duration) { _ = windows.TerminateJobObject(g.job, 1) }
