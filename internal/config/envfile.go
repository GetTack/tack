package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ReadEnvFile vérifie puis lit le fichier de secrets : chemin absolu,
// fichier ordinaire, non lisible par tous.
func ReadEnvFile(path string) (map[string]string, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("doit être un chemin absolu (reçu « %s »)", path)
	}
	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		return nil, fmt.Errorf("%s introuvable", path)
	case err != nil:
		return nil, fmt.Errorf("%s illisible : %v", path, err)
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%s n'est pas un fichier ordinaire", path)
	case info.Mode().Perm()&0o004 != 0:
		return nil, fmt.Errorf("%s est lisible par tous : chmod 640 %s", path, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s illisible : %v (le compte doit être membre du groupe propriétaire du fichier)", path, err)
	}
	defer f.Close()
	env, err := ParseEnvFile(f)
	if err != nil {
		return nil, fmt.Errorf("%s : %w", path, err)
	}
	return env, nil
}

// ParseEnvFile lit des lignes CLE=valeur. Sont acceptés : lignes vides,
// commentaires (#), préfixe « export », valeurs entre guillemets doubles
// (échappements \" \\ \n) ou simples (texte littéral). Une valeur sans
// guillemets est prise telle quelle, espaces de fin retirés. Aucune variable
// n'est développée.
func ParseEnvFile(r io.Reader) (map[string]string, error) {
	env := map[string]string{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, raw, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok {
			return nil, fmt.Errorf("ligne %d : « = » manquant (format attendu : CLE=valeur)", n)
		}
		if !varNameRe.MatchString(key) {
			return nil, fmt.Errorf("ligne %d : nom de variable invalide « %s »", n, key)
		}
		value, err := parseEnvValue(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("ligne %d : %v", n, err)
		}
		env[key] = value
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return env, nil
}

func parseEnvValue(raw string) (string, error) {
	if raw == "" || (raw[0] != '"' && raw[0] != '\'') {
		return raw, nil
	}
	quote := raw[0]
	var b strings.Builder
	for i := 1; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c == quote:
			rest := strings.TrimSpace(raw[i+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return "", fmt.Errorf("texte inattendu après le guillemet fermant : « %s »", rest)
			}
			return b.String(), nil
		case c == '\\' && quote == '"' && i+1 < len(raw):
			i++
			switch raw[i] {
			case 'n':
				b.WriteByte('\n')
			case '"', '\\':
				b.WriteByte(raw[i])
			default:
				b.WriteByte('\\')
				b.WriteByte(raw[i])
			}
		default:
			b.WriteByte(c)
		}
	}
	return "", fmt.Errorf("guillemet fermant %c manquant (les valeurs sur plusieurs lignes ne sont pas acceptées)", quote)
}
