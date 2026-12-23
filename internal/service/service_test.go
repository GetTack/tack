package service

import (
	"strings"
	"testing"
)

func TestUnitProtectsPathsAndOnlyAllowsRootForRoot(t *testing.T) {
	f := Follow{Project: "shop", Executable: "/usr/local/bin/tack", ConfigPath: `/srv/my "$shop" 100%/tack.yml`, Account: "deployer"}
	unit, err := f.unit()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`ExecStart="/usr/local/bin/tack" follow --autodeploy -f "/srv/my \"$$shop\" 100%%/tack.yml"` + "\n",
		"User=deployer\n", "KillMode=process\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("absent : %s\n%s", want, unit)
		}
	}
	if strings.Contains(unit, "--allow-root") || strings.Contains(unit, "Environment") {
		t.Errorf("unité :\n%s", unit)
	}

	f.Account, f.StateDir = "root", "/data/tack"
	if unit, _ = f.unit(); !strings.Contains(unit, " --allow-root\n") || !strings.Contains(unit, `Environment="TACK_STATE_DIR=/data/tack"`) {
		t.Errorf("unité de root :\n%s", unit)
	}
	f.ConfigPath = "/srv/a\nExecStartPre=/bin/evil"
	if _, err = f.unit(); err == nil {
		t.Error("un retour à la ligne doit être refusé")
	}
}
