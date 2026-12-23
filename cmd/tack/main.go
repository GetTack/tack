// Commande tack : déploie un projet décrit par tack.yml.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/gettack/tack/internal/config"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/process"
)

// version est fixée à la compilation : -ldflags "-X main.version=0.1.0".
var version = "dev"

const usage = `tack deploys a project described by tack.yml.

Usage:
  tack                       opens the interface: projects, logs, deploy, rollback
  tack deploy [options]      deploys the current commit
  tack plan                  simulates the deployment, without running anything
  tack validate              checks tack.yml and env_file
  tack create                creates or edits tack.yml on screen, with help for each field
  tack init                  generates a tack.yml to edit by hand
  tack follow                deploys each new commit of git.branch, until stopped
  tack rollback [id|sha]     goes back to a version that was deployed successfully
  tack down                  stops what the project deployed
  tack forget NAME           removes a project whose tack.yml is gone, with its history
  tack list [--scan DIR]     projects on this server, with their version and containers
  tack status                live version, last deployment, lock
  tack history [-n N]        lists the deployments
  tack logs [id]             prints a log (the latest by default)
  tack door                  relays traffic to the live version
  tack notify test           sends a test message to each channel
  tack version               prints the version
  tack update [--check]      installs the latest version, or says whether there is one
  tack uninstall [--purge]   uninstalls tack

Options:
  -f, --file FILE      configuration (default: tack.yml)
  --pull               fetch + merge --ff-only of git.branch before deploying
  --allow-dirty        accepts modified tracked files
  --wait DURATION      waits for the lock to be released (e.g. 5m)
  --every DURATION     time between two looks at the branch (follow, default: git.check)
  --install            creates the service that follows the branch (follow, git.autodeploy)
  --uninstall          deletes that service (follow)
  --autodeploy         pauses while git.autodeploy is not true (follow, used by that service)
  --no-notify          sends no notification
  --allow-root         runs as root (or administrator) without waiting; required for door and follow
  -v                   prints all command output (default in CI)
  -y, --yes            does not ask for confirmation
  -n N                 number of deployments listed (history)
  --scan DIR           adds the projects of this directory never deployed (list)

Exit codes: 0 success · 1 failure · 2 rolled back · 3 rollback failed ·
4 invalid configuration · 5 lock held · 6 interrupted · 10 internal error.
`

var commands = []string{"deploy", "list", "forget", "plan", "validate", "create", "init", "follow", "rollback", "down", "status", "history", "logs", "door", "notify", "version", "update", "uninstall", "help"}

// valueFlags prennent une valeur dans l'argument suivant.
var valueFlags = []string{"-f", "--file", "-file", "--wait", "-wait", "--every", "-every", "-n", "--n", "--scan", "-scan"}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	name, rest := splitCommand(args)
	switch name {
	case "":
		var open func(allowRoot bool) error
		if isTerminal(os.Stdin) && isTerminal(os.Stdout) {
			open = func(allowRoot bool) error { return openInterface(allowRoot, stdout, stderr) }
		}
		return cmdNone(rest, open, stdout, stderr)
	case "deploy":
		return cmdDeploy(rest, stdout, stderr)
	case "follow":
		return cmdFollow(rest, stdout, stderr)
	case "list":
		return cmdList(rest, stdout, stderr)
	case "forget":
		return cmdForget(rest, stdout, stderr)
	case "plan":
		return cmdPlan(rest, stdout, stderr)
	case "validate":
		return cmdValidate(rest, stdout, stderr)
	case "create":
		return cmdCreate(rest, stdout, stderr)
	case "init":
		return cmdInit(rest, stdout, stderr)
	case "rollback":
		return cmdRollback(rest, stdout, stderr)
	case "down":
		return cmdDown(rest, stdout, stderr)
	case "status":
		return cmdStatus(rest, stdout, stderr)
	case "history":
		return cmdHistory(rest, stdout, stderr)
	case "logs":
		return cmdLogs(rest, stdout, stderr)
	case "door":
		return cmdDoor(rest, stdout, stderr)
	case "notify":
		return cmdNotify(rest, stdout, stderr)
	case "uninstall":
		return cmdUninstall(rest, stdout, stderr)
	case "update":
		return cmdUpdate(rest, stdout, stderr)
	case "version":
		fmt.Fprintf(stdout, "tack %s\n", version)
		return 0
	default:
		fmt.Fprint(stdout, usage)
		return 0
	}
}

