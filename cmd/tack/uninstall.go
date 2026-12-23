package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/paths"
	"github.com/gettack/tack/internal/service"
)

// cmdUninstall supprime tack. TACK_STATE_DIR est volontairement ignoré :
// --purge ne supprime que les dossiers de paths.Data.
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
	data := strings.Join(paths.Data(), " and ")
	if purge && !yes {
		if !isTerminal(os.Stdin) {
			fmt.Fprintln(stdout, "✗ no terminal to confirm --purge: run again with --yes")
			return engine.ExitFailed
		}
		question := fmt.Sprintf("Also delete %s (secret files, history and logs of every project)?", data)
		if !confirm(context.Background(), stdout, question) {
			fmt.Fprintln(stdout, "uninstall cancelled")
			return engine.ExitFailed
		}
	}
	for _, project := range service.Installed() {
		if _, err := service.Remove(project); err != nil {
			fmt.Fprintf(stdout, "✗ %v%s\n", err, permissionHintFor(err))
			return engine.ExitFailed
		}
		fmt.Fprintf(stdout, "✓ %s deleted\n", service.Unit(project))
	}
	if err := removeBinary(bin); err != nil {
		fmt.Fprintf(stdout, "✗ deleting %s: %v%s\n", bin, err, permissionHintFor(err))
		return engine.ExitFailed
	}
	fmt.Fprintf(stdout, "✓ %s deleted\n", bin)
	if !purge {
		fmt.Fprintf(stdout, "  kept: %s (tack uninstall --purge also deletes that)\n", data)
		return 0
	}
	for _, dir := range paths.Data() {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(stdout, "✗ deleting %s: %v%s\n", dir, err, permissionHintFor(err))
			return engine.ExitFailed
		}
		fmt.Fprintf(stdout, "✓ %s deleted\n", dir)
	}
	if !paths.PerAccount {
		fmt.Fprintln(stdout, "  the tack system group is kept: sudo groupdel tack deletes it")
	}
	return 0
}

func permissionHintFor(err error) string {
	if errors.Is(err, fs.ErrPermission) {
		return permissionHint
	}
	return ""
}
