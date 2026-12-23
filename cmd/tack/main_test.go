//go:build unix

package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

func TestSplitCommandFindsSubcommandAmongFlags(t *testing.T) {
	cases := []struct {
		args []string
		cmd  string
		rest []string
	}{
		{nil, "", nil},
		{[]string{"--pull", "--wait", "5m"}, "", []string{"--pull", "--wait", "5m"}},
		{[]string{"deploy", "--pull"}, "deploy", []string{"--pull"}},
		{[]string{"--scan", "deploy", "list"}, "list", []string{"--scan", "deploy"}},
		{[]string{"-f", "plan", "rollback", "abc"}, "rollback", []string{"-f", "plan", "abc"}},
		{[]string{"-f", "deploy.yml", "plan"}, "plan", []string{"-f", "deploy.yml"}},
		{[]string{"logs", "20261214", "-f", "x.yml"}, "logs", []string{"20261214", "-f", "x.yml"}},
		{[]string{"frobnicate"}, "", []string{"frobnicate"}},
	}
	for _, tc := range cases {
		cmd, rest := splitCommand(tc.args)
		if cmd != tc.cmd || !slices.Equal(rest, tc.rest) {
			t.Errorf("splitCommand(%v) = %q, %v ; attendu %q, %v", tc.args, cmd, rest, tc.cmd, tc.rest)
		}
	}
}

func TestNoCommandNeverDeploys(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		terminal bool
		code     int
		want     string
	}{
		{"terminal", nil, true, 0, "interface, root=false"},
		{"terminal en root", []string{"--allow-root"}, true, 0, "interface, root=true"},
		{"sans terminal", nil, false, 4, "tack deploy"},
		{"options de déploiement", []string{"--pull"}, true, 4, "tack deploy --pull"},
		{"commande inconnue", []string{"deplo"}, true, 4, `unknown command "deplo"`},
		{"help", []string{"--help"}, false, 0, "Usage"},
	}
	for _, tc := range cases {
		var out bytes.Buffer
		var open func(bool) error
		if tc.terminal {
			open = func(allowRoot bool) error {
				_, err := fmt.Fprintf(&out, "interface, root=%v", allowRoot)
				return err
			}
		}
		if code := cmdNone(tc.args, open, &out, &out); code != tc.code || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s : code %d, %s", tc.name, code, out.String())
		}
	}
}

func TestFlagsAreParsedAnywhere(t *testing.T) {
	f := newFlags("rollback")
	var yes bool
	f.BoolVar(&yes, "yes", false, "")
	var out bytes.Buffer
	positional, _, ok := f.parse([]string{"abc", "--yes", "-f", "x.yml"}, 1, &out, &out)
	if !ok || !yes || f.file != "x.yml" || !slices.Equal(positional, []string{"abc"}) {
		t.Errorf("ok=%v yes=%v file=%q positional=%v", ok, yes, f.file, positional)
	}
	if _, code, ok := newFlags("status").parse([]string{"extra"}, 0, &out, &out); ok || code != 4 || !strings.Contains(out.String(), `unexpected argument "extra"`) {
		t.Errorf("argument en trop : ok=%v code=%d %s", ok, code, out.String())
	}
	if _, code, ok := newFlags("status").parse([]string{"--nope"}, 0, &out, &out); ok || code != 4 {
		t.Errorf("option inconnue : ok=%v code=%d", ok, code)
	}
}

func TestProjectNameFromDirectory(t *testing.T) {
	for dir, want := range map[string]string{
		"/opt/Kalendoo":                 "kalendoo",
		"/srv/my_app.v2":                "my-app-v2",
		"/x/-":                          "app",
		"/x/" + strings.Repeat("a", 50): strings.Repeat("a", 40),
	} {
		if got := projectName(dir); got != want {
			t.Errorf("projectName(%q) = %q, attendu %q", dir, got, want)
		}
	}
}

// buildTack compile le binaire une fois pour les tests d'intégration.
func buildTack(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tack")
	out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("compilation : %v\n%s", err, out)
	}
	return bin
}

// cli exécute le binaire dans dir et renvoie sa sortie et son code.
func cli(t *testing.T, bin, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return string(out), exitErr.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(out), 0
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s n'a pas été créé", path)
}

const cliYML = `
version: 1
name: app
steps:
  - name: work
    run: |
      touch "$MARKS/started"
      if [ -f slow ]; then sleep 1; fi
      echo done > "$MARKS/done"
notify:
  on: [succeeded, failed, aborted]
  channels:
    - type: webhook
      url: ${HOOK}
`

