// Package service confie tack follow à systemd : une unité par projet, créée
// quand git.autodeploy est activé.
package service

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	unitDir    = "/etc/systemd/system"
	unitPrefix = "tack-follow-"
	unitSuffix = ".service"
)

// ErrUnsupported signale une machine sans systemd.
var ErrUnsupported = errors.New("this system does not use systemd")

// Follow décrit le service qui suit la branche d'un projet.
type Follow struct {
	Project string
	// Executable et ConfigPath sont des chemins absolus.
	Executable, ConfigPath string
	// Account est le compte qui déploie.
	Account string
	// StateDir est $TACK_STATE_DIR, "" pour l'emplacement par défaut.
	StateDir string
}

// Unit renvoie le nom de l'unité d'un projet.
func Unit(project string) string { return unitPrefix + project + unitSuffix }

// Supported indique si systemd gère cette machine.
func Supported() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	// Présent seulement si systemd est le PID 1 : le paquet peut être installé
	// dans un conteneur sans tourner.
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

// Install crée l'unité, la démarre et l'active au démarrage du serveur.
func Install(f Follow) error {
	if !Supported() {
		return ErrUnsupported
	}
	content, err := f.unit()
	if err != nil {
		return err
	}
	// Lisible par tous, comme toute unité : elle ne contient aucun secret.
	//nolint:gosec
	if err := os.WriteFile(filepath.Join(unitDir, Unit(f.Project)), []byte(content), 0o644); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	if err := systemctl("enable", Unit(f.Project)); err != nil {
		return err
	}
	return systemctl("restart", Unit(f.Project))
}

// Reload relance l'unité d'un projet pour qu'elle utilise le binaire installé.
// Une unité arrêtée le reste.
func Reload(project string) error { return systemctl("try-restart", Unit(project)) }

// Remove arrête et supprime l'unité d'un projet. Il renvoie false si elle
// n'existe pas.
func Remove(project string) (bool, error) {
	path := filepath.Join(unitDir, Unit(project))
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err := systemctl("disable", "--now", Unit(project)); err != nil {
		return true, err
	}
	if err := os.Remove(path); err != nil {
		return true, err
	}
	return true, systemctl("daemon-reload")
}

// Installed renvoie les projets qui ont une unité.
func Installed() []string {
	paths, _ := filepath.Glob(filepath.Join(unitDir, unitPrefix+"*"+unitSuffix))
	var projects []string
	for _, path := range paths {
		projects = append(projects, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), unitPrefix), unitSuffix))
	}
	return projects
}

func (f Follow) unit() (string, error) {
	for _, value := range []string{f.Executable, f.ConfigPath, f.Account, f.StateDir} {
		if strings.ContainsAny(value, "\r\n") {
			return "", fmt.Errorf("%q cannot be written in a systemd unit", value)
		}
	}
	args := []string{quoteArg(f.Executable), "follow", "--autodeploy", "-f", quoteArg(f.ConfigPath)}
	if f.Account == "root" {
		args = append(args, "--allow-root")
	}
	environment := ""
	if f.StateDir != "" {
		environment = "Environment=" + quote("TACK_STATE_DIR="+f.StateDir) + "\n"
	}
	return `# Written by tack, because of git.autodeploy. To remove it: tack follow --uninstall
[Unit]
Description=tack follow of ` + f.Project + `
Wants=network-online.target
After=network-online.target

[Service]
User=` + f.Account + `
` + environment + `ExecStart=` + strings.Join(args, " ") + `
Restart=always
RestartSec=10
# Stopping the service must not stop a deployment in progress.
KillMode=process

[Install]
WantedBy=multi-user.target
`, nil
}

// quote protège une valeur : systemd développe % partout.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(s) + `"`
}

// quoteArg protège un argument d'ExecStart, où $ désigne une variable.
func quoteArg(s string) string { return strings.ReplaceAll(quote(s), "$", "$$") }

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %w: %s", args[0], err, bytes.TrimSpace(out))
	}
	return nil
}
