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
	con.printf("%s · %s · simulation : rien n'est exécuté\n", p.Name, opts.ConfigPath)

	tag := "?"
	src, err := gitx.Inspect(context.Background(), p.Dir)
	switch {
	case err != nil:
		con.printf("  source     ✗ %v\n", err)
		code = ExitFailed
	case src.SHA == "":
		con.printf("  source     sans Git : la version portera la date du déploiement\n")
	default:
		tag = src.ShortSHA()
		branch := src.Branch
		if branch == "" {
			branch = "HEAD détachée"
		}
		con.printf("  source     %s (%s)\n", tag, branch)
		if src.Dirty && !opts.AllowDirty {
			con.printf("             ✗ fichiers suivis modifiés : refusé sans --allow-dirty\n")
			code = ExitFailed
		}
	}
	switch {
	case (opts.Pull || p.Git.Pull) && err == nil && src.SHA == "":
		con.printf("  git        ✗ %v\n", errPullWithoutGit)
		code = ExitFailed
	case opts.Pull || p.Git.Pull:
		con.printf("  git        fetch + merge --ff-only de %s/%s avant de déployer (tack.yml relu si HEAD change)\n", p.Git.Remote, p.Git.Branch)
	default:
		con.printf("  git        sans pull (git.pull: false, sans --pull)\n")
	}

	history, err := state.New(state.Root(), p.Name).List()
	if err != nil {
		con.printf("  historique ✗ %v\n", err)
	}
	pv := NewPreview(p, history, tag)
	con.printf("  en prod    %s\n", orNone(pv.LiveTag, pv.LiveID))
	if p.Release != nil {
		planRelease(con, p.Release, pv.TrialSlot)
	}
	switch {
	case p.Rollback == nil:
		con.printf("  rollback   aucun (pas de bloc rollback)\n")
	case pv.TargetTag == "":
		con.printf("  rollback   aucune version précédente : un échec d'activation donnerait FAILED\n")
	default:
		con.printf("  rollback   vers %s si une étape d'activation échoue\n", orNone(pv.TargetTag, pv.TargetID))
	}
	con.printf("  timeout    %s (le rollback a son propre budget, de même durée)\n", logx.FormatDuration(p.Timeout))

	con.printf("\nétapes\n")
	planSteps(con, pv.Steps, p.Compose, true)
	if p.Rollback != nil {
		con.printf("\nrollback (TACK_TAG = %s, TACK_KIND = rollback ; on_fail ignoré)\n", orNone(pv.TargetTag, ""))
		planSteps(con, p.Rollback, p.Compose, false)
	}
	con.printf("\nnotifications\n")
	if len(p.Notify.Channels) == 0 {
		con.printf("  aucune\n")
	}
	for i, c := range p.Notify.Channels {
		con.printf("  %d. %s : %s\n", i+1, c.Type, strings.Join(c.Events, ", "))
	}
	return code
}

func orNone(tag, id string) string {
	switch {
	case tag == "":
		return "aucune"
	case id == "":
		return tag
	default:
		return fmt.Sprintf("%s (%s)", tag, id)
	}
}

func planRelease(con console, r *config.Release, trial string) {
	desc := "emplacement " + trial
	if port := r.Ports[trial]; port != 0 {
		desc += fmt.Sprintf(" (port %d)", port)
	}
	con.printf("  essai      %s, sans visiteurs ; puis bascule\n", desc)
	if r.Door != nil {
		con.printf("  porte      %s (%s)\n", r.Door.Listen, strings.Join(r.Door.Protocols, ", "))
	}
	con.printf("  surveillé  %s après la bascule, retour après %d échecs de suite si l'ancienne répond\n", logx.FormatDuration(r.Watch), r.WatchFailures)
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
			props = append(props, "non réversible")
		}
		label := fmt.Sprintf("%d. %s", i+1, s.Name)
		con.printf("  %s %s %s\n", label, dots("  ", label), strings.Join(props, " · "))
		switch {
		case s.Uses == config.UsesPrune:
			con.printf("       (tack) supprime les images de %s au-delà de %d versions ; garde la version en cours, en prod et la cible de rollback\n",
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
			desc += fmt.Sprintf(" contenant « %s »", c.HTTP.Contains)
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
