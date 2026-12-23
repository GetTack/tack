package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gettack/tack/internal/door"
	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
)

// cmdDoor fait tourner la porte du projet au premier plan, jusqu'à SIGINT ou
// SIGTERM. C'est le service à confier à systemd.
func cmdDoor(args []string, stdout, stderr io.Writer) int {
	f := newFlags("door").withAllowRoot()
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	if code, refused := f.refuseRoot(stdout); refused {
		return code
	}
	p, store, records, code := loadHistory(f.file, stdout)
	if code != 0 {
		return code
	}
	if p.Release == nil || p.Release.Door == nil {
		fmt.Fprintf(stdout, "✗ %s ne décrit pas de porte (release.door)\n", f.file)
		return engine.ExitConfig
	}
	if err := store.Init(); err != nil {
		fmt.Fprintf(stdout, "✗ historique inaccessible : %v\n", err)
		return engine.ExitInternal
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	spec := p.Release.Door
	d, err := door.Open(door.Config{
		Listen:    spec.Listen,
		Protocols: spec.Protocols,
		Socket:    store.DoorSocket(),
		Port:      p.Release.Ports[state.LiveSlot(records)],
	}, func(format string, args ...any) {
		fmt.Fprintf(stdout, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
	})
	if err != nil {
		fmt.Fprintf(stdout, "✗ porte : %v\n", err)
		return engine.ExitFailed
	}
	fmt.Fprintf(stdout, "porte de %s ouverte sur %s (%s)\n", p.Name, spec.Listen, strings.Join(spec.Protocols, ", "))
	d.Serve(ctx)
	return 0
}
