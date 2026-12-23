//go:build unix

package inventory

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

const plainYML = "version: 1\nname: %s\nsteps: [{name: a, run: x}]\n"

func plain(name string) string { return strings.Replace(plainYML, "%s", name, 1) }

func saveRecord(t *testing.T, root string, r state.Record) {
	t.Helper()
	s := state.New(root, r.Project)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	r.Kind, r.StartedAt = state.KindDeploy, time.Now()
	if err := s.Save(&r); err != nil {
		t.Fatal(err)
	}
}

func collect(t *testing.T, root, scanDir string) map[string]*Project {
	t.Helper()
	list, err := Collect(context.Background(), Sources{Root: root, ScanDir: scanDir})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSortedFunc(list, func(a, b *Project) int { return strings.Compare(a.Name, b.Name) }) {
		t.Error("projets non triés par nom")
	}
	byName := map[string]*Project{}
	for _, p := range list {
		byName[p.Name] = p
	}
	return byName
}

func TestCollectReadsVersionAndContainers(t *testing.T) {
	testutil.FakeDocker(t, `*" ps -a --format json api worker db")
  echo '{"Service":"api","State":"running","Health":"healthy","Name":"'$TACK_TAG'"}'
  echo '{"Service":"worker","State":"exited"}'
  echo '{"Service":"db","State":"running","Health":"unhealthy"}' ;;`)
	root, dir := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "tack.yml")
	testutil.WriteFile(t, path, "version: 1\nname: shop\ncompose: {services: [api, worker, db]}\nsteps: [{uses: compose/up}]\n")
	testutil.WriteFile(t, filepath.Join(dir, "compose.yml"), "services: {}\n")
	saveRecord(t, root, state.Record{ID: "1", Project: "shop", Status: state.StatusSucceeded, Tag: "abc1234", ConfigPath: path})

	p := collect(t, root, "")["shop"]
	if p == nil || p.LiveTag != "abc1234" || p.Dir() != dir || p.Last.ID != "1" || len(p.Problems) > 0 {
		t.Fatalf("projet : %+v", p)
	}
	if p.Containers == nil || p.Containers.Running != 1 || p.Containers.Total != 3 || len(p.Containers.List) != 3 {
		t.Errorf("conteneurs : %+v", p.Containers)
	}
}

func TestCollectKeepsGoingWhenAProjectIsUnreadable(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "broken", "deployments", "x.json"), "{")
	saveRecord(t, root, state.Record{ID: "1", Project: "moved", Status: state.StatusSucceeded, Tag: "a", ConfigPath: "/nonexistent/tack.yml"})
	saveRecord(t, root, state.Record{ID: "1", Project: "old", Status: state.StatusSucceeded, Tag: "b"})

	got := collect(t, root, "")
	if len(got["broken"].Problems) != 1 || len(got["moved"].Problems) != 1 {
		t.Errorf("problèmes attendus : %+v, %+v", got["broken"], got["moved"])
	}
	if !got["moved"].Missing || got["old"].Missing || got["broken"].Missing {
		t.Error("seul moved a disparu")
	}
	if p := got["old"]; p.LiveTag != "b" || p.Dir() != "" || len(p.Problems) > 0 {
		t.Errorf("enregistrement sans chemin : %+v", p)
	}
}

func TestScanFindsProjectsNeverDeployed(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	files := map[string]string{
		"new/tack.yml":              plain("new"),
		"old/tack.yml":              plain("old"),
		"copy/tack.yml":             plain("known"),
		"notes/tack.yml":            "hello: world\n",
		".hidden/tack.yml":          plain("hidden"),
		"app/node_modules/tack.yml": plain("module"),
		"a/b/c/d/tack.yml":          plain("deep"),
		"a/b/c/d/e/tack.yml":        plain("too-deep"),
	}
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(dir, name), content)
	}
	if err := os.Symlink(filepath.Join(dir, "new"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	known := filepath.Join(t.TempDir(), "tack.yml")
	testutil.WriteFile(t, known, plain("known"))
	saveRecord(t, root, state.Record{ID: "1", Project: "known", Status: state.StatusSucceeded, Tag: "a", ConfigPath: known})
	saveRecord(t, root, state.Record{ID: "1", Project: "old", Status: state.StatusSucceeded, Tag: "b"})

	got := collect(t, root, dir)
	var names []string
	for name := range got {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"deep", "known", "new", "old"}) {
		t.Fatalf("projets : %v", names)
	}
	if p := got["new"]; p.Last != nil || p.LiveTag != "" || len(p.Problems) > 0 {
		t.Errorf("jamais déployé : %+v", p)
	}
	if got["old"].Dir() != filepath.Join(dir, "old") {
		t.Errorf("dossier non complété : %q", got["old"].Dir())
	}
	if p := got["known"]; p.ConfigPath != known || len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "the same name") {
		t.Errorf("homonyme non signalé : %+v", p)
	}
	if _, err := Collect(context.Background(), Sources{Root: root, ScanDir: filepath.Join(dir, "absent")}); err == nil {
		t.Error("un dossier absent doit être une erreur")
	}
}

func TestCollectCountsCommitsNotYetLive(t *testing.T) {
	root := t.TempDir()
	dir := testutil.GitRepo(t, map[string]string{"tack.yml": plain("shop")})
	path := filepath.Join(dir, "tack.yml")
	live := testutil.Git(t, dir, "rev-parse", "HEAD")
	saveRecord(t, root, state.Record{ID: "1", Project: "shop", Status: state.StatusSucceeded, SHA: live, Tag: live[:7], ConfigPath: path})
	testutil.Commit(t, dir, map[string]string{"a": "1"}, "premier")
	testutil.Commit(t, dir, map[string]string{"a": "2"}, "second | avec : ponctuation")

	p := collect(t, root, "")["shop"]
	if p.SourceErr != nil || p.AheadTotal != 2 || len(p.Ahead) != 2 || p.Ahead[0].Subject != "second | avec : ponctuation" {
		t.Errorf("commits : %+v, %v", p.Ahead, p.SourceErr)
	}
}

func TestCollectIncludesTheGivenConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tack.yml")
	testutil.WriteFile(t, path, plain("here"))
	list, err := Collect(context.Background(), Sources{Root: t.TempDir(), ConfigPaths: []string{path, "/nonexistent/tack.yml"}})
	if err != nil || len(list) != 1 || list[0].Name != "here" || list[0].Config == nil {
		t.Errorf("projets : %+v, %v", list, err)
	}
}

func TestMovedProjectKeepsItsHistory(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "app", "tack.yml"), plain("moved"))
	saveRecord(t, root, state.Record{ID: "1", Project: "moved", Status: state.StatusSucceeded, Tag: "a", ConfigPath: "/nonexistent/tack.yml"})
	p := collect(t, root, dir)["moved"]
	if p.Missing || p.LiveTag != "a" || p.Dir() != filepath.Join(dir, "app") || len(p.Problems) > 0 {
		t.Errorf("projet déplacé : %+v", p)
	}
}
