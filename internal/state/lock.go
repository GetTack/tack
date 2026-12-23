package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// ErrLocked signale un verrou détenu par un autre processus.
var ErrLocked = errors.New("a deployment of this project is already running")

// lockPollInterval est la période de réessai de Store.Lock.
const lockPollInterval = 500 * time.Millisecond

// LockInfo décrit le détenteur du verrou, pour les messages d'erreur. Le
// verrou lui-même est celui du système sur le fichier, libéré par le noyau à
// la mort du processus.
type LockInfo struct {
	PID       int       `json:"pid"`
	ID        string    `json:"id,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

// Lock est le verrou exclusif d'un projet.
type Lock struct {
	f *os.File
}

func (s *Store) lockPath() string { return filepath.Join(s.dir, "lock") }

// TryLock prend le verrou sans attendre, ou renvoie ErrLocked.
func (s *Store) TryLock() (*Lock, error) { return tryLock(s.lockPath()) }

func tryLock(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, filePerm)
	switch {
	case err == nil:
		if err := f.Chmod(filePerm); err != nil {
			f.Close()
			return nil, err
		}
	case errors.Is(err, fs.ErrExist):
		if f, err = os.OpenFile(path, os.O_RDWR, 0); err != nil {
			return nil, fmt.Errorf("opening the lock: %w", err)
		}
	default:
		return nil, fmt.Errorf("creating the lock: %w", err)
	}
	if err := lockFile(f); err != nil {
		f.Close()
		if errors.Is(err, ErrLocked) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("taking the lock: %w", err)
	}
	return &Lock{f: f}, nil
}

// Lock prend le verrou, en réessayant pendant wait au plus. Il s'arrête
// avec context.Cause(ctx) si ctx se termine.
func (s *Store) Lock(ctx context.Context, wait time.Duration) (*Lock, error) {
	return waitLock(ctx, s.lockPath(), wait)
}

func waitLock(ctx context.Context, path string, wait time.Duration) (*Lock, error) {
	deadline := time.Now().Add(wait)
	for {
		l, err := tryLock(path)
		if !errors.Is(err, ErrLocked) || !time.Now().Before(deadline) {
			return l, err
		}
		select {
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		case <-time.After(min(lockPollInterval, time.Until(deadline))):
		}
	}
}

// ReadLockInfo lit la description du détenteur du verrou.
func (s *Store) ReadLockInfo() (LockInfo, error) {
	var info LockInfo
	data, err := os.ReadFile(s.lockPath())
	if err != nil {
		return info, err
	}
	err = json.Unmarshal(data, &info)
	return info, err
}

// SetInfo écrit la description du détenteur dans le fichier de verrou.
func (l *Lock) SetInfo(info LockInfo) error { return l.write(info) }

func (l *Lock) write(info any) error {
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	if err := l.f.Truncate(0); err != nil {
		return err
	}
	if _, err := l.f.WriteAt(data, 0); err != nil {
		return err
	}
	return l.f.Sync()
}

// Release libère le verrou.
func (l *Lock) Release() error {
	return l.f.Close()
}
