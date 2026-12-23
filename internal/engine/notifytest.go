package engine

import (
	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/notify"
)

// NotifyTest envoie un message de test à chaque canal, quel que soit son
// filtre on. Il renvoie 0 si tous les canaux l'ont accepté, 1 sinon.
func NotifyTest(opts Options) int {
	s := &session{opts: opts}
	s.setLogger(nil)
	if code := s.loadConfig(config.Options{SkipDocker: true}); code != 0 {
		return code
	}
	if len(s.proj.Notify.Channels) == 0 {
		s.con.printf("✗ no channel in notify.channels\n")
		return ExitFailed
	}
	// Hors déploiement, seules TACK_NAME et TACK_ENV_FILE ont une valeur ; les
	// autres variables intégrées sont vides.
	known := map[string]string{}
	for _, name := range config.BuiltinVars {
		known[name] = ""
	}
	known[config.VarName] = s.proj.Name
	known[config.VarEnvFile] = s.proj.EnvFile
	v := baseVars(s.proj).with(known)
	d, err := notify.New(s.proj.Notify, v.lookup, s.mask)
	if err != nil {
		s.con.printf("✗ %v\n", err)
		return ExitFailed
	}
	code := ExitSucceeded
	for _, r := range d.Test(s.proj.Name, hostname()) {
		if r.Err != nil {
			s.con.printf("✗ %s: %v\n", r.Channel, r.Err)
			code = ExitFailed
			continue
		}
		s.con.printf("✓ %s\n", r.Channel)
	}
	return code
}
