// Package engine exécute un déploiement ou un rollback manuel : verrou,
// reprise après crash, étapes, checks, rollback automatique, historique et
// notifications.
package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/notify"
	"github.com/gettack/tack/internal/state"
)

// Codes de sortie de tack.
const (
	ExitSucceeded      = 0
	ExitFailed         = 1
	ExitRolledBack     = 2
	ExitRollbackFailed = 3
	ExitConfig         = 4
	ExitLocked         = 5
	ExitAborted        = 6
	ExitInternal       = 10
)

func exitCode(status string) int {
	switch status {
	case state.StatusSucceeded:
		return ExitSucceeded
	case state.StatusFailed:
		return ExitFailed
	case state.StatusRolledBack:
		return ExitRolledBack
	case state.StatusRollbackFailed:
		return ExitRollbackFailed
	case state.StatusAborted:
		return ExitAborted
	default:
		return ExitInternal
	}
}

// Options règle un déploiement ou un rollback manuel.
type Options struct {
	// ConfigPath est le chemin de tack.yml.
	ConfigPath string
	Console    io.Writer
	// Verbose recopie la sortie des commandes sur la console.
	Verbose bool
	// Signals reçoit SIGINT et SIGTERM.
	Signals <-chan os.Signal
	// Wait est l'attente maximale du verrou (0 : échec immédiat).
	Wait     time.Duration
	NoNotify bool
}

// session porte ce qui est commun au déploiement et au rollback manuel.
type session struct {
	opts Options
	proj *config.Project
	// mask masque les valeurs d'env_file, partout où tack écrit.
	mask    *logx.Masker
	log     *logx.Logger
	con     console
	intr    *interrupter
	store   *state.Store
	lock    *state.Lock
	orphans []*state.Record

	rec      *state.Record
	logFile  *os.File
	notifier *notify.Dispatcher
	saveErr  error
}

// start charge la configuration, prend le verrou et marque les orphelins.
// Il renvoie nil et un code de sortie en cas d'échec ; sinon la session
// doit être fermée par close.
func start(opts Options) (*session, int) {
	s := &session{opts: opts}
	s.setLogger(nil)
	if code := s.loadConfig(config.Options{}); code != 0 {
		return nil, code
	}
	s.intr = newInterrupter(opts.Signals, func() {
		s.con.printf("\n⚠ rollback en cours : interrompez à nouveau pour l'arrêter de force (la production restera dans un état incertain)\n")
	})
	s.store = state.New(state.Root(), s.proj.Name)
	if err := s.store.Init(); err != nil {
		s.con.printf("✗ historique inaccessible : %v\n", err)
		s.intr.close()
		return nil, ExitInternal
	}
	if code := s.acquireLock(); code != 0 {
		s.intr.close()
		return nil, code
	}
	orphans, err := s.store.RecoverOrphans(time.Now())
	if err != nil {
		s.con.printf("✗ reprise après crash impossible : %v\n", err)
		s.close()
		return nil, ExitInternal
	}
	for _, o := range orphans {
		msg := fmt.Sprintf("le déploiement %s (%s) n'a pas été terminé par son processus : marqué ABORTED (process_lost)", o.ID, o.Tag)
		switch {
		case o.Confirmed:
			msg += " ; sa version était déjà confirmée : elle est en production"
		case o.Activated && o.PreviousSlot != "":
			msg += " ; le prochain essai renverra d'abord le trafic vers la version précédente, qui tourne encore"
		case o.Activated:
			msg += " ; il avait commencé l'activation : état de la production incertain"
		}
		s.con.warning(msg)
	}
	s.orphans = orphans
	return s, 0
}

