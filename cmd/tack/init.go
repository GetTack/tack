package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/engine"
)

var composeFiles = []string{"compose.yml", "compose.yaml", "docker-compose.yml", "docker-compose.yaml"}

const genericTemplate = `# Déploiement de {{.Name}} par tack : https://github.com/gettack/tack
version: 1
name: {{.Name}}
# Secrets CLE=valeur, hors du dépôt, non lisibles par tous (chmod 640) :
# env_file: /etc/tack/{{.Name}}.env
timeout: 30m

git:
  remote: origin
  branch: main
  pull: false # true : fetch + merge --ff-only avant chaque déploiement

steps:
  # Remplacez chaque A_REMPLACER par votre commande : d'ici là, tack ne déploie rien.
  # TACK_TAG vaut le SHA court du commit (la date sans Git) : c'est lui qui doit
  # identifier la version installée (image, dossier…).
  - name: build
    run: A_REMPLACER # ex. docker build -t {{.Name}}:${TACK_TAG} .

  - name: start
    run: A_REMPLACER # ex. ./deploy/start.sh ${TACK_TAG}
    check:
      http:
        url: http://127.0.0.1:8080/health # l'adresse où votre appli répond
        status: 200
      retries: 10
      interval: 3s
    # Étape d'activation : en cas d'échec ou d'interruption, tack exécute
    # le bloc rollback pour revenir à la version précédente.
    on_fail: rollback

rollback:
  steps:
    # Pendant un rollback, TACK_TAG vaut la version à restaurer.
    - name: start-previous
      run: A_REMPLACER # ex. ./deploy/start.sh ${TACK_TAG}

# Ce que lance tack down pour tout arrêter.
down:
  steps:
    - name: stop
      run: A_REMPLACER # ex. systemctl stop {{.Name}}

history:
  keep: 20
`

const composeTemplate = `# Déploiement de {{.Name}} par tack : https://github.com/gettack/tack
version: 1
name: {{.Name}}
# Secrets CLE=valeur, hors du dépôt, non lisibles par tous (chmod 640) :
# env_file: /etc/tack/{{.Name}}.env
timeout: 30m

compose:
  file: {{.ComposeFile}}
  # Services dont l'image est taguée par TACK_TAG dans {{.ComposeFile}}, par exemple :
  #   image: {{.Name}}-api:${TACK_TAG:-dev}
  # Sans ce tag, le rollback est impossible : tack validate le refuse.
  services: [{{.Services}}]
  health: running # healthy si ces services déclarent un healthcheck
  keep_images: 5 # versions gardées sur disque pour un rollback sans rebuild

steps:
  - uses: compose/build
  # Une migration doit rester compatible avec la version précédente :
  # le rollback ne l'annule pas.
  # - name: migrate
  #   run: docker compose run --rm api npm run migrate
  #   reversible: false
  - uses: compose/up # étape d'activation : rollback automatique en cas d'échec
  - uses: compose/prune
# Pas de bloc rollback ni down : compose/rollback et compose/stop sont utilisés par défaut.

history:
  keep: 20
`

var invalidNameChars = regexp.MustCompile(`[^a-z0-9-]+`)

// projectName dérive un nom de projet valide du nom du dossier.
func projectName(dir string) string {
	name := invalidNameChars.ReplaceAllString(strings.ToLower(filepath.Base(dir)), "-")
	name = strings.Trim(name, "-")
	if len(name) > 40 {
		name = strings.TrimRight(name[:40], "-")
	}
	if len(name) < 2 {
		return "app"
	}
	return name
}

func cmdInit(args []string, stdout, stderr io.Writer) int {
	f := newFlags("init")
	if _, code, ok := f.parse(args, 0, stdout, stderr); !ok {
		return code
	}
	path, err := filepath.Abs(f.file)
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitFailed
	}
	if _, err := os.Stat(path); err == nil {
		fmt.Fprintf(stdout, "✗ %s existe déjà : supprimez-le ou modifiez-le\n", f.file)
		return engine.ExitFailed
	}
	dir := filepath.Dir(path)
	data := struct{ Name, ComposeFile, Services string }{Name: projectName(dir)}
	tmpl := genericTemplate
	for _, name := range composeFiles {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			tmpl = composeTemplate
			data.ComposeFile = name
			data.Services = composeServices(dir, name)
			break
		}
	}
	var out strings.Builder
	if err := template.Must(template.New("tack.yml").Parse(tmpl)).Execute(&out, data); err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitInternal
	}
	// tack.yml est versionné et ne contient aucun secret : lisible par tous.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec
	if errors.Is(err, fs.ErrExist) {
		fmt.Fprintf(stdout, "✗ %s existe déjà\n", f.file)
		return engine.ExitFailed
	}
	if err == nil {
		_, err = io.WriteString(file, out.String())
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		fmt.Fprintf(stdout, "✗ écriture de %s : %v\n", f.file, err)
		return engine.ExitFailed
	}
	kind, next := "modèle générique", "remplacez les commandes "+config.Placeholder
	if data.ComposeFile != "" {
		kind, next = "modèle Docker Compose, d'après "+data.ComposeFile, "relisez-le"
	}
	fmt.Fprintf(stdout, "✓ %s créé (%s)\nEnsuite : %s, puis tack validate et tack plan.\n", f.file, kind, next)
	return 0
}

// composeServices liste les services du fichier compose, ou renvoie un
// exemple si Docker ne répond pas.
func composeServices(dir, file string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	services, err := docker.ComposeServices(ctx, dir, file, nil)
	if err != nil || len(services) == 0 {
		return "app"
	}
	return strings.Join(services, ", ")
}
