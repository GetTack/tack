package state_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/gettack/tack/internal/state"
)

func tryLock(t *testing.T, s *state.Store) *state.Lock {
	t.Helper()
	l, err := s.TryLock()
	if err != nil {
		t.Fatalf("TryLock() = %v, attendu le verrou", err)
	}
	return l
}

func release(t *testing.T, l *state.Lock) {
	t.Helper()
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestTryLockCreatesGroupWritableLockFile(t *testing.T) {
	setUmask(t, 0o077)
	s := newStore(t)
	l := tryLock(t, s)
	defer release(t, l)
	assertPerm(t, filepath.Join(s.Dir(), "lock"), 0o660)
}

// flock porte sur la description de fichier ouverte : un second TryLock du
// même processus doit échouer comme celui d'un autre processus.
func TestTryLockFailsWhileHeldAndSucceedsAfterRelease(t *testing.T) {
	s := newStore(t)
	held := tryLock(t, s)
	if l, err := s.TryLock(); !errors.Is(err, state.ErrLocked) {
		if l != nil {
			l.Release()
		}
		t.Fatalf("second TryLock() = %v, attendu ErrLocked", err)
	}
	release(t, held)
	release(t, tryLock(t, s))
}

func TestLockSucceedsWhenReleasedDuringWait(t *testing.T) {
	s := newStore(t)
	held := tryLock(t, s)
	const delay = 200 * time.Millisecond
	released := make(chan error, 1)
	start := time.Now()
	go func() {
		time.Sleep(delay)
		released <- held.Release()
	}()

	l, err := s.Lock(t.Context(), 10*time.Second)
	elapsed := time.Since(start)
	if releaseErr := <-released; releaseErr != nil {
		t.Fatal(releaseErr)
	}
	if err != nil {
		t.Fatalf("Lock() = %v, attendu le verrou libéré pendant l'attente", err)
	}
	defer release(t, l)
	if elapsed < delay || elapsed > 5*time.Second {
		t.Errorf("Lock() a rendu la main après %v, attendu entre %v et l'attente maximale", elapsed, delay)
	}
}

func TestLockReturnsErrLockedAfterWait(t *testing.T) {
	s := newStore(t)
	defer release(t, tryLock(t, s))
	const wait = 300 * time.Millisecond

	start := time.Now()
	l, err := s.Lock(t.Context(), wait)
	elapsed := time.Since(start)
	if !errors.Is(err, state.ErrLocked) {
		if l != nil {
			l.Release()
		}
		t.Fatalf("Lock() = %v, attendu ErrLocked", err)
	}
	if elapsed < wait || elapsed > 5*time.Second {
		t.Errorf("Lock() a rendu la main après %v, attendu %v", elapsed, wait)
	}
}

func TestLockReturnsContextCauseWhenCanceled(t *testing.T) {
	s := newStore(t)
	defer release(t, tryLock(t, s))
	cause := errors.New("interruption requested")
	ctx, cancel := context.WithCancelCause(t.Context())
	time.AfterFunc(100*time.Millisecond, func() { cancel(cause) })

	start := time.Now()
	l, err := s.Lock(ctx, time.Minute)
	if !errors.Is(err, cause) {
		if l != nil {
			l.Release()
		}
		t.Fatalf("Lock() = %v, attendu la cause de l'annulation", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Lock() a rendu la main après %v, attendu dès l'annulation", elapsed)
	}
}

func TestSetInfoRoundTripsThroughReadLockInfo(t *testing.T) {
	s := newStore(t)
	l := tryLock(t, s)
	defer release(t, l)

	for _, info := range []state.LockInfo{
		{PID: 4242, ID: "20261214-153012-a1b2c3d", StartedAt: time.Date(2026, 12, 14, 15, 30, 12, 0, time.UTC)},
		// Une description plus courte remplace entièrement la précédente.
		{PID: 7, StartedAt: time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)},
	} {
		if err := l.SetInfo(info); err != nil {
			t.Fatal(err)
		}
		got, err := s.ReadLockInfo()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, info) {
			t.Errorf("ReadLockInfo() = %+v, attendu %+v", got, info)
		}
	}
}
