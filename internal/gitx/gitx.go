// Package gitx lit l'état du dépôt Git du projet et le met à jour en avance
// rapide uniquement. Il ne fait jamais de reset ni de checkout.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Source est la version du code à déployer.
type Source struct {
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
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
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

// Inspect lit le commit courant, la branche et l'état de l'arbre de dir.
func Inspect(ctx context.Context, dir string) (Source, error) {
	var src Source
	if _, err := git(ctx, dir, "rev-parse", "--is-inside-work-tree"); err != nil {
		return src, fmt.Errorf("%s n'est pas dans un dépôt Git (%v) : tack déploie un commit, initialisez le dépôt avec git init", dir, err)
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
