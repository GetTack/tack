//go:build unix

package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/gettack/tack/internal/state"
)

func TestMissingProjectCanBeRemoved(t *testing.T) {
	f := open(t, `test ! -e "$0.refuse" || { echo "✗ tack door still runs"; exit 1; }`)
	path := f.current().ConfigPath
	if err := os.RemoveAll(f.current().Dir()); err != nil {
		t.Fatal(err)
	}
	f.reload()
	f.expect("PROJECT NOT FOUND", "remove it from tack", "✗ shop")
	f.press("d")
	if f.screen != screenHome {
		t.Error("un projet disparu ne se déploie pas")
	}

	f.press("x")
	f.expect("tack › shop › remove", "Remove shop from tack?", "3 deployments", "cannot be undone")
	f.press("esc")
	if f.called() != "" {
		t.Fatal("Échap ne doit rien lancer")
	}

	refuse := f.opts.Executable + ".refuse"
	if err := os.WriteFile(refuse, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.press("x")
	f.Update(f.pressForget("enter")())
	f.expect("✗ tack door still runs", "Remove shop from tack?")
	if err := os.Remove(refuse); err != nil {
		t.Fatal(err)
	}
	f.Update(f.pressForget("enter")())
	if !strings.HasSuffix(f.called(), "forget --yes -- shop\n") || f.screen != screenHome || f.current() != nil {
		t.Errorf("commandes %q, écran %d, projet %v (%s)", f.called(), f.screen, f.current(), path)
	}
}

func TestExistingProjectIsStoppedNotRemoved(t *testing.T) {
	f := open(t, "")
	f.press("x")
	if f.screen != screenDown || state.ConfigPath(f.current().Records) == "" {
		t.Errorf("écran %d", f.screen)
	}
}
