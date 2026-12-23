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
	"github.com/gettack/tack/internal/paths"
)

var composeFiles = []string{"compose.yml", "compose.yaml", "docker-compose.yml", "docker-compose.yaml"}

const genericTemplate = `# Deployment of {{.Name}} by tack: https://github.com/gettack/tack
version: 1
name: {{.Name}}
# KEY=value secrets, outside the repository, {{.SecretsAdvice}}:
# env_file: {{.SecretsFile}}
timeout: 30m

git:
  remote: origin
  branch: main
  pull: false # true: fetch + merge --ff-only before each deployment

steps:
  # Replace each REPLACE_ME with your command: until then, tack deploys nothing.
  # TACK_TAG is the short SHA of the commit (the date without Git): it must
  # identify the installed version (image, directory…).
  - name: build
    run: REPLACE_ME # e.g. docker build -t {{.Name}}:${TACK_TAG} .

  - name: start
    run: REPLACE_ME # e.g. {{.StartExample}}
    check:
      http:
        url: http://127.0.0.1:8080/health # the address where your app responds
        status: 200
      retries: 10
      interval: 3s
    # Activation step: if it fails or is interrupted, tack runs the
    # rollback block to go back to the previous version.
    on_fail: rollback

rollback:
  steps:
    # During a rollback, TACK_TAG is the version to restore.
    - name: start-previous
      run: REPLACE_ME # e.g. {{.StartExample}}

# What tack down runs to stop everything.
down:
  steps:
    - name: stop
      run: REPLACE_ME # e.g. {{.StopExample}}

history:
  keep: 20
`

const composeTemplate = `# Deployment of {{.Name}} by tack: https://github.com/gettack/tack
version: 1
name: {{.Name}}
# KEY=value secrets, outside the repository, {{.SecretsAdvice}}:
# env_file: {{.SecretsFile}}
timeout: 30m

compose:
  file: {{.ComposeFile}}
  # Services whose image is tagged with TACK_TAG in {{.ComposeFile}}, for example:
  #   image: {{.Name}}-api:${TACK_TAG:-dev}
  # Without this tag, rollback is impossible: tack validate refuses it.
  services: [{{.Services}}]
  health: running # healthy if these services declare a healthcheck
  keep_images: 5 # versions kept on disk to roll back without a rebuild

steps:
  - uses: compose/build
  # A migration must stay compatible with the previous version:
  # the rollback does not undo it.
  # - name: migrate
  #   run: docker compose run --rm api npm run migrate
  #   reversible: false
  - uses: compose/up # activation step: automatic rollback if it fails
  - uses: compose/prune
# No rollback or down block: compose/rollback and compose/stop are used by default.

history:
  keep: 20
`

const releaseTemplate = `# Deployment of {{.Name}} by tack: https://github.com/gettack/tack
version: 1
name: {{.Name}}
# KEY=value secrets, outside the repository, {{.SecretsAdvice}}:
# env_file: {{.SecretsFile}}
timeout: 30m

git:
  remote: origin
  branch: main

# The new version starts in the free slot, next to the one that is live.
release:
  ports: [3001, 3002]
  door:
    listen: 127.0.0.1:3000 # tack door relays the traffic from here
  start: REPLACE_ME # starts the slot ${TACK_SLOT} on ${TACK_PORT}
  stop: REPLACE_ME # stops the slot ${TACK_SLOT}
  check:
    http:
      url: http://127.0.0.1:${TACK_PORT}/health
  watch: 30s

steps:
  - name: build
    run: REPLACE_ME # e.g. docker build -t {{.Name}}:${TACK_TAG} .

  - uses: release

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
		fmt.Fprintf(stdout, "✗ %s already exists: delete it or edit it\n", f.file)
		return engine.ExitFailed
	}
	dir := filepath.Dir(path)
	tmpl, composeFile := genericTemplate, findCompose(dir)
	if composeFile != "" {
		tmpl = composeTemplate
	}
	out, err := renderTemplate(dir, tmpl)
	if err != nil {
		fmt.Fprintf(stdout, "✗ %v\n", err)
		return engine.ExitInternal
	}
	// tack.yml est versionné et ne contient aucun secret : lisible par tous.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec
	if errors.Is(err, fs.ErrExist) {
		fmt.Fprintf(stdout, "✗ %s already exists\n", f.file)
		return engine.ExitFailed
	}
	if err == nil {
		_, err = io.WriteString(file, out)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		fmt.Fprintf(stdout, "✗ writing %s: %v\n", f.file, err)
		return engine.ExitFailed
	}
	kind, next := "generic template", "replace the commands marked "+config.Placeholder
	if composeFile != "" {
		kind, next = "Docker Compose template, based on "+composeFile, "read it over"
	}
	fmt.Fprintf(stdout, "✓ %s created (%s)\nNext: %s, then run tack validate and tack plan.\n", f.file, kind, next)
	return 0
}

// findCompose renvoie le nom du fichier compose de dir, "" s'il n'y en a pas.
func findCompose(dir string) string {
	for _, name := range composeFiles {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return name
		}
	}
	return ""
}

// renderTemplate remplit un modèle avec ce que dit le dossier du projet.
func renderTemplate(dir, tmpl string) (string, error) {
	name := projectName(dir)
	data := struct{ Name, ComposeFile, Services, SecretsFile, SecretsAdvice, StartExample, StopExample string }{
		Name: name, SecretsFile: paths.SecretsFile(name), SecretsAdvice: secretsAdvice, StartExample: startExample, StopExample: stopExample,
	}
	if data.ComposeFile = findCompose(dir); data.ComposeFile != "" && tmpl == composeTemplate {
		data.Services = composeServices(dir, data.ComposeFile)
	}
	var out strings.Builder
	err := template.Must(template.New("tack.yml").Parse(tmpl)).Execute(&out, data)
	return out.String(), err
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
