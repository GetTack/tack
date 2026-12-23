//go:build unix

package config_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/config"
)

const validRelease = `version: 1
name: app
steps:
  - name: build
    run: make
  - uses: release
release:
  ports: [3001, 3002]
  door: { listen: "0.0.0.0:3000", protocols: [tcp, udp] }
  start: ./start.sh
  stop: ./stop.sh
  check: { tcp: {} }
`

func TestReleaseExpandsIntoSteps(t *testing.T) {
	p, _ := mustLoad(t, project(t, validRelease, nil))
	var got []string
	for _, s := range p.Steps {
		got = append(got, s.Name+":"+s.OnFail)
	}
	if want := "build:abort trial:abort switch:rollback watch:rollback stop-old:continue"; strings.Join(got, " ") != want {
		t.Errorf("étapes : %v", got)
	}
	if len(p.Rollback) != 1 || p.Rollback[0].Uses != config.ReleaseSwitchBack {
		t.Errorf("rollback : %+v", p.Rollback)
	}
	if p.Release.Watch != 30*time.Second || p.Release.WatchFailures != 3 || p.Release.Ports["b"] != 3002 {
		t.Errorf("release : %+v", p.Release)
	}
}

func TestReleaseRejectsInvalidConfig(t *testing.T) {
	for name, c := range map[string]struct{ old, new, want string }{
		"sans check":               {"  check: { tcp: {} }\n", "", "release.check"},
		"zéro échec toléré":        {"  check:", "  watch_failures: 0\n  check:", "at least 1"},
		"sans bascule":             {"  door: { listen: \"0.0.0.0:3000\", protocols: [tcp, udp] }\n", "", "door or switch"},
		"door et switch":           {"  start:", "  switch: ./s.sh\n  start:", "not allowed with door"},
		"un seul port":             {"[3001, 3002]", "[3001]", "two different ports"},
		"ports égaux":              {"[3001, 3002]", "[3001, 3001]", "two different ports"},
		"port de la porte repris":  {"0.0.0.0:3000", "0.0.0.0:3001", "already used by a slot"},
		"adresse sans port":        {"0.0.0.0:3000", "0.0.0.0", "host:port"},
		"protocole inconnu":        {"[tcp, udp]", "[http]", "tcp or udp"},
		"check compose":            {"{ tcp: {} }", "{ compose: {} }", "not available"},
		"release non utilisée":     {"  - uses: release\n", "", "unused section"},
		"release deux fois":        {"  - uses: release\n", "  - uses: release\n  - uses: release\n", "only be used once"},
		"option sur uses: release": {"  - uses: release\n", "  - uses: release\n    on_fail: abort\n", "only timeout"},
		"étape bloquante après":    {"release:\n", "  - name: after\n    run: x\nrelease:\n", "must be continue"},
		"autre activation":         {"    run: make\n", "    run: make\n    on_fail: rollback\n", "no other step"},
		"bloc rollback":            {"release:\n", "rollback:\n  steps:\n    - name: back\n      run: x\nrelease:\n", "not allowed with release"},
	} {
		t.Run(name, func(t *testing.T) {
			yml := strings.Replace(validRelease, c.old, c.new, 1)
			if yml == validRelease {
				t.Fatal("la configuration n'a pas été modifiée")
			}
			_, _, err := config.Load(project(t, yml, nil), config.Options{})
			var invalid *config.ValidationError
			if !errors.As(err, &invalid) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("erreur : %v, attendu « %s »", err, c.want)
			}
		})
	}
}

// ${TACK_PORT} n'a de valeur que dans les checks de la section release.
func TestSlotVariablesAreLimitedToRelease(t *testing.T) {
	yml := strings.Replace(validRelease, "    run: make\n", "    run: make\n    check: { http: { url: \"http://127.0.0.1:${TACK_PORT}\" } }\n", 1)
	if _, _, err := config.Load(project(t, yml, nil), config.Options{}); err == nil || !strings.Contains(err.Error(), "TACK_PORT") {
		t.Errorf("erreur : %v", err)
	}
}
