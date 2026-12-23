package state_test

import (
	"context"
	"errors"
	"testing"

	"github.com/gettack/tack/internal/state"
)

func TestFollowStatusTellsWhoFollowsAndWhy(t *testing.T) {
	s := newStore(t)
	status := func() *state.FollowInfo {
		t.Helper()
		info, err := s.FollowStatus()
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	if info := status(); info != nil {
		t.Fatalf("suivi inattendu : %+v", info)
	}
	lock, err := s.LockFollow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.SetFollowInfo(state.FollowInfo{PID: 42, Problem: "bloqué"}); err != nil {
		t.Fatal(err)
	}
	if info := status(); info == nil || info.PID != 42 || info.Problem != "bloqué" {
		t.Errorf("suivi : %+v", info)
	}
	if _, err := s.LockFollow(context.Background()); !errors.Is(err, state.ErrFollowed) {
		t.Errorf("second suivi : %v", err)
	}
	// Le suivi et les déploiements ont chacun leur verrou.
	release(t, tryLock(t, s))
	release(t, lock)
	if info := status(); info != nil {
		t.Errorf("suivi terminé : %+v", info)
	}
}
