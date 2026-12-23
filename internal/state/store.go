package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gettack/tack/internal/paths"
)

// RootEnv remplace la racine de l'historique.
const RootEnv = "TACK_STATE_DIR"

// Les fichiers sont partagés par les membres du groupe tack : un membre doit
// pouvoir reprendre le verrou ou marquer orphelin le déploiement d'un autre.
const (
	dirPerm  = 0o770
	filePerm = 0o660
)

// Root renvoie la racine de l'historique : $TACK_STATE_DIR ou celle du système.
func Root() string {
	if root := os.Getenv(RootEnv); root != "" {
		return root
	}
	return paths.StateRoot()
}

// Store est l'historique d'un projet : <root>/<projet>/{deployments,logs,lock}.
type Store struct {
	dir string
}

// New renvoie l'historique du projet sous root, sans rien créer.
func New(root, project string) *Store {
	return &Store{dir: filepath.Join(root, project)}
}

// Projects renvoie les noms des projets qui ont un historique sous root. Une
// racine absente n'en contient aucun.
func Projects(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// Dir renvoie le dossier du projet dans l'historique.
func (s *Store) Dir() string { return s.dir }

func (s *Store) deploymentsDir() string { return filepath.Join(s.dir, "deployments") }
func (s *Store) recordPath(id string) string {
	return filepath.Join(s.deploymentsDir(), id+".json")
}

// LogPath renvoie le chemin du log du déploiement id.
func (s *Store) LogPath(id string) string { return filepath.Join(s.dir, "logs", id+".log") }

// DoorSocket renvoie le chemin de la socket de contrôle de la porte.
func (s *Store) DoorSocket() string { return filepath.Join(s.dir, "door.sock") }

// Init crée les dossiers du projet. Une racine partagée doit exister : c'est
// l'installation qui la crée, avec le groupe tack.
func (s *Store) Init() error {
	root := filepath.Dir(s.dir)
	if paths.PerAccount && root == paths.StateRoot() {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return err
		}
	}
	if _, err := os.Stat(root); err != nil {
		return fmt.Errorf("%s not found (%v): install tack with install.sh, or set %s", root, err, RootEnv)
	}
	for _, dir := range []string{s.dir, s.deploymentsDir(), filepath.Dir(s.LogPath(""))} {
		if err := mkdirShared(dir); err != nil {
			return err
		}
	}
	return nil
}

func mkdirShared(dir string) error {
	err := os.Mkdir(dir, dirPerm)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if errors.Is(err, fs.ErrPermission) && !paths.PerAccount {
		return fmt.Errorf("not allowed to create %s: add this account to the tack group (sudo usermod -aG tack $USER), then log in again", dir)
	}
	if err != nil {
		return err
	}
	// Le umask a pu retirer l'écriture au groupe ; le bit setgid hérité de
	// /var/lib/tack (groupe tack) est conservé.
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	return os.Chmod(dir, info.Mode()&os.ModeSetgid|dirPerm)
}

// Save écrit r de façon atomique (fichier temporaire, fsync, renommage).
func (s *Store) Save(r *Record) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.recordPath(r.ID), append(data, '\n'))
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	// Sans effet après le renommage ; sinon, retire le fichier incomplet.
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(filePerm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return replaceFile(tmp.Name(), path, dir)
}

// Load lit l'enregistrement id.
func (s *Store) Load(id string) (*Record, error) {
	return readRecord(s.recordPath(id))
}

func readRecord(path string) (*Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("cannot read record %s: %v (move the file out of this directory)", path, err)
	}
	// Le nom du fichier fait foi : l'ID sert à construire des chemins, et le
	// contenu est modifiable par tout le groupe tack.
	r.ID = strings.TrimSuffix(filepath.Base(path), ".json")
	r.fileOwner = ownerOf(info)
	return &r, nil
}

