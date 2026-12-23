package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/gettack/tack/internal/engine"
)

// Dossiers créés par install.sh. TACK_STATE_DIR est volontairement ignoré :
// --purge ne supprime que ces chemins fixes.
var purgeDirs = []string{"/etc/tack", "/var/lib/tack"}

func cmdUninstall(args []string, stdout, stderr io.Writer) int {
	f := newFlags("uninstall")
	var purge, yes bool
	f.BoolVar(&purge, "purge", false, "")
	f.BoolVar(&yes, "yes", false, "")
	f.BoolVar(&yes, "y", false, "")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	bin, err := os.Executable()
	if err == nil {
		bin, err = filepath.EvalSymlinks(bin)
	}
	if err != nil {
		fmt.Fprintf(stdout, "✗ emplacement du binaire inconnu : %v\n", err)
		return engine.ExitInternal
	}
	if purge && !yes {
		if !isTerminal(os.Stdin) {
			fmt.Fprintln(stdout, "✗ pas de terminal pour confirmer --purge : relancez avec --yes")
			return engine.ExitFailed
		}
		question := "Supprimer aussi /etc/tack (fichiers de secrets) et /var/lib/tack (historique et logs de tous les projets) ?"
		if !confirm(context.Background(), stdout, question) {
			fmt.Fprintln(stdout, "désinstallation annulée")
			return engine.ExitFailed
		}
	}
	if err := os.Remove(bin); err != nil {
		fmt.Fprintf(stdout, "✗ suppression de %s : %v%s\n", bin, err, sudoHint(err))
		return engine.ExitFailed
	}
	fmt.Fprintf(stdout, "✓ %s supprimé\n", bin)
	if !purge {
		fmt.Fprintln(stdout, "  /etc/tack et /var/lib/tack sont conservés (tack uninstall --purge pour les supprimer)")
		return 0
	}
	for _, dir := range purgeDirs {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(stdout, "✗ suppression de %s : %v%s\n", dir, err, sudoHint(err))
			return engine.ExitFailed
		}
		fmt.Fprintf(stdout, "✓ %s supprimé\n", dir)
	}
	fmt.Fprintln(stdout, "  le groupe système tack est conservé : sudo groupdel tack pour le supprimer")
	return 0
}

func sudoHint(err error) string {
	if errors.Is(err, fs.ErrPermission) {
		return " (relancez avec sudo)"
	}
	return ""
}
