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
		fmt.Fprintf(stdout, "✗ cannot find the tack binary: %v\n", err)
		return engine.ExitInternal
	}
	if purge && !yes {
		if !isTerminal(os.Stdin) {
			fmt.Fprintln(stdout, "✗ no terminal to confirm --purge: run again with --yes")
			return engine.ExitFailed
		}
		question := "Also delete /etc/tack (secret files) and /var/lib/tack (history and logs of every project)?"
		if !confirm(context.Background(), stdout, question) {
			fmt.Fprintln(stdout, "uninstall cancelled")
			return engine.ExitFailed
		}
	}
	if err := os.Remove(bin); err != nil {
		fmt.Fprintf(stdout, "✗ deleting %s: %v%s\n", bin, err, sudoHint(err))
		return engine.ExitFailed
	}
	fmt.Fprintf(stdout, "✓ %s deleted\n", bin)
	if !purge {
		fmt.Fprintln(stdout, "  /etc/tack and /var/lib/tack are kept (tack uninstall --purge deletes them)")
		return 0
	}
	for _, dir := range purgeDirs {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(stdout, "✗ deleting %s: %v%s\n", dir, err, sudoHint(err))
			return engine.ExitFailed
		}
		fmt.Fprintf(stdout, "✓ %s deleted\n", dir)
	}
	fmt.Fprintln(stdout, "  the tack system group is kept: sudo groupdel tack deletes it")
	return 0
}

func sudoHint(err error) string {
	if errors.Is(err, fs.ErrPermission) {
		return " (run again with sudo)"
	}
	return ""
}
