package main

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/testutil"
)

// elsewhere lance tack hors du dossier du projet.
func (p *project) elsewhere(want int, args ...string) string {
	p.t.Helper()
	dir := p.dir
	p.dir = p.t.TempDir()
	defer func() { p.dir = dir }()
	return p.run(want, args...)
}

func TestProjectIsFoundByNameFromAnyDirectory(t *testing.T) {
	p := newProject(t)
	p.useStep("echo hello-from-step")
	if out := p.elsewhere(4, "-p", "demo", "status"); !strings.Contains(out, `no project named "demo"`) {
		t.Errorf("jamais déployé :\n%s", out)
	}
	if out := p.run(0, "deploy", "--dry-run"); strings.Contains(out, "SUCCEEDED") {
		t.Errorf("--dry-run déploie :\n%s", out)
	}
	if out := p.run(0, "history"); !strings.Contains(out, "no deployments") {
		t.Errorf("--dry-run laisse une trace :\n%s", out)
	}
	p.run(0, "deploy", "--allow-root")
	if out := p.elsewhere(0, "logs", "-p", "demo"); !strings.Contains(out, "hello-from-step") {
		t.Errorf("log :\n%s", out)
	}
	for _, bad := range [][]string{{"-p", "../demo", "status"}, {"-p", "demo", "--file", "x.yml", "status"}} {
		p.elsewhere(4, bad...)
	}

	var status struct {
		Project string
		Live    *struct{ Tag string }
		Last    *struct{ Status string }
		Running bool
	}
	if err := json.Unmarshal([]byte(p.elsewhere(0, "status", "--json", "-p", "demo")), &status); err != nil {
		t.Fatal(err)
	}
	if status.Project != "demo" || status.Live == nil || status.Live.Tag == "" || status.Last.Status != "SUCCEEDED" || status.Running {
		t.Errorf("status --json : %+v", status)
	}
}

func TestLogsFollowsUntilTheEndAndThenTheNextDeployment(t *testing.T) {
	p := newProject(t)
	p.useStep("echo first-run")
	p.run(0, "deploy", "--allow-root")
	if out := p.run(4, "logs", "-f", "other.yml"); !strings.Contains(out, "tack logs --file other.yml") {
		t.Errorf("ancien usage de -f :\n%s", out)
	}
	id := strings.Fields(strings.Split(p.run(0, "history"), "\n")[1])[0]
	if out := p.run(0, "logs", "--follow", id); strings.Count(out, "| first-run") != 1 {
		t.Errorf("un déploiement fini s'affiche une fois, puis tack s'arrête :\n%s", out)
	}

	cmd := p.command("logs", "-f")
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = write, write
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = write.Close()
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = read.Close() }()
	lines := make(chan string, 100)
	go func() {
		for s := bufio.NewScanner(read); s.Scan(); {
			lines <- s.Text()
		}
	}()
	wait := func(want string) {
		t.Helper()
		for limit := time.After(20 * time.Second); ; {
			select {
			case line := <-lines:
				if strings.Contains(line, want) {
					return
				}
			case <-limit:
				t.Fatalf("« %s » n'est pas apparu", want)
			}
		}
	}
	wait("| first-run")
	wait("waiting for the next deployment")
	p.useStep("echo second-run")
	p.run(0, "deploy", "--allow-root", "--allow-dirty")
	wait("| second-run")
	wait("waiting for the next deployment")
}

func TestRollbackListsItsTargets(t *testing.T) {
	p := newProject(t)
	p.useStep("echo ok")
	if out := p.run(4, "rollback", "--list"); !strings.Contains(out, "describes no rollback") {
		t.Errorf("sans rollback :\n%s", out)
	}
	yml := "version: 1\nname: demo\nsteps: [{name: work, run: echo ok}]\nrollback: {steps: [{name: back, run: echo back}]}\n"
	var shas []string
	for _, version := range []string{"1", "2", "3"} {
		testutil.Commit(t, p.dir, map[string]string{"tack.yml": yml, "version": version}, "version "+version)
		shas = append(shas, testutil.Git(t, p.dir, "rev-parse", "--short=7", "HEAD"))
		p.run(0, "deploy", "--allow-root")
	}
	lines := strings.Split(p.run(0, "rollback", "--list"), "\n")
	if !strings.HasPrefix(lines[1], shas[1]) || !strings.Contains(lines[1], "← tack rollback") || !strings.HasPrefix(lines[2], shas[0]) || strings.Contains(strings.Join(lines, ""), shas[2]) {
		t.Errorf("versions %v :\n%s", shas, strings.Join(lines, "\n"))
	}
}

// Chaque option citée par l'aide doit être acceptée par sa commande.
func TestEveryDocumentedOptionExists(t *testing.T) {
	for _, c := range commands {
		if c.name == "help" || c.name == "version" {
			continue
		}
		help := commandUsage(c.name)
		if !strings.HasPrefix(help, "tack "+c.name) {
			t.Errorf("aide de %s :\n%s", c.name, help)
		}
		for _, name := range c.options {
			found := false
			for _, o := range optionHelps {
				found = found || o.name == name || strings.HasPrefix(o.name, name+",")
			}
			if !found {
				t.Errorf("%s : option %s sans explication", c.name, name)
			}
		}
		var out, errOut strings.Builder
		if code := run([]string{c.name, "--help"}, &out, &errOut); code != 0 || out.String() != help {
			t.Errorf("%s --help : code %d, %s", c.name, code, errOut.String())
		}
	}
}