// loadConfig charge tack.yml et prépare le masquage de ses secrets.
func (s *session) loadConfig(opts config.Options) int {
	proj, warnings, err := config.Load(s.opts.ConfigPath, opts)
	s.con.issues(s.opts.ConfigPath, warnings, "⚠")
	var invalid *config.ValidationError
	switch {
	case errors.As(err, &invalid):
		s.con.printf("✗ %s : configuration invalide\n", s.opts.ConfigPath)
		s.con.issues(s.opts.ConfigPath, invalid.Issues, " ")
		return ExitConfig
	case err != nil:
		s.con.printf("✗ %v\n", err)
		return ExitConfig
	}
	s.proj = proj
	s.mask = logx.NewMasker(slices.Collect(maps.Values(proj.Env)))
	s.setLogger(s.mask)
	return 0
}

func (s *session) setLogger(mask *logx.Masker) {
	s.log = logx.New(nil, s.opts.Console, mask, s.opts.Verbose)
	s.con = console{log: s.log}
}

func (s *session) acquireLock() int {
	lock, err := s.store.Lock(s.intr.ctx, s.opts.Wait)
	switch {
	case errors.Is(err, state.ErrLocked):
		msg := fmt.Sprintf("✗ %v", err)
		if info, err := s.store.ReadLockInfo(); err == nil {
			msg += fmt.Sprintf(" (pid %d, %s, depuis %s)", info.PID, info.ID, info.StartedAt.Local().Format("15:04:05"))
		}
		if s.opts.Wait > 0 {
			msg += fmt.Sprintf(" : toujours détenu après %s", s.opts.Wait)
		} else {
			msg += " : relancez avec --wait 5m pour attendre la fin"
		}
		s.con.printf("%s\n", msg)
		return ExitLocked
	case errors.Is(err, errInterrupted):
		s.con.printf("✗ interrompu pendant l'attente du verrou\n")
		return ExitAborted
	case err != nil:
		s.con.printf("✗ verrou : %v\n", err)
		return ExitInternal
	}
	s.lock = lock
	if err := lock.SetInfo(state.LockInfo{PID: os.Getpid(), StartedAt: time.Now()}); err != nil {
		s.con.warning(fmt.Sprintf("description du verrou non écrite : %v", err))
	}
	return 0
}

// begin crée l'enregistrement et son log, puis émet started.
func (s *session) begin(rec *state.Record, notifyVars vars) error {
	f, err := s.store.CreateLog(rec.ID)
	if err != nil {
		return fmt.Errorf("création du log : %w", err)
	}
	s.logFile = f
	s.log.SetFile(f)
	s.rec = rec
	if err := s.store.Save(rec); err != nil {
		return fmt.Errorf("écriture de l'enregistrement : %w", err)
	}
	if err := s.lock.SetInfo(state.LockInfo{PID: rec.PID, ID: rec.ID, StartedAt: rec.StartedAt}); err != nil {
		s.con.warning(fmt.Sprintf("description du verrou non écrite : %v", err))
	}
	s.log.Event("", fmt.Sprintf("%s %s · %s (%s) · %s · par %s", rec.Kind, rec.Project, rec.Tag, sourceLabel(rec), rec.Host, rec.Author()))
	s.setupNotifier(notifyVars)
	for _, o := range s.orphans {
		s.notify(o)
	}
	s.notifyEvent(config.EventStarted, rec)
	return nil
}

func (s *session) setupNotifier(v vars) {
	if s.opts.NoNotify || len(s.proj.Notify.Channels) == 0 {
		return
	}
	n, err := notify.New(s.proj.Notify, v.lookup, s.mask)
	if err != nil {
		s.addWarning(fmt.Sprintf("notifications désactivées : %v", err))
		return
	}
	s.notifier = n
}

// notify émet l'événement final de rec.
func (s *session) notify(rec *state.Record) {
	s.notifyEvent(notify.EventFor(rec.Status), rec)
}

func (s *session) notifyEvent(event string, rec *state.Record) {
	if s.notifier != nil {
		s.notifier.Notify(event, rec)
	}
}

