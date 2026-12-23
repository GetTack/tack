// Package gitx lit l'état du dépôt Git du projet et le met à jour en avance
// rapide uniquement. Il ne fait jamais de reset ni de checkout.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Source est la version du code à déployer.
type Source struct {
	// SHA est le commit courant, "" si le projet n'est pas dans un dépôt Git.
	SHA string
	// Branch est la branche courante, "" si HEAD est détachée.
	Branch string
	// Modified liste les fichiers suivis dont les modifications ne sont pas
	// commitées, tels que « git status --porcelain » les décrit.
	Modified []string
}

// maxModifiedShown borne les fichiers cités dans une erreur.
const maxModifiedShown = 10

// Dirty signale des modifications non commitées de fichiers suivis.
func (s Source) Dirty() bool { return len(s.Modified) > 0 }

// ModifiedError dit quels fichiers empêchent de déployer, puis quoi faire.
func (s Source) ModifiedError(advice string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "files tracked by Git are modified since commit %s:\n", s.ShortSHA())
	for i, file := range s.Modified {
		if i == maxModifiedShown {
			fmt.Fprintf(&b, "    and %d more\n", len(s.Modified)-i)
			break
		}
		fmt.Fprintf(&b, "    %s\n", file)
	}
	fmt.Fprintf(&b, "  to see the changes: git diff HEAD\n  %s", advice)
	return errors.New(b.String())
}

// ShortSHA renvoie les 7 premiers caractères du SHA : c'est le tag déployé.
func (s Source) ShortSHA() string { return s.SHA[:min(7, len(s.SHA))] }

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	// Sans terminal (CI, SSH), git ne doit jamais attendre un mot de passe.
	// Messages en anglais : tack en reconnaît certains, et une traduction perd
	// ses accents quand la locale du compte n'est pas en UTF-8.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C.UTF-8", "LANGUAGE=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", &Error{Args: args, Code: exitErr.ExitCode(), Stderr: strings.TrimSpace(stderr.String())}
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	// Le début compte : « git status --porcelain » y met une espace.
	return strings.TrimRight(string(out), " \r\n"), nil
}

