package engine

import (
	"maps"
	"slices"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/logx"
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
	d, err := idleNotifier(s.proj, s.mask)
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

// NotifyPush annonce le commit sha de la branche suivie, attend la fin des
// envois et renvoie les avertissements.
func NotifyPush(p *config.Project, sha string) []string {
	if len(p.Notify.Channels) == 0 {
		return nil
	}
	d, err := idleNotifier(p, logx.NewMasker(slices.Collect(maps.Values(p.Env))))
	if err != nil {
		return []string{err.Error()}
	}
	d.NotifyPush(notify.Push{Project: p.Name, Remote: p.Git.Remote, Branch: p.Git.Branch, SHA: sha, Host: hostname()})
	return d.Wait()
}

// idleNotifier prépare les canaux hors déploiement : seules TACK_NAME et
// TACK_ENV_FILE ont une valeur, les autres variables intégrées sont vides.
func idleNotifier(p *config.Project, mask *logx.Masker) (*notify.Dispatcher, error) {
	known := map[string]string{}
	for _, name := range config.BuiltinVars {
		known[name] = ""
	}
	known[config.VarName] = p.Name
	known[config.VarEnvFile] = p.EnvFile
	return notify.New(p.Notify, baseVars(p).with(known).lookup, mask)
}