// save réécrit l'enregistrement. Un échec est affiché aussitôt et rendra
// le code de sortie 10 : un historique faux fausserait la cible des
// prochains rollbacks.
func (s *session) save() {
	if err := s.store.Save(s.rec); err != nil && s.saveErr == nil {
		s.saveErr = err
		s.con.printf("\n⚠ enregistrement %s non sauvegardé : %v\n", s.rec.ID, err)
	}
}

func (s *session) addWarning(msg string) {
	msg = s.log.Mask(msg)
	s.log.Event("", "avertissement : "+msg)
	if s.rec != nil {
		s.rec.Warnings = append(s.rec.Warnings, msg)
	} else {
		s.con.warning(msg)
	}
}

// finish clôt l'enregistrement : état final sauvegardé, événement final,
// résumé, rétention de l'historique.
func (s *session) finish() int {
	rec := s.rec
	now := time.Now()
	rec.FinishedAt = &now
	s.save()
	end := "fin : " + rec.Status
	if rec.Reason != "" {
		end += " (" + rec.Reason + ")"
	}
	s.log.Event("", end+" en "+logx.FormatDuration(rec.Duration()))
	s.notify(rec)
	s.con.summary(rec, s.store.LogPath(rec.ID))
	if s.notifier != nil {
		for _, w := range s.notifier.Wait() {
			s.log.Event("", "avertissement : "+w)
			s.con.warning(w)
		}
	}
	s.pruneHistory()
	if s.saveErr != nil {
		s.con.printf("✗ l'historique n'a pas pu être écrit (%v) : vérifiez %s avant le prochain déploiement\n", s.saveErr, s.store.Dir())
		return ExitInternal
	}
	return exitCode(rec.Status)
}

// pruneHistory applique history.keep.
func (s *session) pruneHistory() {
	records, err := s.store.List()
	if err == nil {
		for _, id := range state.ToPrune(records, s.proj.HistoryKeep) {
			if err = s.store.Delete(id); err != nil {
				break
			}
		}
	}
	if err != nil {
		s.con.warning(fmt.Sprintf("rétention de l'historique : %v", err))
	}
}

// close libère le verrou et le log.
func (s *session) close() {
	if s.lock != nil {
		_ = s.lock.Release()
	}
	if s.logFile != nil {
		_ = s.logFile.Close()
	}
	s.intr.close()
}

// newRecord prépare un enregistrement RUNNING.
// newRecord prépare un enregistrement. Sans tag (pas de dépôt Git), la version
// porte l'ID de l'enregistrement : la date, unique dans le projet.
func (s *session) newRecord(kind, sha, tag, branch string) *state.Record {
	now := time.Now()
	id := s.store.NewID(now, tag)
	if tag == "" {
		tag = id
	}
	return &state.Record{
		ID:          id,
		Project:     s.proj.Name,
		ConfigPath:  s.proj.Path,
		Kind:        kind,
		Status:      state.StatusRunning,
		SHA:         sha,
		Tag:         tag,
		Branch:      branch,
		TriggeredBy: state.CurrentAccount(),
		Origin:      origin(),
		Host:        hostname(),
		PID:         os.Getpid(),
		Steps:       []state.StepResult{},
		StartedAt:   now,
	}
}

func pending(steps []config.Step) []state.StepResult {
	results := make([]state.StepResult, len(steps))
	for i, s := range steps {
		results[i] = state.StepResult{Name: s.Name, Status: state.StepPending, Reversible: s.Reversible}
	}
	return results
}

func skipPending(results []state.StepResult) {
	for i := range results {
		if results[i].Status == state.StepPending {
			results[i].Status = state.StepSkipped
		}
	}
}

// interruptionReason distingue un signal du délai global.
func interruptionReason(ctx context.Context, globalTimeout error) string {
	if errors.Is(context.Cause(ctx), globalTimeout) {
		return state.ReasonTimeout
	}
	return state.ReasonInterrupted
}
