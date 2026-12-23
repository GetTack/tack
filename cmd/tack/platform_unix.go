//go:build unix

package main

import (
	"os"
	"os/exec"
)

const (
	updateCommand = "sudo tack update"
	// permissionHint suit un refus du système.
	permissionHint = " (run again with sudo)"
	// Exemples du modèle de tack init.
	startExample  = "./deploy/start.sh ${TACK_TAG}"
	stopExample   = "./deploy/stop.sh"
	secretsAdvice = "not readable by everyone (chmod 640)"
)

// elevated prépare « exe args... » avec les droits de remplacer tack. sudo
// demande son mot de passe comme d'habitude.
func elevated(exe string, args ...string) *exec.Cmd {
	return exec.Command("sudo", append([]string{"--", exe}, args...)...)
}

// removeBinary supprime le binaire de tack.
func removeBinary(path string) error { return os.Remove(path) }
