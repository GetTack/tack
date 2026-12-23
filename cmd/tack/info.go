package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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
		fmt.Fprintf(stdout, "✗ cannot read the history: %v\n", err)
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
	if stopped := state.Stopped(records); stopped != nil {
		fmt.Fprintf(stdout, "  live       no version (project stopped on %s)\n", formatTime(stopped.StartedAt))
	} else if liveTag == "" {
		fmt.Fprintln(stdout, "  live       no version (no successful deployment)")
	} else {
		live := state.Find(records, liveID)
		when := ""
		if live != nil {
			when = " from " + formatTime(live.StartedAt)
		}
		fmt.Fprintf(stdout, "  live       %s · deploy %s%s\n", liveTag, liveID, when)
	}
	if p.Git.Autodeploy {
		printAutodeploy(stdout, p, store)
	}
	if p.Release != nil {
		printRelease(stdout, p.Release, store, records)
	}
	if len(records) == 0 {
		fmt.Fprintln(stdout, "  last       no deployment")
		return 0
	}
	last := records[0]
	fmt.Fprintf(stdout, "  last       %s · %s %s%s · %s · by %s\n",
		last.ID, last.Kind, last.Status, reasonSuffix(last.Reason), formatTime(last.StartedAt), last.Author())
	switch {
	case state.IsFinal(last.Status):
		fmt.Fprintln(stdout, "  lock       free")
	case last.Running():
		fmt.Fprintf(stdout, "  running    %s (pid %d)\n", last.Status, last.PID)
	default:
		fmt.Fprintf(stdout, "  orphaned   process %d is gone: the next tack deploy will mark %s as ABORTED\n", last.PID, last.ID)
	}
	return 0
}

// printAutodeploy dit si la branche est suivie, et ce qui bloque sinon.
func printAutodeploy(stdout io.Writer, p *config.Project, store *state.Store) {
	followed, err := store.FollowStatus()
	switch {
	case err != nil:
		fmt.Fprintf(stdout, "  autodeploy ✗ %v\n", err)
	case followed == nil:
		fmt.Fprintln(stdout, "  autodeploy ✗ nothing follows the branch: run tack deploy again")
	case followed.Problem != "":
		fmt.Fprintf(stdout, "  autodeploy ✗ %s\n", followed.Problem)
	default:
		fmt.Fprintf(stdout, "  autodeploy on: %s/%s every %s\n", p.Git.Remote, p.Git.Branch, p.Git.CheckInterval())
	}
}

// printRelease affiche l'emplacement en production et l'état de la porte.
func printRelease(stdout io.Writer, r *config.Release, store *state.Store, records []*state.Record) {
	if slot := state.LiveSlot(records); slot != "" {
		port := ""
		if n := r.Ports[slot]; n != 0 {
			port = fmt.Sprintf(" (port %d)", n)
		}
		fmt.Fprintf(stdout, "  active     slot %s%s\n", slot, port)
	}
	if r.Door == nil {
		return
	}
	if err := door.Check(context.Background(), store.DoorSocket(), r.Door.Listen, r.Door.Protocols); err != nil {
		fmt.Fprintf(stdout, "  door       ✗ %v\n", err)
		return
	}
	fmt.Fprintf(stdout, "  door       open on %s\n", r.Door.Listen)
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
		fmt.Fprintln(stdout, "no deployments")
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tKIND\tSTATUS\tTAG\tBRANCH\tSTARTED\tDURATION\tBY\tREASON")
	for _, r := range records[:min(*n, len(records))] {
		duration := "-"
		if r.FinishedAt != nil {
			duration = logx.FormatDuration(r.Duration())
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Kind, r.Status, r.Tag,
			dash(r.Branch), formatTime(r.StartedAt), duration, r.Author(), dash(r.Reason))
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
		fmt.Fprintln(stdout, "no deployments")
		return engine.ExitFailed
	}
	rec := records[0]
	if len(positional) == 1 {
		if rec = state.Find(records, positional[0]); rec == nil {
			fmt.Fprintf(stdout, "✗ no deployment matches \"%s\" (see tack history)\n", positional[0])
			return engine.ExitFailed
		}
	}
	log, err := os.Open(store.LogPath(rec.ID))
	if err != nil {
		fmt.Fprintf(stdout, "✗ cannot read the log of %s: %v\n", rec.ID, err)
		return engine.ExitFailed
	}
	defer log.Close()
	_, err = io.Copy(stdout, log)
	return exitOnError(err)
}
