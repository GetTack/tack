//go:build unix

package state

import (
	"os"
	"testing"
	"time"
)

func TestCurrentAccountIgnoresUserVariable(t *testing.T) {
	t.Setenv("USER", "github")
	if got, want := CurrentAccount(), accountName(os.Geteuid()); got != want || got == "github" {
		t.Errorf("compte = %q, %q attendu", got, want)
	}
	if os.Getenv("USER") != "github" {
		t.Error("$USER n'est pas rétabli pour les étapes")
	}
	if got := accountName(987654321); got != "uid:987654321" {
		t.Errorf("compte inconnu = %q", got)
	}
}

func TestAuthor(t *testing.T) {
	cases := []struct {
		name string
		rec  Record
		want string
	}{
		{"compte", Record{TriggeredBy: "jules", Origin: OriginUser, fileOwner: "jules"}, "@jules"},
		{"ci", Record{TriggeredBy: "deployer", Origin: OriginCI, fileOwner: "deployer"}, "@deployer (ci)"},
		{"ancien enregistrement", Record{TriggeredBy: "ci", fileOwner: "deployer"}, "ci (unverified)"},
		{"falsifié", Record{TriggeredBy: "jules", Origin: OriginUser, fileOwner: "bob"}, "@jules (⚠ file written by @bob)"},
		{"clos par un autre", Record{TriggeredBy: "jules", Origin: OriginUser, RecoveredBy: "bob", fileOwner: "bob"}, "@jules (closed by @bob)"},
		{"clôture falsifiée", Record{TriggeredBy: "jules", Origin: OriginUser, RecoveredBy: "jules", fileOwner: "bob"}, "@jules (⚠ file written by @bob)"},
		{"pas encore écrit", Record{TriggeredBy: "jules", Origin: OriginUser}, "@jules"},
	}
	for _, c := range cases {
		if got := c.rec.Author(); got != c.want {
			t.Errorf("%s : %q, %q attendu", c.name, got, c.want)
		}
	}
}

func TestHistoryRevealsWhoWroteARecord(t *testing.T) {
	s := New(t.TempDir(), "shop")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	me := CurrentAccount()
	for _, r := range []*Record{
		{ID: "1", TriggeredBy: me, Origin: OriginUser, Status: StatusSucceeded},
		{ID: "2", TriggeredBy: "someone-else", Origin: OriginUser, Status: StatusSucceeded},
		{ID: "3", TriggeredBy: "someone-else", Origin: OriginUser, Status: StatusRunning},
	} {
		if err := s.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.RecoverOrphans(time.Now()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"1": "@" + me,
		"2": "@someone-else (⚠ file written by @" + me + ")",
		"3": "@someone-else (closed by @" + me + ")",
	} {
		r, err := s.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.Author(); got != want {
			t.Errorf("%s : %q, %q attendu", id, got, want)
		}
	}
}

func TestRecordIDComesFromItsFileName(t *testing.T) {
	s := New(t.TempDir(), "shop")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	forged := []byte(`{"id": "../../../etc/cron", "status": "SUCCEEDED"}`)
	if err := os.WriteFile(s.recordPath("20260101-000000-abc"), forged, 0o600); err != nil {
		t.Fatal(err)
	}
	records, err := s.List()
	if err != nil || len(records) != 1 || records[0].ID != "20260101-000000-abc" {
		t.Errorf("enregistrements : %+v, %v", records, err)
	}
}
