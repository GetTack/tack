package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/testutil"
)

func TestFollowDeploysThePushedCommitOnThisSystem(t *testing.T) {
	p := newProject(t)
	p.useStep("echo ok")
	remote := filepath.Join(t.TempDir(), "remote.git")
	testutil.Git(t, p.dir, "init", "-q", "--bare", "-b", "main", remote)
	testutil.Git(t, p.dir, "remote", "add", "origin", remote)
	sha := testutil.Commit(t, p.dir, map[string]string{"version": "two"}, "two")
	testutil.Git(t, p.dir, "push", "-q", "origin", "main")
	testutil.Git(t, p.dir, "reset", "-q", "--hard", "HEAD~1")

	cmd := p.command("follow", "--allow-root")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	history := ""
	for deadline := time.Now().Add(30 * time.Second); !strings.Contains(history, "SUCCEEDED"); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			stop()
			t.Fatalf("aucun déploiement :\n%s\n%s", history, out.String())
		}
		history = p.run(0, "history")
	}
	if !strings.Contains(history, sha[:7]) || !strings.Contains(history, "(follow)") {
		t.Errorf("commit %s ou origine absents :\n%s", sha[:7], history)
	}
}

func TestFollowRefusesTooShortAnInterval(t *testing.T) {
	var out bytes.Buffer
	if code := run([]string{"follow", "--every", "1s"}, &out, &out); code != 4 || !strings.Contains(out.String(), "at least 10s") {
		t.Errorf("code %d :\n%s", code, out.String())
	}
}
