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
const Placeholder = "A_REMPLACER"

func (v *validator) steps(base fieldPath, specs []StepSpec, c *Compose, r *Release, list stepList) []Step {
	if len(specs) == 0 {
		v.errorf(base, "au moins une étape est requise")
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
		v.errorf(p.key("name"), "requis (sauf pour une étape uses)")
	case s.Name != "" && !stepNameRe.MatchString(s.Name):
		v.errorf(p.key("name"), "« %s » invalide : caractères a-z, 0-9 et -, sans - initial", s.Name)
	}
	if spec.Run == "" && spec.Check == nil && spec.Uses == "" {
		v.errorf(p, "étape vide : run, check ou uses est requis")
	}
	if strings.Contains(spec.Run, Placeholder) {
		v.errorf(p.key("run"), "commande du modèle à remplacer par la vôtre (%s) : tack ne déploie rien tant qu'elle est là", Placeholder)
	}
	switch {
	case list == downSteps && spec.OnFail == OnFailRollback:
		v.errorf(p.key("on_fail"), "rollback n'a pas de sens dans le bloc down (abort ou continue)")
	case list == rollbackSteps && spec.OnFail != "":
		v.warnf(p.key("on_fail"), "ignoré dans le bloc rollback : tout échec y arrête le rollback")
	case s.OnFail == "":
		s.OnFail = OnFailAbort
	case s.OnFail != OnFailAbort && s.OnFail != OnFailRollback && s.OnFail != OnFailContinue:
		v.errorf(p.key("on_fail"), "« %s » invalide (abort, rollback ou continue)", s.OnFail)
	}
	for _, name := range slices.Sorted(maps.Keys(spec.Env)) {
		if !varNameRe.MatchString(name) {
			v.errorf(p.key("env").key(name), "nom de variable invalide")
		}
	}
	if spec.Check != nil {
		s.Check = v.check(p.key("check"), *spec.Check, c, spec.Env)
	}
	return s
}

// expandUses développe un raccourci compose/* en étape concrète. Une étape
// uses peut surcharger name, timeout, on_fail, check et env, pas run.
func (v *validator) expandUses(p fieldPath, spec StepSpec, c *Compose, list stepList, s *Step) {
	up := p.key("uses")
	switch spec.Uses {
	case UsesPull, UsesBuild, UsesUp, UsesPrune:
		if list == rollbackSteps {
			v.errorf(up, "%s est interdit dans le bloc rollback : utilisez compose/rollback", spec.Uses)
			return
		}
		if list == downSteps {
			v.errorf(up, "%s est interdit dans le bloc down : utilisez compose/stop", spec.Uses)
			return
		}
	case UsesRollback:
		if list != rollbackSteps {
			v.errorf(up, "compose/rollback est réservé au bloc rollback")
			return
		}
	case UsesStop:
		if list != downSteps {
			v.errorf(up, "compose/stop est réservé au bloc down")
			return
		}
	default:
		v.errorf(up, "raccourci « %s » inconnu (compose/pull, compose/build, compose/up, compose/prune, compose/rollback, compose/stop, release)", spec.Uses)
		return
	}
	if c == nil {
		v.errorf(up, "%s demande une section compose", spec.Uses)
		return
	}
	for _, f := range []struct {
		name string
		set  bool
	}{{"run", spec.Run != ""}, {"workdir", spec.Workdir != ""}, {"reversible", spec.Reversible != nil}} {
		if f.set {
			v.errorf(p.key(f.name), "interdit avec uses")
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
			v.errorf(p.key("retries"), "doit valoir au moins 1")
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
			v.errorf(p.key("command").key("run"), "requis")
		}
	}
	if len(kinds) != 1 {
		found := "aucun"
		if len(kinds) > 1 {
			found = strings.Join(kinds, ", ")
		}
		v.errorf(p, "exactement un type de check est attendu parmi http, tcp, container, compose, command (trouvé : %s)", found)
	}
	return ch
}

func (v *validator) httpCheck(p fieldPath, h HTTPCheck, stepEnv map[string]string) *HTTPCheck {
	if h.URL == "" {
		v.errorf(p.key("url"), "requis")
	} else {
		v.checkURL(p.key("url"), h.URL, stepEnv)
	}
	if h.Method == "" {
		h.Method = "GET"
	} else if !httpMethodRe.MatchString(h.Method) {
		v.errorf(p.key("method"), "« %s » invalide (ex. GET, HEAD, POST)", h.Method)
	}
	if len(h.Status) == 0 {
		h.Status = StatusList{200}
	}
	for i, code := range h.Status {
		if code < 100 || code > 599 {
			v.errorf(p.key("status").index(i), "statut HTTP %d invalide", code)
		}
	}
	v.interpolated(p.key("contains"), h.Contains, stepEnv)
	for _, name := range slices.Sorted(maps.Keys(h.Headers)) {
		if !headerNameRe.MatchString(name) {
			v.errorf(p.key("headers").key(name), "nom d'en-tête invalide")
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
		v.errorf(p.key("port"), "requis, entre 1 et 65535")
	}
	return &t
}

func (v *validator) containerCheck(p fieldPath, c ContainerCheck, stepEnv map[string]string) *ContainerCheck {
	if c.Name == "" {
		v.errorf(p.key("name"), "requis")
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
			v.errorf(p.key("services").index(i), "nom de service « %s » invalide", name)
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
		v.errorf(p, "« %s » invalide (running ou healthy)", state)
		return state
	}
}
