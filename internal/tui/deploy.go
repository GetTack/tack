package tui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/process"
	"github.com/gettack/tack/internal/state"
)

func (m *model) drawPlan(c *canvas) {
	p := m.current()
	if p.Config == nil {
		_, long := problem(p)
		c.put(2, 2, cut("! "+long, c.w-4), warn)
		drawKeys(c, hint{"Esc", "back"})
		return
	}
	if p.SourceErr != nil {
		c.put(2, 2, "Nothing to deploy yet", bold)
		c.putWrapped(2, 4, c.w-4, c.h-8, "! "+p.SourceErr.Error(), warn)
		drawKeys(c, hint{"Esc", "back"})
		return
	}
	pv := engine.NewPreview(p.Config, p.Records, p.Source.ShortSHA())
	x := 2
	if pv.LiveTag != "" {
		x = c.put(x, 2, pv.LiveTag, plain)
		x = c.put(x, 2, "  ──▶  ", blue)
	}
	if p.Source.SHA == "" {
		c.put(x, 2, "new version", bold)
	} else {
		c.put(x, 2, p.Source.ShortSHA(), bold)
	}
	c.put(2, 3, cut(m.sourceSummary(p), c.w-4), dim)
	c.right(2, cutPath(p.ConfigPath, c.w-40), dim)
	y := 5
	if p.Config.EnvFile != "" {
		c.put(2, 4, cut("secrets from "+p.Config.EnvFile+", set in "+p.Config.EnvFileFrom, c.w-4), dim)
		y++
	}
	if p.AheadTotal > 0 {
		room := max(1, min(4, c.h-24))
		drawCommits(c, p, y, room, c.w-2)
		y += min(room, p.AheadTotal) + 1
	}

	column := 60
	if m.compact() {
		column = 46
	}
	c.put(2, y, "What tack will do", dim)
	c.put(column+2, y, "If it fails", dim)
	y++
	room := max(1, c.h-y-6)
	for i, s := range pv.Steps {
		if i == room-1 && len(pv.Steps) > room {
			c.put(2, y, fmt.Sprintf("and %s more", count(len(pv.Steps)-i, "step")), dim)
			y++
			break
		}
		c.put(2, y, cut(s.Name, 13), bold)
		c.put(16, y, cut(describeStep(p, pv, s), column-16), plain)
		text, st := describeFailure(pv, s)
		c.put(column+2, y, cut(text, c.w-column-4), st)
		y++
	}
	y++
	switch names := irreversible(pv.Steps); {
	case p.Source.SHA == "" && p.Config.Git.Pull:
		c.put(2, y, "! git.pull needs a Git repository: tack will refuse to deploy", warn)
	case p.Source.Dirty():
		c.put(2, y, cut("! tack will refuse to deploy, files modified since the last commit: "+strings.Join(p.Source.Modified, ", "), c.w-4), warn)
	case len(names) > 0:
		c.put(2, y, cut("! not undone by a rollback: "+strings.Join(names, ", "), c.w-4), warn)
	}
	if usual := usualDuration(p.Records); usual > 0 {
		c.put(2, y+1, "Usual duration: "+logx.FormatDuration(usual)+".", dim)
	}
	hints := []hint{{"↵", "deploy"}, {"Esc", "cancel"}}
	if !p.Config.Git.Pull && p.Source.SHA != "" {
		label := "with git pull"
		if m.withPull {
			label = "without git pull"
		}
		hints = append(hints, hint{"g", label})
	}
	drawKeys(c, hints...)
}

func (m *model) sourceSummary(p *inventory.Project) string {
	if p.Source.SHA == "" {
		return "no Git: it will carry the deployment date"
	}
	branch := p.Source.Branch
	if branch == "" {
		branch = "detached HEAD"
	}
	text := "branch " + branch
	switch {
	case p.AheadTotal > 0:
		text = count(p.AheadTotal, "commit") + ", " + text
	case p.LiveTag != "" && p.LiveTag == p.Source.ShortSHA():
		text += ", already live: the same version will be deployed again"
	}
	if m.withPull {
		text += fmt.Sprintf("; updated from %s/%s before deploying", p.Config.Git.Remote, p.Config.Git.Branch)
	}
	return text
}

func describeStep(p *inventory.Project, pv engine.Preview, s config.Step) string {
	r := p.Config.Release
	switch s.Uses {
	case config.ReleaseTrial:
		return "starts alongside" + portSuffix(r.Ports[pv.TrialSlot]) + ", then " + engine.DescribeCheck(*s.Check)
	case config.ReleaseSwitch:
		if r.Door == nil {
			return firstLine(s.Run)
		}
		return fmt.Sprintf("door %s moves to port %d", portOf(r.Door.Listen), r.Ports[pv.TrialSlot])
	case config.ReleaseWatch:
		return "watches for " + logx.FormatDuration(r.Watch)
	case config.ReleaseStopOld:
		return "stops " + pv.LiveTag
	case config.UsesPrune:
		return "deletes old images"
	}
	if s.Run == "" && s.Check != nil {
		return engine.DescribeCheck(*s.Check)
	}
	return firstLine(s.Run)
}

