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
	"unsafe"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/engine"
)

// version est fixée à la compilation : -ldflags "-X main.version=0.1.0".
var version = "dev"

const usage = `tack déploie un projet décrit par tack.yml.

Utilisation :
  tack                       ouvre l'interface : projets, logs, déploiement, retour
  tack deploy [options]      déploie le commit courant
  tack plan                  simule le déploiement, sans rien exécuter
  tack validate              valide tack.yml et env_file
  tack init                  génère un tack.yml
  tack rollback [id|sha]     revient à une version déployée avec succès
  tack list [--scan DOSSIER] projets du serveur, avec leur version et leurs conteneurs
  tack status                version en production, dernier déploiement, verrou
  tack history [-n N]        liste des déploiements
  tack logs [id]             affiche un log (le dernier par défaut)
  tack door                  relaie le trafic vers la version en production
  tack notify test           envoie un message de test à chaque canal
  tack version               affiche la version
  tack update [--check]      installe la dernière version, ou dit si elle existe
  tack uninstall [--purge]   désinstalle tack

Options :
  -f, --file FICHIER   configuration (défaut : tack.yml)
  --pull               fetch + merge --ff-only de git.branch avant de déployer
  --allow-dirty        accepte des fichiers suivis modifiés
  --wait DURÉE         attend la libération du verrou (ex. 5m)
  --no-notify          n'envoie aucune notification
  --allow-root         autorise l'exécution en root
  -v                   affiche toute la sortie des commandes (par défaut en CI)
  -y, --yes            ne demande pas de confirmation
  -n N                 nombre de déploiements listés (history)
  --scan DOSSIER       ajoute les projets jamais déployés de ce dossier (list)

Codes de sortie : 0 succès · 1 échec · 2 rollback effectué · 3 rollback en
échec · 4 configuration invalide · 5 verrou détenu · 6 interrompu · 10 erreur
interne.
`

var commands = []string{"deploy", "list", "plan", "validate", "init", "rollback", "status", "history", "logs", "door", "notify", "version", "update", "uninstall", "help"}

// valueFlags prennent une valeur dans l'argument suivant.
var valueFlags = []string{"-f", "--file", "-file", "--wait", "-wait", "-n", "--n", "--scan", "-scan"}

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
	case "list":
		return cmdList(rest, stdout, stderr)
	case "plan":
		return cmdPlan(rest, stdout, stderr)
	case "validate":
		return cmdValidate(rest, stdout, stderr)
	case "init":
		return cmdInit(rest, stdout, stderr)
	case "rollback":
		return cmdRollback(rest, stdout, stderr)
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
			fmt.Fprintf(stderr, "tack : commande inconnue « %s » (voir tack help)\n", args[0])
			return engine.ExitConfig
		}
		fmt.Fprintf(stderr, "tack : commande manquante. Pour déployer : tack deploy %s\n", strings.Join(args, " "))
		return engine.ExitConfig
	}
	if open == nil {
		fmt.Fprintln(stderr, "tack : commande manquante. Pour déployer : tack deploy (voir tack help)")
		return engine.ExitConfig
	}
	if err := open(allowRoot); err != nil {
		fmt.Fprintf(stderr, "tack : %v\n", err)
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
			fmt.Fprintf(stderr, "tack : %v (voir tack help)\n", err)
			return nil, engine.ExitConfig, false
		}
		if f.NArg() == 0 {
			break
		}
		positional = append(positional, f.Arg(0))
		args = f.Args()[1:]
	}
	if len(positional) > maxArgs {
		fmt.Fprintf(stderr, "tack : argument inattendu « %s » (voir tack help)\n", positional[maxArgs])
		return nil, engine.ExitConfig, false
	}
	return positional, 0, true
}

// verbose : -v, ou par défaut en CI, où rien ne doit être replié.
func (f *flags) verboseOutput() bool {
	return f.verbose || os.Getenv("CI") != ""
}

// refuseRoot refuse l'exécution d'étapes en root sans --allow-root.
func (f *flags) refuseRoot(stdout io.Writer) bool {
	if os.Geteuid() != 0 || f.allowRoot {
		return false
	}
	fmt.Fprintln(stdout, "✗ exécution en root refusée : utilisez un compte membre du groupe tack, ou --allow-root")
	return true
}

// deploySignals prépare la réception des interruptions d'un déploiement.
func deploySignals() <-chan os.Signal {
	// SIGHUP est ignoré : une session SSH coupée ne doit pas laisser un
	// déploiement à moitié fait. SIGPIPE aussi : écrire vers une console
	// fermée doit échouer sans tuer tack.
	signal.Ignore(syscall.SIGHUP, syscall.SIGPIPE)
	ch := make(chan os.Signal, 4)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	return ch
}

// isTerminal indique si f est un terminal. Tester ModeCharDevice ne suffit
// pas : /dev/null en est un aussi.
func isTerminal(f *os.File) bool {
	var termios syscall.Termios
	// Même appel que golang.org/x/term, sans la dépendance.
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), ioctlReadTermios, uintptr(unsafe.Pointer(&termios))) //nolint:gosec
	return errno == 0
}

// confirm pose une question oui/non sur le terminal. Il renvoie false si
// ctx se termine avant la réponse.
func confirm(ctx context.Context, out io.Writer, question string) bool {
	fmt.Fprintf(out, "%s [o/N] ", question)
	answer := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		answer <- strings.ToLower(strings.TrimSpace(line))
	}()
	select {
	case a := <-answer:
		return a == "o" || a == "oui" || a == "y" || a == "yes"
	case <-ctx.Done():
		fmt.Fprintln(out)
		return false
	}
}
