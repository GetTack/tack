//go:build unix

package inventory

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/docker"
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
