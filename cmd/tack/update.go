package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/update"
)

const updateTimeout = 5 * time.Minute

// cmdUpdate installe la dernière version publiée, ou dit seulement si elle
// existe avec --check.
func cmdUpdate(args []string, stdout, stderr io.Writer) int {
	f := newFlags("update")
	checkOnly := f.Bool("check", false, "")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()

	src := update.GitHub()
	latest, err := src.Latest(ctx)
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitFailed
	}
	switch {
	case !update.Comparable(version):
		fmt.Fprintf(stdout, "tack %s n'est pas une version publiée : mettez-la à jour depuis ses sources (dernière version : %s)\n", version, latest)
		return 0
	case !update.Newer(version, latest):
		fmt.Fprintf(stdout, "✓ tack %s est à jour\n", version)
		return 0
	case *checkOnly:
		fmt.Fprintf(stdout, "tack %s → %s disponible : sudo tack update\n", version, latest)
		return 0
	}
	if err := installUpdate(ctx, src, latest); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			err = errors.New("droits insuffisants pour remplacer tack : sudo tack update")
		}
		fmt.Fprintf(stdout, "✗ %v\n  tack %s reste en place.\n", err, version)
		return engine.ExitFailed
	}
	fmt.Fprintf(stdout, "✓ signature vérifiée\n✓ tack %s → %s\n", version, latest)
	fmt.Fprintln(stdout, "  Un tack door déjà lancé garde l'ancienne version jusqu'à son redémarrage.")
	return 0
}

func installUpdate(ctx context.Context, src update.Source, latest string) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("tack n'est publié que pour Linux (système : %s)", runtime.GOOS)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Un lien symbolique doit garder sa place : on remplace ce qu'il désigne.
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	return src.Install(ctx, latest, runtime.GOARCH, exe)
}

// updateFromInterface met tack à jour dans le terminal, une fois l'interface
// fermée. sudo y demande son mot de passe comme d'habitude.
func updateFromInterface(stdout, stderr io.Writer) error {
	if os.Geteuid() == 0 {
		cmdUpdate(nil, stdout, stderr)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "$ sudo %s update\n", exe)
	cmd := exec.Command("sudo", "--", exe, "update")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	return cmd.Run()
}
