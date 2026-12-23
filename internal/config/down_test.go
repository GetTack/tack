//go:build unix

package config_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gettack/tack/internal/config"
)

const stepsOnly = "version: 1\nname: app\nsteps: [{name: up, run: ./up}]\n"

func TestDownSteps(t *testing.T) {
	names := func(p *config.Project) string {
		var got []string
		for _, s := range p.Down {
			got = append(got, s.Name)
		}
		return strings.Join(got, " ")
	}
	p, _ := mustLoad(t, project(t, stepsOnly, nil))
	if p.Down != nil {
		t.Errorf("sans rien pour l'arrêter : %s", names(p))
	}
	p, _ = mustLoad(t, project(t, stepsOnly+"down: {steps: [{name: stop, run: ./stop}]}\n", nil))
	if names(p) != "stop" {
		t.Errorf("bloc down : %s", names(p))
	}
	p, _ = mustLoad(t, project(t, validRelease, nil))
	if names(p) != "stop-a stop-b" {
		t.Errorf("release : %s", names(p))
	}
	composeDocker(t, `{"services":{"api":{"image":"app:__tack_tag_check__"}}}`)
	path := project(t, "version: 1\nname: app\ncompose: {services: [api]}\nsteps: [{uses: compose/up}]\n", map[string]string{"compose.yml": "services: {}\n"})
	p, _ = mustLoad(t, path)
	if names(p) != "compose-stop" || p.Down[0].Run != "docker compose -f "+filepath.Join(p.Dir, "compose.yml")+" stop" {
		t.Errorf("compose : %+v", p.Down)
	}
}

func TestDownRejectsInvalidConfig(t *testing.T) {
	for name, c := range map[string]struct{ yml, want string }{
		"avec release":           {validRelease + "down: {steps: [{name: x, run: x}]}\n", "not allowed with release"},
		"retour en arrière":      {stepsOnly + "down: {steps: [{name: x, run: x, on_fail: rollback}]}\n", "makes no sense"},
		"sans étape":             {stepsOnly + "down: {steps: []}\n", "at least one step"},
		"nom déjà pris":          {stepsOnly + "down: {steps: [{name: up, run: x}]}\n", "already used"},
		"compose/stop hors down": {"version: 1\nname: app\nsteps: [{uses: compose/stop}]\n", "reserved for the down block"},
		"compose/up dans down":   {stepsOnly + "down: {steps: [{uses: compose/up}]}\n", "not allowed in the down block"},
		"ancien modèle":          {"version: 1\nname: app\nsteps: [{name: up, run: A_REMPLACER}]\n", "template command"},
		"commande du modèle":     {"version: 1\nname: app\nsteps: [{name: up, run: REPLACE_ME}]\n", "template command"},
		"arrêt laissé tel quel":  {stepsOnly + "down: {steps: [{name: x, run: A_REMPLACER}]}\n", "template command"},
	} {
		_, _, err := config.Load(project(t, c.yml, nil), config.Options{SkipDocker: true})
		var invalid *config.ValidationError
		if !errors.As(err, &invalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s : %v, attendu « %s »", name, err, c.want)
		}
	}
}
