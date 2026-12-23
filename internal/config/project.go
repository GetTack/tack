package config

import "time"

// Valeurs de on_fail.
const (
	OnFailAbort    = "abort"
	OnFailRollback = "rollback"
	OnFailContinue = "continue"
)

// États attendus des checks container et compose.
const (
	StateRunning = "running"
	StateHealthy = "healthy"
)

// Raccourcis compose/*.
const (
	UsesPull     = "compose/pull"
	UsesBuild    = "compose/build"
	UsesUp       = "compose/up"
	UsesRollback = "compose/rollback"
	UsesPrune    = "compose/prune"
	UsesStop     = "compose/stop"
)

// Variables intégrées, fournies à chaque étape.
const (
	VarName        = "TACK_NAME"
	VarID          = "TACK_ID"
	VarSHA         = "TACK_SHA"
	VarSHAShort    = "TACK_SHA_SHORT"
	VarTag         = "TACK_TAG"
	VarPreviousTag = "TACK_PREVIOUS_TAG"
	VarBranch      = "TACK_BRANCH"
	VarKind        = "TACK_KIND"
	VarTriggeredBy = "TACK_TRIGGERED_BY"
	// VarEnvFile permet au fichier compose de désigner le même fichier de
	// secrets que tack, où qu'il soit sur ce serveur.
	VarEnvFile = "TACK_ENV_FILE"
)

// Événements de notification (valeurs de notify.on et channels[].on).
const (
	// EventPush annonce un nouveau commit vu par tack follow.
	EventPush           = "push"
	EventStarted        = "started"
	EventSucceeded      = "succeeded"
	EventFailed         = "failed"
	EventRolledBack     = "rolled_back"
	EventRollbackFailed = "rollback_failed"
	EventAborted        = "aborted"
)

// Events liste tous les événements ; DefaultEvents, ceux notifiés quand
// notify.on est absent (push et started sont désactivés par défaut).
var (
	Events        = []string{EventPush, EventStarted, EventSucceeded, EventFailed, EventRolledBack, EventRollbackFailed, EventAborted}
	DefaultEvents = []string{EventSucceeded, EventFailed, EventRolledBack, EventRollbackFailed, EventAborted}
)

// BuiltinVars liste les variables intégrées.
var BuiltinVars = []string{
	VarName, VarID, VarSHA, VarSHAShort, VarTag, VarPreviousTag, VarBranch, VarKind, VarTriggeredBy, VarEnvFile,
}

// Project est tack.yml validé et résolu : valeurs par défaut appliquées,
// raccourcis développés, chemins absolus.
type Project struct {
	Name string
	// Path est le chemin absolu de tack.yml ; Dir, le dossier du projet.
	Path string
	Dir  string
	// EnvFile est le chemin du fichier de secrets ("" si absent) ; Env, son contenu.
	EnvFile string
	// EnvFileFrom est le nom du fichier qui le désigne : tack.yml ou
	// tack.local.yml.
	EnvFileFrom string
	Env         map[string]string
	Timeout     time.Duration
	Git         GitSpec
	// Compose vaut nil si la section compose est absente.
	Compose *Compose
	// Release vaut nil si la version n'est pas testée à côté de la production.
	Release *Release
	Steps   []Step
	// Rollback vaut nil si aucun retour arrière n'est décrit.
	Rollback []Step
	// Down liste les étapes de tack down, nil si rien ne dit comment arrêter
	// le projet.
	Down        []Step
	Notify      Notify
	HistoryKeep int
}

// Compose est la section compose résolue.
type Compose struct {
	// File est le chemin absolu du fichier compose.
	File          string
	Services      []string
	Health        string
	HealthTimeout time.Duration
	KeepImages    int
	// Repositories liste les dépôts d'images (sans tag) des services
	// versionnés, sans doublon. Vide si Docker n'a pas été interrogé.
	Repositories []string
}

// Step est une étape prête à exécuter.
type Step struct {
	Name string
	// Uses garde le raccourci d'origine ("" pour une étape run/check).
	Uses string
	// Run est le script shell ; vide pour une étape réduite à un check ou
	// pour compose/prune, exécuté par tack lui-même.
	Run        string
	Workdir    string
	Env        map[string]string
	Timeout    time.Duration
	Check      *Check
	OnFail     string
	Reversible bool
	// index est la position dans steps de tack.yml : une étape uses peut en
	// produire plusieurs.
	index int
}

// Activates indique une étape d'activation : à partir d'elle, la production
// a pu changer et un retour arrière a un sens.
func (s Step) Activates() bool { return s.OnFail == OnFailRollback }

// Check est un check résolu : exactement un des types est non nil.
type Check struct {
	HTTP      *HTTPCheck
	TCP       *TCPCheck
	Container *ContainerCheck
	Compose   *ComposeCheck
	Command   *CommandCheck

	Retries        int
	Interval       time.Duration
	StartPeriod    time.Duration
	AttemptTimeout time.Duration
}

// Kind renvoie le type du check (http, tcp, container, compose, command).
func (c Check) Kind() string {
	switch {
	case c.HTTP != nil:
		return "http"
	case c.TCP != nil:
		return "tcp"
	case c.Container != nil:
		return "container"
	case c.Compose != nil:
		return "compose"
	default:
		return "command"
	}
}

// Notify est la configuration des notifications résolue. Les champs des
// canaux ne sont pas encore interpolés : ils le sont à l'envoi.
type Notify struct {
	Channels []Channel
}

// Channel est un canal de notification avec ses événements effectifs.
type Channel struct {
	ChannelSpec
	// Events remplace ChannelSpec.On : filtre du canal, sinon filtre global,
	// sinon événements par défaut.
	Events []string
}
