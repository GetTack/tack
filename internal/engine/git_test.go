//go:build unix

package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

const markYML = "version: 1\nname: app\nsteps:\n  - name: a\n    run: echo %s > \"$MARKS/ran\"\n"

func markConfig(word string) string { return strings.Replace(markYML, "%s", word, 1) }

func TestDirtyTreeRequiresAllowDirty(t *testing.T) {
	h := newHarness(t, markConfig("v1"), map[string]string{"app.txt": "1"})
	testutil.WriteFile(t, filepath.Join(h.dir, "app.txt"), "modifié")
	if code := h.deploy(); code != engine.ExitFailed || len(h.records()) != 0 {
		t.Fatalf("code %d, attendu %d sans enregistrement", code, engine.ExitFailed)
	}
	if out := h.console.String(); !strings.Contains(out, "--allow-dirty") || !strings.Contains(out, "app.txt") {
		t.Errorf("message :\n%s", h.console.String())
	}
	rec := h.assertStatus(h.deploy(func(o *engine.DeployOptions) { o.AllowDirty = true }), engine.ExitSucceeded, state.StatusSucceeded, "")
	if !rec.Dirty {
		t.Error("l'enregistrement doit indiquer dirty")
	}
}

// withoutGit retire le dépôt du projet.
func (h *harness) withoutGit() {
	h.t.Helper()
	if err := os.RemoveAll(filepath.Join(h.dir, ".git")); err != nil {
		h.t.Fatal(err)
	}
}

func TestDeployWithoutGitNamesVersionsByDate(t *testing.T) {
	h := newHarness(t, `version: 1
name: app
steps:
  - name: up
    run: test ! -e broken && echo "$TACK_TAG" > "$MARKS/live"
    on_fail: rollback
rollback:
  steps:
    - name: back
      run: echo "$TACK_TAG" > "$MARKS/live"
`, nil)
	h.withoutGit()
	first := h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	if first.SHA != "" || first.Tag != first.ID || h.mark("live") != first.Tag {
		t.Errorf("version : %+v, marque %q", first, h.mark("live"))
	}
	if !strings.Contains(h.console.String(), "no Git, dated version") {
		t.Errorf("message :\n%s", h.console.String())
	}
	second := h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	if second.Tag == first.Tag {
		t.Fatalf("deux versions portent le tag %s", first.Tag)
	}

	testutil.WriteFile(t, filepath.Join(h.dir, "broken"), "")
	h.assertStatus(h.deploy(), engine.ExitRolledBack, state.StatusRolledBack, state.ReasonStepFailed)
	if got := h.mark("live"); got != second.Tag {
		t.Errorf("retour automatique à %q, attendu %q", got, second.Tag)
	}
	if code := engine.Rollback(engine.RollbackOptions{Options: h.options(), Ref: first.Tag}); code != engine.ExitSucceeded || h.mark("live") != first.Tag {
		t.Errorf("retour manuel : code %d, marque %q\n%s", code, h.mark("live"), h.console.String())
	}
}

func TestPullWithoutGitIsRefused(t *testing.T) {
	h := newHarness(t, markConfig("v1"), nil)
	h.withoutGit()
	if code := h.deploy(func(o *engine.DeployOptions) { o.Pull = true }); code != engine.ExitFailed || !strings.Contains(h.console.String(), "need a Git repository") {
		t.Errorf("code %d :\n%s", code, h.console.String())
	}
	if code := engine.Plan(engine.DeployOptions{Options: h.options(), Pull: true}); code != engine.ExitFailed {
		t.Errorf("plan : code %d", code)
	}
}

func TestBrokenRepositoryIsNotTakenForNoRepository(t *testing.T) {
	h := newHarness(t, markConfig("v1"), nil)
	if err := os.Remove(filepath.Join(h.dir, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	if code := h.deploy(); code != engine.ExitFailed || !strings.Contains(h.console.String(), "cannot read the Git repository") {
		t.Errorf("code %d :\n%s", code, h.console.String())
	}
}

// withRemote relie le projet à un dépôt nu « origin » et renvoie un clone
// de travail qui y pousse.
func withRemote(t *testing.T, h *harness) string {
	t.Helper()
	remote := filepath.Join(t.TempDir(), "remote.git")
	testutil.Git(t, h.dir, "init", "-q", "--bare", "-b", "main", remote)
	testutil.Git(t, h.dir, "remote", "add", "origin", remote)
	testutil.Git(t, h.dir, "push", "-q", "origin", "main")
	clone := filepath.Join(t.TempDir(), "clone")
	testutil.Git(t, h.dir, "clone", "-q", remote, clone)
	testutil.Git(t, clone, "config", "user.email", "test@example.invalid")
	testutil.Git(t, clone, "config", "user.name", "test")
	return clone
}

func TestPullFastForwardsAndUsesNewConfig(t *testing.T) {
	h := newHarness(t, markConfig("v1"), nil)
	clone := withRemote(t, h)
	pushed := testutil.Commit(t, clone, map[string]string{"tack.yml": markConfig("v2")}, "v2")
	testutil.Git(t, clone, "push", "-q", "origin", "main")

	rec := h.assertStatus(h.deploy(func(o *engine.DeployOptions) { o.Pull = true }), engine.ExitSucceeded, state.StatusSucceeded, "")
	if rec.SHA != pushed || h.mark("ran") != "v2" {
		t.Errorf("déployé %s avec l'étape %q, attendu %s et la configuration v2", rec.SHA, h.mark("ran"), pushed)
	}
}

func TestPullRefusesDivergedHistoryWithoutChanges(t *testing.T) {
	h := newHarness(t, markConfig("v1"), nil)
	clone := withRemote(t, h)
	testutil.Commit(t, clone, map[string]string{"remote.txt": "r"}, "distant")
	testutil.Git(t, clone, "push", "-q", "origin", "main")
	local := testutil.Commit(t, h.dir, map[string]string{"local.txt": "l"}, "local")

	code := h.deploy(func(o *engine.DeployOptions) { o.Pull = true })
	if code != engine.ExitFailed || len(h.records()) != 0 || !strings.Contains(h.console.String(), "have diverged") {
		t.Fatalf("code %d :\n%s", code, h.console.String())
	}
	if head := testutil.Git(t, h.dir, "rev-parse", "HEAD"); head != local {
		t.Errorf("le dépôt a été modifié : HEAD %s, attendu %s", head, local)
	}
	if status := testutil.Git(t, h.dir, "status", "--porcelain"); status != "" {
		t.Errorf("arbre modifié : %s", status)
	}
}

func TestPullRequiresConfiguredBranch(t *testing.T) {
	h := newHarness(t, markConfig("v1"), nil)
	withRemote(t, h)
	testutil.Git(t, h.dir, "switch", "-q", "-c", "feature")
	code := h.deploy(func(o *engine.DeployOptions) { o.Pull = true })
	if code != engine.ExitFailed || !strings.Contains(h.console.String(), `the current branch is "feature"`) {
		t.Errorf("code %d :\n%s", code, h.console.String())
	}
}
