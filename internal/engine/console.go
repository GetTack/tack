package engine

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// statusColumn est la colonne où s'aligne l'état des étapes.
const statusColumn = 38

// console affiche le déroulement d'un déploiement :
//
//	kalendoo · a1b2c3d (main) · srv2
//	▸ build ............................ OK 1m01s
//	▸ up ............................... FAILED 34s
//	  check http: status 502 (expected: 200) after 10 attempts
//	↺ rollback to e4f5a6b
//	  ▸ up-previous ...................... OK 9s
//	✗ ROLLED_BACK in 1m42s (step_failed) · log: tack logs 20261214-153012-a1b2c3d
//
// Hors mode verbose, la sortie des commandes n'est pas affichée, sauf ses
// dernières lignes en cas d'échec.
type console struct {
	log *logx.Logger
}

func (c console) printf(format string, args ...any) {
	c.log.Print(fmt.Sprintf(format, args...))
}

// issues affiche les erreurs ou avertissements de validation.
func (c console) issues(file string, issues []config.Issue, label string) {
	for _, i := range issues {
		c.printf("%s %s\n", label, i.Format(file))
	}
}

func (c console) warning(msg string) {
	c.printf("⚠ %s\n", msg)
}

// sourceLabel dit d'où vient la version de rec.
func sourceLabel(rec *state.Record) string {
	switch {
	case rec.SHA == "":
		return "no Git, dated version"
	case rec.Branch == "":
		return "detached HEAD"
	}
	return rec.Branch
}

func (c console) header(rec *state.Record) {
	source := sourceLabel(rec)
	if rec.Dirty {
		source += ", modified tree"
	}
	host := ""
	if rec.Host != "" {
		host = " · " + rec.Host
	}
	c.printf("%s · %s (%s)%s\n", rec.Project, rec.Tag, source, host)
}

func dots(indent, name string) string {
	n := statusColumn - utf8.RuneCountInString(indent+name)
	return strings.Repeat(".", max(3, n))
}

func (c console) stepStart(indent, name string) {
	if c.log.Verbose() {
		c.printf("%s▸ %s\n", indent, name)
		return
	}
	// L'état complète la ligne à la fin de l'étape.
	c.printf("%s▸ %s %s ", indent, name, dots(indent, name))
}

func (c console) stepEnd(indent string, res *state.StepResult, tail []string) {
	status := fmt.Sprintf("%s %s", res.Status, logx.FormatDuration(res.Duration()))
	if c.log.Verbose() {
		c.printf("%s▸ %s %s %s\n", indent, res.Name, dots(indent, res.Name), status)
	} else {
		c.printf("%s\n", status)
	}
	if res.Error != "" {
		c.printf("%s  %s\n", indent, res.Error)
	}
	if res.Status == state.StepFailed && !c.log.Verbose() {
		for _, line := range tail {
			c.printf("%s  │ %s\n", indent, line)
		}
	}
}

func (c console) summary(rec *state.Record, logPath string) {
	for _, w := range rec.Warnings {
		c.warning(w)
	}
	mark := "✗"
	if rec.Status == state.StatusSucceeded {
		mark = "✓"
	}
	reason := ""
	if rec.Reason != "" {
		reason = " (" + rec.Reason + ")"
	}
	c.printf("%s %s in %s%s · log: tack logs %s\n", mark, rec.Status, logx.FormatDuration(rec.Duration()), reason, rec.ID)
	if rec.Status == state.StatusRollbackFailed {
		c.printf("  manual action required: production is in an uncertain state (full log: %s)\n", logPath)
	}
}
