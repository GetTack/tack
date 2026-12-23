package config

import (
	"regexp"
	"strings"
)

// shellSafeRe reconnaît un mot que PowerShell lit tel quel.
var shellSafeRe = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

// PowerShell ferme aussi une chaîne avec les apostrophes typographiques.
var quoteEscaper = strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛")

// shellQuote protège s pour PowerShell.
func shellQuote(s string) string {
	if shellSafeRe.MatchString(s) {
		return s
	}
	return "'" + quoteEscaper.Replace(s) + "'"
}
