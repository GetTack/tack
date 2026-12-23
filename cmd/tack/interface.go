package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/process"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/tui"
	"github.com/gettack/tack/internal/update"
)

// openInterface ouvre l'interface en plein écran.
func openInterface(allowRoot bool, stdout, stderr io.Writer) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot find the path of tack: %w", err)
	}
	host, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("cannot find the host name: %w", err)
	}
	configPath, err := filepath.Abs(config.DefaultFile)
	if err != nil {
		return err
	}
	root := process.Superuser()
	wantsUpdate, err := tui.Run(tui.Options{
		Root: state.Root(), ConfigPath: configPath, Executable: exe, Version: version, AllowRoot: allowRoot || root, WarnRoot: root && !allowRoot,
		Identity: state.CurrentAccount() + "@" + host, Latest: latestVersion(),
	}, stdout)
	if err != nil || !wantsUpdate {
		return err
	}
	return updateFromInterface(stdout, stderr)
}

// latestVersion renvoie la recherche de nouvelle version de l'interface, nil
// si elle est désactivée ou n'a pas de sens pour ce binaire.
func latestVersion() func(context.Context) (string, error) {
	if os.Getenv("TACK_NO_UPDATE_CHECK") != "" || !update.Comparable(version) {
		return nil
	}
	return update.GitHub().Latest
}
