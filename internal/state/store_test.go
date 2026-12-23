package state_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gettack/tack/internal/state"
)

// newStore renvoie l'historique initialisé du projet « proj » sous une
// racine temporaire.
func newStore(t *testing.T) *state.Store {
	t.Helper()
	s := state.New(t.TempDir(), "proj")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	return s
}

// setUmask applique mask le temps du test : les droits attendus ne doivent
// pas dépendre du umask de l'utilisateur.
func setUmask(t *testing.T, mask int) {
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

func assertPerm(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("droits de %s = %#o, attendu %#o", path, got, want)
	}
}

func save(t *testing.T, s *state.Store, records ...*state.Record) {
	t.Helper()
	for _, r := range records {
		if err := s.Save(r); err != nil {
			t.Fatal(err)
		}
	}
}

func ids(records []*state.Record) []string {
	var out []string
	for _, r := range records {
		out = append(out, r.ID)
	}
	return out
}

// sameContent compare ce qui est écrit sur le disque : un enregistrement relu
// connaît en plus le propriétaire de son fichier.
func sameContent(t *testing.T, a, b *state.Record) bool {
	t.Helper()
	left, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	right, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Equal(left, right)
}

func sampleRecord(id string) *state.Record {
	started := time.Date(2026, 12, 14, 15, 30, 12, 0, time.UTC)
	stepEnd := started.Add(3 * time.Second)
	return &state.Record{
		ID:          id,
		Project:     "proj",
		Kind:        state.KindDeploy,
		Status:      state.StatusRunning,
		SHA:         "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
		Tag:         "a1b2c3d",
		Branch:      "main",
		Dirty:       true,
		TriggeredBy: "deployer",
		Host:        "web-1",
		PID:         4242,
		PreviousTag: "f0e1d2c",
		Activated:   true,
		Steps: []state.StepResult{
			{Name: "build", Status: state.StepOK, Reversible: true, StartedAt: &started, FinishedAt: &stepEnd},
			{Name: "up", Status: state.StepPending},
		},
		Warnings: []string{"avertissement"},
		Rollback: &state.Rollback{
			TargetID:  "20261213-090000-f0e1d2c",
			TargetTag: "f0e1d2c",
			Steps:     []state.StepResult{{Name: "up", Status: state.StepPending}},
		},
		StartedAt: started,
	}
}

func TestRootHonorsTackStateDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TACK_STATE_DIR", root)
	if got := state.Root(); got != root {
		t.Errorf("Root() = %q, attendu %q", got, root)
	}
}

func TestRootDefaultsToVarLibTack(t *testing.T) {
	t.Setenv("TACK_STATE_DIR", "")
	os.Unsetenv("TACK_STATE_DIR")
	if got := state.Root(); got != "/var/lib/tack" {
		t.Errorf("Root() = %q, attendu /var/lib/tack", got)
	}
}

func TestInitFailsWithTackStateDirHintWhenRootIsMissing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	err := state.New(root, "proj").Init()
	if err == nil || !strings.Contains(err.Error(), "TACK_STATE_DIR") {
		t.Fatalf("Init() = %v, attendu une erreur citant TACK_STATE_DIR", err)
	}
	if _, err := os.Stat(root); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Init a créé la racine absente %s (%v)", root, err)
	}
}

func TestInitCreatesGroupWritableProjectDirectories(t *testing.T) {
	setUmask(t, 0o077)
	root := t.TempDir()
	t.Setenv("TACK_STATE_DIR", root)
	s := state.New(state.Root(), "proj")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "proj"); s.Dir() != want {
		t.Errorf("Dir() = %q, attendu %q", s.Dir(), want)
	}
	for _, dir := range []string{"proj", "proj/deployments", "proj/logs"} {
		assertPerm(t, filepath.Join(root, dir), 0o770)
	}
	if err := s.Init(); err != nil {
		t.Errorf("second Init() = %v, attendu nil", err)
	}
}

func TestSaveWritesRecordAtomicallyWithGroupReadWriteMode(t *testing.T) {
	setUmask(t, 0o077)
	s := newStore(t)
	r := sampleRecord("20261214-153012-a1b2c3d")
	save(t, s, r)
	// Réécriture après un changement d'état, comme pendant un déploiement.
	finished := r.StartedAt.Add(time.Minute)
	r.Status, r.FinishedAt = state.StatusSucceeded, &finished
	save(t, s, r)

	dir := filepath.Join(s.Dir(), "deployments")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{r.ID + ".json"}; !reflect.DeepEqual(names, want) {
		t.Errorf("contenu de deployments = %q, attendu %q (aucun fichier temporaire)", names, want)
	}
	assertPerm(t, filepath.Join(dir, r.ID+".json"), 0o660)

	got, err := s.Load(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !sameContent(t, got, r) {
		t.Errorf("Load() = %+v\nattendu %+v", got, r)
	}
}

func TestCreateLogCreatesGroupWritableFileUnderLogs(t *testing.T) {
	setUmask(t, 0o077)
	s := newStore(t)
	id := "20261214-153012-a1b2c3d"
	want := filepath.Join(s.Dir(), "logs", id+".log")
	if got := s.LogPath(id); got != want {
		t.Errorf("LogPath() = %q, attendu %q", got, want)
	}
	f, err := s.CreateLog(id)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	assertPerm(t, want, 0o660)
}

func TestNewIDUsesUTCDateAndShortSHA(t *testing.T) {
	s := newStore(t)
	now := time.Date(2026, 12, 14, 16, 30, 12, 0, time.FixedZone("CET", 3600))
	if got := s.NewID(now, "a1b2c3d"); got != "20261214-153012-a1b2c3d" {
		t.Errorf("NewID() = %q, attendu 20261214-153012-a1b2c3d", got)
	}
}

func TestNewIDAddsNumericSuffixOnCollision(t *testing.T) {
	s := newStore(t)
	now := time.Date(2026, 12, 14, 15, 30, 12, 0, time.UTC)
	for _, want := range []string{"20261214-153012-a1b2c3d", "20261214-153012-a1b2c3d-2", "20261214-153012-a1b2c3d-3"} {
		id := s.NewID(now, "a1b2c3d")
		if id != want {
			t.Fatalf("NewID() = %q, attendu %q", id, want)
		}
		save(t, s, sampleRecord(id))
	}
}

func TestListReturnsRecordsFromNewestToOldest(t *testing.T) {
	s := newStore(t)
	base := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	middle, oldest, newest := sampleRecord("b"), sampleRecord("c"), sampleRecord("a")
	middle.StartedAt = base.Add(time.Hour)
	oldest.StartedAt = base
	newest.StartedAt = base.Add(2 * time.Hour)
	save(t, s, middle, oldest, newest)

	records, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ids(records), []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("List() = %q, attendu %q", got, want)
	}
}

