package state_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/state"
)

// Les historiques de ces tests sont écrits du plus récent au plus ancien,
// comme les renvoie Store.List.

func sha(tag string) string { return tag + strings.Repeat("0", 40-len(tag)) }

func deploy(id, status, tag string) *state.Record {
	return &state.Record{ID: id, Kind: state.KindDeploy, Status: status, Tag: tag, SHA: sha(tag)}
}

// rolledBack est un deploy de tag revenu à la version de target.
func rolledBack(id, tag string, target *state.Record) *state.Record {
	r := deploy(id, state.StatusRolledBack, tag)
	r.Rollback = &state.Rollback{TargetID: target.ID, TargetTag: target.Tag}
	return r
}

// manualRollback est un rollback manuel vers la version de target.
func manualRollback(id, status string, target *state.Record) *state.Record {
	return &state.Record{
		ID: id, Kind: state.KindRollback, Status: status, Tag: target.Tag, SHA: target.SHA,
		Rollback: &state.Rollback{TargetID: target.ID, TargetTag: target.Tag},
	}
}

func TestLiveVersion(t *testing.T) {
	a := deploy("1", state.StatusSucceeded, "a1b2c3d")
	b := deploy("2", state.StatusSucceeded, "b2c3d4e")
	rollbackFailed := rolledBack("5", "e5f6071", a)
	rollbackFailed.Status = state.StatusRollbackFailed
	aborted := rolledBack("4", "d4e5f60", a)
	aborted.Status = state.StatusAborted

	tests := []struct {
		name    string
		records []*state.Record
		wantTag string
		wantID  string
	}{
		{"empty history", nil, "", ""},
		{"last succeeded deploy", []*state.Record{b, a}, b.Tag, b.ID},
		{
			"failed, aborted and rollback_failed records are ignored",
			[]*state.Record{deploy("6", state.StatusFailed, "f607182"), rollbackFailed, aborted, b, a},
			b.Tag, b.ID,
		},
		{"rolled back deploy points to its target", []*state.Record{rolledBack("3", "c3d4e5f", a), b, a}, a.Tag, a.ID},
		{"succeeded manual rollback points to its target", []*state.Record{manualRollback("3", state.StatusSucceeded, a), b, a}, a.Tag, a.ID},
		{"failed manual rollback is ignored", []*state.Record{manualRollback("3", state.StatusFailed, a), b, a}, b.Tag, b.ID},
		{
			"newer succeeded deploy wins over older rollback",
			[]*state.Record{deploy("4", state.StatusSucceeded, "c3d4e5f"), manualRollback("3", state.StatusSucceeded, a), b, a},
			"c3d4e5f", "4",
		},
		{"no succeeded deploy", []*state.Record{deploy("1", state.StatusFailed, "a1b2c3d")}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag, id := state.LiveVersion(tt.records)
			if tag != tt.wantTag || id != tt.wantID {
				t.Errorf("LiveVersion() = %q, %q, attendu %q, %q", tag, id, tt.wantTag, tt.wantID)
			}
		})
	}
}

func TestRollbackTarget(t *testing.T) {
	a := deploy("1", state.StatusSucceeded, "a1b2c3d")
	b := deploy("2", state.StatusSucceeded, "b2c3d4e")
	bAgain := deploy("3", state.StatusSucceeded, "b2c3d4e")

	tests := []struct {
		name    string
		records []*state.Record
		current string
		wantTag string
		wantID  string
	}{
		{"live version differs from current", []*state.Record{b, a}, "c3d4e5f", b.Tag, b.ID},
		{"live version equals current: last succeeded deploy of another tag", []*state.Record{bAgain, b, a}, b.Tag, a.Tag, a.ID},
		{"live version comes from a rolled back deploy", []*state.Record{rolledBack("4", "c3d4e5f", a), b, a}, "d4e5f60", a.Tag, a.ID},
		{"no other version", []*state.Record{bAgain, b}, b.Tag, "", ""},
		{"empty history", nil, "a1b2c3d", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag, id := state.RollbackTarget(tt.records, tt.current)
			if tag != tt.wantTag || id != tt.wantID {
				t.Errorf("RollbackTarget(%q) = %q, %q, attendu %q, %q", tt.current, tag, id, tt.wantTag, tt.wantID)
			}
		})
	}
}