// List renvoie tous les enregistrements, du plus récent au plus ancien. Un
// historique absent est vide.
func (s *Store) List() ([]*Record, error) {
	entries, err := os.ReadDir(s.deploymentsDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []*Record
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		r, err := readRecord(filepath.Join(s.deploymentsDir(), name))
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	sort.SliceStable(records, func(i, j int) bool {
		a, b := records[i], records[j]
		if !a.StartedAt.Equal(b.StartedAt) {
			return a.StartedAt.After(b.StartedAt)
		}
		return a.ID > b.ID
	})
	return records, nil
}

// NewID renvoie un identifiant libre : date UTC et SHA court
// (20261214-153012-a1b2c3d), suffixé de -2, -3… en cas de collision.
func (s *Store) NewID(now time.Time, shortSHA string) string {
	base := now.UTC().Format("20060102-150405")
	if shortSHA != "" {
		base += "-" + shortSHA
	}
	id := base
	for n := 2; ; n++ {
		if _, err := os.Stat(s.recordPath(id)); errors.Is(err, fs.ErrNotExist) {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

// CreateLog crée le fichier de log du déploiement id.
func (s *Store) CreateLog(id string) (*os.File, error) {
	f, err := os.OpenFile(s.LogPath(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(filePerm); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Delete supprime l'enregistrement id et son log.
func (s *Store) Delete(id string) error {
	for _, path := range []string{s.recordPath(id), s.LogPath(id)} {
		if err := removeFile(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// ConfigPath renvoie le dernier chemin connu de tack.yml, "" si aucun
// enregistrement ne l'a noté.
func ConfigPath(records []*Record) string {
	for _, r := range records {
		if r.ConfigPath != "" {
			return r.ConfigPath
		}
	}
	return ""
}

// Forget supprime tout l'historique du projet. Il refuse tant qu'un
// déploiement, un suivi ou la porte s'en sert.
func (s *Store) Forget() error {
	lock, err := s.TryLock()
	if err != nil {
		return err
	}
	// Windows ne supprime pas un fichier ouvert : le verrou est rendu avant.
	if err := lock.Release(); err != nil {
		return err
	}
	followed, err := s.FollowStatus()
	if err != nil {
		return err
	}
	if followed != nil {
		return fmt.Errorf("tack follow still runs for this project (pid %d): stop it first", followed.PID)
	}
	if conn, err := net.DialTimeout("unix", s.DoorSocket(), time.Second); err == nil {
		_ = conn.Close()
		return errors.New("tack door still runs for this project: stop it first")
	}
	return os.RemoveAll(s.dir)
}

// RecoverOrphans marque ABORTED (process_lost) tout enregistrement resté
// dans un état non final. À appeler en détenant le verrou : aucun autre
// processus ne peut alors être en train de déployer.
func (s *Store) RecoverOrphans(now time.Time) ([]*Record, error) {
	records, err := s.List()
	if err != nil {
		return nil, err
	}
	var orphans []*Record
	for _, r := range records {
		if IsFinal(r.Status) {
			continue
		}
		r.Status = StatusAborted
		r.Reason = ReasonProcessLost
		r.RecoveredBy = CurrentAccount()
		r.Error = "the tack process disappeared during the deployment (killed, crash or reboot)"
		finished := now
		r.FinishedAt = &finished
		markInterrupted(r.Steps, now)
		if r.Rollback != nil {
			markInterrupted(r.Rollback.Steps, now)
		}
		if err := s.Save(r); err != nil {
			return orphans, err
		}
		orphans = append(orphans, r)
	}
	return orphans, nil
}

func markInterrupted(steps []StepResult, now time.Time) {
	for i := range steps {
		switch steps[i].Status {
		case StepRunning, StepChecking:
			steps[i].Status = StepFailed
			steps[i].Error = "process gone"
			finished := now
			steps[i].FinishedAt = &finished
		case StepPending:
			steps[i].Status = StepSkipped
		}
	}
}
