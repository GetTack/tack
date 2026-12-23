package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/process"
	"github.com/gettack/tack/internal/testutil"
)

// project est un projet réel : le binaire tack, un dépôt Git et un serveur
// web, avec les commandes du système qui exécute le test.
type project struct {
	t        *testing.T
	tack     string
	dir      string
	env      []string
	doorPort int
}

func build(t *testing.T, dir, name, pkg string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if out, err := exec.Command("go", "build", "-o", path, pkg).CombinedOutput(); err != nil {
		t.Fatalf("compilation de %s : %v\n%s", pkg, err, out)
	}
	return path
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func block(script string, indent int) string {
	margin := strings.Repeat(" ", indent)
	return "|\n" + margin + strings.ReplaceAll(script, "\n", "\n"+margin)
}

func newProject(t *testing.T) *project {
	t.Helper()
	bin := t.TempDir()
	p := &project{t: t, tack: build(t, bin, "tack", "."), doorPort: freePort(t)}
	server := build(t, bin, "server", "../../internal/testutil/server")
	// Chemin court : la socket de la porte n'accepte qu'une centaine d'octets.
	root, err := os.MkdirTemp("", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	p.env = append(os.Environ(), "TACK_STATE_DIR="+root, "TACK_TEST_SERVER="+server, "CI=")
	p.dir = testutil.GitRepo(t, map[string]string{
		"version":    "one",
		".gitignore": "*.pid\n*.log\n",
		"tack.yml": fmt.Sprintf(`version: 1
name: demo
steps:
  - uses: release
release:
  ports: [%d, %d]
  door: { listen: "127.0.0.1:%d" }
  start: %s
  stop: %s
  check:
    http: { url: "http://127.0.0.1:${TACK_PORT}/" }
    retries: 5
    interval: 500ms
  watch: 1s
`, freePort(t), freePort(t), p.doorPort, block(startScript, 4), block(stopScript, 4)),
	})
	return p
}

func (p *project) command(args ...string) *exec.Cmd {
	cmd := exec.Command(p.tack, args...)
	cmd.Dir, cmd.Env = p.dir, p.env
	return cmd
}

// run lance tack et vérifie son code de sortie.
func (p *project) run(want int, args ...string) string {
	p.t.Helper()
	out, err := p.command(args...).CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		p.t.Fatal(err)
	}
	code := 0
	if exit != nil {
		code = exit.ExitCode()
	}
	if code != want {
		p.t.Fatalf("tack %s : code %d au lieu de %d\n%s", strings.Join(args, " "), code, want, out)
	}
	return string(out)
}

// openDoor lance la porte jusqu'à la fin du test.
func (p *project) openDoor() {
	p.t.Helper()
	door := p.command("door", "--allow-root")
	if err := door.Start(); err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() {
		_ = door.Process.Kill()
		_ = door.Wait()
	})
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", p.doorPort)); err == nil {
			_ = conn.Close()
			return
		}
	}
	p.t.Fatal("la porte ne s'ouvre pas")
}

// visitors renvoie ce que voit un visiteur, "" si personne ne répond.
func (p *project) visitors() string {
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/", p.doorPort))
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

func (p *project) expectVisitorsSee(want string) {
	p.t.Helper()
	if got := p.visitors(); got != want {
		p.t.Errorf("les visiteurs voient %q au lieu de %q", got, want)
	}
}

func TestReleaseOnThisSystem(t *testing.T) {
	p := newProject(t)
	p.openDoor()
	t.Cleanup(func() { p.run(0, "down", "--yes", "--allow-root") })

	p.run(0, "deploy", "--allow-root")
	p.expectVisitorsSee("one")

	testutil.Commit(t, p.dir, map[string]string{"version": "broken"}, "broken")
	if out := p.run(1, "deploy", "--allow-root"); !strings.Contains(out, "status 500") {
		t.Errorf("cause absente :\n%s", out)
	}
	p.expectVisitorsSee("one")

	testutil.Commit(t, p.dir, map[string]string{"version": "two"}, "two")
	p.run(0, "deploy", "--allow-root")
	p.expectVisitorsSee("two")
	if out := p.run(0, "status"); !strings.Contains(out, "lock       free") {
		t.Errorf("verrou non libéré :\n%s", out)
	}

	p.run(0, "down", "--yes", "--allow-root")
	p.expectVisitorsSee("")
	p.run(0, "deploy", "--allow-root")
	p.expectVisitorsSee("two")
}

func (p *project) useStep(script string) {
	testutil.Commit(p.t, p.dir, map[string]string{
		"tack.yml": "version: 1\nname: demo\nsteps:\n  - name: work\n    run: " + block(script, 6) + "\n",
	}, "step")
}

func TestStepStopsAtItsFirstFailureOnThisSystem(t *testing.T) {
	p := newProject(t)
	p.useStep(failScript)
	out := p.run(1, "deploy", "--allow-root", "-v")
	if !strings.Contains(out, "exit code 7") || strings.Contains(out, "never") {
		t.Errorf("l'étape devait s'arrêter au code 7 :\n%s", out)
	}
}

func TestInterruptOnThisSystem(t *testing.T) {
	p := newProject(t)
	p.useStep(slowScript)
	cmd := p.command("deploy", "--allow-root")
	process.Detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Pas d'interruption avant que l'étape tourne.
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(p.run(0, "status"), "running    "); {
		if time.Now().After(deadline) {
			t.Fatal("le déploiement n'a pas commencé")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if out := p.run(5, "deploy", "--allow-root"); !strings.Contains(out, "already running") {
		t.Errorf("second déploiement :\n%s", out)
	}
	if err := process.Interrupt(cmd.Process); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_ = cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code != 6 || time.Since(start) > 15*time.Second {
		t.Errorf("code %d après %s, attendu 6 sans attendre la fin de l'étape", code, time.Since(start))
	}
}
