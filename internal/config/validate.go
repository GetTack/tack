package config

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gettack/tack/internal/gitx"
	"github.com/gettack/tack/internal/paths"
	"go.yaml.in/yaml/v3"
)

// Valeurs par défaut.
const (
	defaultTimeout     = 30 * time.Minute
	defaultStepTimeout = 10 * time.Minute
	defaultHistoryKeep = 20
	defaultRemote      = "origin"
	defaultBranch      = "main"
	defaultGitCheck    = 10 * time.Second
	// minGitCheck évite de se faire limiter par l'hébergeur du dépôt.
	minGitCheck    = 10
	defaultNtfyURL = "https://ntfy.sh"
)

var (
	projectNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,39}$`)
	stepNameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	// gitRefRe refuse notamment un « - » initial, qui ferait de la valeur
	// une option de git.
	gitRefRe = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_./:@+-]*$`)
)

// validator accumule les erreurs et avertissements pendant la résolution.
type validator struct {
	path      string // tack.yml, chemin absolu
	dir       string
	root      *yaml.Node
	opts      Options
	env       map[string]string // contenu de env_file
	envSource envSource
	// envFileFailed évite les erreurs qui découlent d'un env_file illisible.
	envFileFailed bool
	errors        []Issue
	warnings      []Issue
	// slotVars liste les variables de release disponibles dans le check en
	// cours de validation.
	slotVars []string
}

// envSource est le fichier qui donne env_file : tack.yml ou tack.local.yml.
type envSource struct {
	file string // tel qu'affiché
	root *yaml.Node
}

func (s envSource) issue(format string, args ...any) Issue {
	p := fieldPath{"env_file"}
	return Issue{File: s.file, Line: lineOf(s.root, p), Path: p.String(), Msg: fmt.Sprintf(format, args...)}
}

func (v *validator) errorf(p fieldPath, format string, args ...any) {
	v.errors = append(v.errors, Issue{Line: lineOf(v.root, p), Path: p.String(), Msg: fmt.Sprintf(format, args...)})
}

func (v *validator) warnf(p fieldPath, format string, args ...any) {
	v.warnings = append(v.warnings, Issue{Line: lineOf(v.root, p), Path: p.String(), Msg: fmt.Sprintf(format, args...)})
}

func (v *validator) resolve(f *File) *Project {
	p := &Project{
		Name:        f.Name,
		Path:        v.path,
		Dir:         v.dir,
		Timeout:     durationOr(f.Timeout, defaultTimeout),
		Git:         f.Git,
		HistoryKeep: defaultHistoryKeep,
	}
	switch {
	case f.Version == 0:
		v.errorf(fieldPath{"version"}, "required (accepted value: 1)")
	case f.Version != 1:
		v.errorf(fieldPath{"version"}, "only the value 1 is accepted (got %d)", f.Version)
	}
	if !projectNameRe.MatchString(f.Name) {
		v.errorf(fieldPath{"name"}, "invalid value \"%s\": 2 to 40 characters among a-z, 0-9 and -, not starting with -", f.Name)
	}
	v.resolveGit(&p.Git)
	if f.History.Keep != nil {
		if *f.History.Keep < 1 {
			v.errorf(fieldPath{"history", "keep"}, "must be at least 1")
		}
		p.HistoryKeep = *f.History.Keep
	}
	p.EnvFile, p.Env = v.readEnvFile(f.EnvFile)
	p.EnvFileFrom = filepath.Base(v.envSource.file)
	v.env = p.Env

	p.Compose = v.compose(f.Compose)
	p.Release = v.release(f.Release)
	p.Steps = v.steps(fieldPath{"steps"}, f.Steps, p.Compose, p.Release, mainSteps)
	p.Rollback = v.rollback(f.Rollback, p.Compose, p.Release)
	p.Down = v.down(f.Down, p.Compose, p.Release)
	for _, s := range p.Steps {
		if s.Activates() && p.Rollback == nil {
			v.errorf(fieldPath{"steps"}.index(s.index).key("on_fail"), "on_fail: rollback needs a rollback block (or a compose section, which provides compose/rollback)")
		}
	}
	v.checkReleaseOrder(f, p)
	v.checkUniqueNames(p)
	p.Notify = v.notify(f.Notify)
	if !v.opts.SkipDocker {
		v.checkDocker(p)
	}
	return p
}

