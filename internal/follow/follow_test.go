package follow

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

const validYML = "version: 1\nname: app\nsteps: [{name: up, run: echo ok}]\n"

// fixture est un projet cloné, le clone d'un développeur qui pousse sur la
// même branche, et un déploiement qui ne fait qu'écrire l'historique.
type fixture struct {
	*follower
	t         *testing.T
	dev       string
	status    string
	deployed  []string
	log       strings.Builder
	announced []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Setenv(state.RootEnv, t.TempDir())
	dir := testutil.GitRepo(t, map[string]string{"tack.yml": validYML})
	remote := filepath.Join(t.TempDir(), "remote.git")
	testutil.Git(t, dir, "init", "-q", "--bare", "-b", "main", remote)
	testutil.Git(t, dir, "remote", "add", "origin", remote)
	testutil.Git(t, dir, "push", "-q", "origin", "main")
	x := &fixture{t: t, dev: filepath.Join(t.TempDir(), "dev"), status: state.StatusSucceeded}
	testutil.Git(t, dir, "clone", "-q", remote, x.dev)
	testutil.Git(t, x.dev, "config", "user.email", "test@example.invalid")
	testutil.Git(t, x.dev, "config", "user.name", "test")

	path := filepath.Join(dir, "tack.yml")
	proj, _, err := config.Load(path, config.Options{SkipDocker: true})
	if err != nil {
		t.Fatal(err)
	}
	x.follower = &follower{
		Options: Options{ConfigPath: path, Every: time.Millisecond, Deploy: x.deploy, Logf: func(format string, args ...any) {
			fmt.Fprintf(&x.log, format+"\n", args...)
		}, Announce: func(_ *config.Project, sha string) { x.announced = append(x.announced, sha) }, Problem: func(string) {}},
		proj:  proj,
		store: state.New(state.Root(), proj.Name),
	}
	return x
}

func (x *fixture) deploy(context.Context) error {
	sha := testutil.Git(x.t, x.proj.Dir, "rev-parse", "HEAD")
	x.deployed = append(x.deployed, sha)
	x.record(state.KindDeploy, x.status, sha)
	return nil
}

func (x *fixture) record(kind, status, sha string) {
	x.t.Helper()
	if err := x.store.Init(); err != nil {
		x.t.Fatal(err)
	}
	now := time.Now()
	r := &state.Record{ID: x.store.NewID(now, sha[:min(7, len(sha))]), Kind: kind, Status: status, SHA: sha, StartedAt: now}
	if err := x.store.Save(r); err != nil {
		x.t.Fatal(err)
	}
}

func (x *fixture) push(files map[string]string) string {
	x.t.Helper()
	sha := testutil.Commit(x.t, x.dev, files, "change")
	testutil.Git(x.t, x.dev, "push", "-q", "origin", "main")
	return sha
}

// expect fait un tour et vérifie le nombre total de déploiements et l'erreur.
func (x *fixture) expect(deployed int, problem string) {
	x.t.Helper()
	err := x.check(context.Background())
	if problem == "" && err != nil || problem != "" && (err == nil || !strings.Contains(err.Error(), problem)) {
		x.t.Fatalf("erreur %v, attendu %q", err, problem)
	}
	if len(x.deployed) != deployed {
		x.t.Fatalf("%d déploiement(s), attendu %d", len(x.deployed), deployed)
	}
}

func TestDeploysEachNewCommitOnce(t *testing.T) {
	x := newFixture(t)
	x.expect(1, "")
	x.expect(1, "")
	sha := x.push(map[string]string{"a": "1"})
	x.expect(2, "")
	x.expect(2, "")
	if x.deployed[1] != sha {
		t.Errorf("déployé %s, attendu %s", x.deployed[1], sha)
	}
}

func TestFailedCommitIsNotRetried(t *testing.T) {
	x := newFixture(t)
	x.status = state.StatusRolledBack
	x.expect(1, "")
	x.expect(1, "")
	x.status = state.StatusSucceeded
	x.push(map[string]string{"a": "fixed"})
	x.expect(2, "")
}

func TestManualRollbackIsNotUndone(t *testing.T) {
	x := newFixture(t)
	x.expect(1, "")
	x.record(state.KindRollback, state.StatusSucceeded, x.deployed[0])
	x.expect(1, "")
}

func TestStoppedProjectIsNotRestarted(t *testing.T) {
	x := newFixture(t)
	x.expect(1, "")
	x.record(state.KindDown, state.StatusSucceeded, x.deployed[0])
	x.push(map[string]string{"a": "1"})
	x.expect(1, "tack down")
}