func TestFindRollbackTargetWithoutRefPicksLastSucceededDeployOtherThanLive(t *testing.T) {
	a := deploy("1", state.StatusSucceeded, "a1b2c3d")
	b := deploy("2", state.StatusSucceeded, "b2c3d4e")
	c := deploy("3", state.StatusSucceeded, "c3d4e5f")

	tests := []struct {
		name    string
		records []*state.Record
		want    string
	}{
		{"live is the last succeeded deploy", []*state.Record{deploy("4", state.StatusFailed, "d4e5f60"), c, b, a}, b.ID},
		{"live comes from a manual rollback", []*state.Record{manualRollback("4", state.StatusSucceeded, a), c, b, a}, c.ID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := state.FindRollbackTarget(tt.records, "")
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != tt.want {
				t.Errorf("FindRollbackTarget(\"\") = %s, attendu %s", got.ID, tt.want)
			}
		})
	}
}

func TestFindRollbackTargetWithoutRefFailsWithoutOtherSucceededDeploy(t *testing.T) {
	a := deploy("1", state.StatusSucceeded, "a1b2c3d")
	for name, records := range map[string][]*state.Record{
		"empty history":         nil,
		"only the live version": {deploy("2", state.StatusFailed, "b2c3d4e"), a},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := state.FindRollbackTarget(records, ""); err == nil {
				t.Errorf("FindRollbackTarget(\"\") = %s, attendu une erreur", got.ID)
			}
		})
	}
}

func TestFindRollbackTargetResolvesIDSHAPrefixOrTag(t *testing.T) {
	a := deploy("20261212-100000-a1b2c3d", state.StatusSucceeded, "a1b2c3d")
	b := deploy("20261213-100000-b2c3d4e", state.StatusSucceeded, "b2c3d4e")
	records := []*state.Record{b, a}

	for _, ref := range []string{a.ID, a.Tag, a.SHA[:4], a.SHA} {
		t.Run(ref, func(t *testing.T) {
			got, err := state.FindRollbackTarget(records, ref)
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != a.ID {
				t.Errorf("FindRollbackTarget(%q) = %s, attendu %s", ref, got.ID, a.ID)
			}
		})
	}
}

func TestFindRollbackTargetPicksMostRecentSucceededDeployMatchingRef(t *testing.T) {
	old := deploy("1", state.StatusSucceeded, "a1b2c3d")
	recent := deploy("3", state.StatusSucceeded, "a1b2c3d")
	records := []*state.Record{
		manualRollback("5", state.StatusSucceeded, recent),
		deploy("4", state.StatusFailed, "a1b2c3d"),
		recent,
		deploy("2", state.StatusSucceeded, "b2c3d4e"),
		old,
	}
	for _, ref := range []string{"a1b2c3d", "a1b2"} {
		t.Run(ref, func(t *testing.T) {
			got, err := state.FindRollbackTarget(records, ref)
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != recent.ID {
				t.Errorf("FindRollbackTarget(%q) = %s, attendu %s", ref, got.ID, recent.ID)
			}
		})
	}
}

