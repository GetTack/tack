// Package testutil fournit des aides aux tests : un faux binaire docker et
// des dépôts Git temporaires. Il n'est importé que par des fichiers _test.go.
package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ComposeVersionCase fait répondre au faux docker qu'il a Compose v2.
const ComposeVersionCase = `"compose version --short") echo 2.29.1 ;;`

// FakeDocker installe en tête du PATH un script « docker » qui journalise
// chaque appel (une ligne par appel, arguments séparés par des espaces) et
// répond selon cases : des branches de case shell sur "$*", par exemple
//
//	"compose version --short") echo 2.29.1 ;;
//	*" ps -a --format json"*) cat "$FAKE_DOCKER_DIR/ps.json" ;;
//
// Toute autre commande réussit sans rien afficher. Le script voit le
// dossier du faux docker dans $FAKE_DOCKER_DIR. FakeDocker renvoie ce
// dossier ; les appels sont dans le fichier « calls ».
func FakeDocker(t *testing.T, cases string) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"FAKE_DOCKER_DIR=" + shellQuote(dir) + "\n" +
		"echo \"$*\" >> \"$FAKE_DOCKER_DIR/calls\"\n" +
		"case \"$*\" in\n" + cases + "\n*) ;;\nesac\n"
	WriteFile(t, filepath.Join(dir, "docker"), script)
	if err := os.Chmod(filepath.Join(dir, "docker"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// DockerCalls renvoie les appels reçus par le faux docker installé dans dir.
func DockerCalls(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// WriteFile écrit content dans path en créant les dossiers parents.
func WriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// GitRepo crée un dépôt Git contenant files et un premier commit.
func GitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	Git(t, dir, "init", "-q", "-b", "main")
	Git(t, dir, "config", "user.email", "test@example.invalid")
	Git(t, dir, "config", "user.name", "test")
	Git(t, dir, "config", "commit.gpgsign", "false")
	Commit(t, dir, files, "initial")
	return dir
}

// Commit écrit files dans le dépôt dir, les commite et renvoie le SHA.
func Commit(t *testing.T, dir string, files map[string]string, msg string) string {
	t.Helper()
	for name, content := range files {
		WriteFile(t, filepath.Join(dir, name), content)
	}
	Git(t, dir, "add", "-A")
	Git(t, dir, "commit", "-q", "--allow-empty", "-m", msg)
	return Git(t, dir, "rev-parse", "HEAD")
}

// Git exécute git dans dir et renvoie sa sortie, sans espaces de fin.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s : %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
