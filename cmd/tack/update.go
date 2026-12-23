package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/process"
	"github.com/gettack/tack/internal/service"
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
		fmt.Fprintf(stdout, "tack %s is not a published version: update it from its sources (latest version: %s)\n", version, latest)
		return 0
	case !update.Newer(version, latest):
		fmt.Fprintf(stdout, "✓ tack %s is up to date\n", version)
		return 0
	case *checkOnly:
		fmt.Fprintf(stdout, "tack %s → %s available: %s\n", version, latest, updateCommand)
		return 0
	}
	if err := installUpdate(ctx, src, latest); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			err = errors.New("not allowed to replace tack: " + updateCommand)
		}
		fmt.Fprintf(stdout, "✗ %v\n  tack %s stays in place.\n", err, version)
		return engine.ExitFailed
	}
	fmt.Fprintf(stdout, "✓ signature verified\n✓ tack %s → %s\n", version, latest)
	reloadFollows(stdout, service.Installed())
	fmt.Fprintln(stdout, "  A tack door that is already running keeps the old version until it restarts.")
	return 0
}

// reloadFollows fait passer les services de suivi à la nouvelle version. La
// porte n'est pas relancée : elle porte le trafic. Un échec n'annule pas la
// mise à jour, déjà faite.
func reloadFollows(stdout io.Writer, projects []string) {
	for _, project := range projects {
		if err := service.Reload(project); err != nil {
			fmt.Fprintf(stdout, "⚠ %s keeps the old version: %v\n  To restart it: sudo systemctl restart %s\n", service.Unit(project), err, service.Unit(project))
			continue
		}
		fmt.Fprintf(stdout, "✓ %s uses the new version\n", service.Unit(project))
	}
}

func installUpdate(ctx context.Context, src update.Source, latest string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Un lien symbolique doit garder sa place : on remplace ce qu'il désigne.
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	return src.Install(ctx, latest, runtime.GOOS, runtime.GOARCH, exe)
}

// updateFromInterface met tack à jour dans le terminal, une fois l'interface
// fermée.
func updateFromInterface(stdout, stderr io.Writer) error {
	if process.Superuser() {
		cmdUpdate(nil, stdout, stderr)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := elevated(exe, "update")
	fmt.Fprintf(stdout, "$ %s\n", strings.Join(cmd.Args, " "))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	return cmd.Run()
}
