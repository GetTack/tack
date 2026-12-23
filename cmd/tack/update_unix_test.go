//go:build unix

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateReloadsEveryFollowEvenIfOneFails(t *testing.T) {
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$@\" >> '" + calls + "'\ncase \"$*\" in *broken*) echo denied; exit 1;; esac\n"
	//nolint:gosec // le faux systemctl doit être exécutable
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	var out bytes.Buffer
	reloadFollows(&out, []string{"broken", "shop"})
	for _, want := range []string{"⚠ tack-follow-broken.service keeps the old version", "denied", "✓ tack-follow-shop.service uses the new version"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("absent : %s\n%s", want, out.String())
		}
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	// try-restart, et non restart : un suivi arrêté exprès ne repart pas.
	if want := "try-restart tack-follow-broken.service\ntry-restart tack-follow-shop.service\n"; string(got) != want {
		t.Errorf("appels : %q", got)
	}
}