// Error est l'échec d'une commande git.
type Error struct {
	Args   []string
	Code   int
	Stderr string
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("git %s: exit code %d", e.Args[0], e.Code)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

// hasGitDir indique si dir ou un de ses parents contient une entrée .git.
func hasGitDir(dir string) bool {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// explainUnreadable dit quoi faire quand Git ne lit pas le dépôt de dir.
func explainUnreadable(dir string, err error) error {
	if strings.Contains(err.Error(), "dubious ownership") {
		return fmt.Errorf("%s belongs to another account and Git refuses to read it: use that account, or git config --global --add safe.directory %s", dir, dir)
	}
	return fmt.Errorf("cannot read the Git repository of %s: %w", dir, err)
}

// Inspect lit le commit courant, la branche et l'état de l'arbre de dir. Hors
// d'un dépôt Git, il renvoie une Source vide. Un dépôt présent mais illisible
// est une erreur : il ne doit pas passer pour une absence.
func Inspect(ctx context.Context, dir string) (Source, error) {
	var src Source
	if _, err := git(ctx, dir, "rev-parse", "--is-inside-work-tree"); err != nil {
		if strings.Contains(err.Error(), "not a git repository") && !hasGitDir(dir) {
			return src, nil
		}
		return src, explainUnreadable(dir, err)
	}
	sha, err := git(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return src, fmt.Errorf("the repository has no commits: commit before deploying (%v)", err)
	}
	src.SHA = sha
	// symbolic-ref -q sort avec le code 1, sans message, si HEAD est détachée.
	if branch, err := git(ctx, dir, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		src.Branch = branch
	}
	status, err := git(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return src, err
	}
	if status != "" {
		for _, line := range strings.Split(status, "\n") {
			// Deux lettres d'état et une espace précèdent le chemin.
			src.Modified = append(src.Modified, strings.TrimRight(line[3:], "\r"))
		}
	}
	return src, nil
}

// Commit est un commit du projet.
type Commit struct {
	SHA     string
	Subject string
	When    time.Time
}

// ShortSHA renvoie les 7 premiers caractères du SHA.
func (c Commit) ShortSHA() string { return c.SHA[:min(7, len(c.SHA))] }

var shaRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// Since renvoie les commits de HEAD absents de sha, du plus récent au plus
// ancien : limit au plus, et leur nombre total.
func Since(ctx context.Context, dir, sha string, limit int) ([]Commit, int, error) {
	// sha vient de l'historique : il ne doit pas pouvoir devenir une option.
	if !shaRe.MatchString(sha) {
		return nil, 0, fmt.Errorf("invalid SHA \"%s\"", sha)
	}
	count, err := git(ctx, dir, "rev-list", "--count", sha+"..HEAD")
	if err != nil {
		return nil, 0, err
	}
	total, err := strconv.Atoi(count)
	if err != nil || total == 0 {
		return nil, 0, err
	}
	out, err := git(ctx, dir, "-c", "log.showSignature=false", "log", "--max-count="+strconv.Itoa(limit), "--format=%H%x00%ct%x00%s", sha+"..HEAD")
	if err != nil {
		return nil, 0, err
	}
	var commits []Commit
	for _, line := range strings.Split(out, "\n") {
		fields := strings.SplitN(line, "\x00", 3)
		if len(fields) != 3 {
			return nil, 0, fmt.Errorf("cannot read the output of git log: %q", line)
		}
		seconds, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return nil, 0, fmt.Errorf("cannot read the commit date: %w", err)
		}
		commits = append(commits, Commit{SHA: fields[0], Subject: fields[2], When: time.Unix(seconds, 0)})
	}
	return commits, total, nil
}

// Pull met à jour la branche courante depuis remote en avance rapide
// uniquement : la branche courante doit être branch, et un historique
// divergent est refusé sans rien modifier. Renvoie true si HEAD a changé.
func Pull(ctx context.Context, dir, remote, branch string) (bool, error) {
	src, err := Inspect(ctx, dir)
	if err != nil {
		return false, err
	}
	if src.Branch != branch {
		current := src.Branch
		if current == "" {
			current = "detached HEAD"
		}
		return false, fmt.Errorf("the current branch is \"%s\", git.branch expects \"%s\": git switch %s", current, branch, branch)
	}
	if _, err := git(ctx, dir, "fetch", "--quiet", remote, "refs/heads/"+branch); err != nil {
		return false, fmt.Errorf("cannot fetch %s/%s: %w", remote, branch, err)
	}
	fetched, err := git(ctx, dir, "rev-parse", "--verify", "FETCH_HEAD")
	if err != nil {
		return false, err
	}
	if fetched == src.SHA {
		return false, nil
	}
	if !isAncestor(ctx, dir, src.SHA, fetched) {
		if isAncestor(ctx, dir, fetched, src.SHA) {
			// Le dépôt local est en avance sur le distant : rien à récupérer.
			return false, nil
		}
		return false, fmt.Errorf("%s and %s/%s have diverged, nothing was changed: reconcile the repository by hand", branch, remote, branch)
	}
	if _, err := git(ctx, dir, "merge", "--ff-only", "--quiet", fetched); err != nil {
		return false, fmt.Errorf("cannot fast-forward: %w", err)
	}
	return true, nil
}

// RemoteHead renvoie le dernier commit de branch sur remote, sans rien
// modifier dans dir.
func RemoteHead(ctx context.Context, dir, remote, branch string) (string, error) {
	out, err := git(ctx, dir, "ls-remote", "--quiet", remote, "refs/heads/"+branch)
	if err != nil {
		return "", fmt.Errorf("cannot read %s/%s: %w", remote, branch, err)
	}
	if out == "" {
		return "", fmt.Errorf("%s has no branch %s", remote, branch)
	}
	sha, _, _ := strings.Cut(out, "\t")
	return sha, nil
}

// Contains indique si HEAD contient déjà le commit sha.
func Contains(ctx context.Context, dir, sha string) bool {
	return isAncestor(ctx, dir, sha, "HEAD")
}

func isAncestor(ctx context.Context, dir, ancestor, descendant string) bool {
	_, err := git(ctx, dir, "merge-base", "--is-ancestor", ancestor, descendant)
	return err == nil
}

// IsIgnored indique si path est ignoré par le dépôt Git de dir. ok vaut
// false si la question n'a pas de sens (dir hors d'un dépôt Git).
func IsIgnored(ctx context.Context, dir, path string) (ignored, ok bool) {
	_, err := git(ctx, dir, "check-ignore", "-q", "--", path)
	if err == nil {
		return true, true
	}
	var gitErr *Error
	if errors.As(err, &gitErr) && gitErr.Code == 1 {
		return false, true
	}
	return false, false
}
