package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/process"
	"github.com/gettack/tack/internal/service"
	"github.com/gettack/tack/internal/state"
)

const followDocs = "https://tack.naosis.me/docs/follow"

// ensureFollowed démarre le suivi de la branche après un déploiement réussi,
// si git.autodeploy le demande et que rien ne suit encore le projet.
func ensureFollowed(file string, stdout io.Writer) {
	if os.Getenv(state.OriginEnv) == state.OriginFollow {
		return
	}
	p, _, err := config.Load(file, config.Options{SkipDocker: true})
	if err != nil || !p.Git.Autodeploy {
		return
	}
	followed, err := state.New(state.Root(), p.Name).FollowStatus()
	switch {
	case err != nil:
		fmt.Fprintf(stdout, "⚠ autodeploy: %v\n", err)
	case followed != nil:
	case !service.Supported():
		fmt.Fprintf(stdout, "⚠ autodeploy: nothing follows %s yet, run tack follow as a service: %s\n", p.Git.Branch, followDocs)
	case !process.Superuser():
		fmt.Fprintf(stdout, "⚠ autodeploy: nothing follows %s yet, run once: sudo tack follow --install -f %s\n", p.Git.Branch, p.Path)
	default:
		installFollow(p, "root", stdout)
	}
}

// installFollow crée le service qui suit la branche de p avec les droits
// d'account.
func installFollow(p *config.Project, account string, stdout io.Writer) int {
	exe, err := os.Executable()
	if err == nil {
		// Le chemin durable de tack, et non celui d'un lien.
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err == nil {
		err = service.Install(service.Follow{
			Project: p.Name, Executable: exe, ConfigPath: p.Path, Account: account, StateDir: os.Getenv(state.RootEnv),
		})
	}
	if errors.Is(err, service.ErrUnsupported) {
		fmt.Fprintf(stdout, "✗ %v: run tack follow as a service yourself, see %s\n", err, followDocs)
		return engine.ExitFailed
	}
	if err != nil {
		fmt.Fprintf(stdout, "✗ autodeploy: %v%s\n", err, permissionHintFor(err))
		return engine.ExitFailed
	}
	fmt.Fprintf(stdout, "✓ autodeploy: %s/%s is looked at every %s as %s (journalctl -u %s)\n",
		p.Git.Remote, p.Git.Branch, p.Git.CheckInterval(), account, service.Unit(p.Name))
	return 0
}

// cmdInstallFollow traite tack follow --install.
func cmdInstallFollow(f *flags, stdout io.Writer) int {
	p, store, _, code := loadHistory(f.file, stdout)
	if code != 0 {
		return code
	}
	if !p.Git.Autodeploy {
		fmt.Fprintf(stdout, "✗ set git.autodeploy to true in %s first\n", f.file)
		return engine.ExitConfig
	}
	followed, err := store.FollowStatus()
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitInternal
	}
	if followed != nil {
		fmt.Fprintf(stdout, "✓ %s is already followed (pid %d)\n", p.Name, followed.PID)
		return 0
	}
	return installFollow(p, deployAccount(), stdout)
}

// cmdUninstallFollow traite tack follow --uninstall.
func cmdUninstallFollow(f *flags, stdout io.Writer) int {
	p, _, _, code := loadHistory(f.file, stdout)
	if code != 0 {
		return code
	}
	found, err := service.Remove(p.Name)
	switch {
	case err != nil:
		fmt.Fprintf(stdout, "✗ %v%s\n", err, permissionHintFor(err))
		return engine.ExitFailed
	case !found:
		fmt.Fprintf(stdout, "%s has no service created by tack\n", p.Name)
	default:
		fmt.Fprintf(stdout, "✓ %s deleted\n", service.Unit(p.Name))
	}
	return 0
}

// deployAccount est le compte qui a appelé sudo, sinon le compte courant :
// le suivi doit garder les droits de celui qui déploie d'habitude.
func deployAccount() string {
	if process.Superuser() {
		if u, err := user.Lookup(os.Getenv("SUDO_USER")); err == nil {
			return u.Username
		}
	}
	return state.CurrentAccount()
}
