package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// stepTime est la durée habituelle d'une étape.
type stepTime struct {
	name   string
	median time.Duration
}

// stepFailures compte les échecs d'une étape.
type stepFailures struct {
	name  string
	count int
	last  *state.Record
}

// deploys renvoie les déploiements terminés, sans les retours manuels.
func deploys(records []*state.Record) []*state.Record {
	return slices.DeleteFunc(slices.Clone(records), func(r *state.Record) bool {
		return r.Kind != state.KindDeploy || !state.IsFinal(r.Status)
	})
}

func median(values []time.Duration) time.Duration {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	return values[len(values)/2]
}

// usualDuration est la durée médiane d'un déploiement réussi.
func usualDuration(records []*state.Record) time.Duration {
	var values []time.Duration
	for _, r := range deploys(records) {
		if r.Status == state.StatusSucceeded {
			values = append(values, r.Duration())
		}
	}
	return median(values)
}

// usualSteps est la durée médiane de chaque étape réussie, parmi celles que
// stepsOf retient d'un enregistrement.
func usualSteps(records []*state.Record, stepsOf func(*state.Record) []state.StepResult) map[string]time.Duration {
	values := map[string][]time.Duration{}
	for _, r := range records {
		for _, s := range stepsOf(r) {
			if s.Status == state.StepOK {
				values[s.Name] = append(values[s.Name], s.Duration())
			}
		}
	}
	usual := map[string]time.Duration{}
	for name, v := range values {
		usual[name] = median(v)
	}
	return usual
}

// slowestSteps trie les étapes des déploiements, de la plus longue à la plus courte.
func slowestSteps(records []*state.Record) []stepTime {
	var steps []stepTime
	for name, d := range usualSteps(deploys(records), func(r *state.Record) []state.StepResult { return r.Steps }) {
		steps = append(steps, stepTime{name, d})
	}
	slices.SortFunc(steps, func(a, b stepTime) int {
		if a.median != b.median {
			return int(b.median - a.median)
		}
		return strings.Compare(a.name, b.name)
	})
	return steps
}

// failuresByStep compte les étapes qui ont fait échouer un déploiement.
func failuresByStep(records []*state.Record) []stepFailures {
	var failures []stepFailures
	for _, r := range deploys(records) {
		if r.FailedStep == "" {
			continue
		}
		i := slices.IndexFunc(failures, func(f stepFailures) bool { return f.name == r.FailedStep })
		if i < 0 {
			failures = append(failures, stepFailures{name: r.FailedStep, last: r})
			i = len(failures) - 1
		}
		failures[i].count++
	}
	slices.SortStableFunc(failures, func(a, b stepFailures) int { return b.count - a.count })
	return failures
}

func (m *model) drawStats(c *canvas) {
	all := deploys(m.current().Records)
	drawKeys(c, hint{"l", "logs"}, hint{"Échap", "retour"}, hint{"?", "aide"})
	if len(all) == 0 {
		c.put(2, 2, "Aucun déploiement terminé pour l'instant", bold)
		return
	}
	c.put(2, 2, count(len(all), "déploiement")+" depuis le "+formatDate(all[len(all)-1].StartedAt, m.now), bold)

	counts := map[string]int{}
	for _, r := range all {
		counts[r.Status]++
	}
	shown := all[:min(len(all), (c.w-4)/2)]
	for i, r := range shown {
		// Du plus ancien au plus récent.
		sign, s := "■", good
		switch r.Status {
		case state.StatusSucceeded:
		case state.StatusRolledBack:
			sign, s = "◧", warn
		default:
			sign, s = "□", bad
		}
		c.put(2+(len(shown)-1-i)*2, 4, sign, s)
	}
	x := c.put(2, 5, "■ "+count(counts[state.StatusSucceeded], "réussi"), good)
	x = c.put(x+3, 5, "◧ "+count(counts[state.StatusRolledBack], "retour")+" en arrière", warn)
	failed := counts[state.StatusFailed] + counts[state.StatusRollbackFailed] + counts[state.StatusAborted]
	c.put(x+3, 5, "□ "+count(failed, "échec"), bad)

	c.put(2, 8, "Où part le temps", dim)
	c.right(8, "médiane "+logx.FormatDuration(usualDuration(all)), dim)
	steps := slowestSteps(all)
	rows := min(len(steps), max(1, c.h-18))
	for i, s := range steps[:rows] {
		c.put(2, 9+i, cut(s.name, 13), plain)
		bar := max(1, int(float64(c.w-28)*float64(s.median)/float64(max(1, steps[0].median))))
		st := relief2
		if i == 0 {
			st = blue
		}
		c.fill(16, 9+i, bar, "█", st)
		c.right(9+i, logx.FormatDuration(s.median), plain)
	}

	y := 10 + rows
	failures := failuresByStep(all)
	if len(failures) == 0 {
		c.put(2, y, "Aucune étape n'a échoué", dim)
		return
	}
	c.put(2, y, "Ce qui échoue", dim)
	for i, f := range failures[:min(len(failures), max(0, c.h-4-y))] {
		c.put(2, y+1+i, cut(f.name, 13), plain)
		c.put(16, y+1+i, fmt.Sprintf("%d fois", f.count), plain)
		reason := strings.TrimPrefix(f.last.Error, f.name+" : ")
		c.put(26, y+1+i, cut(formatDate(f.last.StartedAt, m.now)+" : "+reason, c.w-28), dim)
	}
}
