package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/service"
	"github.com/gettack/tack/internal/state"
)

// cmdForget retire de l'historique un projet dont le tack.yml n'existe plus.
// Le nom est donné en argument : il n'y a plus de fichier où le lire.
func cmdForget(args []string, stdout, stderr io.Writer) int {
	f := newFlags("forget")
	var yes bool
	f.BoolVar(&yes, "yes", false, "")
	f.BoolVar(&yes, "y", false, "")
	positional, code, ok := f.parse(args, 1, stdout, stderr)
	if !ok {
		return code
	}
	if len(positional) != 1 {
		fmt.Fprintln(stderr, "tack: usage: tack forget NAME (see tack list)")
		return engine.ExitConfig
	}
	name := positional[0]
	// Le nom doit être dans la liste : il sert ensuite à construire un chemin.
	known, err := state.Projects(state.Root())
	if err == nil && !slices.Contains(known, name) {
		err = fmt.Errorf("no project named \"%s\" (see tack list)", name)
	}
	store := state.New(state.Root(), name)
	var records []*state.Record
	if err == nil {
		records, err = store.List()
	}
	if err == nil {
		err = checkGone(records)
	}
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitFailed
	}
	if !yes {
		if !canConfirm(stdout) {
			return engine.ExitFailed
		}
		question := fmt.Sprintf("Delete the history and logs of %s (%d deployment(s))? What it left running is not stopped.", name, len(records))
		if !confirm(context.Background(), stdout, question) {
			fmt.Fprintln(stdout, "cancelled")
			return engine.ExitFailed
		}
	}
	if _, err := service.Remove(name); err != nil {
		fmt.Fprintf(stdout, "✗ %v%s\n", err, permissionHintFor(err))
		return engine.ExitFailed
	}
	if err := store.Forget(); err != nil {
		fmt.Fprintf(stdout, "✗ %v%s\n", err, permissionHintFor(err))
		if errors.Is(err, state.ErrLocked) {
			return engine.ExitLocked
		}
		return engine.ExitFailed
	}
	fmt.Fprintf(stdout, "✓ %s removed\n", name)
	return 0
}

// checkGone refuse un projet dont le tack.yml existe : sans historique, il ne
// pourrait plus revenir à une version précédente.
func checkGone(records []*state.Record) error {
	path := state.ConfigPath(records)
	if path == "" {
		return nil
	}
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s still exists: tack only forgets projects that are gone", path)
}
