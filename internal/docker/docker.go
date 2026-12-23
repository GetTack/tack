// Package docker appelle la CLI Docker et interprète ses sorties. C'est le
// seul paquet de tack qui exécute « docker ».
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

// run exécute docker avec args dans dir et renvoie sa sortie standard. env
// vaut nil pour hériter de l'environnement du processus.
func run(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = dir
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		name := "docker " + strings.Join(args[:min(2, len(args))], " ")
		if msg := lastLine(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%s: %s", name, msg)
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}

// CheckCompose vérifie que Docker Compose v2 ou plus (plugin « docker
// compose ») est disponible.
func CheckCompose(ctx context.Context) error {
	out, err := run(ctx, "", nil, "compose", "version", "--short")
	if err != nil {
		return fmt.Errorf("docker compose v2 not found (%v): install the Docker Compose plugin", err)
	}
	version := strings.TrimPrefix(strings.TrimSpace(string(out)), "v")
	major, _, _ := strings.Cut(version, ".")
	if n, err := strconv.Atoi(major); err != nil || n < 2 {
		return fmt.Errorf("found docker compose version %s: version 2 or later is required", version)
	}
	return nil
}

// ComposeProject est l'extrait utile de « docker compose config --format json ».
type ComposeProject struct {
	Services map[string]ComposeService `json:"services"`
}

// ComposeService est un service du fichier compose, variables développées.
type ComposeService struct {
	Image       string       `json:"image"`
	Healthcheck *Healthcheck `json:"healthcheck"`
}

// Healthcheck est le healthcheck déclaré dans le fichier compose.
type Healthcheck struct {
	Disable bool     `json:"disable"`
	Test    []string `json:"test"`
}

// HasHealthcheck indique un healthcheck déclaré et actif. Un HEALTHCHECK
// défini seulement dans le Dockerfile n'apparaît pas ici.
func (s ComposeService) HasHealthcheck() bool {
	h := s.Healthcheck
	return h != nil && !h.Disable && len(h.Test) > 0 && h.Test[0] != "NONE"
}

// ComposeConfig renvoie la configuration compose développée avec env.
func ComposeConfig(ctx context.Context, dir, file string, env []string) (*ComposeProject, error) {
	out, err := run(ctx, dir, env, "compose", "-f", file, "config", "--format", "json")
	if err != nil {
		return nil, err
	}
	var p ComposeProject
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, fmt.Errorf("cannot read the output of docker compose config: %w", err)
	}
	return &p, nil
}

