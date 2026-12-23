package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForgetOnlyRemovesAMissingProject(t *testing.T) {
	p := newProject(t)
	p.useStep("echo ok")
	p.run(0, "deploy", "--allow-root")
	name := strings.Fields(p.run(0, "status"))[0]

	if out := p.run(1, "forget", "--yes", name); !strings.Contains(out, "still exists") {
		t.Errorf("projet présent :\n%s", out)
	}
	for _, bad := range []string{"unknown", "..", "../" + name} {
		if out := p.run(1, "forget", "--yes", bad); !strings.Contains(out, "no project named") {
			t.Errorf("%s :\n%s", bad, out)
		}
	}
	if err := os.Remove(filepath.Join(p.dir, "tack.yml")); err != nil {
		t.Fatal(err)
	}
	if out := p.run(0, "list"); !strings.Contains(out, "project not found") || !strings.Contains(out, "tack forget "+name) {
		t.Errorf("liste :\n%s", out)
	}
	p.run(0, "forget", "--yes", name)
	if out := p.run(0, "list"); !strings.Contains(out, "no projects") {
		t.Errorf("après le retrait :\n%s", out)
	}
}
