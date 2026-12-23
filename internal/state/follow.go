package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// followStartWait laisse passer une lecture de FollowStatus, qui tient le
// verrou un instant.
const followStartWait = 3 * time.Second

// followProbeWait distingue un suivi d'une autre lecture de FollowStatus.
const followProbeWait = 50 * time.Millisecond

// ErrFollowed signale un projet déjà suivi.
var ErrFollowed = errors.New("another tack follow already follows this project")

// FollowInfo est ce que tack follow dit de lui-même.
type FollowInfo struct {
	PID int `json:"pid"`
	// Problem dit pourquoi il ne déploie pas, "" si tout va bien.
	Problem string `json:"problem,omitempty"`
}

func (s *Store) followPath() string { return filepath.Join(s.dir, "follow.lock") }

// LockFollow réserve le suivi du projet jusqu'à Release : deux suivis
// déploieraient deux fois le même commit.
func (s *Store) LockFollow(ctx context.Context) (*Lock, error) {
	lock, err := waitLock(ctx, s.followPath(), followStartWait)
	if errors.Is(err, ErrLocked) {
		return nil, ErrFollowed
	}
	return lock, err
}

// SetFollowInfo publie l'état du suivi dans son verrou.
func (l *Lock) SetFollowInfo(info FollowInfo) error { return l.write(info) }

// FollowStatus renvoie l'état du suivi du projet, nil si rien ne le suit.
func (s *Store) FollowStatus() (*FollowInfo, error) {
	f, err := os.OpenFile(s.followPath(), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot tell whether the branch is followed: %w", err)
	}
	defer f.Close()
	err = lockFile(f)
	if errors.Is(err, ErrLocked) {
		// Une autre lecture peut le tenir un instant ; un suivi le garde.
		time.Sleep(followProbeWait)
		err = lockFile(f)
	}
	if err == nil {
		return nil, nil // personne ne le tenait
	}
	if !errors.Is(err, ErrLocked) {
		return nil, err
	}
	var info FollowInfo
	// Illisible pendant une écriture : le suivi tourne, c'est l'essentiel.
	if data, err := os.ReadFile(s.followPath()); err == nil {
		_ = json.Unmarshal(data, &info)
	}
	return &info, nil
}