// ComposeServices renvoie tous les services du fichier compose.
func ComposeServices(ctx context.Context, dir, file string, env []string) ([]string, error) {
	out, err := run(ctx, dir, env, "compose", "-f", file, "config", "--services")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// Container est un conteneur listé par « docker compose ps ».
type Container struct {
	Name    string `json:"Name"`
	Service string `json:"Service"`
	State   string `json:"State"`
	Health  string `json:"Health"`
	// Publishers liste ses ports, publiés ou non sur le serveur.
	Publishers []Publisher `json:"Publishers"`
}

// Publisher est un port d'un conteneur. PublishedPort vaut 0 s'il n'est pas
// ouvert sur le serveur.
type Publisher struct {
	URL           string `json:"URL"`
	PublishedPort int    `json:"PublishedPort"`
	Protocol      string `json:"Protocol"`
}

// ComposePS liste les conteneurs (arrêtés compris) des services donnés, ou
// de tous les services si services est vide.
func ComposePS(ctx context.Context, dir, file string, env, services []string) ([]Container, error) {
	args := append([]string{"compose", "-f", file, "ps", "-a", "--format", "json"}, services...)
	out, err := run(ctx, dir, env, args...)
	if err != nil {
		return nil, err
	}
	return ParseComposePS(out)
}

// ParseComposePS lit la sortie JSON de « docker compose ps », qui selon la
// version est un tableau JSON ou un objet par ligne.
func ParseComposePS(out []byte) ([]Container, error) {
	out = bytes.TrimSpace(out)
	if len(out) == 0 {
		return nil, nil
	}
	var containers []Container
	if out[0] == '[' {
		if err := json.Unmarshal(out, &containers); err != nil {
			return nil, fmt.Errorf("cannot read the output of docker compose ps: %w", err)
		}
		return containers, nil
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var c Container
		err := dec.Decode(&c)
		if errors.Is(err, io.EOF) {
			return containers, nil
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read the output of docker compose ps: %w", err)
		}
		containers = append(containers, c)
	}
}

// Leftovers renvoie les conteneurs qui tournent encore pour un projet Compose
// du dossier dir, même supprimé : Compose le note sur chaque conteneur.
func Leftovers(ctx context.Context, dir string) ([]string, error) {
	out, err := run(ctx, "", nil, "ps", "--filter", "label=com.docker.compose.project.working_dir="+dir, "--format", "{{.Names}}")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// PublishedOn renvoie les conteneurs qui publient le port TCP port du serveur.
func PublishedOn(ctx context.Context, port int) ([]string, error) {
	out, err := run(ctx, "", nil, "ps", "--filter", fmt.Sprintf("publish=%d/tcp", port), "--format", "{{.Names}}")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// Usage est la charge d'un conteneur à un instant.
type Usage struct {
	Name string
	// CPU est un pourcentage d'un cœur : il peut dépasser 100.
	CPU    float64
	Memory int64
}

// Stats mesure la charge des conteneurs names. L'appel dure une à deux
// secondes : Docker compare deux mesures.
func Stats(ctx context.Context, names []string) ([]Usage, error) {
	out, err := run(ctx, "", nil, append([]string{"stats", "--no-stream", "--format", "{{json .}}"}, names...)...)
	if err != nil {
		return nil, err
	}
	return ParseStats(out)
}

// ParseStats lit la sortie de « docker stats », un objet JSON par ligne.
func ParseStats(out []byte) ([]Usage, error) {
	var usages []Usage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var raw struct{ Name, CPUPerc, MemUsage string }
		err := dec.Decode(&raw)
		if errors.Is(err, io.EOF) {
			return usages, nil
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read the output of docker stats: %w", err)
		}
		// « -- » : le conteneur vient de s'arrêter.
		cpu, cpuErr := strconv.ParseFloat(strings.TrimSuffix(raw.CPUPerc, "%"), 64)
		used, _, _ := strings.Cut(raw.MemUsage, " / ")
		memory, memErr := parseSize(used)
		if cpuErr != nil || memErr != nil {
			continue
		}
		usages = append(usages, Usage{Name: raw.Name, CPU: cpu, Memory: memory})
	}
}

// sizeUnits va du suffixe le plus long au plus court : « B » les termine tous.
var sizeUnits = []struct {
	suffix string
	bytes  float64
}{{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"GiB", 1 << 30}, {"TiB", 1 << 40}, {"kB", 1e3}, {"MB", 1e6}, {"GB", 1e9}, {"TB", 1e12}, {"B", 1}}

func parseSize(s string) (int64, error) {
	for _, u := range sizeUnits {
		if number, ok := strings.CutSuffix(s, u.suffix); ok {
			n, err := strconv.ParseFloat(number, 64)
			return int64(n * u.bytes), err
		}
	}
	return 0, fmt.Errorf("cannot read the size \"%s\"", s)
}

// ContainerState est l'état d'un conteneur selon docker inspect.
type ContainerState struct {
	Status string `json:"Status"`
	Health *struct {
		Status string `json:"Status"`
	} `json:"Health"`
}

// HealthStatus renvoie l'état du healthcheck, ou "" si le conteneur n'en a pas.
func (s ContainerState) HealthStatus() string {
	if s.Health == nil {
		return ""
	}
	return s.Health.Status
}

// InspectContainer renvoie l'état du conteneur name.
func InspectContainer(ctx context.Context, env []string, name string) (ContainerState, error) {
	var st ContainerState
	out, err := run(ctx, "", env, "inspect", "--type", "container", "--format", "{{json .State}}", name)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &st); err != nil {
		return st, fmt.Errorf("cannot read the output of docker inspect: %w", err)
	}
	return st, nil
}

// ImageTags renvoie les tags présents localement pour le dépôt repo.
func ImageTags(ctx context.Context, env []string, repo string) ([]string, error) {
	out, err := run(ctx, "", env, "image", "ls", "--format", "{{.Tag}}", repo)
	if err != nil {
		return nil, err
	}
	var tags []string
	for _, t := range strings.Fields(string(out)) {
		if t != "<none>" {
			tags = append(tags, t)
		}
	}
	return tags, nil
}

// RemoveImage supprime l'image ref (dépôt:tag).
func RemoveImage(ctx context.Context, env []string, ref string) error {
	_, err := run(ctx, "", env, "image", "rm", ref)
	return err
}
