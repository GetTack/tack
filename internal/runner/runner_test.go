//go:build unix

package runner_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gettack/tack/internal/runner"
)

func run(t *testing.T, ctx context.Context, c runner.Command) (string, error) {
	t.Helper()
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := runner.Run(ctx, c)
	return out.String(), err
}

func TestRunSucceedsAndPassesEnvAndDir(t *testing.T) {
	dir := t.TempDir()
	out, err := run(t, context.Background(), runner.Command{
		Script: `echo "$GREETING from $(pwd)"`,
		Dir:    dir,
		Env:    []string{"GREETING=salut", "PATH=" + os.Getenv("PATH")},
	})
	resolved, _ := filepath.EvalSymlinks(dir)
	if err != nil || !strings.Contains(out, "salut from ") || !strings.Contains(out, resolved) {
		t.Errorf("sortie %q, erreur %v", out, err)
	}
}

func TestRunReportsExitCode(t *testing.T) {
	_, err := run(t, context.Background(), runner.Command{Script: "exit 3"})
	var exitErr *runner.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 3 || err.Error() != "exit code 3" {
		t.Errorf("obtenu %v", err)
	}
}

func TestRunStopsAtFirstFailure(t *testing.T) {
	out, err := run(t, context.Background(), runner.Command{Script: "false\necho after"})
	if err == nil || strings.Contains(out, "after") {
		t.Errorf("set -e inactif : sortie %q, erreur %v", out, err)
	}
}

func TestRunGivesEmptyStdin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := run(t, ctx, runner.Command{Script: "cat"}); err != nil {
		t.Errorf("cat doit lire /dev/null et finir : %v", err)
	}
}

// waitForPID attend que le script ait écrit le PID d'un processus enfant.
func waitForPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && strings.HasSuffix(string(data), "\n") {
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("le script n'a pas écrit le PID de son enfant")
	return 0
}

func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func TestRunKillsWholeProcessGroupWhenContextEnds(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cause := errors.New("délai dépassé pour le test")
	ctx, cancel := context.WithTimeoutCause(context.Background(), 300*time.Millisecond, cause)
	defer cancel()
	start := time.Now()
	_, err := run(t, ctx, runner.Command{Script: "sleep 30 &\necho $! > " + pidFile + "\nwait"})
	if !errors.Is(err, cause) {
		t.Errorf("Run doit renvoyer la cause du contexte, obtenu %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("arrêt trop lent : %s", time.Since(start))
	}
	pid := waitForPID(t, pidFile)
	time.Sleep(100 * time.Millisecond)
	if alive(pid) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Errorf("le processus enfant %d a survécu", pid)
	}
}

func TestRunSendsSIGKILLAfterGrace(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel(errors.New("interrupted"))
	}()
	start := time.Now()
	_, err := run(t, ctx, runner.Command{
		Script: "trap '' TERM\nwhile :; do sleep 0.1; done",
		Grace:  300 * time.Millisecond,
	})
	elapsed := time.Since(start)
	if err == nil || err.Error() != "interrupted" {
		t.Errorf("obtenu %v", err)
	}
	if elapsed < 500*time.Millisecond || elapsed > 5*time.Second {
		t.Errorf("SIGKILL attendu après le délai de grâce, arrêt en %s", elapsed)
	}
}

func TestRunDoesNotWaitForBackgroundProcessHoldingOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("attend le délai de fermeture des sorties (5 s)")
	}
	pidFile := filepath.Join(t.TempDir(), "bg.pid")
	start := time.Now()
	_, err := run(t, context.Background(), runner.Command{Script: "sleep 30 &\necho $! > " + pidFile})
	pid := waitForPID(t, pidFile)
	defer syscall.Kill(pid, syscall.SIGKILL)
	if err != nil {
		t.Errorf("le script a réussi, obtenu %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("Run a attendu le processus d'arrière-plan : %s", elapsed)
	}
}
