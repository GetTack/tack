package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"text/tabwriter"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/door"
	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// loadHistory lit le nom du projet dans tack.yml, sans interroger Docker,
// puis son historique.
func loadHistory(file string, stdout io.Writer) (*config.Project, *state.Store, []*state.Record, int) {
	p, _, err := config.Load(file, config.Options{SkipDocker: true})
	var invalid *config.ValidationError
	switch {
	case errors.As(err, &invalid):
		fmt.Fprintln(stdout, invalid.Error())
		return nil, nil, nil, engine.ExitConfig
	case err != nil:
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return nil, nil, nil, engine.ExitConfig
	}
	store := state.New(state.Root(), p.Name)
	records, err := store.List()
	if err != nil {
		fmt.Fprintf(stdout, "✗ historique illisible : %v\n", err)
		return nil, nil, nil, engine.ExitInternal
	}
	return p, store, records, 0
}

func cmdStatus(args []string, stdout, stderr io.Writer) int {
	f := newFlags("status")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	p, store, records, code := loadHistory(f.file, stdout)
	if code != 0 {
		return code
	}
	fmt.Fprintln(stdout, p.Name)
	liveTag, liveID := state.LiveVersion(records)
	if liveTag == "" {
		fmt.Fprintln(stdout, "  en prod    aucune version (aucun déploiement réussi)")
	} else {
		live := state.Find(records, liveID)
		when := ""
		if live != nil {
			when = " du " + formatTime(live.StartedAt)
		}
		fmt.Fprintf(stdout, "  en prod    %s · deploy %s%s\n", liveTag, liveID, when)
	}
	if p.Release != nil {
		printRelease(stdout, p.Release, store, records)
	}
	if len(records) == 0 {
		fmt.Fprintln(stdout, "  dernier    aucun déploiement")
		return 0
	}
	last := records[0]
	fmt.Fprintf(stdout, "  dernier    %s · %s %s%s · %s · par %s\n",
		last.ID, last.Kind, last.Status, reasonSuffix(last.Reason), formatTime(last.StartedAt), last.TriggeredBy)
	switch {
	case state.IsFinal(last.Status):
		fmt.Fprintln(stdout, "  verrou     libre")
	case processAlive(last.PID):
		fmt.Fprintf(stdout, "  en cours   %s (pid %d)\n", last.Status, last.PID)
	default:
		fmt.Fprintf(stdout, "  orphelin   le processus %d a disparu : le prochain tack deploy marquera %s ABORTED\n", last.PID, last.ID)
	}
	return 0
}

// printRelease affiche l'emplacement en production et l'état de la porte.
func printRelease(stdout io.Writer, r *config.Release, store *state.Store, records []*state.Record) {
	if slot := state.LiveSlot(records); slot != "" {
		port := ""
		if n := r.Ports[slot]; n != 0 {
			port = fmt.Sprintf(" (port %d)", n)
		}
		fmt.Fprintf(stdout, "  actif      emplacement %s%s\n", slot, port)
	}
	if r.Door == nil {
		return
	}
	if err := door.Check(context.Background(), engine.DoorSocket(store), r.Door.Listen, r.Door.Protocols); err != nil {
		fmt.Fprintf(stdout, "  porte      ✗ %v\n", err)
		return
	}
	fmt.Fprintf(stdout, "  porte      ouverte sur %s\n", r.Door.Listen)
}

// processAlive indique si pid existe (EPERM : il existe, sous un autre compte).
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func reasonSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return " (" + reason + ")"
}

func cmdHistory(args []string, stdout, stderr io.Writer) int {
	f := newFlags("history")
	n := f.Int("n", 20, "")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	_, _, records, code := loadHistory(f.file, stdout)
	if code != 0 {
		return code
	}
	if len(records) == 0 {
		fmt.Fprintln(stdout, "aucun déploiement")
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tTYPE\tÉTAT\tTAG\tBRANCHE\tDÉBUT\tDURÉE\tPAR\tCAUSE")
	for _, r := range records[:min(*n, len(records))] {
		duration := "-"
		if r.FinishedAt != nil {
			duration = logx.FormatDuration(r.Duration())
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Kind, r.Status, r.Tag,
			dash(r.Branch), formatTime(r.StartedAt), duration, r.TriggeredBy, dash(r.Reason))
	}
	return exitOnError(w.Flush())
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func exitOnError(err error) int {
	if err != nil {
		return engine.ExitInternal
	}
	return 0
}

func cmdLogs(args []string, stdout, stderr io.Writer) int {
	f := newFlags("logs")
	positional, code, ok := f.parse(args, 1, stdout, stderr)
	if !ok {
		return code
	}
	_, store, records, code := loadHistory(f.file, stdout)
	if code != 0 {
		return code
	}
	if len(records) == 0 {
		fmt.Fprintln(stdout, "aucun déploiement")
		return engine.ExitFailed
	}
	rec := records[0]
	if len(positional) == 1 {
		if rec = state.Find(records, positional[0]); rec == nil {
			fmt.Fprintf(stdout, "✗ aucun déploiement ne correspond à « %s » (voir tack history)\n", positional[0])
			return engine.ExitFailed
		}
	}
	log, err := os.Open(store.LogPath(rec.ID))
	if err != nil {
		fmt.Fprintf(stdout, "✗ log de %s illisible : %v\n", rec.ID, err)
		return engine.ExitFailed
	}
	defer log.Close()
	_, err = io.Copy(stdout, log)
	return exitOnError(err)
}
