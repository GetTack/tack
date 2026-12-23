package config

import (
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Étapes produites par « uses: release », exécutées par tack lui-même.
const (
	UsesRelease = "release"

	ReleaseTrial      = "release/trial"
	ReleaseSwitch     = "release/switch"
	ReleaseWatch      = "release/watch"
	ReleaseStopOld    = "release/stop-old"
	ReleaseSwitchBack = "release/switch-back"
	ReleaseStopA      = "release/stop-a"
	ReleaseStopB      = "release/stop-b"
)

// Variables ajoutées aux commandes et aux checks de la section release.
const (
	VarSlot = "TACK_SLOT"
	VarPort = "TACK_PORT"
)

// SlotVars liste les variables propres à la section release.
var SlotVars = []string{VarSlot, VarPort}

// Emplacements : la production occupe l'un, l'essai se fait dans l'autre.
const (
	SlotA = "a"
	SlotB = "b"
)

const (
	defaultWatch = 30 * time.Second
	// Une requête perdue ne suffit pas à revenir en arrière.
	defaultWatchFailures = 3
)

// ReleaseSpec décrit une version testée à côté de la production, puis mise
// à sa place sans redémarrage.
type ReleaseSpec struct {
	Ports         []int      `yaml:"ports"`
	Door          *DoorSpec  `yaml:"door"`
	Start         string     `yaml:"start"`
	Switch        string     `yaml:"switch"`
	Stop          string     `yaml:"stop"`
	Check         *CheckSpec `yaml:"check"`
	Watch         *Duration  `yaml:"watch"`
	WatchFailures *int       `yaml:"watch_failures"`
	LiveCheck     *CheckSpec `yaml:"live_check"`
}

// DoorSpec décrit la porte de tack.
type DoorSpec struct {
	Listen    string   `yaml:"listen"`
	Protocols []string `yaml:"protocols"`
}

// Release est la section release résolue.
type Release struct {
	// Ports associe un port local à chaque emplacement ; nil s'ils ne sont
	// pas déclarés.
	Ports map[string]int
	// Door vaut nil si la bascule est faite par Switch.
	Door                *DoorSpec
	Start, Switch, Stop string
	// Check valide l'essai ; LiveCheck, la version en production pendant la
	// surveillance (à défaut, le même).
	Check, LiveCheck Check
	Watch            time.Duration
	// WatchFailures est le nombre d'échecs de suite qui, pendant la
	// surveillance, fait échouer la nouvelle version.
	WatchFailures int
}

// steps renvoie les étapes qui remplacent « uses: release ».
func (r *Release) steps(dir string, timeout time.Duration) []Step {
	step := func(name, uses, run, onFail string) Step {
		return Step{Name: name, Uses: uses, Run: run, Workdir: dir, Timeout: timeout, OnFail: onFail, Reversible: true}
	}
	trial := step("trial", ReleaseTrial, r.Start, OnFailAbort)
	trial.Check = &r.Check
	watch := step("watch", ReleaseWatch, "", OnFailRollback)
	watch.Timeout += r.Watch
	return []Step{
		trial,
		step("switch", ReleaseSwitch, r.Switch, OnFailRollback),
		watch,
		step("stop-old", ReleaseStopOld, r.Stop, OnFailContinue),
	}
}

// rollbackSteps renvoie le retour vers l'ancienne version, qui tourne encore.
func (r *Release) rollbackSteps(dir string) []Step {
	return []Step{{
		Name: "switch-back", Uses: ReleaseSwitchBack, Run: r.Switch, Workdir: dir,
		Timeout: defaultStepTimeout, Check: &r.Check, Reversible: true,
	}}
}

// downSteps arrête les deux emplacements : un essai interrompu a pu rester
// dans celui qui n'est pas en production.
func (r *Release) downSteps(dir string) []Step {
	step := func(name, uses string) Step {
		return Step{Name: name, Uses: uses, Run: r.Stop, Workdir: dir, Timeout: defaultStepTimeout, OnFail: OnFailAbort, Reversible: true}
	}
	return []Step{step("stop-a", ReleaseStopA), step("stop-b", ReleaseStopB)}
}

// ReleaseSteps renvoie les seules étapes de release : un rollback manuel ne
// reconstruit rien.
func (p *Project) ReleaseSteps() []Step {
	return slices.DeleteFunc(slices.Clone(p.Steps), func(s Step) bool { return !strings.HasPrefix(s.Uses, UsesRelease+"/") })
}

func (v *validator) release(spec *ReleaseSpec) *Release {
	if spec == nil {
		return nil
	}
	p := fieldPath{"release"}
	r := &Release{Start: spec.Start, Switch: spec.Switch, Stop: spec.Stop, Watch: defaultWatch, WatchFailures: defaultWatchFailures}
	for _, f := range []struct{ name, value string }{{"start", spec.Start}, {"stop", spec.Stop}} {
		if f.value == "" {
			v.errorf(p.key(f.name), "requis")
		}
	}
	if spec.Watch != nil {
		r.Watch = time.Duration(*spec.Watch)
	}
	if spec.WatchFailures != nil {
		if *spec.WatchFailures < 1 {
			v.errorf(p.key("watch_failures"), "doit valoir au moins 1")
		}
		r.WatchFailures = *spec.WatchFailures
	}
	r.Ports = v.releasePorts(p.key("ports"), spec.Ports)
	switch {
	case spec.Door != nil && spec.Switch != "":
		v.errorf(p.key("switch"), "interdit avec door : la porte fait la bascule")
	case spec.Door == nil && spec.Switch == "":
		v.errorf(p, "door ou switch est requis : l'un des deux fait la bascule")
	case spec.Door != nil:
		if len(spec.Ports) == 0 {
			v.errorf(p.key("ports"), "requis avec door (ex. [3001, 3002])")
		}
		r.Door = v.door(p.key("door"), *spec.Door, spec.Ports)
	}
	if spec.Check == nil {
		v.errorf(p.key("check"), "requis : sans lui, tack ne peut pas savoir si l'essai est réussi")
		return r
	}
	r.Check = v.releaseCheck(p.key("check"), *spec.Check, r)
	r.LiveCheck = r.Check
	if spec.LiveCheck != nil {
		if spec.LiveCheck.Retries != nil {
			v.warnf(p.key("live_check").key("retries"), "ignoré pendant la surveillance : utilisez release.watch_failures")
		}
		r.LiveCheck = v.releaseCheck(p.key("live_check"), *spec.LiveCheck, r)
	}
	return r
}

func (v *validator) releasePorts(p fieldPath, ports []int) map[string]int {
	if len(ports) == 0 {
		return nil
	}
	if len(ports) != 2 || ports[0] == ports[1] {
		v.errorf(p, "deux ports différents sont attendus, un par emplacement (ex. [3001, 3002])")
		return nil
	}
	for i, port := range ports {
		if port < 1 || port > 65535 {
			v.errorf(p.index(i), "entre 1 et 65535")
		}
	}
	return map[string]int{SlotA: ports[0], SlotB: ports[1]}
}

func (v *validator) door(p fieldPath, d DoorSpec, ports []int) *DoorSpec {
	_, port, err := net.SplitHostPort(d.Listen)
	n, convErr := strconv.Atoi(port)
	switch {
	case err != nil || convErr != nil || n < 1 || n > 65535:
		v.errorf(p.key("listen"), "adresse attendue sous la forme hôte:port (ex. 127.0.0.1:3000)")
	case slices.Contains(ports, n):
		v.errorf(p.key("listen"), "le port %d est déjà celui d'un emplacement", n)
	}
	if len(d.Protocols) == 0 {
		d.Protocols = []string{"tcp"}
	}
	for i, protocol := range d.Protocols {
		if protocol != "tcp" && protocol != "udp" {
			v.errorf(p.key("protocols").index(i), "« %s » invalide (tcp ou udp)", protocol)
		} else if slices.Index(d.Protocols, protocol) != i {
			v.errorf(p.key("protocols").index(i), "« %s » listé deux fois", protocol)
		}
	}
	return &d
}

// releaseCheck résout un check qui dispose en plus des variables SlotVars.
// Sans port, un check tcp vise celui de l'emplacement.
func (v *validator) releaseCheck(p fieldPath, spec CheckSpec, r *Release) Check {
	if spec.Compose != nil {
		v.errorf(p.key("compose"), "indisponible dans release, où chaque emplacement est un projet compose distinct : utilisez http, tcp, container ou command")
		return Check{}
	}
	v.slotVars = []string{VarSlot}
	if r.Ports != nil {
		v.slotVars = SlotVars
	}
	defer func() { v.slotVars = nil }()
	return *v.check(p, spec, nil, nil)
}

// expandRelease remplace « uses: release » par ses étapes.
func (v *validator) expandRelease(p fieldPath, spec StepSpec, r *Release) []Step {
	if r == nil {
		v.errorf(p.key("uses"), "release demande une section release")
		return nil
	}
	if spec.Name != "" || spec.Run != "" || spec.Workdir != "" || spec.Env != nil || spec.Check != nil || spec.OnFail != "" || spec.Reversible != nil {
		v.errorf(p, "seul timeout peut accompagner uses: release")
	}
	return r.steps(v.dir, durationOr(spec.Timeout, defaultStepTimeout))
}

// checkReleaseOrder vérifie que release est la seule étape d'activation et
// que rien ne peut échouer après elle : l'ancienne version est arrêtée, il
// n'y aurait plus de retour possible.
func (v *validator) checkReleaseOrder(f *File, p *Project) {
	if p.Release == nil {
		return
	}
	if f.Rollback != nil {
		v.errorf(fieldPath{"rollback"}, "interdit avec release, qui fournit son propre retour en arrière")
	}
	position := slices.IndexFunc(f.Steps, func(s StepSpec) bool { return s.Uses == UsesRelease })
	if position < 0 {
		v.errorf(fieldPath{"release"}, "section inutilisée : ajoutez « - uses: release » dans steps")
		return
	}
	for _, s := range p.Steps {
		at := fieldPath{"steps"}.index(s.index)
		switch {
		case s.index == position:
		case f.Steps[s.index].Uses == UsesRelease:
			v.errorf(at.key("uses"), "release ne peut être utilisé qu'une fois")
		case s.Activates():
			v.errorf(at, "avec release, aucune autre étape ne peut activer la version (on_fail: rollback, compose/up)")
		case s.index > position && s.OnFail != OnFailContinue:
			v.errorf(at.key("on_fail"), "doit valoir continue après release : la nouvelle version est déjà en production")
		}
	}
}
