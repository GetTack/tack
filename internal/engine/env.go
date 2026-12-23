package engine

import (
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/state"
)

// vars est un environnement de variables. Chaque étape reçoit, du moins au
// plus prioritaire : l'environnement du processus, env_file, les variables
// intégrées, l'env de l'étape.
type vars map[string]string

// baseVars renvoie l'environnement du processus complété par env_file,
// et par le chemin de ce fichier.
func baseVars(p *config.Project) vars {
	v := vars{}
	for _, kv := range os.Environ() {
		if name, value, ok := strings.Cut(kv, "="); ok {
			v[name] = value
		}
	}
	maps.Copy(v, p.Env)
	v[config.VarEnvFile] = p.EnvFile
	return v
}

// with renvoie une copie de v complétée par extra (prioritaire).
func (v vars) with(extra map[string]string) vars {
	out := maps.Clone(v)
	maps.Copy(out, extra)
	return out
}

func (v vars) lookup(name string) (string, bool) {
	value, ok := v[name]
	return value, ok
}

// list renvoie l'environnement au format CLE=valeur, trié.
func (v vars) list() []string {
	out := make([]string, 0, len(v))
	for _, name := range slices.Sorted(maps.Keys(v)) {
		out = append(out, name+"="+v[name])
	}
	return out
}

// builtins renvoie les variables intégrées. kind vaut deploy, rollback ou down ;
// tag est la version installée (la cible pendant un rollback), previous la
// version remplacée.
func builtins(rec *state.Record, kind, tag, previous string) map[string]string {
	return map[string]string{
		config.VarName:        rec.Project,
		config.VarID:          rec.ID,
		config.VarSHA:         rec.SHA,
		config.VarSHAShort:    rec.SHA[:min(7, len(rec.SHA))],
		config.VarTag:         tag,
		config.VarPreviousTag: previous,
		config.VarBranch:      rec.Branch,
		config.VarKind:        kind,
		config.VarTriggeredBy: rec.TriggeredBy,
	}
}

// origin vaut follow si tack follow a lancé ce déploiement, ci si $CI est
// défini, sinon user.
func origin() string {
	if os.Getenv(state.OriginEnv) == state.OriginFollow {
		return state.OriginFollow
	}
	if os.Getenv("CI") != "" {
		return state.OriginCI
	}
	return state.OriginUser
}

// hostname renvoie le nom de la machine, "" s'il est inconnu.
func hostname() string {
	name, _ := os.Hostname()
	return name
}
