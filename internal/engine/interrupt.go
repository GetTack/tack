package engine

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"
)

// Causes d'arrêt des contextes, lues avec context.Cause.
var (
	errInterrupted = errors.New("interrompu par un signal")
	errForced      = errors.New("rollback arrêté de force par un second signal")
)

// interrupter traduit les signaux (SIGINT, SIGTERM) en annulations.
//
// Hors rollback, le premier signal annule ctx : l'étape en cours est
// arrêtée et le déploiement part en rollback ou en ABORTED. Pendant un
// rollback, le premier signal ne fait qu'avertir ; le second l'arrête de
// force. Les signaux sont comptés depuis le début du rollback.
type interrupter struct {
	// ctx couvre la préparation et les étapes principales.
	ctx    context.Context
	cancel context.CancelCauseFunc

	mu             sync.Mutex
	inRollback     bool
	rollbackSignal int
	cancelRollback context.CancelCauseFunc
	warn           func()
	stop           chan struct{}
}

// newInterrupter écoute signals jusqu'à close. warn est appelé au premier
// signal reçu pendant un rollback.
func newInterrupter(signals <-chan os.Signal, warn func()) *interrupter {
	ctx, cancel := context.WithCancelCause(context.Background())
	in := &interrupter{ctx: ctx, cancel: cancel, warn: warn, stop: make(chan struct{})}
	go func() {
		for {
			select {
			case <-signals:
				in.handle()
			case <-in.stop:
				return
			}
		}
	}()
	return in
}

func (in *interrupter) handle() {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.inRollback {
		in.cancel(errInterrupted)
		return
	}
	in.rollbackSignal++
	if in.rollbackSignal == 1 {
		in.warn()
		return
	}
	in.cancelRollback(errForced)
}

// enterRollback passe en mode rollback et renvoie le contexte des étapes du
// rollback, borné par son propre budget : il ne dépend pas de ctx, déjà
// annulé si le rollback suit une interruption ou le délai global.
func (in *interrupter) enterRollback(budget time.Duration, timeoutCause error) (context.Context, context.CancelFunc) {
	in.mu.Lock()
	defer in.mu.Unlock()
	base, cancel := context.WithCancelCause(context.Background())
	ctx, cancelTimeout := context.WithTimeoutCause(base, budget, timeoutCause)
	in.inRollback = true
	in.rollbackSignal = 0
	in.cancelRollback = cancel
	return ctx, func() {
		cancelTimeout()
		cancel(context.Canceled)
		in.mu.Lock()
		defer in.mu.Unlock()
		in.inRollback = false
	}
}

func (in *interrupter) close() {
	close(in.stop)
	in.cancel(context.Canceled)
}
