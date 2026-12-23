//go:build unix

package docker_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/testutil"
)

const (
	webJSON    = `{"Name":"app-web-1","Service":"web","State":"running","Health":"healthy","Image":"registry/app:a1b2c3d"}`
	workerJSON = `{"Name":"app-worker-1","Service":"worker","State":"exited","Health":""}`
)

var psContainers = []docker.Container{
	{Name: "app-web-1", Service: "web", State: "running", Health: "healthy"},
	{Name: "app-worker-1", Service: "worker", State: "exited"},
}

func assertCalls(t *testing.T, fake string, want ...string) {
	t.Helper()
	if got := testutil.DockerCalls(t, fake); !reflect.DeepEqual(got, want) {
		t.Errorf("appels à docker = %q, attendu %q", got, want)
	}
}

func readFakeFile(t *testing.T, fake, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fake, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestParseComposePSAcceptsJSONArray(t *testing.T) {
	got, err := docker.ParseComposePS([]byte("[" + webJSON + "," + workerJSON + "]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, psContainers) {
		t.Errorf("ParseComposePS() = %+v, attendu %+v", got, psContainers)
	}
}

func TestParseComposePSAcceptsOneObjectPerLine(t *testing.T) {
	got, err := docker.ParseComposePS([]byte(webJSON + "\n" + workerJSON + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, psContainers) {
		t.Errorf("ParseComposePS() = %+v, attendu %+v", got, psContainers)
	}
}

func TestParseComposePSAcceptsEmptyOutput(t *testing.T) {
	for _, out := range []string{"", " \n\t\n"} {
		got, err := docker.ParseComposePS([]byte(out))
		if err != nil || len(got) != 0 {
			t.Errorf("ParseComposePS(%q) = %+v, %v, attendu aucun conteneur sans erreur", out, got, err)
		}
	}
}

func TestParseComposePSRejectsInvalidJSON(t *testing.T) {
	for _, out := range []string{`[{"Name":`, webJSON + "\nnot json\n", "Error: no such service"} {
		if got, err := docker.ParseComposePS([]byte(out)); err == nil {
			t.Errorf("ParseComposePS(%q) = %+v, attendu une erreur", out, got)
		}
	}
}

func TestHasHealthcheck(t *testing.T) {
	tests := []struct {
		name    string
		service docker.ComposeService
		want    bool
	}{
		{"absent", docker.ComposeService{Image: "app"}, false},
		{"disabled", docker.ComposeService{Healthcheck: &docker.Healthcheck{Disable: true, Test: []string{"CMD", "true"}}}, false},
		{"test NONE", docker.ComposeService{Healthcheck: &docker.Healthcheck{Test: []string{"NONE"}}}, false},
		{"command", docker.ComposeService{Healthcheck: &docker.Healthcheck{Test: []string{"CMD-SHELL", "curl -f http://localhost"}}}, true},
	}
	for _, tt := range tests {
		if got := tt.service.HasHealthcheck(); got != tt.want {
			t.Errorf("%s : HasHealthcheck() = %v, attendu %v", tt.name, got, tt.want)
		}
	}
}

func TestCheckComposeAcceptsVersion2OrLater(t *testing.T) {
	for _, version := range []string{"2.29.1", "v2.20.0", "5.3.0"} {
		t.Run(version, func(t *testing.T) {
			fake := testutil.FakeDocker(t, `"compose version --short") echo `+version+` ;;`)
			if err := docker.CheckCompose(t.Context()); err != nil {
				t.Errorf("CheckCompose() = %v, attendu nil", err)
			}
			assertCalls(t, fake, "compose version --short")
		})
	}
}

func TestCheckComposeRejectsComposeV1(t *testing.T) {
	testutil.FakeDocker(t, `"compose version --short") echo 1.29.2 ;;`)
	err := docker.CheckCompose(t.Context())
	if err == nil || !strings.Contains(err.Error(), "1.29.2") {
		t.Errorf("CheckCompose() = %v, attendu une erreur citant la version 1.29.2", err)
	}
}

func TestCheckComposeExplainsMissingCompose(t *testing.T) {
	testutil.FakeDocker(t, `"compose version --short") echo "docker: 'compose' is not a docker command." >&2; exit 1 ;;`)
	err := docker.CheckCompose(t.Context())
	if err == nil || !strings.Contains(err.Error(), "Compose") || !strings.Contains(err.Error(), "'compose' is not a docker command.") {
		t.Errorf("CheckCompose() = %v, attendu une erreur explicite citant la sortie de docker", err)
	}
}

func TestComposeConfigRunsInDirWithEnvAndParsesServices(t *testing.T) {
	fake := testutil.FakeDocker(t, `*" config --format json")
	pwd -P > "$FAKE_DOCKER_DIR/pwd"
	echo "$APP_IMAGE" > "$FAKE_DOCKER_DIR/env"
	echo '{"name":"app","services":{"web":{"image":"registry/app:a1b2c3d","healthcheck":{"test":["CMD","true"],"interval":"5s"}},"worker":{"image":"registry/worker"}}}' ;;`)
	dir := t.TempDir()

	p, err := docker.ComposeConfig(t.Context(), dir, "compose.prod.yml", []string{"APP_IMAGE=registry/app:a1b2c3d"})
	if err != nil {
		t.Fatal(err)
	}
	assertCalls(t, fake, "compose -f compose.prod.yml config --format json")
	wantDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFakeFile(t, fake, "pwd"); got != wantDir {
		t.Errorf("docker lancé dans %s, attendu %s", got, wantDir)
	}
	if got := readFakeFile(t, fake, "env"); got != "registry/app:a1b2c3d" {
		t.Errorf("APP_IMAGE vu par docker = %q, attendu registry/app:a1b2c3d", got)
	}
	web, worker := p.Services["web"], p.Services["worker"]
	if len(p.Services) != 2 || web.Image != "registry/app:a1b2c3d" || !web.HasHealthcheck() || worker.Image != "registry/worker" || worker.HasHealthcheck() {
		t.Errorf("ComposeConfig() = %+v", p)
	}
}

func TestComposeConfigRejectsUnreadableOutput(t *testing.T) {
	testutil.FakeDocker(t, `*" config --format json") echo 'services: {}' ;;`)
	if p, err := docker.ComposeConfig(t.Context(), t.TempDir(), "compose.yml", nil); err == nil {
		t.Errorf("ComposeConfig() = %+v, attendu une erreur", p)
	}
}

func TestComposeServicesListsServices(t *testing.T) {
	fake := testutil.FakeDocker(t, `*" config --services") printf 'web\nworker\n' ;;`)
	got, err := docker.ComposeServices(t.Context(), t.TempDir(), "compose.yml", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"web", "worker"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ComposeServices() = %q, attendu %q", got, want)
	}
	assertCalls(t, fake, "compose -f compose.yml config --services")
}

func TestComposePSListsContainersOfGivenServices(t *testing.T) {
	fake := testutil.FakeDocker(t, `*" ps -a --format json"*) printf '%s\n' '`+webJSON+`' '`+workerJSON+`' ;;`)
	dir := t.TempDir()

	got, err := docker.ComposePS(t.Context(), dir, "compose.yml", nil, []string{"web", "worker"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, psContainers) {
		t.Errorf("ComposePS() = %+v, attendu %+v", got, psContainers)
	}
	if _, err := docker.ComposePS(t.Context(), dir, "compose.yml", nil, nil); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, fake,
		"compose -f compose.yml ps -a --format json web worker",
		"compose -f compose.yml ps -a --format json",
	)
}

func TestInspectContainerReadsStateAndHealth(t *testing.T) {
	fake := testutil.FakeDocker(t, `"inspect --type container --format {{json .State}} app-web-1") echo '{"Status":"running","Health":{"Status":"healthy","FailingStreak":0}}' ;;
"inspect --type container --format {{json .State}} app-worker-1") echo '{"Status":"exited","ExitCode":1}' ;;`)

	web, err := docker.InspectContainer(t.Context(), nil, "app-web-1")
	if err != nil {
		t.Fatal(err)
	}
	if web.Status != "running" || web.HealthStatus() != "healthy" {
		t.Errorf("app-web-1 : état %q, santé %q, attendu running, healthy", web.Status, web.HealthStatus())
	}
	worker, err := docker.InspectContainer(t.Context(), nil, "app-worker-1")
	if err != nil {
		t.Fatal(err)
	}
	if worker.Status != "exited" || worker.HealthStatus() != "" {
		t.Errorf("app-worker-1 : état %q, santé %q, attendu exited sans healthcheck", worker.Status, worker.HealthStatus())
	}
	assertCalls(t, fake,
		"inspect --type container --format {{json .State}} app-web-1",
		"inspect --type container --format {{json .State}} app-worker-1",
	)
}

func TestImageTagsIgnoresUntaggedImages(t *testing.T) {
	fake := testutil.FakeDocker(t, `"image ls --format {{.Tag}} registry/app") printf 'b2c3d4e\n<none>\na1b2c3d\n' ;;`)
	got, err := docker.ImageTags(t.Context(), nil, "registry/app")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"b2c3d4e", "a1b2c3d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ImageTags() = %q, attendu %q", got, want)
	}
	assertCalls(t, fake, "image ls --format {{.Tag}} registry/app")
}

func TestRemoveImageRemovesGivenReference(t *testing.T) {
	fake := testutil.FakeDocker(t, "")
	if err := docker.RemoveImage(t.Context(), nil, "registry/app:a1b2c3d"); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, fake, "image rm registry/app:a1b2c3d")
}

