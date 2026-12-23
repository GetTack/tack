package config

import (
	"fmt"
	"regexp"
	"strings"
)

var varNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// UnknownVarError signale une variable ${VAR} sans valeur.
type UnknownVarError struct {
	Name string
}

func (e *UnknownVarError) Error() string {
	return fmt.Sprintf("variable inconnue ${%s}", e.Name)
}

// Interpolate remplace ${VAR} par sa valeur et $$ par un $ littéral. Un $
// suivi d'autre chose reste tel quel. Une variable inconnue est une erreur.
//
// tack n'interpole que les champs non shell (paramètres de check hors
// command, champs de notify) : dans run, c'est le shell qui développe $VAR.
func Interpolate(s string, lookup func(string) (string, bool)) (string, error) {
	if !strings.Contains(s, "$") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case '$':
			b.WriteByte('$')
			i++
		case '{':
			end := strings.IndexByte(s[i+2:], '}')
			if end < 0 {
				return "", fmt.Errorf("« ${ » sans « } » fermante dans « %s »", s)
			}
			name := s[i+2 : i+2+end]
			if !varNameRe.MatchString(name) {
				return "", fmt.Errorf("nom de variable invalide « ${%s} »", name)
			}
			value, ok := lookup(name)
			if !ok {
				return "", &UnknownVarError{Name: name}
			}
			b.WriteString(value)
			i += 2 + end
		default:
			b.WriteByte('$')
		}
	}
	return b.String(), nil
}

// VarNames renvoie les variables ${VAR} référencées par s.
func VarNames(s string) ([]string, error) {
	var names []string
	_, err := Interpolate(s, func(name string) (string, bool) {
		names = append(names, name)
		return "", true
	})
	return names, err
}