func TestCommandLine(t *testing.T) {
	if testing.Short() {
		t.Skip("compile et exécute le binaire")
	}
	bin := buildTack(t)
	marks := t.TempDir()
	t.Setenv("MARKS", marks)
	t.Setenv("TACK_STATE_DIR", t.TempDir())
	t.Setenv("CI", "")
	var mu sync.Mutex
	var received []string
	events := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(received)
	}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		received = append(received, r.Header.Get("X-Tack-Event"))
	}))
	defer hook.Close()
	t.Setenv("HOOK", hook.URL)
	dir := testutil.GitRepo(t, map[string]string{"tack.yml": cliYML})

	if out, code := cli(t, bin, dir, "version"); code != 0 || !strings.HasPrefix(out, "tack ") {
		t.Errorf("version : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "validate"); code != 0 || !strings.Contains(out, "✓ tack.yml is valid") {
		t.Errorf("validate : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "init"); code != 1 || !strings.Contains(out, "already exists") {
		t.Errorf("init sur un tack.yml existant : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "notify", "test"); code != 0 || !strings.Contains(out, "✓ channel 1 (webhook)") || !slices.Contains(events(), "test") {
		t.Errorf("notify test : %d %s (reçu %v)", code, out, events())
	}
	for _, args := range [][]string{nil, {"--pull", "--wait", "5m"}} {
		if out, code := cli(t, bin, dir, args...); code != 4 || !strings.Contains(out, "tack deploy") {
			t.Errorf("tack %v sans commande : %d %s", args, code, out)
		}
	}
	if _, err := os.Stat(filepath.Join(marks, "started")); err == nil {
		t.Fatal("tack sans commande a déployé")
	}
	if out, code := cli(t, bin, dir, "list", "--scan", dir); code != 0 || !strings.Contains(out, "never deployed") {
		t.Errorf("list avant tout déploiement : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "deploy"); code != 0 || !strings.Contains(out, "✓ SUCCEEDED") {
		t.Errorf("déploiement : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "status"); code != 0 || !strings.Contains(out, "  live  ") || !strings.Contains(out, "lock       free") {
		t.Errorf("status : %d %s", code, out)
	}
	if out, code := cli(t, bin, t.TempDir(), "list"); code != 0 || !strings.Contains(out, "SUCCEEDED") || !strings.Contains(out, filepath.Base(dir)) {
		t.Errorf("list : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "status"); code != 0 || !strings.Contains(out, "by @"+state.CurrentAccount()) {
		t.Errorf("auteur : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "history", "-n", "1"); code != 0 || !strings.Contains(out, "SUCCEEDED") {
		t.Errorf("history : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "logs"); code != 0 || !strings.Contains(out, "[work] tack | start") {
		t.Errorf("logs : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "rollback"); code != 1 || !strings.Contains(out, "--yes") {
		t.Errorf("rollback sans terminal ni --yes : %d %s", code, out)
	}
	if out, code := cli(t, bin, dir, "down"); code != 1 || !strings.Contains(out, "--yes") {
		t.Errorf("down sans terminal ni --yes : %d %s", code, out)
	}
	fresh := t.TempDir()
	if out, code := cli(t, bin, fresh, "init"); code != 0 || !strings.Contains(out, "REPLACE_ME") {
		t.Errorf("init : %d %s", code, out)
	}
	if out, code := cli(t, bin, fresh, "deploy", "--allow-root"); code != 4 || strings.Count(out, "template command") != 4 {
		t.Errorf("le modèle de tack init ne doit pas se déployer tel quel : %d %s", code, out)
	}

	t.Run("SIGHUP est ignoré", func(t *testing.T) {
		testutil.Commit(t, dir, map[string]string{"slow": ""}, "slow")
		os.Remove(filepath.Join(marks, "started"))
		os.Remove(filepath.Join(marks, "done"))
		cmd := exec.Command(bin, "deploy")
		cmd.Dir = dir
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waitFile(t, filepath.Join(marks, "started"))
		if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatalf("le déploiement doit aller au bout malgré SIGHUP : %v", err)
		}
		waitFile(t, filepath.Join(marks, "done"))
	})

	t.Run("SIGINT interrompt avant activation", func(t *testing.T) {
		testutil.Commit(t, dir, map[string]string{"n": "1"}, "n")
		os.Remove(filepath.Join(marks, "started"))
		os.Remove(filepath.Join(marks, "done"))
		cmd := exec.Command(bin, "deploy")
		cmd.Dir = dir
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waitFile(t, filepath.Join(marks, "started"))
		if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		err := cmd.Wait()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 6 {
			t.Fatalf("code 6 attendu, obtenu %v", err)
		}
		if _, err := os.Stat(filepath.Join(marks, "done")); err == nil {
			t.Error("l'étape interrompue n'aurait pas dû finir")
		}
	})
}
