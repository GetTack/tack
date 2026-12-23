package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/testutil"
)

// project écrit tack.yml (et les fichiers extra) dans un dossier temporaire
// et renvoie le chemin de tack.yml. Dans yml, $DIR vaut ce dossier.
func project(t *testing.T, yml string, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range extra {
		testutil.WriteFile(t, filepath.Join(dir, name), content)
	}
	path := filepath.Join(dir, "tack.yml")
	testutil.WriteFile(t, path, strings.ReplaceAll(yml, "$DIR", dir))
	return path
}

// envFile écrit un fichier de secrets en 0600 et renvoie son chemin.
func envFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secrets.env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustLoad(t *testing.T, path string) (*config.Project, []config.Issue) {
	t.Helper()
	p, warnings, err := config.Load(path, config.Options{})
	if err != nil {
		t.Fatalf("Load : %v", err)
	}
	return p, warnings
}

func TestLoadResolvesSpecExample(t *testing.T) {
	env := envFile(t, "DISCORD_WEBHOOK_URL=https://discord.example/api/webhooks/1/abcdef\n")
	path := project(t, `
version: 1
name: kalendoo
env_file: `+env+`
timeout: 30m
git:
  remote: origin
  branch: main
  pull: false
steps:
  - name: build
    run: docker compose build
    timeout: 10m
  - name: migrate
    run: docker compose run --rm api npm run migrate
    reversible: false
  - name: up
    run: docker compose up -d
    check:
      http:
        url: http://127.0.0.1:3000/health
        status: 200
      retries: 10
      interval: 3s
      start_period: 5s
    on_fail: rollback
  - name: cleanup
    run: docker image prune -f
    on_fail: continue
rollback:
  steps:
    - name: up-previous
      run: docker compose up -d --no-build
      check:
        http: { url: http://127.0.0.1:3000/health, status: 200 }
notify:
  on: [succeeded, failed, rolled_back, rollback_failed, aborted]
  channels:
    - type: discord
      url: ${DISCORD_WEBHOOK_URL}
history:
  keep: 20
`, nil)
	p, warnings := mustLoad(t, path)
	if len(warnings) != 0 {
		t.Errorf("avertissements inattendus : %v", warnings)
	}
	if p.Name != "kalendoo" || p.Timeout != 30*time.Minute || p.HistoryKeep != 20 || p.Dir != filepath.Dir(path) {
		t.Errorf("racine mal résolue : %+v", p)
	}
	if p.Env["DISCORD_WEBHOOK_URL"] == "" {
		t.Error("env_file non lu")
	}
	if len(p.Steps) != 4 || len(p.Rollback) != 1 {
		t.Fatalf("%d étapes et %d étapes de rollback, attendu 4 et 1", len(p.Steps), len(p.Rollback))
	}
	build, migrate, up, cleanup := p.Steps[0], p.Steps[1], p.Steps[2], p.Steps[3]
	if build.OnFail != config.OnFailAbort || build.Timeout != 10*time.Minute || !build.Reversible || build.Workdir != p.Dir {
		t.Errorf("build mal résolue : %+v", build)
	}
	if migrate.Reversible {
		t.Error("migrate devrait être non réversible")
	}
	if !up.Activates() || up.Check == nil || up.Check.HTTP == nil {
		t.Fatalf("up devrait être une étape d'activation avec un check http : %+v", up)
	}
	c := up.Check
	if c.Retries != 10 || c.Interval != 3*time.Second || c.StartPeriod != 5*time.Second || c.AttemptTimeout != 5*time.Second {
		t.Errorf("répétition du check mal résolue : %+v", c)
	}
	if c.HTTP.Method != "GET" || len(c.HTTP.Status) != 1 || c.HTTP.Status[0] != 200 {
		t.Errorf("check http mal résolu : %+v", c.HTTP)
	}
	if cleanup.OnFail != config.OnFailContinue {
		t.Errorf("cleanup : on_fail %q", cleanup.OnFail)
	}
	if len(p.Notify.Channels) != 1 || len(p.Notify.Channels[0].Events) != 5 {
		t.Errorf("notifications mal résolues : %+v", p.Notify)
	}
}

