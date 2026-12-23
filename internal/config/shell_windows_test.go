package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPowerShellQuoting(t *testing.T) {
	for in, want := range map[string]string{
		"api":              "api",
		`C:\My app\c.yml`:  `'C:\My app\c.yml'`,
		"it's":             "'it''s'",
		"a’; rm b":         "'a’’; rm b'",
		"$(Get-ChildItem)": "'$(Get-ChildItem)'",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, attendu %s", in, got, want)
		}
	}
}

func TestEnvFileReadableByEveryoneIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "demo.env")
	if err := os.WriteFile(path, []byte("TOKEN=secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	icacls := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("icacls", append([]string{path}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("icacls : %v\n%s", err, out)
		}
	}
	icacls("/inheritance:r", "/grant:r", os.Getenv("USERNAME")+":F")
	if env, err := ReadEnvFile(path); err != nil || env["TOKEN"] != "secret" {
		t.Errorf("fichier privé : %v, %v", env, err)
	}
	icacls("/grant", "*S-1-1-0:R")
	if _, err := ReadEnvFile(path); err == nil || !strings.Contains(err.Error(), "readable by everyone") {
		t.Errorf("fichier public accepté : %v", err)
	}
}
