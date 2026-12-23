package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
)

// deployFlags ajoute les options d'un déploiement.
type deployFlags struct {
	*flags
	opts engine.DeployOptions
}

func newDeployFlags(name string) *deployFlags {
	f := &deployFlags{flags: newFlags(name)}
	f.BoolVar(&f.opts.Pull, "pull", false, "")
	f.BoolVar(&f.opts.AllowDirty, "allow-dirty", false, "")
	return f
}

func cmdDeploy(args []string, stdout, stderr io.Writer) int {
	f := newDeployFlags("deploy")
	f.withAllowRoot()
	f.DurationVar(&f.opts.Wait, "wait", 0, "")
	f.BoolVar(&f.opts.NoNotify, "no-notify", false, "")
	dryRun := f.Bool("dry-run", false, "")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	if *dryRun {
		return f.plan(stdout)
	}
	if !f.acceptRoot(stdout) {
		return engine.ExitAborted
	}
	f.opts.ConfigPath = f.file
	f.opts.Console = stdout
	f.opts.Verbose = f.verboseOutput()
	f.opts.Signals = deploySignals()
	code := engine.Deploy(f.opts)
	if code == 0 {
		ensureFollowed(f.file, stdout)
	}
	return code
}

func cmdPlan(args []string, stdout, stderr io.Writer) int {
	f := newDeployFlags("plan")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	return f.plan(stdout)
}

func (f *deployFlags) plan(stdout io.Writer) int {
	f.opts.ConfigPath = f.file
	f.opts.Console = stdout
	return engine.Plan(f.opts)
}

func cmdValidate(args []string, stdout, stderr io.Writer) int {
	f := newFlags("validate")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	p, warnings, err := config.Load(f.file, config.Options{})
	for _, w := range warnings {
		fmt.Fprintf(stdout, "⚠ %s\n", w.Format(f.file))
	}
	var invalid *config.ValidationError
	switch {
	case errors.As(err, &invalid):
		fmt.Fprintln(stdout, invalid.Error())
		return engine.ExitConfig
	case err != nil:
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitConfig
	}
	rollback := "none"
	if p.Rollback != nil {
		rollback = fmt.Sprintf("%d step(s)", len(p.Rollback))
	}
	fmt.Fprintf(stdout, "✓ %s is valid: %s, %d step(s), rollback: %s, %d notification channel(s)\n",
		f.file, p.Name, len(p.Steps), rollback, len(p.Notify.Channels))
	return 0
}

func cmdRollback(args []string, stdout, stderr io.Writer) int {
	f := newFlags("rollback").withAllowRoot()
	var opts engine.RollbackOptions
	var yes bool
	f.BoolVar(&yes, "yes", false, "")
	f.BoolVar(&yes, "y", false, "")
	f.DurationVar(&opts.Wait, "wait", 0, "")
	f.BoolVar(&opts.NoNotify, "no-notify", false, "")
	list := f.Bool("list", false, "")
	positional, code, ok := f.parse(args, 1, stdout, stderr)
	if !ok {
		return code
	}
	if *list {
		if len(positional) > 0 {
			fmt.Fprintln(stderr, "tack: --list takes no version")
			return engine.ExitConfig
		}
		return listRollbacks(f.file, stdout)
	}
	if !f.acceptRoot(stdout) {
		return engine.ExitAborted
	}
	if len(positional) == 1 {
		opts.Ref = positional[0]
	}
	if !yes {
		if !canConfirm(stdout) {
			return engine.ExitFailed
		}
		opts.Confirm = func(ctx context.Context, question string) bool { return confirm(ctx, stdout, question) }
	}
	opts.ConfigPath = f.file
	opts.Console = stdout
	opts.Verbose = f.verboseOutput()
	opts.Signals = deploySignals()
	return engine.Rollback(opts)
}

// listRollbacks affiche les versions que tack rollback peut restaurer.
func listRollbacks(file string, stdout io.Writer) int {
	p, _, records, code := loadHistory(file, stdout)
	if code != 0 {
		return code
	}
	if len(p.Rollback) == 0 {
		fmt.Fprintf(stdout, "✗ %s describes no rollback: no rollback, release or compose section\n", file)
		return engine.ExitConfig
	}
	choices := state.RollbackChoices(records)
	if len(choices) == 0 {
		fmt.Fprintln(stdout, "no other version was deployed successfully")
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "VERSION\tID\tBRANCH\tDEPLOYED\tBY")
	for i, r := range choices {
		by := r.Author()
		if i == 0 {
			by += "  ← tack rollback"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Tag, r.ID, dash(r.Branch), formatTime(r.StartedAt), by)
	}
	return exitOnError(w.Flush())
}

func cmdDown(args []string, stdout, stderr io.Writer) int {
	f := newFlags("down").withAllowRoot()
	var opts engine.DownOptions
	var yes bool
	f.BoolVar(&yes, "yes", false, "")
	f.BoolVar(&yes, "y", false, "")
	f.DurationVar(&opts.Wait, "wait", 0, "")
	f.BoolVar(&opts.NoNotify, "no-notify", false, "")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	if !yes {
		if !canConfirm(stdout) {
			return engine.ExitFailed
		}
		opts.Confirm = func(ctx context.Context, question string) bool { return confirm(ctx, stdout, question) }
	}
	if !f.acceptRoot(stdout) {
		return engine.ExitAborted
	}
	opts.ConfigPath = f.file
	opts.Console = stdout
	opts.Verbose = f.verboseOutput()
	opts.Signals = deploySignals()
	return engine.Down(opts)
}

// canConfirm indique qu'un terminal permet de répondre à une confirmation.
func canConfirm(stdout io.Writer) bool {
	if isTerminal(os.Stdin) {
		return true
	}
	fmt.Fprintln(stdout, "✗ no terminal to confirm: run again with --yes")
	return false
}

func cmdNotify(args []string, stdout, stderr io.Writer) int {
	f := newFlags("notify")
	positional, code, ok := f.parse(args, 1, stdout, stderr)
	if !ok {
		return code
	}
	if len(positional) != 1 || positional[0] != "test" {
		fmt.Fprintln(stderr, "tack: usage: tack notify test")
		return engine.ExitConfig
	}
	return engine.NotifyTest(engine.Options{ConfigPath: f.file, Console: stdout})
}

// formatTime affiche une date locale courte.
func formatTime(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04:05")
}
