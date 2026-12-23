package config

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Valeurs par défaut des checks.
const (
	defaultRetries        = 10
	defaultInterval       = 3 * time.Second
	defaultAttemptTimeout = 5 * time.Second
)

var (
	httpMethodRe = regexp.MustCompile(`^[A-Z]+$`)
	headerNameRe = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]+$`)
)

// stepList distingue les étapes principales de celles des blocs rollback et down.
type stepList int

const (
	mainSteps stepList = iota
	rollbackSteps
	downSteps
)

// Placeholder occupe, dans le modèle de tack init, la place des commandes à
// écrire : tack refuse de déployer tant qu'il y est.
const Placeholder = "REPLACE_ME"

// frenchPlaceholder est celui des modèles créés jusqu'à la version 0.3.0.
const frenchPlaceholder = "A_REMPLACER"

func (v *validator) steps(base fieldPath, specs []StepSpec, c *Compose, r *Release, list stepList) []Step {
	if len(specs) == 0 {
		v.errorf(base, "at least one step is required")
	}
	steps := make([]Step, 0, len(specs))
	for i, spec := range specs {
		produced := []Step{}
		if spec.Uses == UsesRelease && list == mainSteps {
			produced = v.expandRelease(base.index(i), spec, r)
		} else {
			produced = append(produced, v.step(base.index(i), spec, c, list))
		}
		for _, s := range produced {
			s.index = i
			steps = append(steps, s)
		}
	}
	return steps
}

func (v *validator) rollback(spec *RollbackSpec, c *Compose, r *Release) []Step {
	if r != nil {
		return r.rollbackSteps(v.dir)
	}
	if spec == nil {
		if c == nil {
			return nil
		}
		// Sans bloc rollback, la section compose fournit compose/rollback.
		return []Step{v.step(fieldPath{"compose"}, StepSpec{Uses: UsesRollback}, c, rollbackSteps)}
	}
	return v.steps(fieldPath{"rollback", "steps"}, spec.Steps, c, nil, rollbackSteps)
}

func (v *validator) step(p fieldPath, spec StepSpec, c *Compose, list stepList) Step {
	s := Step{
		Name:       spec.Name,
		Uses:       spec.Uses,
		Run:        spec.Run,
		Workdir:    v.dir,
		Env:        spec.Env,
		Timeout:    durationOr(spec.Timeout, defaultStepTimeout),
		OnFail:     spec.OnFail,
		Reversible: spec.Reversible == nil || *spec.Reversible,
	}
	if spec.Workdir != "" {
		s.Workdir = spec.Workdir
		if !filepath.IsAbs(s.Workdir) {
			s.Workdir = filepath.Join(v.dir, s.Workdir)
		}
	}
	if spec.Uses != "" {
		v.expandUses(p, spec, c, list, &s)
	}
	switch {
	case s.Name == "" && spec.Uses == "":
		v.errorf(p.key("name"), "required (except for a uses step)")
	case s.Name != "" && !stepNameRe.MatchString(s.Name):
		v.errorf(p.key("name"), "invalid value \"%s\": use a-z, 0-9 and -, not starting with -", s.Name)
	}
	if spec.Run == "" && spec.Check == nil && spec.Uses == "" {
		v.errorf(p, "empty step: run, check or uses is required")
	}
	v.checkPlaceholder(p.key("run"), spec.Run)
	switch {
	case list == downSteps && spec.OnFail == OnFailRollback:
		v.errorf(p.key("on_fail"), "rollback makes no sense in the down block (abort or continue)")
	case list == rollbackSteps && spec.OnFail != "":
		v.warnf(p.key("on_fail"), "ignored in the rollback block: any failure there stops the rollback")
	case s.OnFail == "":
		s.OnFail = OnFailAbort
	case s.OnFail != OnFailAbort && s.OnFail != OnFailRollback && s.OnFail != OnFailContinue:
		v.errorf(p.key("on_fail"), "invalid value \"%s\" (abort, rollback or continue)", s.OnFail)
	}
	for _, name := range slices.Sorted(maps.Keys(spec.Env)) {
		if !varNameRe.MatchString(name) {
			v.errorf(p.key("env").key(name), "invalid variable name")
		}
	}
	if spec.Check != nil {
		s.Check = v.check(p.key("check"), *spec.Check, c, spec.Env)
	}
	return s
}

// checkPlaceholder refuse une commande de modèle laissée telle quelle.
func (v *validator) checkPlaceholder(p fieldPath, command string) {
	for _, placeholder := range []string{Placeholder, frenchPlaceholder} {
		if strings.Contains(command, placeholder) {
			v.errorf(p, "template command to replace with your own (%s): tack deploys nothing while it is there", placeholder)
		}
	}
}

// expandUses développe un raccourci compose/* en étape concrète. Une étape
// uses peut surcharger name, timeout, on_fail, check et env, pas run.
func (v *validator) expandUses(p fieldPath, spec StepSpec, c *Compose, list stepList, s *Step) {
	up := p.key("uses")
	switch spec.Uses {
	case UsesPull, UsesBuild, UsesUp, UsesPrune:
		if list == rollbackSteps {
			v.errorf(up, "%s is not allowed in the rollback block: use compose/rollback", spec.Uses)
			return
		}
		if list == downSteps {
			v.errorf(up, "%s is not allowed in the down block: use compose/stop", spec.Uses)
			return
		}
	case UsesRollback:
		if list != rollbackSteps {
			v.errorf(up, "compose/rollback is reserved for the rollback block")
			return
		}
	case UsesStop:
		if list != downSteps {
			v.errorf(up, "compose/stop is reserved for the down block")
			return
		}
	default:
		v.errorf(up, "unknown shortcut \"%s\" (compose/pull, compose/build, compose/up, compose/prune, compose/rollback, compose/stop, release)", spec.Uses)
		return
	}
	if c == nil {
		v.errorf(up, "%s needs a compose section", spec.Uses)
		return
	}
	for _, f := range []struct {
		name string
		set  bool
	}{{"run", spec.Run != ""}, {"workdir", spec.Workdir != ""}, {"reversible", spec.Reversible != nil}} {
		if f.set {
			v.errorf(p.key(f.name), "not allowed with uses")
		}
	}
	if s.Name == "" {
		s.Name = strings.ReplaceAll(spec.Uses, "/", "-")
	}
	s.Workdir = v.dir
	compose := "docker compose -f " + shellQuote(c.File)
	services := shellJoin(c.Services)
	defaultOnFail := OnFailAbort
	switch spec.Uses {
	case UsesPull:
		s.Run = compose + " pull " + services
	case UsesBuild:
		s.Run = compose + " build " + services
	case UsesUp, UsesRollback:
		s.Run = compose + " up -d --no-build"
		if spec.Check == nil {
			s.Check = composeHealthCheck(c)
		}
		defaultOnFail = OnFailRollback
	case UsesStop:
		// stop et non down : down détacherait les volumes anonymes, et une base
		// de données paraîtrait vide au prochain démarrage.
		s.Run = compose + " stop"
	case UsesPrune:
		// Exécuté par tack lui-même : voir engine.
		defaultOnFail = OnFailContinue
	}
	if spec.OnFail == "" && list == mainSteps {
		s.OnFail = defaultOnFail
	}
}

// composeHealthCheck est le check de compose/up : les services versionnés
// atteignent l'état compose.health avant compose.health_timeout.
func composeHealthCheck(c *Compose) *Check {
	retries := int((c.HealthTimeout + defaultInterval - 1) / defaultInterval)
	return &Check{
		Compose:        &ComposeCheck{Services: ServiceList{Names: c.Services}, State: c.Health, File: c.File},
		Retries:        max(1, retries),
		Interval:       defaultInterval,
		AttemptTimeout: defaultAttemptTimeout,
	}
}

func (v *validator) check(p fieldPath, spec CheckSpec, c *Compose, stepEnv map[string]string) *Check {
	ch := &Check{
		Retries:        defaultRetries,
		Interval:       durationOr(spec.Interval, defaultInterval),
		StartPeriod:    time.Duration(spec.StartPeriod),
		AttemptTimeout: durationOr(spec.AttemptTimeout, defaultAttemptTimeout),
	}
	if spec.Retries != nil {
		if *spec.Retries < 1 {
			v.errorf(p.key("retries"), "must be at least 1")
		}
		ch.Retries = *spec.Retries
	}
	var kinds []string
	if spec.HTTP != nil {
		kinds = append(kinds, "http")
		ch.HTTP = v.httpCheck(p.key("http"), *spec.HTTP, stepEnv)
	}
	if spec.TCP != nil {
		kinds = append(kinds, "tcp")
		ch.TCP = v.tcpCheck(p.key("tcp"), *spec.TCP, stepEnv)
	}
	if spec.Container != nil {
		kinds = append(kinds, "container")
		ch.Container = v.containerCheck(p.key("container"), *spec.Container, stepEnv)
	}
	if spec.Compose != nil {
		kinds = append(kinds, "compose")
		ch.Compose = v.composeCheck(p.key("compose"), *spec.Compose, c)
	}
	if spec.Command != nil {
		kinds = append(kinds, "command")
		ch.Command = spec.Command
		if spec.Command.Run == "" {
			v.errorf(p.key("command").key("run"), "required")
		}
	}
	if len(kinds) != 1 {
		found := "none"
		if len(kinds) > 1 {
			found = strings.Join(kinds, ", ")
		}
		v.errorf(p, "expected exactly one check type among http, tcp, container, compose, command (found: %s)", found)
	}
	return ch
}

func (v *validator) httpCheck(p fieldPath, h HTTPCheck, stepEnv map[string]string) *HTTPCheck {
	if h.URL == "" {
		v.errorf(p.key("url"), "required")
	} else {
		v.checkURL(p.key("url"), h.URL, stepEnv)
	}
	if h.Method == "" {
		h.Method = "GET"
	} else if !httpMethodRe.MatchString(h.Method) {
		v.errorf(p.key("method"), "invalid value \"%s\" (e.g. GET, HEAD, POST)", h.Method)
	}
	if len(h.Status) == 0 {
		h.Status = StatusList{200}
	}
	for i, code := range h.Status {
		if code < 100 || code > 599 {
			v.errorf(p.key("status").index(i), "invalid HTTP status %d", code)
		}
	}
	v.interpolated(p.key("contains"), h.Contains, stepEnv)
	for _, name := range slices.Sorted(maps.Keys(h.Headers)) {
		if !headerNameRe.MatchString(name) {
			v.errorf(p.key("headers").key(name), "invalid header name")
		}
		v.interpolated(p.key("headers").key(name), h.Headers[name], stepEnv)
	}
	return &h
}

func (v *validator) tcpCheck(p fieldPath, t TCPCheck, stepEnv map[string]string) *TCPCheck {
	if t.Host == "" {
		t.Host = "127.0.0.1"
	}
	v.interpolated(p.key("host"), t.Host, stepEnv)
	slotPort := t.Port == 0 && slices.Contains(v.slotVars, VarPort)
	if !slotPort && (t.Port < 1 || t.Port > 65535) {
		v.errorf(p.key("port"), "required, between 1 and 65535")
	}
	return &t
}

func (v *validator) containerCheck(p fieldPath, c ContainerCheck, stepEnv map[string]string) *ContainerCheck {
	if c.Name == "" {
		v.errorf(p.key("name"), "required")
	}
	v.interpolated(p.key("name"), c.Name, stepEnv)
	c.State = v.expectedState(p.key("state"), c.State)
	return &c
}

func (v *validator) composeCheck(p fieldPath, cc ComposeCheck, c *Compose) *ComposeCheck {
	cc.State = v.expectedState(p.key("state"), cc.State)
	if len(cc.Services.Names) == 0 {
		cc.Services.All = true
	}
	for i, name := range cc.Services.Names {
		if !composeServiceRe.MatchString(name) {
			v.errorf(p.key("services").index(i), "invalid service name \"%s\"", name)
		}
	}
	if c != nil {
		cc.File = c.File
		return &cc
	}
	file, err := detectComposeFile(v.dir)
	if err != nil {
		v.errorf(p, "%v", err)
	}
	cc.File = file
	return &cc
}

func (v *validator) expectedState(p fieldPath, state string) string {
	switch state {
	case "":
		return StateRunning
	case StateRunning, StateHealthy:
		return state
	default:
		v.errorf(p, "invalid value \"%s\" (running or healthy)", state)
		return state
	}
}