func TestFailedDockerCommandReportsLastStderrLine(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	calls := []struct {
		name string
		call func() error
	}{
		{"CheckCompose", func() error { return docker.CheckCompose(ctx) }},
		{"ComposeConfig", func() error { _, err := docker.ComposeConfig(ctx, dir, "compose.yml", nil); return err }},
		{"ComposeServices", func() error { _, err := docker.ComposeServices(ctx, dir, "compose.yml", nil); return err }},
		{"ComposePS", func() error { _, err := docker.ComposePS(ctx, dir, "compose.yml", nil, nil); return err }},
		{"InspectContainer", func() error { _, err := docker.InspectContainer(ctx, nil, "app-web-1"); return err }},
		{"ImageTags", func() error { _, err := docker.ImageTags(ctx, nil, "registry/app"); return err }},
		{"RemoveImage", func() error { return docker.RemoveImage(ctx, nil, "registry/app:a1b2c3d") }},
	}
	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			testutil.FakeDocker(t, `*) echo "WARNING: first line" >&2; echo "Error response from daemon: boom" >&2; exit 1 ;;`)
			err := c.call()
			if err == nil || !strings.Contains(err.Error(), "Error response from daemon: boom") {
				t.Errorf("erreur = %v, attendu la dernière ligne de stderr", err)
			}
		})
	}
}

func TestParseStats(t *testing.T) {
	got, err := docker.ParseStats([]byte(`{"Name":"api","CPUPerc":"112.50%","MemUsage":"184.5MiB / 7.6GiB"}
{"Name":"gone","CPUPerc":"--","MemUsage":"-- / --"}
{"Name":"db","CPUPerc":"0.00%","MemUsage":"2GiB / 7.6GiB"}
`))
	want := []docker.Usage{{Name: "api", CPU: 112.5, Memory: 193462272}, {Name: "db", Memory: 2 << 30}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("parseStats() = %+v, %v", got, err)
	}
	if _, err := docker.ParseStats([]byte("oups")); err == nil {
		t.Error("une sortie illisible doit être une erreur")
	}
}
