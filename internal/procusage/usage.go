// Package procusage mesure la charge d'une app lancée sans Docker. L'app est
// retrouvée par le port local où elle écoute : le processus qui le tient et
// tous ses descendants. Tout se lit dans /proc, sans programme externe.
package procusage

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
)

// interval sépare les deux lectures du temps CPU.
const interval = time.Second

// ErrUnsupported signale un système sans /proc.
var ErrUnsupported = errors.New("without Docker, usage is only measured on Linux")

// App est la charge d'une app à un instant.
type App struct {
	// Name est le nom du programme qui écoute.
	Name string
	// CPU est un pourcentage d'un cœur : il peut dépasser 100.
	CPU    float64
	Memory int64
}

// Measure mesure l'app qui écoute sur port. L'appel dure une seconde.
func Measure(ctx context.Context, port int) (App, error) {
	if runtime.GOOS != "linux" {
		return App{}, ErrUnsupported
	}
	return measure(ctx, "/proc", port, interval)
}

func measure(ctx context.Context, proc string, port int, wait time.Duration) (App, error) {
	holders, err := listeners(proc, port)
	if err != nil {
		return App{}, err
	}
	before, start := family(proc, holders), time.Now()
	select {
	case <-ctx.Done():
		return App{}, ctx.Err()
	case <-time.After(wait):
	}
	after, elapsed := family(proc, holders), time.Since(start).Seconds()
	if len(after) == 0 {
		return App{}, fmt.Errorf("the app on port %d just stopped", port)
	}
	app := App{Name: programName(proc, holders[0])}
	var ticks int64
	for pid, p := range after {
		ticks += p.ticks
		// Un processus né entre les deux lectures compte en entier.
		if old, ok := before[pid]; ok && old.started == p.started {
			ticks -= old.ticks
		}
		app.Memory += memory(proc, pid, p)
	}
	app.CPU = float64(ticks) / ticksPerSecond / elapsed * 100
	return app, nil
}