func TestFindRollbackTargetRejectsRecordThatIsNotSucceededDeploy(t *testing.T) {
	a := deploy("20261210-100000-a1b2c3d", state.StatusSucceeded, "a1b2c3d")
	failed := deploy("20261211-100000-b2c3d4e", state.StatusFailed, "b2c3d4e")
	aborted := deploy("20261212-100000-c3d4e5f", state.StatusAborted, "c3d4e5f")
	rolled := rolledBack("20261213-100000-d4e5f60", "d4e5f60", a)
	manual := manualRollback("20261214-100000-a1b2c3d", state.StatusSucceeded, a)
	records := []*state.Record{manual, rolled, aborted, failed, a}

	tests := []struct {
		name   string
		ref    string
		record *state.Record
	}{
		{"failed deploy by ID", failed.ID, failed},
		{"aborted deploy by SHA prefix", aborted.SHA[:6], aborted},
		{"rolled back deploy by tag", rolled.Tag, rolled},
		{"manual rollback by ID", manual.ID, manual},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := state.FindRollbackTarget(records, tt.ref)
			if err == nil {
				t.Fatalf("FindRollbackTarget(%q) = %s, attendu une erreur", tt.ref, got.ID)
			}
			if msg := err.Error(); !strings.Contains(msg, tt.record.ID) || !strings.Contains(msg, tt.record.Status) {
				t.Errorf("erreur %q : attendu l'ID %s et l'état %s de l'enregistrement désigné", msg, tt.record.ID, tt.record.Status)
			}
		})
	}
}

func TestFindRollbackTargetRejectsUnknownOrTooShortRef(t *testing.T) {
	records := []*state.Record{deploy("1", state.StatusSucceeded, "a1b2c3d")}
	for _, ref := range []string{"ffffff0", "a1b", "20261214-000000-ffffff0"} {
		t.Run(ref, func(t *testing.T) {
			got, err := state.FindRollbackTarget(records, ref)
			if err == nil {
				t.Fatalf("FindRollbackTarget(%q) = %s, attendu une erreur", ref, got.ID)
			}
			if !strings.Contains(err.Error(), ref) {
				t.Errorf("erreur %q : attendu la référence %q", err, ref)
			}
		})
	}
}

func TestToPrune(t *testing.T) {
	a := deploy("1", state.StatusSucceeded, "a1b2c3d")
	b := deploy("2", state.StatusSucceeded, "b2c3d4e")
	c := deploy("3", state.StatusSucceeded, "c3d4e5f")
	z := deploy("0", state.StatusSucceeded, "f0e1d2c")

	tests := []struct {
		name    string
		records []*state.Record
		keep    int
		want    []string
	}{
		{
			"keeps the most recent records",
			[]*state.Record{deploy("5", state.StatusSucceeded, "e5f6071"), deploy("4", state.StatusSucceeded, "d4e5f60"), c, b, a},
			3, []string{"1", "2"},
		},
		{"keeps everything when keep covers the history", []*state.Record{c, b, a}, 3, nil},
		{
			"keeps the last succeeded deploy and the previous succeeded version",
			[]*state.Record{
				deploy("6", state.StatusFailed, "e5f6071"), deploy("5", state.StatusFailed, "e5f6071"),
				deploy("4", state.StatusFailed, "d4e5f60"), c, b, a,
			},
			2, []string{"1", "4"},
		},
		{
			"keeps the live version restored by a manual rollback",
			[]*state.Record{manualRollback("4", state.StatusSucceeded, a), c, b, a, z},
			1, []string{"0", "2"},
		},
		{
			"keeps the live version restored by a rolled back deploy",
			[]*state.Record{rolledBack("5", "e5f6071", b), deploy("4", state.StatusFailed, "d4e5f60"), b, a, z},
			1, []string{"0", "4"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := state.ToPrune(tt.records, tt.keep)
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("ToPrune(keep=%d) = %q, attendu %q", tt.keep, got, tt.want)
			}
		})
	}
}

func TestDeployedTagsListsDeployTagsNewestFirstWithoutDuplicates(t *testing.T) {
	a := deploy("1", state.StatusSucceeded, "a1b2c3d")
	records := []*state.Record{
		deploy("6", state.StatusSucceeded, "c3d4e5f"),
		manualRollback("5", state.StatusSucceeded, a),
		deploy("4", state.StatusFailed, "d4e5f60"),
		deploy("3", state.StatusSucceeded, "c3d4e5f"),
		deploy("2", state.StatusSucceeded, "b2c3d4e"),
		a,
	}
	want := []string{"c3d4e5f", "d4e5f60", "b2c3d4e", "a1b2c3d"}
	if got := state.DeployedTags(records); !reflect.DeepEqual(got, want) {
		t.Errorf("DeployedTags() = %q, attendu %q", got, want)
	}
}

