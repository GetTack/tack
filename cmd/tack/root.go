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
	"github.com/gettack/tack/internal/process"
)

// rootDelay laisse le temps d'annuler une exécution en root involontaire.
const rootDelay = 5

// acceptRoot prévient avant d'exécuter des étapes en root et laisse le temps
// d'annuler. Il renvoie false si l'utilisateur l'a fait.
func (f *flags) acceptRoot(stdout io.Writer) bool {
	if !process.Superuser() || f.allowRoot {
		return true
	}
	// SIGHUP compris : une session coupée ici n'a encore rien commencé.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return countdownAsRoot(ctx, stdout, time.Second)
}

func countdownAsRoot(ctx context.Context, stdout io.Writer, tick time.Duration) bool {
	fmt.Fprintf(stdout, "⚠ running as %s: a badly written step would have full rights on this server\n  Ctrl+C to cancel, starting in", process.SuperuserName)
	for left := rootDelay; left > 0; left-- {
		fmt.Fprintf(stdout, " %d", left)
		select {
		case <-ctx.Done():
			fmt.Fprintln(stdout, "\n✗ cancelled, nothing was run")
			return false
		case <-time.After(tick):
		}
	}
	fmt.Fprintln(stdout)
	return true
}

// refuseRoot refuse sans --allow-root un processus permanent en root : ni
// la porte ni le suivi d'une branche n'en ont besoin.
func (f *flags) refuseRoot(stdout io.Writer) (code int, refused bool) {
	if !process.Superuser() || f.allowRoot {
		return 0, false
	}
	fmt.Fprintf(stdout, "✗ refusing to run as %s: use a dedicated account, or --allow-root\n", process.SuperuserName)
	return engine.ExitConfig, true
}