func firstLine(script string) string {
	first, rest, _ := strings.Cut(strings.TrimSpace(script), "\n")
	if rest != "" {
		first += " …"
	}
	return first
}

func describeFailure(pv engine.Preview, s config.Step) (string, style) {
	switch {
	case s.OnFail == config.OnFailContinue:
		return "a warning, nothing more", dim
	case s.OnFail == config.OnFailRollback && pv.TargetTag == "":
		return "fails, with no version to go back to", warn
	case s.OnFail == config.OnFailRollback:
		return "back to " + pv.TargetTag, warn
	case s.Uses == config.ReleaseTrial:
		return "the trial is removed", dim
	}
	return "it stops there", dim
}

func irreversible(steps []config.Step) []string {
	var names []string
	for _, s := range steps {
		if !s.Reversible {
			names = append(names, s.Name)
		}
	}
	return names
}

func (m *model) drawDeploy(c *canvas) {
	if m.pending != nil {
		left := max(1, int(math.Ceil(m.pending.at.Sub(m.now).Seconds())))
		c.put(2, 2, fmt.Sprintf("Starting as %s in %d s", process.SuperuserName, left), bold)
		c.putWrapped(2, 4, c.w-4, 3, "! A badly written step would have full rights on this server. A dedicated account limits the damage.", warn)
		drawKeys(c, hint{"Esc", "cancel"})
		return
	}
	r := m.record()
	if r == nil {
		m.drawLaunching(c)
		return
	}
	x := c.put(2, 2, r.Tag, bold)
	m.drawVerdict(c, x+2, r)
	steps := shownSteps(r)
	usual := usualSteps(m.current().Records, shownSteps)
	// La sortie garde au moins six lignes.
	room := max(1, c.h-16)
	first := max(0, min(activeStep(steps)-room/2, len(steps)-room))
	shown := steps[first:min(len(steps), first+room)]
	for i, s := range shown {
		m.drawStep(c, 4+i, s, usual[s.Name])
	}
	m.drawVisitors(c, r)
	y := 5 + max(6, len(shown))
	c.put(2, y, "Output", dim)
	if m.log.id == r.ID {
		tail := max(0, c.h-4-y)
		drawLogLines(c, m.log.lines[max(0, len(m.log.lines)-tail):], y+1, c.w-2)
	}
	m.drawDeployKeys(c)
}

func (m *model) drawVerdict(c *canvas, x int, r *state.Record) {
	if r.Running() {
		word := "running"
		if r.Kind == state.KindDown {
			word = "stopping"
		}
		if r.Status == state.StatusRollingBack {
			word = "rolling back"
		} else if run := m.runs[r.Project]; run != nil && run.interrupted && m.ownsRun() {
			word = "interruption requested"
		}
		c.put(x, 2, word, blue)
		c.right(2, logx.FormatDuration(m.now.Sub(r.StartedAt)), dim)
		return
	}
	_, word, s := outcome(r)
	if state.IsFinal(r.Status) {
		word += " in " + logx.FormatDuration(r.Duration())
	}
	c.put(x, 2, word, s)
	text, ts := r.Error, bad
	if text == "" && len(r.Warnings) > 0 {
		text, ts = "! "+r.Warnings[0], warn
	}
	c.put(2, 3, cut(text, c.w-4), ts)
}

// drawLaunching couvre le temps où la commande n'a pas encore d'enregistrement,
// et ses refus : verrou détenu ou configuration invalide.
func (m *model) drawLaunching(c *canvas) {
	run := m.runs[m.current().Name]
	switch {
	case m.launchErr != nil:
		c.put(2, 2, cut("✗ "+m.launchErr.Error(), c.w-4), bad)
	case run == nil:
		c.put(2, 2, "this deployment is no longer in the history", dim)
	case !run.done:
		c.put(2, 2, m.spin()+" starting", blue)
	default:
		c.put(2, 2, "tack refused to start", bad)
		lines := strings.Split(strings.TrimSpace(run.console()), "\n")
		y := 4
		for _, line := range lines[max(0, len(lines)-(c.h-8)):] {
			y = c.putWrapped(2, y, c.w-4, max(1, c.h-3-y), line, plain)
		}
	}
	m.drawDeployKeys(c)
}