func TestRollbackChoicesListsEachOtherVersionOnce(t *testing.T) {
	live := deploy("5", state.StatusSucceeded, "ccccccc")
	records := []*state.Record{live, deploy("4", state.StatusFailed, "ddddddd"), deploy("3", state.StatusSucceeded, "bbbbbbb"), deploy("2", state.StatusSucceeded, "bbbbbbb"), deploy("1", state.StatusSucceeded, "aaaaaaa")}
	if got := ids(state.RollbackChoices(records)); !slices.Equal(got, []string{"3", "1"}) {
		t.Errorf("RollbackChoices() = %v", got)
	}
}

func TestLiveSinceSpansFailedAttempts(t *testing.T) {
	at := func(r *state.Record, hour int) *state.Record {
		r.StartedAt = time.Date(2026, 1, 1, hour, 0, 0, 0, time.UTC)
		return r
	}
	first := at(deploy("2", state.StatusSucceeded, "bbbbbbb"), 2)
	records := []*state.Record{at(rolledBack("4", "ddddddd", first), 4), at(deploy("3", state.StatusFailed, "ccccccc"), 3), first, at(deploy("1", state.StatusSucceeded, "aaaaaaa"), 1)}
	if got := state.LiveSince(records); got.Hour() != 2 {
		t.Errorf("LiveSince() = %v", got)
	}
	if !state.LiveSince(nil).IsZero() {
		t.Error("sans version en production, la date doit être nulle")
	}
}

func down(id, status, tag string) *state.Record {
	return &state.Record{ID: id, Kind: state.KindDown, Status: status, SHA: sha(tag), Tag: tag}
}

func TestDownLeavesNoLiveVersion(t *testing.T) {
	a := deploy("1", state.StatusSucceeded, "a1b2c3d")
	stopped := down("2", state.StatusSucceeded, a.Tag)
	failed := deploy("3", state.StatusFailed, "b2c3d4e")
	for name, c := range map[string]struct {
		records []*state.Record
		live    string
		stopped bool
	}{
		"arrêté":                       {[]*state.Record{stopped, a}, "", true},
		"arrêt raté":                   {[]*state.Record{down("2", state.StatusFailed, a.Tag), a}, a.Tag, false},
		"déploiement raté depuis":      {[]*state.Record{failed, stopped, a}, "", true},
		"remis en ligne par un deploy": {[]*state.Record{deploy("4", state.StatusSucceeded, "b2c3d4e"), stopped, a}, "b2c3d4e", false},
		"remis en ligne par un retour": {[]*state.Record{manualRollback("4", state.StatusSucceeded, a), stopped, a}, a.Tag, false},
	} {
		if tag, _ := state.LiveVersion(c.records); tag != c.live {
			t.Errorf("%s : en ligne %q, attendu %q", name, tag, c.live)
		}
		if got := state.Stopped(c.records) != nil; got != c.stopped {
			t.Errorf("%s : arrêté %v", name, got)
		}
	}

	records := []*state.Record{failed, stopped, a}
	if tag, _ := state.RollbackTarget(records, "c3d4e5f"); tag != "" {
		t.Errorf("un échec relancerait %s, que l'utilisateur avait arrêté", tag)
	}
	if target, err := state.FindRollbackTarget(records, ""); err != nil || target != a {
		t.Errorf("retour manuel : %v, %v", target, err)
	}
	if pruned := state.ToPrune(records, 1); len(pruned) != 0 {
		t.Errorf("supprimer %v ferait oublier l'arrêt", pruned)
	}
}
