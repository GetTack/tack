package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Le programme remplacé tourne : c'est le cas de tack update lui-même.
func TestSwapReplacesARunningProgram(t *testing.T) {
	dir := t.TempDir()
	target, binary := filepath.Join(dir, "tack.exe"), filepath.Join(dir, "new.exe")
	program, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, program, 0o600); err != nil {
		t.Fatal(err)
	}
	running := exec.Command(target, "-n", "60", "127.0.0.1")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = running.Process.Kill()
		_ = running.Wait()
	}()
	if err := os.WriteFile(binary, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := swap(binary, target); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Errorf("contenu %q, %v", got, err)
	}
}