// cmdNone traite un appel sans sous-commande : open ouvre l'interface, nil
// sans terminal. Il ne déploie jamais : un déploiement se demande par son nom.
func cmdNone(args []string, open func(allowRoot bool) error, stdout, stderr io.Writer) int {
	if slices.ContainsFunc(args, func(a string) bool { return a == "-h" || a == "-help" || a == "--help" }) {
		fmt.Fprint(stdout, usage)
		return 0
	}
	allowRoot := len(args) == 1 && args[0] == "--allow-root"
	if len(args) > 0 && !allowRoot {
		if !strings.HasPrefix(args[0], "-") {
			fmt.Fprintf(stderr, "tack: unknown command \"%s\" (see tack help)\n", args[0])
			return engine.ExitConfig
		}
		fmt.Fprintf(stderr, "tack: missing command. To deploy: tack deploy %s\n", strings.Join(args, " "))
		return engine.ExitConfig
	}
	if open == nil {
		fmt.Fprintln(stderr, "tack: missing command. To deploy: tack deploy (see tack help)")
		return engine.ExitConfig
	}
	if err := open(allowRoot); err != nil {
		fmt.Fprintf(stderr, "tack: %v\n", err)
		return engine.ExitInternal
	}
	return 0
}

// splitCommand trouve la sous-commande, où qu'elle soit parmi les options
// (« tack -f x.yml plan » comme « tack plan -f x.yml »).
func splitCommand(args []string) (string, []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if slices.Contains(valueFlags, a) {
				i++
			}
			continue
		}
		if slices.Contains(commands, a) {
			return a, append(args[:i:i], args[i+1:]...)
		}
		return "", args
	}
	return "", args
}

// flags regroupe les options communes.
type flags struct {
	*flag.FlagSet
	file      string
	verbose   bool
	allowRoot bool
}

func newFlags(name string) *flags {
	f := &flags{FlagSet: flag.NewFlagSet(name, flag.ContinueOnError)}
	f.SetOutput(io.Discard)
	f.StringVar(&f.file, "f", config.DefaultFile, "")
	f.StringVar(&f.file, "file", config.DefaultFile, "")
	f.BoolVar(&f.verbose, "v", false, "")
	return f
}

func (f *flags) withAllowRoot() *flags {
	f.BoolVar(&f.allowRoot, "allow-root", false, "")
	return f
}

// parse lit les options où qu'elles soient et renvoie les arguments
// positionnels. Si ok vaut false, la commande s'arrête avec code : aide
// affichée (0), option invalide ou plus de maxArgs arguments (4).
func (f *flags) parse(args []string, maxArgs int, stdout, stderr io.Writer) (positional []string, code int, ok bool) {
	for {
		err := f.Parse(args)
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usage)
			return nil, 0, false
		}
		if err != nil {
			fmt.Fprintf(stderr, "tack: %v (see tack help)\n", err)
			return nil, engine.ExitConfig, false
		}
		if f.NArg() == 0 {
			break
		}
		positional = append(positional, f.Arg(0))
		args = f.Args()[1:]
	}
	if len(positional) > maxArgs {
		fmt.Fprintf(stderr, "tack: unexpected argument \"%s\" (see tack help)\n", positional[maxArgs])
		return nil, engine.ExitConfig, false
	}
	return positional, 0, true
}

// verbose : -v, ou par défaut en CI, où rien ne doit être replié.
func (f *flags) verboseOutput() bool {
	return f.verbose || os.Getenv("CI") != ""
}

// deploySignals prépare la réception des interruptions d'un déploiement.
func deploySignals() <-chan os.Signal {
	// SIGHUP est ignoré : une session SSH coupée ne doit pas laisser un
	// déploiement à moitié fait. SIGPIPE aussi : écrire vers une console
	// fermée doit échouer sans tuer tack.
	signal.Ignore(syscall.SIGHUP, syscall.SIGPIPE)
	ch := make(chan os.Signal, 4)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	if err := process.ListenInterrupt(ch); err != nil {
		fmt.Fprintf(os.Stderr, "⚠ this deployment cannot be interrupted from the interface: %v\n", err)
	}
	return ch
}

// isTerminal indique si f est un terminal. Tester ModeCharDevice ne suffit
// pas : /dev/null en est un aussi.
func isTerminal(f *os.File) bool { return term.IsTerminal(f.Fd()) }

// confirm pose une question oui/non sur le terminal. Il renvoie false si
// ctx se termine avant la réponse.
func confirm(ctx context.Context, out io.Writer, question string) bool {
	fmt.Fprintf(out, "%s [y/N] ", question)
	answer := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		answer <- strings.ToLower(strings.TrimSpace(line))
	}()
	select {
	case a := <-answer:
		return a == "y" || a == "yes"
	case <-ctx.Done():
		fmt.Fprintln(out)
		return false
	}
}