func (v *validator) resolveGit(g *GitSpec) {
	if g.Remote == "" {
		g.Remote = defaultRemote
	}
	if g.Branch == "" {
		g.Branch = defaultBranch
	}
	if g.Check != nil && *g.Check < minGitCheck {
		v.errorf(fieldPath{"git", "check"}, "must be at least %d (seconds)", minGitCheck)
	}
	if !gitRefRe.MatchString(g.Remote) {
		v.errorf(fieldPath{"git", "remote"}, "invalid value \"%s\"", g.Remote)
	}
	if !gitRefRe.MatchString(g.Branch) || strings.Contains(g.Branch, "..") {
		v.errorf(fieldPath{"git", "branch"}, "invalid value \"%s\"", g.Branch)
	}
}

func (v *validator) readEnvFile(path string) (string, map[string]string) {
	if path == "" {
		return "", map[string]string{}
	}
	env, err := ReadEnvFile(path)
	if err != nil {
		v.errors = append(v.errors, v.envSource.issue("%v", err))
		v.envFileFailed = true
		return path, map[string]string{}
	}
	if rel, err := filepath.Rel(v.dir, path); err == nil && !strings.HasPrefix(rel, "..") {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if ignored, ok := gitx.IsIgnored(ctx, v.dir, path); ok && !ignored {
			v.warnings = append(v.warnings, v.envSource.issue("%s is in the project and not ignored by Git: add %s to .gitignore, or move it to %s", path, filepath.ToSlash(rel), paths.SecretsDir()))
		}
	}
	return path, env
}

// knownVar indique si name peut être interpolé : variable intégrée,
// env_file, environnement du processus ou env de l'étape.
func (v *validator) knownVar(name string, stepEnv map[string]string) bool {
	if slices.Contains(BuiltinVars, name) || slices.Contains(v.slotVars, name) {
		return true
	}
	if _, ok := v.env[name]; ok {
		return true
	}
	if _, ok := stepEnv[name]; ok {
		return true
	}
	_, ok := os.LookupEnv(name)
	return ok
}

// interpolated vérifie les ${VAR} de s et renvoie un aperçu de la valeur, où
// les variables intégrées (encore inconnues) valent « tack ». ok vaut false
// si une erreur a été signalée.
func (v *validator) interpolated(p fieldPath, s string, stepEnv map[string]string) (string, bool) {
	preview, err := Interpolate(s, func(name string) (string, bool) {
		if !v.knownVar(name, stepEnv) {
			return "", false
		}
		if name == VarPort && slices.Contains(v.slotVars, name) {
			// Un port doit rester un nombre pour que l'URL soit analysable.
			return "1", true
		}
		if slices.Contains(BuiltinVars, name) || slices.Contains(v.slotVars, name) {
			return "tack", true
		}
		if value, ok := stepEnv[name]; ok {
			return value, true
		}
		if value, ok := v.env[name]; ok {
			return value, true
		}
		return os.Getenv(name), true
	})
	if err != nil {
		v.errorf(p, "%v (available variables: built-in TACK_*, env_file, process environment)", err)
		return "", false
	}
	return preview, true
}

// checkURL vérifie un champ URL interpolable : schéma http(s) et hôte.
func (v *validator) checkURL(p fieldPath, raw string, stepEnv map[string]string) {
	preview, ok := v.interpolated(p, raw, stepEnv)
	if !ok {
		return
	}
	u, err := url.Parse(preview)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		v.errorf(p, "invalid URL: expected http:// or https:// followed by a host")
	}
}

