package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gettack/tack/internal/docker"
)

const (
	defaultHealthTimeout = 2 * time.Minute
	defaultKeepImages    = 5
	// tagSentinel remplace TACK_TAG pendant la vérification du fichier
	// compose : l'image d'un service versionné doit se terminer par ce tag.
	tagSentinel = "__tack_tag_check__"
)

var (
	composeFileNames = []string{"compose.yml", "compose.yaml", "docker-compose.yml", "docker-compose.yaml"}
	composeServiceRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
)

func (v *validator) compose(spec *ComposeSpec) *Compose {
	if spec == nil {
		return nil
	}
	p := fieldPath{"compose"}
	c := &Compose{
		Services:      spec.Services,
		Health:        spec.Health,
		HealthTimeout: durationOr(spec.HealthTimeout, defaultHealthTimeout),
		KeepImages:    defaultKeepImages,
	}
	if spec.File == "" {
		file, err := detectComposeFile(v.dir)
		if err != nil {
			v.errorf(p.key("file"), "%v", err)
		}
		c.File = file
	} else {
		c.File = spec.File
		if !filepath.IsAbs(c.File) {
			c.File = filepath.Join(v.dir, c.File)
		}
		if _, err := os.Stat(c.File); err != nil {
			v.errorf(p.key("file"), "%s introuvable", c.File)
		}
	}
	if len(c.Services) == 0 {
		v.errorf(p.key("services"), "au moins un service versionné par TACK_TAG est requis")
	}
	for i, name := range c.Services {
		switch {
		case !composeServiceRe.MatchString(name):
			v.errorf(p.key("services").index(i), "nom de service « %s » invalide", name)
		case slices.Index(c.Services, name) != i:
			v.errorf(p.key("services").index(i), "service « %s » listé deux fois", name)
		}
	}
	c.Health = v.expectedState(p.key("health"), c.Health)
	if spec.KeepImages != nil {
		if *spec.KeepImages < 1 {
			v.errorf(p.key("keep_images"), "doit valoir au moins 1")
		}
		c.KeepImages = *spec.KeepImages
	}
	return c
}

func detectComposeFile(dir string) (string, error) {
	for _, name := range composeFileNames {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("aucun fichier compose dans %s (%s) : précisez compose.file", dir, strings.Join(composeFileNames, ", "))
}

// usesDocker renvoie le champ qui rend Docker nécessaire, ou nil.
func usesDocker(p *Project) fieldPath {
	if p.Compose != nil {
		return fieldPath{"compose"}
	}
	for _, list := range []struct {
		at    fieldPath
		steps []Step
	}{{fieldPath{"steps"}, p.Steps}, {fieldPath{"rollback", "steps"}, p.Rollback}, {fieldPath{"down", "steps"}, p.Down}} {
		for _, s := range list.steps {
			if s.Check != nil && (s.Check.Container != nil || s.Check.Compose != nil) {
				return list.at.index(s.index).key("check")
			}
		}
	}
	return nil
}

// checkDocker vérifie la présence de Docker Compose v2 et, avec une section
// compose, que chaque service versionné utilise ${TACK_TAG} comme tag.
func (v *validator) checkDocker(p *Project) {
	where := usesDocker(p)
	if where == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := docker.CheckCompose(ctx); err != nil {
		v.errorf(where, "%v", err)
		return
	}
	if p.Compose == nil || p.Compose.File == "" {
		return
	}
	v.checkComposeFile(ctx, p)
}

// ComposeEnv renvoie l'environnement pour lire le fichier compose hors d'un
// déploiement : les variables intégrées autres que TACK_TAG y sont factices.
func (p *Project) ComposeEnv(tag string) []string {
	env := os.Environ()
	for name, value := range p.Env {
		env = append(env, name+"="+value)
	}
	for _, name := range BuiltinVars {
		env = append(env, name+"=tack")
	}
	return append(env, VarTag+"="+tag)
}

func (v *validator) checkComposeFile(ctx context.Context, p *Project) {
	c := p.Compose
	cfg, err := docker.ComposeConfig(ctx, p.Dir, c.File, p.ComposeEnv(tagSentinel))
	if err != nil {
		v.errorf(fieldPath{"compose", "file"}, "%v", err)
		return
	}
	file := filepath.Base(c.File)
	for i, name := range c.Services {
		at := fieldPath{"compose", "services"}.index(i)
		svc, ok := cfg.Services[name]
		if !ok {
			v.errorf(at, "service « %s » absent de %s", name, file)
			continue
		}
		repo, ok := strings.CutSuffix(svc.Image, ":"+tagSentinel)
		if !ok {
			v.errorf(at, "l'image du service %s (« %s ») n'a pas ${TACK_TAG} pour tag, le rollback serait impossible : écrivez par exemple image: %s-%s:${TACK_TAG:-dev}", name, svc.Image, p.Name, name)
			continue
		}
		if !slices.Contains(c.Repositories, repo) {
			c.Repositories = append(c.Repositories, repo)
		}
		if c.Health == StateHealthy && !svc.HasHealthcheck() {
			v.errorf(at, "health: healthy, mais le service %s n'a pas de healthcheck dans %s (un HEALTHCHECK du Dockerfile n'est pas détecté) : déclarez-le, ou utilisez health: running", name, file)
		}
	}
}

// shellSafeRe reconnaît un mot que /bin/sh lit tel quel.
var shellSafeRe = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+-]+$`)

// shellQuote protège s pour /bin/sh.
func shellQuote(s string) string {
	if shellSafeRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellQuote(a)
	}
	return strings.Join(quoted, " ")
}