func TestFailedRollbackPausesUntilAManualDeployment(t *testing.T) {
	x := newFixture(t)
	x.status = state.StatusRollbackFailed
	x.expect(1, "")
	x.status = state.StatusSucceeded
	x.push(map[string]string{"a": "1"})
	x.expect(1, "manual action required")
	x.record(state.KindDeploy, state.StatusSucceeded, x.deployed[0])
	x.expect(2, "")
}

func TestBrokenConfigIsRepairedByTheNextCommit(t *testing.T) {
	x := newFixture(t)
	x.expect(1, "")
	x.push(map[string]string{"tack.yml": "version: 1\nname: app\nstep: []\n"})
	x.expect(1, "step")
	x.expect(1, "step")
	x.push(map[string]string{"tack.yml": validYML})
	x.expect(2, "")
}

func TestRenamedProjectIsNotDeployed(t *testing.T) {
	x := newFixture(t)
	x.expect(1, "")
	x.push(map[string]string{"tack.yml": strings.Replace(validYML, "app", "other", 1)})
	x.expect(1, "name changed")
	x.expect(1, "name changed")
}

func TestLocalChangesAreNeverOverwritten(t *testing.T) {
	t.Run("fichier modifié", func(t *testing.T) {
		x := newFixture(t)
		x.push(map[string]string{"a": "1"})
		testutil.WriteFile(t, x.ConfigPath, validYML+"# local\n")
		x.expect(0, "tack.yml")
	})
	t.Run("commit non poussé", func(t *testing.T) {
		x := newFixture(t)
		testutil.Commit(t, x.proj.Dir, map[string]string{"local": "1"}, "local")
		x.expect(0, "ahead of origin/main")
	})
	t.Run("historiques divergents", func(t *testing.T) {
		x := newFixture(t)
		testutil.Commit(t, x.proj.Dir, map[string]string{"local": "1"}, "local")
		x.push(map[string]string{"a": "1"})
		x.expect(0, "have diverged")
	})
}

func TestWaitsForTheDeploymentInProgress(t *testing.T) {
	x := newFixture(t)
	if err := x.store.Init(); err != nil {
		t.Fatal(err)
	}
	lock, err := x.store.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	head := testutil.Git(t, x.proj.Dir, "rev-parse", "HEAD")
	x.push(map[string]string{"a": "1"})
	x.expect(0, "")
	if got := testutil.Git(t, x.proj.Dir, "rev-parse", "HEAD"); got != head {
		t.Error("le code a changé pendant un déploiement")
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	x.expect(1, "")
}

func TestSameProblemIsLoggedOnce(t *testing.T) {
	x := newFixture(t)
	testutil.Git(t, x.proj.Dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing"))
	for range 3 {
		x.report(x.check(context.Background()))
	}
	if n := strings.Count(x.log.String(), "cannot read origin/main"); n != 1 {
		t.Errorf("problème écrit %d fois :\n%s", n, x.log.String())
	}
	x.report(nil)
	if !strings.Contains(x.log.String(), "following again") {
		t.Errorf("reprise non signalée :\n%s", x.log.String())
	}
}

func TestAutodeployFollowsTackYML(t *testing.T) {
	x := newFixture(t)
	x.Autodeploy, x.Every = true, 0
	x.expect(0, "git.autodeploy")

	enabled := strings.Replace(validYML, "steps:", "git: {pull: false, autodeploy: true, check: 60}\nsteps:", 1)
	sha := x.push(map[string]string{"tack.yml": enabled})
	testutil.Git(t, x.proj.Dir, "pull", "-q", "--ff-only", "origin", "main")
	x.expect(1, "")
	if x.deployed[0] != sha || x.interval() != time.Minute {
		t.Errorf("déployé %v, délai %s", x.deployed, x.interval())
	}
	x.push(map[string]string{"tack.yml": validYML})
	x.expect(2, "")
	x.push(map[string]string{"a": "1"})
	x.expect(2, "git.autodeploy")
}

func TestPushIsAnnouncedOnceEvenIfBlocked(t *testing.T) {
	x := newFixture(t)
	x.expect(1, "")
	sha := x.push(map[string]string{"a": "1"})
	testutil.WriteFile(t, x.ConfigPath, validYML+"# local\n")
	x.expect(1, "tack.yml")
	x.expect(1, "tack.yml")
	if len(x.announced) != 2 || x.announced[1] != sha {
		t.Errorf("annonces : %v, attendu une seule de %s", x.announced, sha)
	}
}

func TestReportHidesCredentials(t *testing.T) {
	x := newFixture(t)
	x.report(errors.New("cannot read https://user:s3cret@example.com/a.git"))
	if out := x.log.String(); strings.Contains(out, "s3cret") || !strings.Contains(out, "example.com") {
		t.Errorf("journal : %s", out)
	}
}
