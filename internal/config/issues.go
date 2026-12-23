package config

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Issue est une erreur ou un avertissement de validation, localisé par le
// chemin du champ (ex. steps[2].check.http.url) et, si possible, la ligne.
type Issue struct {
	// File est le fichier en cause, "" pour tack.yml.
	File string
	Line int
	Path string
	Msg  string
}

// Format rend l'issue sous la forme « fichier:ligne: champ: message ».
func (i Issue) Format(file string) string {
	if i.File != "" {
		file = i.File
	}
	loc := file
	if i.Line > 0 {
		loc = fmt.Sprintf("%s:%d", file, i.Line)
	}
	if i.Path == "" {
		return loc + ": " + i.Msg
	}
	return fmt.Sprintf("%s: %s: %s", loc, i.Path, i.Msg)
}

// ValidationError regroupe toutes les erreurs trouvées dans tack.yml.
type ValidationError struct {
	File   string
	Issues []Issue
}

func (e *ValidationError) Error() string {
	lines := make([]string, 0, len(e.Issues)+1)
	lines = append(lines, fmt.Sprintf("%s: invalid configuration", e.File))
	for _, issue := range e.Issues {
		lines = append(lines, "  "+issue.Format(e.File))
	}
	return strings.Join(lines, "\n")
}

// fieldPath est le chemin d'un champ : clés (string) et indices (int).
type fieldPath []any

func (p fieldPath) key(k string) fieldPath { return append(p[:len(p):len(p)], k) }
func (p fieldPath) index(i int) fieldPath  { return append(p[:len(p):len(p)], i) }
func (p fieldPath) String() string {
	var b strings.Builder
	for _, seg := range p {
		switch s := seg.(type) {
		case string:
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(s)
		case int:
			fmt.Fprintf(&b, "[%d]", s)
		}
	}
	return b.String()
}

// lineOf renvoie la ligne du champ p dans le document, ou celle de son plus
// proche parent présent (un champ requis absent n'a pas de ligne).
func lineOf(root *yaml.Node, p fieldPath) int {
	if root == nil {
		return 0
	}
	n := root
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	line := 0
	for _, seg := range p {
		switch s := seg.(type) {
		case string:
			next := mappingValue(n, s)
			if next == nil {
				return line
			}
			line, n = next.key.Line, next.value
		case int:
			if n.Kind != yaml.SequenceNode || s >= len(n.Content) {
				return line
			}
			n = n.Content[s]
			line = n.Line
		}
	}
	return line
}

type keyValue struct{ key, value *yaml.Node }

func mappingValue(n *yaml.Node, key string) *keyValue {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return &keyValue{n.Content[i], n.Content[i+1]}
		}
	}
	return nil
}

var (
	yamlLineRe   = regexp.MustCompile(`^(?:yaml: )?line (\d+): (.*)$`)
	unknownKeyRe = regexp.MustCompile(`^field (\S+) not found in type \S+$`)
	wrongTypeRe  = regexp.MustCompile("^cannot unmarshal !!(\\w+)(?: `(.*)`)? into (.+)$")
	alreadySetRe = regexp.MustCompile(`^mapping key "(.*)" already defined at line \d+$`)
)

// decodeIssues traduit les erreurs du décodeur YAML en issues localisées.
func decodeIssues(err error) []Issue {
	var typeErr *yaml.TypeError
	if errors.As(err, &typeErr) {
		issues := make([]Issue, 0, len(typeErr.Errors))
		for _, msg := range typeErr.Errors {
			issues = append(issues, yamlIssue(msg))
		}
		return issues
	}
	return []Issue{yamlIssue(err.Error())}
}

func yamlIssue(msg string) Issue {
	var issue Issue
	if m := yamlLineRe.FindStringSubmatch(msg); m != nil {
		issue.Line, _ = strconv.Atoi(m[1])
		msg = m[2]
	}
	switch m := unknownKeyRe.FindStringSubmatch(msg); {
	case m != nil:
		issue.Msg = fmt.Sprintf("unknown key \"%s\"", m[1])
	case wrongTypeRe.MatchString(msg):
		w := wrongTypeRe.FindStringSubmatch(msg)
		issue.Msg = fmt.Sprintf("expected %s", goTypeName(w[3]))
		if w[2] != "" {
			issue.Msg = fmt.Sprintf("invalid value \"%s\": %s", w[2], issue.Msg)
		}
	case alreadySetRe.MatchString(msg):
		issue.Msg = fmt.Sprintf("key \"%s\" is set twice", alreadySetRe.FindStringSubmatch(msg)[1])
	default:
		issue.Msg = strings.TrimPrefix(msg, "yaml: ")
	}
	return issue
}

func goTypeName(t string) string {
	switch {
	case strings.HasPrefix(t, "[]"):
		return "a list"
	case strings.HasPrefix(t, "map["), strings.HasPrefix(t, "config."):
		return "a mapping (key: value)"
	case strings.HasPrefix(t, "int"):
		return "an integer"
	case t == "bool":
		return "true or false"
	case t == "string":
		return "a string"
	default:
		return t
	}
}
