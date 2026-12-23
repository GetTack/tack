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
	"slices"
	"syscall"
	"time"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
)

// logInterval sépare deux lectures d'un log suivi.
const logInterval = 300 * time.Millisecond

func cmdLogs(args []string, stdout, stderr io.Writer) int {
	// -f suit le log, comme docker logs et tail ; la configuration garde --file.
	f := newLongFlags("logs")
	var follow bool
	f.BoolVar(&follow, "f", false, "")
	f.BoolVar(&follow, "follow", false, "")
	positional, code, ok := f.parse(args, 1, stdout, stderr)
	if !ok {
		return code
	}
	ref := ""
	if len(positional) == 1 {
		ref = positional[0]
	}
	if ext := filepath.Ext(ref); follow && (ext == ".yml" || ext == ".yaml") {
		fmt.Fprintf(stderr, "tack: with logs, -f follows the log. To choose a configuration: tack logs --file %s\n", ref)
		return engine.ExitConfig
	}
	_, store, records, code := loadHistory(f.file, stdout)
	if code != 0 {
		return code
	}
	if len(records) == 0 && (ref != "" || !follow) {
		fmt.Fprintln(stdout, "no deployments")
		return engine.ExitFailed
	}
	var rec *state.Record
	if ref != "" {
		if rec = state.Find(records, ref); rec == nil {
			fmt.Fprintf(stdout, "✗ no deployment matches \"%s\" (see tack history)\n", ref)
			return engine.ExitFailed
		}
	}
	if follow {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		id := ""
		if rec != nil {
			id = rec.ID
		}
		return reportLogs(followLogs(ctx, store, id, stdout, stderr), stdout)
	}
	if rec == nil {
		rec = records[0]
	}
	log, err := os.Open(store.LogPath(rec.ID))
	if err != nil {
		return reportLogs(err, stdout)
	}
	defer log.Close()
	_, err = io.Copy(stdout, log)
	return exitOnError(err)
}

func reportLogs(err error, stdout io.Writer) int {
	if err != nil {
		fmt.Fprintf(stdout, "✗ cannot read the log: %v\n", err)
		return engine.ExitFailed
	}
	return 0
}

// followLogs affiche le log du déploiement id jusqu'à sa fin. Sans id, il
// commence par le dernier, puis enchaîne sur les suivants jusqu'à la fin de ctx.
func followLogs(ctx context.Context, store *state.Store, id string, stdout, notices io.Writer) error {
	if id != "" {
		return followLog(ctx, store, id, stdout)
	}
	for announced := false; ctx.Err() == nil; {
		records, err := store.List()
		if err != nil {
			return err
		}
		if next := nextRecord(records, id); next != "" {
			id, announced = next, false
			if err := followLog(ctx, store, id, stdout); err != nil {
				return err
			}
			continue
		}
		if !announced {
			fmt.Fprintln(notices, "waiting for the next deployment (Ctrl+C to stop)")
			announced = true
		}
		sleep(ctx, logInterval)
	}
	return nil
}

// nextRecord renvoie le déploiement qui suit id, "" s'il n'y en a pas encore.
// records va du plus récent au plus ancien.
func nextRecord(records []*state.Record, id string) string {
	if len(records) == 0 {
		return ""
	}
	i := slices.IndexFunc(records, func(r *state.Record) bool { return r.ID == id })
	switch {
	case i > 0:
		return records[i-1].ID
	case i < 0:
		return records[0].ID // id vide, ou retiré par history.keep
	}
	return ""
}

func followLog(ctx context.Context, store *state.Store, id string, stdout io.Writer) error {
	var log *os.File
	defer func() {
		if log != nil {
			_ = log.Close()
		}
	}()
	for finished := false; ; {
		records, err := store.List()
		if err != nil {
			return err
		}
		rec := state.Find(records, id)
		if log == nil {
			log, err = os.Open(store.LogPath(id))
			// Le log naît juste après l'enregistrement.
			if err != nil && (!errors.Is(err, fs.ErrNotExist) || finished) {
				return err
			}
			if err != nil {
				log = nil
			}
		}
		if log != nil {
			if _, err := io.Copy(stdout, log); err != nil {
				return err
			}
		}
		if finished {
			return nil
		}
		// Un dernier tour : le bilan s'écrit juste après l'état final.
		finished = rec == nil || !rec.Running()
		if !sleep(ctx, logInterval) {
			return nil
		}
	}
}

// sleep renvoie false si ctx se termine avant d.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
