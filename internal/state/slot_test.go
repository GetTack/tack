package state

import "testing"

func TestLiveSlot(t *testing.T) {
	release := func(status string, confirmed bool) *Record {
		return &Record{Kind: KindDeploy, Status: status, Slot: "b", PreviousSlot: "a", Activated: true, Confirmed: confirmed}
	}
	for name, c := range map[string]struct {
		records   []*Record
		slot      string
		uncertain bool
	}{
		"vide":                          {nil, "", false},
		"réussie":                       {[]*Record{release(StatusSucceeded, true)}, "b", false},
		"revenue en arrière":            {[]*Record{release(StatusRolledBack, false)}, "a", false},
		"crash avant confirmation":      {[]*Record{release(StatusAborted, false)}, "a", true},
		"crash après confirmation":      {[]*Record{release(StatusAborted, true)}, "b", false},
		"déploiement classique ensuite": {[]*Record{{Status: StatusSucceeded}, release(StatusSucceeded, true)}, "", false},
		"échec classique ensuite":       {[]*Record{{Status: StatusFailed}, release(StatusSucceeded, true)}, "b", false},
	} {
		if got := LiveSlot(c.records); got != c.slot {
			t.Errorf("%s : emplacement %q, attendu %q", name, got, c.slot)
		}
		if got := SwitchUncertain(c.records); got != c.uncertain {
			t.Errorf("%s : bascule incertaine %v", name, got)
		}
	}
}
