package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/follow"
	"github.com/gettack/tack/internal/gitx"
	"github.com/gettack/tack/internal/process"
	"github.com/gettack/tack/internal/state"
)

// minEvery évite de se faire limiter par l'hébergeur du dépôt.
const minEvery = 10 * time.Second

// cmdFollow suit la branche du projet au premier plan, jusqu'à SIGINT ou
// SIGTERM. C'est un service à confier au système, comme la porte.
func cmdFollow(args []string, stdout, stderr io.Writer) int {
	f := newFlags("follow").withAllowRoot()
	every := f.Duration("every", 0, "")
	autodeploy := f.Bool("autodeploy", false, "")
	install := f.Bool("install", false, "")
	uninstall := f.Bool("uninstall", false, "")
	noNotify := f.Bool("no-notify", false, "")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	if *every != 0 && *every < minEvery {
		fmt.Fprintf(stderr, "tack: --every must be at least %s\n", minEvery)
		return engine.ExitConfig
	}
	switch {
	case *install:
		return cmdInstallFollow(f, stdout)
	case *uninstall:
		return cmdUninstallFollow(f, stdout)
	}
	if code, refused := f.refuseRoot(stdout); refused {
		return code
	}
	p, store, _, code := loadHistory(f.file, stdout)
	if code != 0 {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	src, err := gitx.Inspect(ctx, p.Dir)
	if err == nil && src.SHA == "" {
		err = errors.New("tack follow needs a Git repository: the project is not in one")
	}
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitFailed
	}
	file, err := filepath.Abs(f.file)
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitInternal
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitInternal
	}
	if err := store.Init(); err != nil {
		fmt.Fprintf(stdout, "✗ cannot access the history: %v\n", err)
		return engine.ExitInternal
	}
	lock, err := store.LockFollow(ctx)
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitLocked
	}
	defer func() { _ = lock.Release() }()
	logf := func(format string, args ...any) {
		fmt.Fprintf(stdout, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
	}
	publish := func(problem string) {
		if err := lock.SetFollowInfo(state.FollowInfo{PID: os.Getpid(), Problem: problem}); err != nil {
			logf("⚠ state not written: %v", err)
		}
	}
	publish("")
	deploy := []string{"deploy", "-f", file}
	if f.allowRoot {
		deploy = append(deploy, "--allow-root")
	}
	if *noNotify {
		deploy = append(deploy, "--no-notify")
	}
	if f.verbose {
		deploy = append(deploy, "-v")
	}
	interval := *every
	if interval == 0 {
		interval = p.Git.CheckInterval()
	}
	fmt.Fprintf(stdout, "following %s/%s for %s, every %s\n", p.Git.Remote, p.Git.Branch, p.Name, interval)
	follow.Run(ctx, p, follow.Options{
		ConfigPath: file,
		Every:      *every,
		Autodeploy: *autodeploy,
		Problem:    publish,
		Announce: func(p *config.Project, sha string) {
			if *noNotify {
				return
			}
			go func() {
				for _, w := range engine.NotifyPush(p, sha) {
					logf("⚠ %s", w)
				}
			}()
		},
		Deploy: func(ctx context.Context) error { return deployApart(ctx, stdout, exe, p.Dir, deploy) },
		Logf:   logf,
	})
	return 0
}

// deployApart lance un déploiement dans un processus à part : arrêter le suivi
// ne l'interrompt pas, et l'interface peut l'interrompre sans arrêter le suivi.
func deployApart(ctx context.Context, stdout io.Writer, exe, dir string, args []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = stdout, stdout
	cmd.Env = append(os.Environ(), state.OriginEnv+"="+state.OriginFollow)
	process.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start the deployment: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-done:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil // déjà affiché par le déploiement, et dans l'historique
		}
		return err
	}
}
