package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/tui"
)

// cmdCreate ouvre l'éditeur de tack.yml, que le fichier existe ou non.
func cmdCreate(args []string, stdout, stderr io.Writer) int {
	f := newFlags("create")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		fmt.Fprintln(stdout, "✗ tack create needs a terminal: tack init writes a tack.yml without one")
		return engine.ExitFailed
	}
	path, err := filepath.Abs(f.file)
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitFailed
	}
	saved, problems, err := tui.Create(tui.CreateOptions{Path: path, Templates: createTemplates(filepath.Dir(path))})
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		var invalid *config.ValidationError
		if errors.As(err, &invalid) {
			return engine.ExitConfig
		}
		return engine.ExitFailed
	}
	switch {
	case !saved:
		fmt.Fprintf(stdout, "%s was not changed\n", f.file)
	case len(problems) > 0:
		fmt.Fprintf(stdout, "✓ %s saved, with %d problem(s) to fix: tack validate lists them\n", f.file, len(problems))
	default:
		fmt.Fprintf(stdout, "✓ %s saved\nNext: tack plan shows what a deployment would do. With Git, commit the file first: tack refuses modified files.\n", f.file)
	}
	return 0
}

// createTemplates propose les points de départ, le plus adapté à dir d'abord.
func createTemplates(dir string) []tui.Template {
	from := func(tmpl string) func() (string, error) {
		return func() (string, error) { return renderTemplate(dir, tmpl) }
	}
	list := []tui.Template{
		{Name: "My own commands", Description: "systemd, pm2, a script, a binary…", Content: from(genericTemplate)},
		{Name: "Zero downtime", Description: "tests the new version next to the old one", Content: from(releaseTemplate)},
	}
	if file := findCompose(dir); file != "" {
		return append([]tui.Template{{Name: "Docker Compose", Description: "found " + file, Content: from(composeTemplate)}}, list...)
	}
	return list
}
