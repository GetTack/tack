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
			v.errorf(p.key(f.name), "required")
		}
		v.checkPlaceholder(p.key(f.name), f.value)
	}
	v.checkPlaceholder(p.key("switch"), spec.Switch)
	if spec.Watch != nil {
		r.Watch = time.Duration(*spec.Watch)
	}
	if spec.WatchFailures != nil {
		if *spec.WatchFailures < 1 {
			v.errorf(p.key("watch_failures"), "must be at least 1")
		}
		r.WatchFailures = *spec.WatchFailures
	}
	r.Ports = v.releasePorts(p.key("ports"), spec.Ports)
	switch {
	case spec.Door != nil && spec.Switch != "":
		v.errorf(p.key("switch"), "not allowed with door: the door does the switch")
	case spec.Door == nil && spec.Switch == "":
		v.errorf(p, "door or switch is required: one of them does the switch")
	case spec.Door != nil:
		if len(spec.Ports) == 0 {
			v.errorf(p.key("ports"), "required with door (e.g. [3001, 3002])")
		}
		r.Door = v.door(p.key("door"), *spec.Door, spec.Ports)
	}
	if spec.Check == nil {
		v.errorf(p.key("check"), "required: without it, tack cannot tell whether the trial succeeded")
		return r
	}
	r.Check = v.releaseCheck(p.key("check"), *spec.Check, r)
	r.LiveCheck = r.Check
	if spec.LiveCheck != nil {
		if spec.LiveCheck.Retries != nil {
			v.warnf(p.key("live_check").key("retries"), "ignored during the watch: use release.watch_failures")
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
		v.errorf(p, "expected two different ports, one per slot (e.g. [3001, 3002])")
		return nil
	}
	for i, port := range ports {
		if port < 1 || port > 65535 {
			v.errorf(p.index(i), "must be between 1 and 65535")
		}
	}
	return map[string]int{SlotA: ports[0], SlotB: ports[1]}
}

func (v *validator) door(p fieldPath, d DoorSpec, ports []int) *DoorSpec {
	_, port, err := net.SplitHostPort(d.Listen)
	n, convErr := strconv.Atoi(port)
	switch {
	case err != nil || convErr != nil || n < 1 || n > 65535:
		v.errorf(p.key("listen"), "expected an address like host:port (e.g. 127.0.0.1:3000)")
	case slices.Contains(ports, n):
		v.errorf(p.key("listen"), "port %d is already used by a slot", n)
	}
	if len(d.Protocols) == 0 {
		d.Protocols = []string{"tcp"}
	}
	for i, protocol := range d.Protocols {
		if protocol != "tcp" && protocol != "udp" {
			v.errorf(p.key("protocols").index(i), "invalid value \"%s\" (tcp or udp)", protocol)
		} else if slices.Index(d.Protocols, protocol) != i {
			v.errorf(p.key("protocols").index(i), "\"%s\" is listed twice", protocol)
		}
	}
	return &d
}

// releaseCheck résout un check qui dispose en plus des variables SlotVars.
// Sans port, un check tcp vise celui de l'emplacement.
func (v *validator) releaseCheck(p fieldPath, spec CheckSpec, r *Release) Check {
	if spec.Compose != nil {
		v.errorf(p.key("compose"), "not available in release, where each slot is a separate compose project: use http, tcp, container or command")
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
		v.errorf(p.key("uses"), "release needs a release section")
		return nil
	}
	if spec.Name != "" || spec.Run != "" || spec.Workdir != "" || spec.Env != nil || spec.Check != nil || spec.OnFail != "" || spec.Reversible != nil {
		v.errorf(p, "only timeout can be set next to uses: release")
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
		v.errorf(fieldPath{"rollback"}, "not allowed with release, which provides its own rollback")
	}
	position := slices.IndexFunc(f.Steps, func(s StepSpec) bool { return s.Uses == UsesRelease })
	if position < 0 {
		v.errorf(fieldPath{"release"}, "unused section: add \"- uses: release\" to steps")
		return
	}
	for _, s := range p.Steps {
		at := fieldPath{"steps"}.index(s.index)
		switch {
		case s.index == position:
		case f.Steps[s.index].Uses == UsesRelease:
			v.errorf(at.key("uses"), "release can only be used once")
		case s.Activates():
			v.errorf(at, "with release, no other step can activate the version (on_fail: rollback, compose/up)")
		case s.index > position && s.OnFail != OnFailContinue:
			v.errorf(at.key("on_fail"), "must be continue after release: the new version is already live")
		}
	}
}
