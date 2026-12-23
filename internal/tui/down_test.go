//go:build unix

package tui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

func TestStopProject(t *testing.T) {
	f := open(t, "")
	f.press("x")
	f.expect("tack › shop › stop", "Stop shop?", "stop-a", "stop-b", "./stop")
	f.press("esc")
	if len(f.runs) != 0 {
		t.Fatal("Échap ne doit rien lancer")
	}
	f.press("x", "enter")
	f.finish()
	if got := f.called(); !strings.HasPrefix(got, "down --yes -f ") {
		t.Errorf("commande : %s", got)
	}

	live := f.current().LiveTag
	now := time.Now()
	f.save(&state.Record{
		ID: "20260104-000000-" + live, Project: "shop", Kind: state.KindDown, Status: state.StatusSucceeded, Tag: live, PreviousTag: live,
		ConfigPath: f.current().ConfigPath, StartedAt: now, FinishedAt: &now,
	})
	f.reload()
	f.show(screenHome)
	f.expect("Project stopped a few seconds ago", "○ "+live+"  stopped")
	f.press("x")
	if f.screen != screenHome {
		t.Error("un projet arrêté ne s'arrête pas deux fois")
	}
	f.current().Containers = &inventory.Containers{Total: 1, List: []docker.Container{{Name: "api-1", Service: "api", State: "exited"}}}
	f.measured["shop"] = []docker.Usage{{Name: "api-1", CPU: 42}}
	f.show(screenProject)
	f.expect("stopped a few seconds ago", "api")
	if strings.Contains(text(f.draw()), "42.0%") {
		t.Error("un conteneur arrêté n'a pas de charge")
	}
	f.press("r")
	f.expect("live: nothing", live)
	f.follow("20260104-000000-" + live)
	f.expect("project stopped")
}

func TestStopNeedsInstructions(t *testing.T) {
	f := open(t, "")
	testutil.WriteFile(t, filepath.Join(f.current().Dir(), "tack.yml"), "version: 1\nname: shop\nsteps: [{name: a, run: b}]\n")
	f.reload()
	f.press("x")
	f.expect("tack.yml does not say how to stop")
	f.press("enter")
	if len(f.runs) != 0 {
		t.Error("rien ne doit être lancé")
	}
}

func TestListeningAddress(t *testing.T) {
	f := open(t, "")
	f.expect("listening on 127.0.0.1:3000 (door), this server only")

	path := filepath.Join(f.current().Dir(), "tack.yml")
	testutil.WriteFile(t, path, "version: 1\nname: shop\nsteps: [{name: a, run: b, check: {tcp: {port: 8080}}}]\n")
	f.reload()
	f.expect("tested on 127.0.0.1:8080, the check address")
	f.current().Containers = &inventory.Containers{List: []docker.Container{{Service: "api", Publishers: []docker.Publisher{{URL: "0.0.0.0", PublishedPort: 80}}}}}
	f.expect("listening on 0.0.0.0:80 (api), all networks")

	testutil.WriteFile(t, path, "version: 1\nname: shop\nsteps: [{name: a, run: b}]\n")
	f.reload()
	f.show(screenProject)
	f.expect("unknown port")
}
