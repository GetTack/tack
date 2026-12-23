//go:build unix

package config

import (
	"regexp"
	"strings"
)

// shellSafeRe reconnaît un mot que /bin/sh lit tel quel.
var shellSafeRe = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+-]+$`)

// shellQuote protège s pour /bin/sh.
func shellQuote(s string) string {
	if shellSafeRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