func (m *model) drawDeployKeys(c *canvas) {
	switch {
	case m.confirmStop:
		text := "Interrupt this deployment? After the switch, tack goes back to the previous version."
		if r := m.record(); r != nil && r.Kind == state.KindDown {
			text = "Interrupt this stop? Part of the project may keep running."
		}
		c.put(2, c.h-3, text, warn)
		drawKeys(c, hint{"↵", "interrupt"}, hint{"Esc", "continue"})
	case m.deployFinished():
		drawKeys(c, hint{"↵", "done"}, hint{"l", "full log"})
	case m.canStop():
		drawKeys(c, hint{"Esc", "leave it running"}, hint{"Ctrl+C", "interrupt"})
	default:
		drawKeys(c, hint{"Esc", "leave it running"}, hint{"l", "full log"})
	}
}

// shownSteps renvoie les étapes de r, suivies de celles du retour en arrière.
func shownSteps(r *state.Record) []state.StepResult {
	if r.Rollback == nil {
		return r.Steps
	}
	return slices.Concat(r.Steps, r.Rollback.Steps)
}

// activeStep renvoie l'indice de la dernière étape commencée.
func activeStep(steps []state.StepResult) int {
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].StartedAt != nil {
			return i
		}
	}
	return 0
}

func (m *model) drawStep(c *canvas, y int, s state.StepResult, usual time.Duration) {
	name := cut(s.Name, 15)
	switch s.Status {
	case state.StepOK:
		c.put(2, y, "✓", good)
		c.put(4, y, name, plain)
		c.put(20, y, logx.FormatDuration(s.Duration()), dim)
	case state.StepFailed:
		c.put(2, y, "✗", bad)
		c.put(4, y, name, plain)
		c.put(20, y, "failed", bad)
	case state.StepRunning, state.StepChecking:
		c.put(2, y, m.spin(), blue)
		c.put(4, y, name, plain)
		elapsed := m.now.Sub(*s.StartedAt)
		if usual < time.Second {
			c.put(20, y, logx.FormatDuration(elapsed), blue)
			return
		}
		// La barre compare au temps habituel : elle ne se dit jamais finie.
		const w = 14
		n := min(w-1, int(w*elapsed/usual))
		x := c.put(20, y, strings.Repeat("█", n), blue)
		c.put(x, y, strings.Repeat("░", w-n), relief1)
	case state.StepSkipped:
		c.put(2, y, "·", dim)
		c.put(4, y, name, dim)
		c.put(20, y, "not run", dim)
	default:
		c.put(2, y, "·", dim)
		c.put(4, y, name, dim)
	}
}

// drawVisitors dit quelle version reçoit les visiteurs, d'après les étapes.
func (m *model) drawVisitors(c *canvas, r *state.Record) {
	const x = 40
	c.put(x, 4, "Your visitors see", dim)
	tag, note, s := visitorsSee(r)
	end := c.put(x, 5, tag, bold)
	c.put(end+2, 5, cut(note, c.w-end-4), s)
	if m.log.id != r.ID {
		return
	}
	var results []bool
	for _, l := range m.log.lines {
		if ok, isCheck := checkResult(l); isCheck {
			results = append(results, ok)
		}
	}
	if len(results) == 0 {
		return
	}
	c.put(x, 7, "Tests", dim)
	for i, ok := range results[max(0, len(results)-(c.w-x-2)/2):] {
		// Le signe change aussi : la couleur seule ne suffit pas.
		if ok {
			c.put(x+i*2, 8, "■", good)
		} else {
			c.put(x+i*2, 8, "□", bad)
		}
	}
}

func visitorsSee(r *state.Record) (tag, note string, s style) {
	previous := r.PreviousTag
	if previous == "" {
		previous = "nothing"
	}
	switch {
	case r.Kind == state.KindDown && r.Status == state.StatusSucceeded:
		return "nothing", "project stopped", dim
	case r.Kind == state.KindDown && state.IsFinal(r.Status):
		return "uncertain", "stop not finished", warn
	case r.Kind == state.KindDown:
		return previous, "stopping", blue
	case r.Status == state.StatusSucceeded, r.Confirmed:
		return r.Tag, "the new version", good
	case r.Status == state.StatusRolledBack && r.Rollback != nil:
		return r.Rollback.TargetTag, "back online", good
	case !r.Activated:
		return previous, "not touched yet", good
	case r.Slot == "" || state.IsFinal(r.Status):
		// Sans release, l'activation remplace la version en place.
		return "uncertain", "activation started", warn
	}
	for _, step := range r.Steps {
		if step.Name == "switch" && step.Status == state.StepOK {
			return r.Tag, "being watched", blue
		}
	}
	return previous, "switching", blue
}

// checkResult lit le résultat d'un essai de check dans une ligne de tack.
func checkResult(l logLine) (ok, isCheck bool) {
	if !l.fromTack() {
		return false, false
	}
	switch {
	case strings.HasPrefix(l.text, "check "):
		return strings.Contains(l.text, " passed (attempt "), true
	case strings.HasPrefix(l.text, "watch (slot "):
		return false, true
	}
	return false, false
}