func (v *validator) checkUniqueNames(p *Project) {
	seen := map[string]bool{}
	check := func(base fieldPath, steps []Step) {
		for _, s := range steps {
			if s.Name == "" {
				continue
			}
			if seen[s.Name] {
				v.errorf(base.index(s.index).key("name"), "name \"%s\" is already used by another step", s.Name)
			}
			seen[s.Name] = true
		}
	}
	check(fieldPath{"steps"}, p.Steps)
	check(fieldPath{"rollback", "steps"}, p.Rollback)
	check(fieldPath{"down", "steps"}, p.Down)
}

// channelFields liste, par type de canal, les champs requis et optionnels,
// et ceux qui portent un secret (à fournir par ${VAR}).
var channelFields = map[string]struct{ required, optional, secret []string }{
	"discord":  {required: []string{"url"}, secret: []string{"url"}},
	"slack":    {required: []string{"url"}, secret: []string{"url"}},
	"telegram": {required: []string{"bot_token", "chat_id"}, secret: []string{"bot_token"}},
	"ntfy":     {required: []string{"topic"}, optional: []string{"url", "token"}, secret: []string{"token"}},
	"webhook":  {required: []string{"url"}, optional: []string{"secret"}, secret: []string{"url", "secret"}},
}

// ChannelTypes liste les types de canal, triés.
func ChannelTypes() []string { return slices.Sorted(maps.Keys(channelFields)) }

// ChannelFields renvoie les champs d'un type de canal, les requis d'abord.
func ChannelFields(kind string) (required, optional []string) {
	f := channelFields[kind]
	return f.required, f.optional
}

type channelField struct{ name, value string }

func channelValues(c ChannelSpec) []channelField {
	return []channelField{
		{"url", c.URL}, {"bot_token", c.BotToken}, {"chat_id", c.ChatID},
		{"topic", c.Topic}, {"token", c.Token}, {"secret", c.Secret},
	}
}

func (v *validator) notify(ns *NotifySpec) Notify {
	if ns == nil {
		return Notify{}
	}
	base := fieldPath{"notify"}
	global := DefaultEvents
	if ns.On != nil {
		global = v.events(base.key("on"), ns.On)
	}
	if len(ns.Channels) == 0 {
		v.errorf(base.key("channels"), "at least one channel is required")
	}
	var n Notify
	for i, spec := range ns.Channels {
		p := base.key("channels").index(i)
		fields, ok := channelFields[spec.Type]
		if !ok {
			v.errorf(p.key("type"), "unknown value \"%s\" (discord, slack, telegram, ntfy, webhook)", spec.Type)
			continue
		}
		for _, field := range channelValues(spec) {
			name, value := field.name, field.value
			switch {
			case value == "" && slices.Contains(fields.required, name):
				v.errorf(p.key(name), "required for a %s channel", spec.Type)
			case value == "":
			case !slices.Contains(fields.required, name) && !slices.Contains(fields.optional, name):
				v.errorf(p.key(name), "does not apply to a %s channel", spec.Type)
			case name == "url":
				v.checkURL(p.key(name), value, nil)
			default:
				v.interpolated(p.key(name), value, nil)
			}
			if value != "" && slices.Contains(fields.secret, name) && !strings.Contains(value, "${") {
				v.warnf(p.key(name), "value hard-coded in tack.yml: put it in env_file and write ${VARIABLE}")
			}
		}
		if spec.Type == "ntfy" && spec.URL == "" {
			spec.URL = defaultNtfyURL
		}
		events := global
		if spec.On != nil {
			events = v.events(p.key("on"), spec.On)
		}
		n.Channels = append(n.Channels, Channel{ChannelSpec: spec, Events: events})
	}
	return n
}

func (v *validator) events(p fieldPath, events []string) []string {
	for i, e := range events {
		if !slices.Contains(Events, e) {
			v.errorf(p.index(i), "unknown event \"%s\" (%s)", e, strings.Join(Events, ", "))
		}
	}
	return events
}

func durationOr(d Duration, def time.Duration) time.Duration {
	if d == 0 {
		return def
	}
	return time.Duration(d)
}
