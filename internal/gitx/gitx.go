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
	// Dirty signale des modifications non commitées de fichiers suivis.
	Dirty bool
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
		return "", fmt.Errorf("git %s : %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Error est l'échec d'une commande git.
type Error struct {
	Args   []string
	Code   int
	Stderr string
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("git %s : code de sortie %d", e.Args[0], e.Code)
	if e.Stderr != "" {
		msg += " : " + e.Stderr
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
		return fmt.Errorf("%s appartient à un autre compte et Git refuse de le lire : utilisez ce compte, ou git config --global --add safe.directory %s", dir, dir)
	}
	return fmt.Errorf("dépôt Git de %s illisible : %w", dir, err)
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
		return src, fmt.Errorf("le dépôt n'a aucun commit : commitez avant de déployer (%v)", err)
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
	src.Dirty = status != ""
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
		return nil, 0, fmt.Errorf("SHA invalide « %s »", sha)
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
			return nil, 0, fmt.Errorf("sortie de git log illisible : %q", line)
		}
		seconds, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return nil, 0, fmt.Errorf("date de commit illisible : %w", err)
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
			current = "HEAD détachée"
		}
		return false, fmt.Errorf("--pull : la branche courante est « %s », git.branch attend « %s » : git switch %s", current, branch, branch)
	}
	if _, err := git(ctx, dir, "fetch", "--quiet", remote, "refs/heads/"+branch); err != nil {
		return false, fmt.Errorf("--pull : récupération de %s/%s impossible : %w", remote, branch, err)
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
		return false, fmt.Errorf("--pull : %s et %s/%s ont divergé, aucune modification faite : réconciliez le dépôt à la main", branch, remote, branch)
	}
	if _, err := git(ctx, dir, "merge", "--ff-only", "--quiet", fetched); err != nil {
		return false, fmt.Errorf("--pull : avance rapide impossible : %w", err)
	}
	return true, nil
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
