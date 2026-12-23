// Package config charge, valide et résout le fichier tack.yml.
//
// Le fichier est décodé tel quel dans les types *Spec (forme YAML), puis
// validé et résolu en un Project : valeurs par défaut appliquées, raccourcis
// compose/* développés en étapes concrètes, chemins rendus absolus.
package config

import (
	"fmt"
	"time"

	"go.yaml.in/yaml/v3"
)

// File est la forme brute de tack.yml.
type File struct {
	Version  int           `yaml:"version"`
	Name     string        `yaml:"name"`
	EnvFile  string        `yaml:"env_file"`
	Timeout  Duration      `yaml:"timeout"`
	Git      GitSpec       `yaml:"git"`
	Compose  *ComposeSpec  `yaml:"compose"`
	Steps    []StepSpec    `yaml:"steps"`
	Release  *ReleaseSpec  `yaml:"release"`
	Rollback *RollbackSpec `yaml:"rollback"`
	Down     *DownSpec     `yaml:"down"`
	Notify   *NotifySpec   `yaml:"notify"`
	History  HistorySpec   `yaml:"history"`
}

// GitSpec décrit la source Git du déploiement.
type GitSpec struct {
	Remote string `yaml:"remote"`
	Branch string `yaml:"branch"`
	Pull   bool   `yaml:"pull"`
	// Autodeploy déploie chaque nouveau commit de Branch, quel que soit Pull.
	Autodeploy bool `yaml:"autodeploy"`
	// Check est le délai entre deux lectures de la branche, en secondes.
	Check *int `yaml:"check"`
}

// CheckInterval renvoie le délai entre deux lectures de la branche.
func (g GitSpec) CheckInterval() time.Duration {
	if g.Check == nil {
		return defaultGitCheck
	}
	return time.Duration(*g.Check) * time.Second
}

// ComposeSpec active les raccourcis Docker Compose.
type ComposeSpec struct {
	File          string   `yaml:"file"`
	Services      []string `yaml:"services"`
	Health        string   `yaml:"health"`
	HealthTimeout Duration `yaml:"health_timeout"`
	KeepImages    *int     `yaml:"keep_images"`
}

// StepSpec est une étape telle qu'écrite dans tack.yml.
type StepSpec struct {
	Name       string            `yaml:"name"`
	Uses       string            `yaml:"uses"`
	Run        string            `yaml:"run"`
	Workdir    string            `yaml:"workdir"`
	Env        map[string]string `yaml:"env"`
	Timeout    Duration          `yaml:"timeout"`
	Check      *CheckSpec        `yaml:"check"`
	OnFail     string            `yaml:"on_fail"`
	Reversible *bool             `yaml:"reversible"`
}

// CheckSpec est un check tel qu'écrit dans tack.yml : exactement un type
// (http, tcp, container, compose, command) et les paramètres de répétition.
type CheckSpec struct {
	HTTP      *HTTPCheck      `yaml:"http"`
	TCP       *TCPCheck       `yaml:"tcp"`
	Container *ContainerCheck `yaml:"container"`
	Compose   *ComposeCheck   `yaml:"compose"`
	Command   *CommandCheck   `yaml:"command"`

	Retries        *int     `yaml:"retries"`
	Interval       Duration `yaml:"interval"`
	StartPeriod    Duration `yaml:"start_period"`
	AttemptTimeout Duration `yaml:"attempt_timeout"`
}

// HTTPCheck réussit si la réponse a un statut attendu et, si Contains est
// défini, si le corps le contient.
type HTTPCheck struct {
	URL      string            `yaml:"url"`
	Method   string            `yaml:"method"`
	Status   StatusList        `yaml:"status"`
	Contains string            `yaml:"contains"`
	Headers  map[string]string `yaml:"headers"`
	Insecure bool              `yaml:"insecure"`
}

// TCPCheck réussit si une connexion TCP s'établit.
type TCPCheck struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
}

// ContainerCheck réussit si le conteneur est dans l'état attendu.
type ContainerCheck struct {
	Name  string `yaml:"name"`
	State string `yaml:"state"`
}

// ComposeCheck réussit si tous les conteneurs des services sont dans l'état
// attendu.
type ComposeCheck struct {
	Services ServiceList `yaml:"services"`
	State    string      `yaml:"state"`
	// File est le fichier compose (chemin absolu), résolu à la validation.
	File string `yaml:"-"`
}

// CommandCheck réussit si la commande sort avec le code 0.
type CommandCheck struct {
	Run string `yaml:"run"`
}

// RollbackSpec décrit les étapes du retour arrière.
type RollbackSpec struct {
	Steps []StepSpec `yaml:"steps"`
}

// DownSpec décrit l'arrêt du projet.
type DownSpec struct {
	Steps []StepSpec `yaml:"steps"`
}

// NotifySpec décrit les notifications du projet.
type NotifySpec struct {
	On       []string      `yaml:"on"`
	Channels []ChannelSpec `yaml:"channels"`
}

// ChannelSpec est un canal de notification. Les champs utiles dépendent de
// Type ; la validation refuse ceux qui ne s'appliquent pas.
type ChannelSpec struct {
	Type     string   `yaml:"type"`
	URL      string   `yaml:"url"`
	BotToken string   `yaml:"bot_token"`
	ChatID   string   `yaml:"chat_id"`
	Topic    string   `yaml:"topic"`
	Token    string   `yaml:"token"`
	Secret   string   `yaml:"secret"`
	On       []string `yaml:"on"`
}

// HistorySpec règle la rétention de l'historique.
type HistorySpec struct {
	Keep *int `yaml:"keep"`
}

// Duration est une durée écrite comme "30s", "10m" ou "1h". Zéro signifie
// « non renseignée » : la valeur par défaut du champ s'applique.
type Duration time.Duration

// UnmarshalYAML refuse les durées négatives ou mal formées.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if n.Kind != yaml.ScalarNode || err != nil || v < 0 {
		return typeError(n, "invalid duration \"%s\" (examples: 30s, 10m, 1h)", n.Value)
	}
	*d = Duration(v)
	return nil
}

// StatusList accepte un entier ou une liste d'entiers.
type StatusList []int

// UnmarshalYAML accepte « status: 200 » comme « status: [200, 204] ».
func (s *StatusList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		var code int
		if err := n.Decode(&code); err != nil {
			return typeError(n, "invalid HTTP status \"%s\"", n.Value)
		}
		*s = StatusList{code}
		return nil
	}
	var codes []int
	if err := n.Decode(&codes); err != nil {
		return typeError(n, "status must be an integer or a list of integers")
	}
	*s = codes
	return nil
}

// ServiceList vaut « all » ou une liste de noms de services.
type ServiceList struct {
	All   bool
	Names []string
}

// UnmarshalYAML accepte « services: all » comme « services: [api, worker] ».
func (s *ServiceList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.Value == "all" {
		*s = ServiceList{All: true}
		return nil
	}
	var names []string
	if n.Kind != yaml.SequenceNode || n.Decode(&names) != nil {
		return typeError(n, "services must be \"all\" or a list of services")
	}
	*s = ServiceList{Names: names}
	return nil
}

// typeError produit une erreur que le décodeur YAML agrège avec les autres,
// en gardant le numéro de ligne.
func typeError(n *yaml.Node, format string, args ...any) error {
	return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: ", n.Line) + fmt.Sprintf(format, args...)}}
}
