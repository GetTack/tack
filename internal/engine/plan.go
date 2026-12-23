package engine

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/gitx"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// Plan affiche ce que ferait Deploy, sans rien exécuter ni modifier. Il
// renvoie 0 si le déploiement pourrait démarrer, 1 si la source Git serait
// refusée, 4 si la configuration est invalide.
func Plan(opts DeployOptions) int {
	s := &session{opts: opts.Options}
	s.setLogger(nil)
	if code := s.loadConfig(config.Options{}); code != 0 {
		return code
	}
	p, con := s.proj, s.con
	code := ExitSucceeded
	con.printf("%s · %s · simulation: nothing is run\n", p.Name, opts.ConfigPath)

	if p.EnvFile != "" {
		con.printf("  secrets    %s (set in %s)\n", p.EnvFile, p.EnvFileFrom)
	}
	tag := "?"
	src, err := gitx.Inspect(context.Background(), p.Dir)
	switch {
	case err != nil:
		con.printf("  source     ✗ %v\n", err)
		code = ExitFailed
	case src.SHA == "":
		con.printf("  source     no Git: the version will carry the deployment date\n")
	default:
		tag = src.ShortSHA()
		branch := src.Branch
		if branch == "" {
			branch = "detached HEAD"
		}
		con.printf("  source     %s (%s)\n", tag, branch)
		if src.Dirty() && !opts.AllowDirty {
			con.printf("             ✗ refused without --allow-dirty, files modified since this commit: %s\n", strings.Join(src.Modified, ", "))
			code = ExitFailed
		}
	}
	if p.Git.Autodeploy {
		con.printf("  autodeploy each new commit of %s/%s, looking every %s\n", p.Git.Remote, p.Git.Branch, p.Git.CheckInterval())
	}
	switch {
	case (opts.Pull || p.Git.Pull) && err == nil && src.SHA == "":
		con.printf("  git        ✗ %v\n", errPullWithoutGit)
		code = ExitFailed
	case opts.Pull || p.Git.Pull:
		con.printf("  git        fetch + merge --ff-only of %s/%s before deploying (tack.yml is read again if HEAD changes)\n", p.Git.Remote, p.Git.Branch)
	default:
		con.printf("  git        no pull (git.pull: false, without --pull)\n")
	}

	history, err := state.New(state.Root(), p.Name).List()
	if err != nil {
		con.printf("  history    ✗ %v\n", err)
	}
	pv := NewPreview(p, history, tag)
	con.printf("  live       %s\n", orNone(pv.LiveTag, pv.LiveID))
	if p.Release != nil {
		planRelease(con, p.Release, pv.TrialSlot)
	}
	switch {
	case p.Rollback == nil:
		con.printf("  rollback   none (no rollback block)\n")
	case pv.TargetTag == "":
		con.printf("  rollback   no previous version: a failed activation would end as FAILED\n")
	default:
		con.printf("  rollback   to %s if an activation step fails\n", orNone(pv.TargetTag, pv.TargetID))
	}
	con.printf("  timeout    %s (the rollback has its own limit, of the same length)\n", logx.FormatDuration(p.Timeout))

	con.printf("\nsteps\n")
	planSteps(con, pv.Steps, p.Compose, true)
	if p.Rollback != nil {
		con.printf("\nrollback (TACK_TAG = %s, TACK_KIND = rollback; on_fail ignored)\n", orNone(pv.TargetTag, ""))
		planSteps(con, p.Rollback, p.Compose, false)
	}
	con.printf("\nnotifications\n")
	if len(p.Notify.Channels) == 0 {
		con.printf("  none\n")
	}
	for i, c := range p.Notify.Channels {
		con.printf("  %d. %s: %s\n", i+1, c.Type, strings.Join(c.Events, ", "))
	}
	return code
}

func orNone(tag, id string) string {
	switch {
	case tag == "":
		return "none"
	case id == "":
		return tag
	default:
		return fmt.Sprintf("%s (%s)", tag, id)
	}
}

func planRelease(con console, r *config.Release, trial string) {
	desc := "slot " + trial
	if port := r.Ports[trial]; port != 0 {
		desc += fmt.Sprintf(" (port %d)", port)
	}
	con.printf("  trial      %s, without visitors; then switch\n", desc)
	if r.Door != nil {
		con.printf("  door       %s (%s)\n", r.Door.Listen, strings.Join(r.Door.Protocols, ", "))
	}
	con.printf("  watched    %s after the switch, back after %d failures in a row if the old version responds\n", logx.FormatDuration(r.Watch), r.WatchFailures)
}

func planSteps(con console, steps []config.Step, c *config.Compose, main bool) {
	for i, s := range steps {
		var props []string
		if main {
			onFail := s.OnFail
			if s.Activates() {
				onFail += " (activation)"
			}
			props = append(props, "on_fail: "+onFail)
		}
		props = append(props, "timeout "+logx.FormatDuration(s.Timeout))
		if !s.Reversible {
			props = append(props, "not reversible")
		}
		label := fmt.Sprintf("%d. %s", i+1, s.Name)
		con.printf("  %s %s %s\n", label, dots("  ", label), strings.Join(props, " · "))
		switch {
		case s.Uses == config.UsesPrune:
			con.printf("       (tack) deletes images of %s beyond %d versions; keeps the current version, the live one and the rollback target\n",
				strings.Join(c.Repositories, ", "), c.KeepImages)
		case s.Run != "":
			for _, line := range strings.Split(strings.TrimRight(s.Run, "\n"), "\n") {
				con.printf("       $ %s\n", line)
			}
		}
		if s.Check != nil {
			con.printf("       check %s · %d × %s", DescribeCheck(*s.Check), s.Check.Retries, logx.FormatDuration(s.Check.Interval))
			if s.Check.StartPeriod > 0 {
				con.printf(", start_period %s", logx.FormatDuration(s.Check.StartPeriod))
			}
			con.printf("\n")
		}
	}
}

// DescribeCheck résume un check en une ligne.
func DescribeCheck(c config.Check) string {
	switch {
	case c.HTTP != nil:
		status := make([]string, len(c.HTTP.Status))
		for i, code := range c.HTTP.Status {
			status[i] = strconv.Itoa(code)
		}
		desc := fmt.Sprintf("http %s %s → %s", c.HTTP.Method, c.HTTP.URL, strings.Join(status, ","))
		if c.HTTP.Contains != "" {
			desc += fmt.Sprintf(" containing \"%s\"", c.HTTP.Contains)
		}
		return desc
	case c.TCP != nil:
		if c.TCP.Port == 0 {
			return fmt.Sprintf("tcp %s:${%s}", c.TCP.Host, config.VarPort)
		}
		return fmt.Sprintf("tcp %s:%d", c.TCP.Host, c.TCP.Port)
	case c.Container != nil:
		return fmt.Sprintf("container %s %s", c.Container.Name, c.Container.State)
	case c.Compose != nil:
		services := "all"
		if !c.Compose.Services.All {
			services = strings.Join(c.Compose.Services.Names, ",")
		}
		return fmt.Sprintf("compose %s %s", services, c.Compose.State)
	default:
		return "command $ " + c.Command.Run
	}
}
