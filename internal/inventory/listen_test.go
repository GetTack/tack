//go:build unix

package inventory

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

func loaded(t *testing.T, yml string) *Project {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tack.yml")
	testutil.WriteFile(t, path, yml)
	cfg, _, err := config.Load(path, config.Options{SkipDocker: true})
	if err != nil {
		t.Fatal(err)
	}
	return &Project{Name: cfg.Name, Config: cfg}
}

func TestListenersComeFromDockerPorts(t *testing.T) {
	p := loaded(t, plain("shop"))
	list, err := docker.ParseComposePS([]byte(`{"Service":"api","Publishers":[
		{"URL":"0.0.0.0","PublishedPort":8080,"Protocol":"tcp"},{"URL":"::","PublishedPort":8080,"Protocol":"tcp"},
		{"URL":"","PublishedPort":0,"Protocol":"tcp"},{"URL":"127.0.0.1","PublishedPort":9090,"Protocol":"tcp"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	p.Containers = &Containers{List: list}
	want := []Listener{{"0.0.0.0:8080", "api"}, {"127.0.0.1:9090", "api"}}
	if got := p.Listeners(); !slices.Equal(got, want) {
		t.Errorf("Listeners() = %v, attendu %v", got, want)
	}
}

func TestCheckedAddressNeverShowsTheWholeURL(t *testing.T) {
	for url, want := range map[string]string{
		"http://127.0.0.1:8080/health":          "127.0.0.1:8080",
		"http://user:secret@example.com/?key=x": "example.com",
		"http://127.0.0.1:${TACK_TAG}/":         "",
	} {
		p := &Project{Config: &config.Project{Steps: []config.Step{{Check: &config.Check{HTTP: &config.HTTPCheck{URL: url}}}}}}
		if got := p.CheckedAddress(); got != want {
			t.Errorf("CheckedAddress(%s) = %q, attendu %q", url, got, want)
		}
	}
	if got := loaded(t, plain("shop")).CheckedAddress(); got != "" {
		t.Errorf("sans check : %q", got)
	}
}

func TestLivePortIsTheOneOfTheLiveVersion(t *testing.T) {
	step := func(check string) string {
		return "version: 1\nname: shop\nsteps: [{name: a, run: x, check: {" + check + "}}]\n"
	}
	release := "version: 1\nname: shop\nrelease: {ports: [3001, 3002], start: a, switch: b, stop: c, check: {tcp: {}}}\nsteps: [{uses: release}]\n"
	for _, tc := range []struct {
		yml, slot string
		want      int
	}{
		{release, "a", 3001},
		{release, "b", 3002},
		{step("tcp: {port: 8080}"), "", 8080},
		{step("http: {url: 'http://localhost:8081/health'}"), "", 8081},
		{step("http: {url: 'https://shop.example.com:8443/'}"), "", 0},
		{plain("shop"), "", 0},
	} {
		p := loaded(t, tc.yml)
		if p.LivePort() != 0 {
			t.Error("rien n'est en production")
		}
		p.SetRecords([]*state.Record{{ID: "1", Kind: state.KindDeploy, Status: state.StatusSucceeded, Tag: "a", Slot: tc.slot}})
		if got := p.LivePort(); got != tc.want {
			t.Errorf("LivePort() = %d, attendu %d\n%s", got, tc.want, tc.yml)
		}
	}
}