func TestListOfMissingHistoryIsEmpty(t *testing.T) {
	records, err := state.New(t.TempDir(), "proj").List()
	if err != nil || len(records) != 0 {
		t.Errorf("List() = %v, %v, attendu un historique vide sans erreur", records, err)
	}
}

func TestListIgnoresLeftoverTemporaryFiles(t *testing.T) {
	s := newStore(t)
	save(t, s, sampleRecord("20261214-153012-a1b2c3d"))
	// Reste d'une écriture interrompue avant le renommage.
	tmp := filepath.Join(s.Dir(), "deployments", ".20261214-160000-b2c3d4e.json.123.tmp")
	if err := os.WriteFile(tmp, []byte(`{"id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	records, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(records); !reflect.DeepEqual(got, []string{"20261214-153012-a1b2c3d"}) {
		t.Errorf("List() = %q, attendu le seul enregistrement complet", got)
	}
}

func TestRecoverOrphansAbortsUnfinishedRecordsOnly(t *testing.T) {
	s := newStore(t)
	started := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	earlier := started.Add(-time.Hour)
	now := started.Add(10 * time.Minute)

	running := sampleRecord("running")
	running.Rollback = nil
	running.Steps = []state.StepResult{
		{Name: "build", Status: state.StepOK},
		{Name: "up", Status: state.StepRunning, StartedAt: &started},
		{Name: "check", Status: state.StepPending},
	}
	rollingBack := sampleRecord("rolling-back")
	rollingBack.Status = state.StatusRollingBack
	rollingBack.Steps = []state.StepResult{
		{Name: "up", Status: state.StepChecking, StartedAt: &started},
		{Name: "migrate", Status: state.StepFailed},
	}
	rollingBack.Rollback.Steps = []state.StepResult{
		{Name: "down", Status: state.StepOK},
		{Name: "up", Status: state.StepChecking, StartedAt: &started},
		{Name: "check", Status: state.StepPending},
	}
	failed := sampleRecord("failed")
	failed.Status, failed.Reason, failed.FinishedAt = state.StatusFailed, state.ReasonStepFailed, &earlier
	failed.Steps = []state.StepResult{{Name: "build", Status: state.StepFailed}, {Name: "up", Status: state.StepSkipped}}
	aborted := sampleRecord("aborted")
	aborted.Status, aborted.Reason, aborted.FinishedAt = state.StatusAborted, state.ReasonInterrupted, &earlier
	succeeded := sampleRecord("succeeded")
	succeeded.Status, succeeded.FinishedAt = state.StatusSucceeded, &earlier
	save(t, s, running, rollingBack, failed, aborted, succeeded)

	orphans, err := s.RecoverOrphans(now)
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := ids(orphans)
	slices.Sort(gotIDs)
	if want := []string{"rolling-back", "running"}; !reflect.DeepEqual(gotIDs, want) {
		t.Errorf("orphelins = %q, attendu %q", gotIDs, want)
	}

	steps := func(results []state.StepResult) []string {
		var out []string
		for _, step := range results {
			out = append(out, step.Status)
		}
		return out
	}
	for _, tc := range []struct {
		id            string
		steps         []string
		rollbackSteps []string
	}{
		{"running", []string{state.StepOK, state.StepFailed, state.StepSkipped}, nil},
		{"rolling-back", []string{state.StepFailed, state.StepFailed}, []string{state.StepOK, state.StepFailed, state.StepSkipped}},
	} {
		r, err := s.Load(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status != state.StatusAborted || r.Reason != state.ReasonProcessLost {
			t.Errorf("%s : état %s/%s, attendu ABORTED/process_lost", tc.id, r.Status, r.Reason)
		}
		if r.FinishedAt == nil || !r.FinishedAt.Equal(now) {
			t.Errorf("%s : FinishedAt = %v, attendu %v", tc.id, r.FinishedAt, now)
		}
		if got := steps(r.Steps); !reflect.DeepEqual(got, tc.steps) {
			t.Errorf("%s : étapes %q, attendu %q", tc.id, got, tc.steps)
		}
		if tc.rollbackSteps != nil {
			if got := steps(r.Rollback.Steps); !reflect.DeepEqual(got, tc.rollbackSteps) {
				t.Errorf("%s : étapes du rollback %q, attendu %q", tc.id, got, tc.rollbackSteps)
			}
		}
	}

	for _, want := range []*state.Record{failed, aborted, succeeded} {
		got, err := s.Load(want.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !sameContent(t, got, want) {
			t.Errorf("l'enregistrement final %s a été modifié : %+v", want.ID, got)
		}
	}
}
