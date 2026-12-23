package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gettack/tack/internal/engine"
)

// rootDelay laisse le temps d'annuler une exécution en root involontaire.
const rootDelay = 5

// acceptRoot prévient avant d'exécuter des étapes en root et laisse le temps
// d'annuler. Il renvoie false si l'utilisateur l'a fait.
func (f *flags) acceptRoot(stdout io.Writer) bool {
	if os.Geteuid() != 0 || f.allowRoot {
		return true
	}
	// SIGHUP compris : une session coupée ici n'a encore rien commencé.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return countdownAsRoot(ctx, stdout, time.Second)
}

func countdownAsRoot(ctx context.Context, stdout io.Writer, tick time.Duration) bool {
	fmt.Fprintf(stdout, "⚠ exécution en root : une étape mal écrite aurait tous les droits sur ce serveur\n  Ctrl+C pour annuler, départ dans")
	for left := rootDelay; left > 0; left-- {
		fmt.Fprintf(stdout, " %d", left)
		select {
		case <-ctx.Done():
			fmt.Fprintln(stdout, "\n✗ annulé, rien n'a été exécuté")
			return false
		case <-time.After(tick):
		}
	}
	fmt.Fprintln(stdout)
	return true
}

// refuseRoot refuse sans --allow-root un processus permanent en root : la
// porte n'en a pas besoin.
func (f *flags) refuseRoot(stdout io.Writer) (code int, refused bool) {
	if os.Geteuid() != 0 || f.allowRoot {
		return 0, false
	}
	fmt.Fprintln(stdout, "✗ exécution en root refusée : utilisez un compte membre du groupe tack, ou --allow-root")
	return engine.ExitConfig, true
}
