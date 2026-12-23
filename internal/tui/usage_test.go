//go:build unix

package tui

import (
	"errors"
	"testing"

	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/testutil"
)

func TestUsageOfAnAppWithoutContainers(t *testing.T) {
	f := open(t, "")
	f.view = viewUsage
	f.expect("first measurement")
	f.Update(usageMsg{project: "shop", usages: []docker.Usage{{Name: "node", CPU: 12.5, Memory: 84 << 20}}})
	f.expect("node", "running", "12.5%", "84 MB", "CPU", "█")

	// Une ancienne mesure ne doit pas passer pour l'état actuel.
	f.Update(usageMsg{project: "shop", err: errors.New("nothing listens on port 3001")})
	f.expect("nothing listens on port 3001")

	testutil.WriteFile(t, f.current().ConfigPath, "version: 1\nname: shop\nsteps: [{name: a, run: b}]\n")
	f.reload()
	f.expect("no container or local port to measure", "tack does not know where this app listens")
}

func TestMeasureFindsTheContainerThatPublishesThePort(t *testing.T) {
	testutil.FakeDocker(t, `"ps --filter publish=3001/tcp --format {{.Names}}") echo shop-a ;;
"stats --no-stream --format {{json .}} shop-a") echo '{"Name":"shop-a","CPUPerc":"1.5%","MemUsage":"10MiB / 1GiB"}' ;;`)
	got, err := measure(t.Context(), nil, 3001)
	if err != nil || len(got) != 1 || got[0].Name != "shop-a" || got[0].Memory != 10<<20 {
		t.Errorf("mesure : %+v, %v", got, err)
	}
}
