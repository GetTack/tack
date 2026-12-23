package tui

import (
	"fmt"
	"regexp"
	"time"

	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/state"
)

var months = [...]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// formatDate affiche une date locale courte : « 21 Dec 22:15 », ou « 21 Dec
// 2025 » si l'année n'est pas celle de now.
func formatDate(t, now time.Time) string {
	t = t.Local()
	day := fmt.Sprintf("%d %s", t.Day(), months[t.Month()-1])
	if t.Year() != now.Local().Year() {
		return fmt.Sprintf("%s %d", day, t.Year())
	}
	return day + t.Format(" 15:04")
}

// formatAge affiche une durée arrondie à sa plus grande unité.
func formatAge(d time.Duration) string {
	days := int(d.Hours() / 24)
	switch {
	case d < time.Minute:
		return "a few seconds"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case days < 1:
		return fmt.Sprintf("%d h", int(d.Hours()))
	case days < 14:
		return count(days, "day")
	case days < 60:
		return count(days/7, "week")
	case days < 730:
		return fmt.Sprintf("%d months", days/30)
	default:
		return count(days/365, "year")
	}
}

var datedTagRe = regexp.MustCompile(`^\d{8}-\d{6}(-\d+)?$`)

// shortTag tient dans les huit colonnes d'une liste. Une version sans commit
// porte sa date, que la ligne affiche déjà.
func shortTag(tag string) string {
	if datedTagRe.MatchString(tag) {
		return "no Git"
	}
	return cut(tag, 8)
}

// syncStatus dit pourquoi les commits à déployer sont inconnus, "" s'ils sont connus.
func syncStatus(p *inventory.Project) string {
	switch {
	case p.AheadKnown:
		return ""
	case p.Source.SHA == "":
		return "no Git: changes are not tracked"
	}
	return "the live version does not come from a commit"
}

func count(n int, noun string) string {
	if n > 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n < 1<<20:
		return "< 1 MB"
	default:
		return fmt.Sprintf("%d MB", n>>20)
	}
}

func formatCPU(percent float64) string {
	return fmt.Sprintf("%.1f%%", percent)
}

// outcome décrit l'état d'un déploiement : signe, mot et style.
func outcome(r *state.Record) (sign, word string, s style) {
	if r.Kind == state.KindDown {
		switch r.Status {
		case state.StatusSucceeded:
			return "○", "stopped", dim
		case state.StatusFailed:
			return "✗", "stop failed", bad
		}
	}
	switch r.Status {
	case state.StatusSucceeded:
		if r.Kind == state.KindRollback {
			return "↺", "manual rollback", good
		}
		return "●", "succeeded", good
	case state.StatusRolledBack:
		return "↺", "rolled back", warn
	case state.StatusRollbackFailed:
		return "✗", "rollback failed", bad
	case state.StatusFailed:
		return "✗", "failed", bad
	case state.StatusAborted:
		return "✗", "interrupted", warn
	}
	if !r.Running() {
		return "!", "process gone", warn
	}
	return "◌", "running", blue
}

// putAuthor écrit qui a lancé r. La couleur, le @ et la mention (ci) ou (follow) disent
// la même chose ; un auteur que le fichier contredit est en rouge.
func putAuthor(c *canvas, x, y, room int, r *state.Record) int {
	if writer := r.UnexpectedWriter(); writer != "" {
		return c.put(x, y, cut("⚠ written by @"+writer, room), bad)
	}
	s := plain
	switch r.Origin {
	case "":
		s = dim
	case state.OriginCI, state.OriginFollow:
		s = violet
	}
	return c.put(x, y, cut(r.Author(), room), s)
}
