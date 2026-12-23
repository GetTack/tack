package main

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/state"
)

func cmdList(args []string, stdout, stderr io.Writer) int {
	f := newFlags("list")
	scanDir := f.String("scan", "", "")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	projects, err := inventory.Collect(context.Background(), inventory.Sources{Root: state.Root(), ScanDir: *scanDir})
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitFailed
	}
	if len(projects) == 0 {
		fmt.Fprintf(stdout, "aucun projet dans %s", state.Root())
		if *scanDir != "" {
			fmt.Fprintf(stdout, " ni dans %s\n", *scanDir)
		} else {
			fmt.Fprintln(stdout, " : cherchez ceux jamais déployés avec tack list --scan DOSSIER")
		}
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PROJET\tEN PROD\tDERNIER DÉPLOIEMENT\tCONTENEURS\tDOSSIER")
	for _, p := range projects {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", p.Name, dash(p.LiveTag), describeLast(p), describeContainers(p.Containers), dash(p.Dir()))
	}
	if err := w.Flush(); err != nil {
		return engine.ExitInternal
	}
	for _, p := range projects {
		for _, problem := range p.Problems {
			fmt.Fprintf(stdout, "⚠ %s : %s\n", p.Name, problem)
		}
	}
	return 0
}

func describeLast(p *inventory.Project) string {
	switch {
	case p.Last != nil && p.Last == state.Stopped(p.Records):
		return "arrêté " + formatTime(p.Last.StartedAt)
	case p.Last != nil:
		return p.Last.Status + " " + formatTime(p.Last.StartedAt)
	case len(p.Problems) > 0:
		return "-"
	default:
		return "jamais déployé"
	}
}

func describeContainers(c *inventory.Containers) string {
	switch {
	case c == nil:
		return "-"
	case c.Total == 0:
		return "aucun"
	default:
		return fmt.Sprintf("%d/%d en marche", c.Running, c.Total)
	}
}