func TestLoadAppliesDefaults(t *testing.T) {
	path := project(t, `
version: 1
name: app
steps:
  - name: a
    run: "true"
    workdir: sub
    check:
      tcp: { port: 5432 }
  - name: b
    check:
      container: { name: db }
  - name: c
    check:
      command: { run: "true" }
notify:
  channels:
    - type: ntfy
      topic: t
`, nil)
	p, _, err := config.Load(path, config.Options{SkipDocker: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.Timeout != 30*time.Minute || p.Git.Remote != "origin" || p.Git.Branch != "main" || p.HistoryKeep != 20 {
		t.Errorf("valeurs par défaut de la racine : %+v", p)
	}
	if p.Steps[0].Workdir != filepath.Join(p.Dir, "sub") {
		t.Errorf("workdir relatif non résolu : %s", p.Steps[0].Workdir)
	}
	if p.Steps[0].Check.TCP.Host != "127.0.0.1" {
		t.Errorf("hôte tcp par défaut : %s", p.Steps[0].Check.TCP.Host)
	}
	if p.Steps[1].Check.Container.State != config.StateRunning {
		t.Errorf("état container par défaut : %s", p.Steps[1].Check.Container.State)
	}
	if p.Rollback != nil {
		t.Error("aucun rollback attendu sans bloc rollback ni compose")
	}
	ch := p.Notify.Channels[0]
	if ch.URL != "https://ntfy.sh" || strings.Join(ch.Events, ",") != strings.Join(config.DefaultEvents, ",") {
		t.Errorf("canal ntfy par défaut : %+v", ch)
	}
}

func TestLoadRejectsInvalidConfig(t *testing.T) {
	worldReadable := filepath.Join(t.TempDir(), "open.env")
	if err := os.WriteFile(worldReadable, []byte("A=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(worldReadable, 0o644); err != nil {
		t.Fatal(err)
	}
	const head = "version: 1\nname: app\n"
	cases := []struct {
		name, yml string
		// want est un extrait attendu d'une des issues formatées
		// (fichier:ligne: champ : message).
		want string
	}{
		{"clé inconnue à la racine", head + "steps: [{name: a, run: x}]\nfoo: 1\n", "tack.yml:4: clé inconnue « foo »"},
		{"clé inconnue dans une étape", head + "steps:\n  - name: a\n    comand: x\n", "tack.yml:5: clé inconnue « comand »"},
		{"clé inconnue dans un check", head + "steps:\n  - name: a\n    check:\n      http: {url: http://x, statut: 200}\n", "clé inconnue « statut »"},
		{"syntaxe YAML", head + "steps: [\n", "tack.yml:"},
		{"clé définie deux fois", head + "name: b\nsteps: [{name: a, run: x}]\n", "définie deux fois"},
		{"fichier vide", "", "fichier vide"},
		{"version absente", "name: app\nsteps: [{name: a, run: x}]\n", "version : requis"},
		{"version inconnue", "version: 2\nname: app\nsteps: [{name: a, run: x}]\n", "tack.yml:1: version : seule la valeur 1"},
		{"nom invalide", "version: 1\nname: App\nsteps: [{name: a, run: x}]\n", "tack.yml:2: name : « App » invalide"},
		{"nom trop court", "version: 1\nname: a\nsteps: [{name: a, run: x}]\n", "name : « a » invalide"},
		{"aucune étape", head + "steps: []\n", "steps : au moins une étape"},
		{"étape sans nom", head + "steps:\n  - run: x\n", "steps[0].name : requis"},
		{"nom d'étape invalide", head + "steps:\n  - name: Build\n    run: x\n", "steps[0].name : « Build » invalide"},
		{"étape vide", head + "steps:\n  - name: a\n", "steps[0] : étape vide"},
		{"noms dupliqués", head + "steps:\n  - {name: a, run: x}\n  - {name: a, run: y}\n", "tack.yml:5: steps[1].name : nom « a » déjà utilisé"},
		{"noms dupliqués avec le rollback", head + "steps:\n  - {name: a, run: x, on_fail: rollback}\nrollback:\n  steps:\n    - {name: a, run: y}\n", "rollback.steps[0].name : nom « a » déjà utilisé"},
		{"on_fail inconnu", head + "steps:\n  - name: a\n    run: x\n    on_fail: retry\n", "tack.yml:6: steps[0].on_fail : « retry » invalide"},
		{"rollback sans bloc rollback", head + "steps:\n  - name: a\n    run: x\n    on_fail: rollback\n", "steps[0].on_fail : on_fail: rollback demande un bloc rollback"},
		{"bloc rollback vide", head + "steps: [{name: a, run: x}]\nrollback:\n  steps: []\n", "rollback.steps : au moins une étape"},
		{"check sans type", head + "steps:\n  - name: a\n    check: {retries: 3}\n", "exactement un type de check est attendu parmi http, tcp, container, compose, command (trouvé : aucun)"},
		{"check à deux types", head + "steps:\n  - name: a\n    check:\n      tcp: {port: 1}\n      command: {run: x}\n", "(trouvé : tcp, command)"},
		{"retries nul", head + "steps:\n  - name: a\n    check:\n      tcp: {port: 1}\n      retries: 0\n", "steps[0].check.retries : doit valoir au moins 1"},
		{"url http absente", head + "steps:\n  - name: a\n    check:\n      http: {status: 200}\n", "steps[0].check.http.url : requis"},
		{"url http non http", head + "steps:\n  - name: a\n    check:\n      http: {url: ftp://x}\n", "check.http.url : URL invalide"},
		{"statut http invalide", head + "steps:\n  - name: a\n    check:\n      http: {url: http://x, status: [200, 99]}\n", "check.http.status[1] : statut HTTP 99 invalide"},
		{"statut http mal typé", head + "steps:\n  - name: a\n    check:\n      http: {url: http://x, status: ok}\n", "statut HTTP invalide « ok »"},
		{"méthode invalide", head + "steps:\n  - name: a\n    check:\n      http: {url: http://x, method: get}\n", "check.http.method : « get » invalide"},
		{"port tcp absent", head + "steps:\n  - name: a\n    check:\n      tcp: {host: db}\n", "check.tcp.port : requis"},
		{"état container inconnu", head + "steps:\n  - name: a\n    check:\n      container: {name: db, state: up}\n", "check.container.state : « up » invalide"},
		{"commande de check absente", head + "steps:\n  - name: a\n    check:\n      command: {}\n", "check.command.run : requis"},
		{"variable inconnue", head + "steps:\n  - name: a\n    check:\n      http: {url: \"http://x/${NOPE_TACK_TEST}\"}\n", "variable inconnue ${NOPE_TACK_TEST}"},
		{"accolade non fermée", head + "steps:\n  - name: a\n    check:\n      http: {url: \"http://x/${TACK_TAG\"}\n", "sans « } » fermante"},
		{"durée invalide", head + "timeout: 10 minutes\nsteps: [{name: a, run: x}]\n", "tack.yml:3: durée invalide « 10 minutes »"},
		{"durée négative", head + "steps:\n  - name: a\n    run: x\n    timeout: -1s\n", "durée invalide « -1s »"},
		{"raccourci inconnu", head + "steps:\n  - uses: compose/start\n", "steps[0].uses : raccourci « compose/start » inconnu"},
		{"raccourci sans section compose", head + "steps:\n  - uses: compose/build\n", "steps[0].uses : compose/build demande une section compose"},
		{"compose/rollback hors rollback", head + "compose: {services: [api]}\nsteps:\n  - uses: compose/rollback\n", "compose/rollback est réservé au bloc rollback"},
		{"compose/up dans le rollback", head + "compose: {services: [api]}\nsteps: [{uses: compose/up}]\nrollback:\n  steps:\n    - uses: compose/up\n", "rollback.steps[0].uses : compose/up est interdit dans le bloc rollback"},
		{"run avec uses", head + "compose: {services: [api]}\nsteps:\n  - uses: compose/build\n    run: make\n", "steps[0].run : interdit avec uses"},
		{"compose sans service", head + "compose: {services: []}\nsteps: [{uses: compose/build}]\n", "compose.services : au moins un service"},
		{"compose sans fichier", "version: 1\nname: app\ncompose: {services: [api], file: nope.yml}\nsteps: [{uses: compose/build}]\n", "compose.file : "},
		{"health inconnu", head + "compose: {services: [api], health: ready}\nsteps: [{uses: compose/build}]\n", "compose.health : « ready » invalide"},
		{"branche git en option", head + "git: {branch: --upload-pack=x}\nsteps: [{name: a, run: x}]\n", "git.branch : « --upload-pack=x » invalide"},
		{"history.keep nul", head + "history: {keep: 0}\nsteps: [{name: a, run: x}]\n", "history.keep : doit valoir au moins 1"},
		{"env_file relatif", head + "env_file: secrets.env\nsteps: [{name: a, run: x}]\n", "env_file : doit être un chemin absolu"},
		{"env_file absent", head + "env_file: /nonexistent/tack.env\nsteps: [{name: a, run: x}]\n", "env_file : /nonexistent/tack.env introuvable"},
		{"env_file lisible par tous", head + "env_file: " + worldReadable + "\nsteps: [{name: a, run: x}]\n", "lisible par tous : chmod 640"},
		{"type de canal inconnu", head + "steps: [{name: a, run: x}]\nnotify:\n  channels:\n    - type: email\n", "notify.channels[0].type : « email » inconnu"},
		{"canal sans url", head + "steps: [{name: a, run: x}]\nnotify:\n  channels:\n    - type: discord\n", "notify.channels[0].url : requis pour un canal discord"},
		{"champ hors type de canal", head + "steps: [{name: a, run: x}]\nnotify:\n  channels:\n    - {type: telegram, bot_token: b, chat_id: c, url: \"http://x\"}\n", "notify.channels[0].url : ne s'applique pas à un canal telegram"},
		{"événement inconnu", head + "steps: [{name: a, run: x}]\nnotify:\n  on: [done]\n  channels:\n    - {type: ntfy, topic: t}\n", "notify.on[0] : événement « done » inconnu"},
		{"notify sans canal", head + "steps: [{name: a, run: x}]\nnotify:\n  on: [failed]\n", "notify.channels : au moins un canal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := project(t, tc.yml, map[string]string{"compose.yml": "services: {}\n"})
			_, _, err := config.Load(path, config.Options{SkipDocker: true})
			var invalid *config.ValidationError
			if !errors.As(err, &invalid) {
				t.Fatalf("attendu une erreur de validation, obtenu %v", err)
			}
			msg := strings.ReplaceAll(invalid.Error(), filepath.Dir(path)+"/", "")
			if !strings.Contains(msg, tc.want) {
				t.Errorf("message sans « %s » :\n%s", tc.want, msg)
			}
		})
	}
}

func TestLoadWarnsAboutHardcodedSecrets(t *testing.T) {
	t.Setenv("TACK_TEST_HOOK", "https://hooks.example/abc")
	path := project(t, `
version: 1
name: app
steps: [{name: a, run: x}]
notify:
  channels:
    - type: discord
      url: https://discord.example/api/webhooks/1/abc
    - type: webhook
      url: ${TACK_TEST_HOOK}
      secret: s3cret
`, nil)
	_, warnings := mustLoad(t, path)
	var paths []string
	for _, w := range warnings {
		paths = append(paths, w.Path)
	}
	if strings.Join(paths, ",") != "notify.channels[0].url,notify.channels[1].secret" {
		t.Errorf("avertissements : %v", warnings)
	}
}

func TestLoadWarnsAboutEnvFileTrackedByGit(t *testing.T) {
	const yml = "version: 1\nname: app\nenv_file: $DIR/.env\nsteps: [{name: a, run: x}]\n"
	for _, ignored := range []bool{false, true} {
		files := map[string]string{"tack.yml": yml}
		if ignored {
			files[".gitignore"] = ".env\n"
		}
		dir := testutil.GitRepo(t, files)
		testutil.WriteFile(t, filepath.Join(dir, "tack.yml"), strings.ReplaceAll(yml, "$DIR", dir))
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("A=1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, warnings := mustLoad(t, filepath.Join(dir, "tack.yml"))
		warned := len(warnings) == 1 && warnings[0].Path == "env_file" && strings.Contains(warnings[0].Msg, ".gitignore")
		if warned == ignored {
			t.Errorf("env_file ignoré par Git = %v : avertissements %v", ignored, warnings)
		}
	}
}

func TestLoadWarnsThatRollbackOnFailIsIgnored(t *testing.T) {
	path := project(t, "version: 1\nname: app\nsteps: [{name: a, run: x}]\nrollback:\n  steps:\n    - {name: b, run: y, on_fail: continue}\n", nil)
	_, warnings := mustLoad(t, path)
	if len(warnings) != 1 || warnings[0].Path != "rollback.steps[0].on_fail" {
		t.Errorf("avertissements : %v", warnings)
	}
}

// composeDocker installe un faux docker dont « compose config » renvoie
// configJSON, et note la valeur de TACK_TAG reçue.
func composeDocker(t *testing.T, configJSON string) string {
	t.Helper()
	dir := testutil.FakeDocker(t, testutil.ComposeVersionCase+`
*" config --format json") echo "$TACK_TAG" > "$FAKE_DOCKER_DIR/tag"; cat "$FAKE_DOCKER_DIR/config.json" ;;`)
	testutil.WriteFile(t, filepath.Join(dir, "config.json"), configJSON)
	return dir
}

const composeYML = `
version: 1
name: app
compose:
  services: [api, worker]
steps:
  - uses: compose/build
  - uses: compose/up
    name: up
    timeout: 5m
  - uses: compose/prune
`

func TestComposeShortcutsExpand(t *testing.T) {
	docker := composeDocker(t, `{"services": {
		"api": {"image": "reg.example/app:__tack_tag_check__"},
		"worker": {"image": "reg.example/app:__tack_tag_check__"},
		"db": {"image": "postgres:16"}}}`)
	path := project(t, composeYML, map[string]string{"compose.yml": "services: {}\n"})
	p, _ := mustLoad(t, path)
	file := filepath.Join(p.Dir, "compose.yml")

	if got, _ := os.ReadFile(filepath.Join(docker, "tag")); strings.TrimSpace(string(got)) != "__tack_tag_check__" {
		t.Errorf("docker compose config doit recevoir TACK_TAG=__tack_tag_check__, reçu %q", got)
	}
	c := p.Compose
	if c.File != file || c.Health != config.StateRunning || c.HealthTimeout != 2*time.Minute || c.KeepImages != 5 {
		t.Errorf("section compose mal résolue : %+v", c)
	}
	if strings.Join(c.Repositories, ",") != "reg.example/app" {
		t.Errorf("dépôts d'images : %v (un seul dépôt partagé attendu)", c.Repositories)
	}
	build, up, prune := p.Steps[0], p.Steps[1], p.Steps[2]
	if build.Name != "compose-build" || build.Run != "docker compose -f "+file+" build api worker" || build.OnFail != config.OnFailAbort {
		t.Errorf("compose/build : %+v", build)
	}
	if up.Name != "up" || up.Timeout != 5*time.Minute || up.Run != "docker compose -f "+file+" up -d --no-build" || !up.Activates() {
		t.Errorf("compose/up : %+v", up)
	}
	if up.Check == nil || up.Check.Compose == nil || up.Check.Retries != 40 || up.Check.Compose.State != config.StateRunning ||
		strings.Join(up.Check.Compose.Services.Names, ",") != "api,worker" || up.Check.Compose.File != file {
		t.Errorf("check de compose/up : %+v", up.Check)
	}
	if prune.Name != "compose-prune" || prune.Run != "" || prune.OnFail != config.OnFailContinue {
		t.Errorf("compose/prune : %+v", prune)
	}
	if len(p.Rollback) != 1 || p.Rollback[0].Uses != config.UsesRollback || p.Rollback[0].Check == nil ||
		p.Rollback[0].Run != "docker compose -f "+file+" up -d --no-build" {
		t.Errorf("rollback par défaut : %+v", p.Rollback)
	}
}

func TestComposeRejectsUnversionedImages(t *testing.T) {
	composeDocker(t, `{"services": {
		"api": {"image": "app-api:latest"},
		"worker": {"image": "app-worker:__tack_tag_check__"}}}`)
	path := project(t, composeYML, map[string]string{"compose.yml": "services: {}\n"})
	_, _, err := config.Load(path, config.Options{})
	if err == nil || !strings.Contains(err.Error(), "compose.services[0] : l'image du service api (« app-api:latest ») n'a pas ${TACK_TAG}") {
		t.Errorf("erreur attendue sur le service non versionné, obtenu : %v", err)
	}
}

func TestComposeRejectsMissingServiceAndHealthcheck(t *testing.T) {
	composeDocker(t, `{"services": {
		"api": {"image": "app:__tack_tag_check__", "healthcheck": {"test": ["NONE"]}}}}`)
	path := project(t, strings.Replace(composeYML, "services: [api, worker]", "services: [api, worker]\n  health: healthy", 1),
		map[string]string{"compose.yml": "services: {}\n"})
	_, _, err := config.Load(path, config.Options{})
	if err == nil || !strings.Contains(err.Error(), "le service api n'a pas de healthcheck") ||
		!strings.Contains(err.Error(), "service « worker » absent de compose.yml") {
		t.Errorf("erreurs attendues sur healthcheck et service absent, obtenu : %v", err)
	}
}

func TestDockerChecksRequireComposeV2(t *testing.T) {
	yml := "version: 1\nname: app\nsteps:\n  - name: a\n    check:\n      container: {name: db}\n"
	t.Run("docker absent", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, _, err := config.Load(project(t, yml, nil), config.Options{})
		if err == nil || !strings.Contains(err.Error(), "steps[0].check : docker compose v2 introuvable") {
			t.Errorf("obtenu : %v", err)
		}
	})
	t.Run("compose v1", func(t *testing.T) {
		testutil.FakeDocker(t, `"compose version --short") echo 1.29.2 ;;`)
		_, _, err := config.Load(project(t, yml, nil), config.Options{})
		if err == nil || !strings.Contains(err.Error(), "la version 2 ou plus est requise") {
			t.Errorf("obtenu : %v", err)
		}
	})
	t.Run("ignoré avec SkipDocker", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if _, _, err := config.Load(project(t, yml, nil), config.Options{SkipDocker: true}); err != nil {
			t.Errorf("obtenu : %v", err)
		}
	})
}

func TestLoadReportsMissingFile(t *testing.T) {
	_, _, err := config.Load(filepath.Join(t.TempDir(), "tack.yml"), config.Options{})
	if err == nil || !strings.Contains(err.Error(), "tack init") {
		t.Errorf("obtenu : %v", err)
	}
}

func TestInterpolate(t *testing.T) {
	lookup := func(name string) (string, bool) {
		v, ok := map[string]string{"X": "1", "EMPTY": ""}[name]
		return v, ok
	}
	cases := []struct{ in, want, err string }{
		{in: "plain", want: "plain"},
		{in: "a${X}b", want: "a1b"},
		{in: "${EMPTY}", want: ""},
		{in: "$$", want: "$"},
		{in: "$${X}", want: "${X}"},
		{in: "$$$${X}", want: "$${X}"},
		{in: "$X et 100$", want: "$X et 100$"},
		{in: "${NOPE}", err: "variable inconnue ${NOPE}"},
		{in: "${X", err: "sans « } » fermante"},
		{in: "${1X}", err: "nom de variable invalide"},
	}
	for _, tc := range cases {
		got, err := config.Interpolate(tc.in, lookup)
		switch {
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("Interpolate(%q) : erreur %v, attendu « %s »", tc.in, err, tc.err)
		case tc.err == "" && (err != nil || got != tc.want):
			t.Errorf("Interpolate(%q) = %q, %v ; attendu %q", tc.in, got, err, tc.want)
		}
	}
	var unknown *config.UnknownVarError
	if _, err := config.Interpolate("${NOPE}", lookup); !errors.As(err, &unknown) || unknown.Name != "NOPE" {
		t.Errorf("UnknownVarError attendu, obtenu %v", err)
	}
	names, err := config.VarNames("${A} $$ ${B}")
	if err != nil || strings.Join(names, ",") != "A,B" {
		t.Errorf("VarNames = %v, %v", names, err)
	}
}

func TestParseEnvFile(t *testing.T) {
	env, err := config.ParseEnvFile(strings.NewReader(`
# commentaire
PLAIN=value with spaces
export EXPORTED=1
EQUALS=a=b
EMPTY=
DOUBLE="ligne\nsuivante \"cité\" \\ $HOME"
SINGLE='littéral \n $HOME'
COMMENTED="x" # commentaire
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"PLAIN": "value with spaces", "EXPORTED": "1", "EQUALS": "a=b", "EMPTY": "",
		"DOUBLE": "ligne\nsuivante \"cité\" \\ $HOME", "SINGLE": `littéral \n $HOME`, "COMMENTED": "x",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, attendu %q", k, env[k], v)
		}
	}
	if len(env) != len(want) {
		t.Errorf("variables lues : %v", env)
	}
	for in, msg := range map[string]string{
		"A=1\nnoequals\n":  "ligne 2 : « = » manquant",
		"1A=x\n":           "ligne 1 : nom de variable invalide",
		"A=\"unclosed\n":   "ligne 1 : guillemet fermant",
		"A=\"x\" trailing": "texte inattendu après le guillemet",
	} {
		if _, err := config.ParseEnvFile(strings.NewReader(in)); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("ParseEnvFile(%q) : erreur %v, attendu « %s »", in, err, msg)
		}
	}
}
