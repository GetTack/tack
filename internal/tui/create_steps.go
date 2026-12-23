package tui

import (
	"fmt"
	"strings"

	"github.com/gettack/tack/internal/config"
)

func (c *creator) stepName(p config.Path) string {
	if name := c.doc.Text(at(p, "name")); name != "" {
		return name
	}
	return c.doc.Text(at(p, "uses"))
}

func (c *creator) stepNames(list config.Path) string {
	var names []string
	for i := range c.doc.Len(list) {
		names = append(names, c.stepName(at(list, i)))
	}
	return strings.Join(names, " → ")
}

// stepsPage liste les étapes d'un bloc : steps, rollback ou down.
func (c *creator) stepsPage(list config.Path) []row {
	var rows []row
	for i := range c.doc.Len(list) {
		p := at(list, i)
		r := row{label: fmt.Sprintf("%d. %s", i+1, c.stepName(p)), value: c.shown(at(p, "run"), scriptField), style: plain, path: p,
			help:   "Runs after the step above. K and J change the order.",
			enter:  func() { c.openPage(c.stepName(p), func() []row { return c.stepPage(p, list) }) },
			remove: func() { c.confirm("Remove "+c.stepName(p)+"?", func() { c.doc.Delete(p) }) },
			move:   func(delta int) { c.change(func() { c.doc.Move(list, i, i+delta) }) },
		}
		if uses := c.doc.Text(at(p, "uses")); uses != "" {
			r.value, r.style = shortcutHelp[uses], dim
		}
		rows = append(rows, r)
	}
	return append(rows, row{label: "+ Add a step", style: dim, help: "A command of yours, or a ready-made step.", enter: func() { c.menu = c.stepMenu(list) }})
}

var shortcutHelp = map[string]string{
	config.UsesPull:     "downloads the images",
	config.UsesBuild:    "builds the images",
	config.UsesUp:       "starts them, rolls back if it fails",
	config.UsesPrune:    "deletes old images",
	config.UsesRollback: "restarts the previous images",
	config.UsesStop:     "stops the containers",
	config.UsesRelease:  "tests the new version, then switches",
}

func (c *creator) stepMenu(list config.Path) *menu {
	m := &menu{title: "Add a step"}
	add := func(label, help, yaml string) {
		m.options = append(m.options, option{label, help, func() { c.change(func() { c.appendStep(list, yaml) }) }})
	}
	add("Command", "any script", "name: command\nrun: REPLACE_ME\n")
	shortcuts := []string{config.UsesPull, config.UsesBuild, config.UsesUp, config.UsesPrune}
	switch list[0] {
	case "steps":
		add("Database migration", "a rollback will say it does not undo it", "name: migrate\nrun: REPLACE_ME\nreversible: false\n")
		if !c.doc.Has(config.Path{"release"}) {
			add("Start and check", "starts the app, rolls back if it does not respond",
				"name: start\nrun: REPLACE_ME\ncheck:\n  http:\n    url: http://127.0.0.1:8080/health\non_fail: rollback\n")
		} else if !strings.Contains(c.stepNames(list), config.UsesRelease) {
			add(config.UsesRelease, shortcutHelp[config.UsesRelease], "uses: release\n")
		}
	case "rollback":
		shortcuts = []string{config.UsesRollback}
	case "down":
		shortcuts = []string{config.UsesStop}
	}
	if c.doc.Has(config.Path{"compose"}) {
		for _, uses := range shortcuts {
			add(uses, shortcutHelp[uses], "uses: "+uses+"\n")
		}
	}
	return m
}

// appendStep ajoute une étape, sous un nom encore libre.
func (c *creator) appendStep(list config.Path, yaml string) {
	i, err := c.doc.Append(list, yaml)
	if err != nil {
		c.must(err)
		return
	}
	name := c.doc.Text(at(list, i, "name"))
	if name == "" {
		return
	}
	taken := map[string]int{}
	for _, other := range []config.Path{{"steps"}, {"rollback", "steps"}, {"down", "steps"}} {
		for j := range c.doc.Len(other) {
			taken[c.doc.Text(at(other, j, "name"))]++
		}
	}
	for n := 2; taken[name] > 1 || n > 2 && taken[name] > 0; n++ {
		name = fmt.Sprintf("%s-%d", c.doc.Text(at(list, i, "name")), n)
	}
	c.doc.SetText(at(list, i, "name"), name)
}

func (c *creator) stepPage(p, list config.Path) []row {
	uses := c.doc.Text(at(p, "uses"))
	limit := field{key: "timeout", label: "Time limit", kind: durationField, byDefault: "10m", help: "Longest time for the command and its check.", example: "10m"}
	if uses == config.UsesRelease {
		return c.fields(p, limit)
	}
	name := field{key: "name", label: "Name", required: uses == "", help: "Shown in the logs and the history: a-z, 0-9 and -.", example: "build"}
	env := field{key: "env", label: "Variables", kind: pairsField, help: "Variables for this step only. Secrets belong in the secrets file."}
	onFail := field{key: "on_fail", label: "If it fails", byDefault: config.OnFailAbort, help: "What tack does if the command or its check fails.", choices: []choice{
		{config.OnFailAbort, "stop there: production has not changed yet"},
		{config.OnFailRollback, "go back: this step changes production"},
		{config.OnFailContinue, "only warn, and go on"}}}
	if list[0] == "down" {
		onFail.choices = []choice{onFail.choices[0], onFail.choices[2]}
		onFail.choices[0].help = "stop there"
	}
	switch uses {
	case config.UsesUp:
		onFail.byDefault = config.OnFailRollback
	case config.UsesPrune:
		onFail.byDefault = config.OnFailContinue
	}
	var rows []row
	if uses == "" {
		rows = c.fields(p, name,
			field{key: "run", label: "Command", kind: scriptField, help: "Run by the shell from the project folder; stops at the first error. ${TACK_TAG} is the version being deployed.", example: "make build"},
			field{key: "workdir", label: "Folder", byDefault: "project", help: "Where the command runs.", example: "frontend"},
			env, limit)
	} else {
		rows = c.fields(p, name, env, limit)
	}
	rows = append(rows, c.checkRow(at(p, "check"), "Check", false, false))
	if list[0] != "rollback" {
		rows = append(rows, c.field(p, onFail))
	}
	if uses == "" && list[0] == "steps" {
		rows = append(rows, c.field(p, field{key: "reversible", label: "Reversible", kind: flagField, byDefault: "true", help: "false: a rollback warns that it does not undo this step, for example a migration."}))
	}
	return rows
}

// checkKinds liste les types de check et ce qu'ils contiennent au départ.
var checkKinds = []struct{ kind, help, initial string }{
	{"http", "an address responds", "url: http://127.0.0.1:8080/health\n"},
	{"tcp", "a port accepts connections", "port: 8080\n"},
	{"command", "a command succeeds", "run: curl -fsS http://127.0.0.1:8080/health\n"},
	{"container", "a Docker container runs", "name: app\nstate: running\n"},
	{"compose", "compose services run", "services: all\nstate: running\n"},
}

func (c *creator) checkKind(p config.Path) string {
	for _, k := range checkKinds {
		if c.doc.Has(at(p, k.kind)) {
			return k.kind
		}
	}
	return ""
}

// checkRow résume un check et l'ouvre. slot indique un check de release, où le
// port est celui de l'emplacement.
func (c *creator) checkRow(p config.Path, label string, slot, required bool) row {
	r := row{label: label, path: p, style: plain, help: "Proves that it worked: tack tries until it succeeds, or gives up."}
	if label == "Live check" {
		r.help = "Used instead of the check while watching the new version, for example on the public address."
	}
	kind := c.checkKind(p)
	if kind == "" {
		r.value, r.style = "none", dim
		r.enter = func() { c.menu = c.checkMenu(p, slot) }
		return r
	}
	r.value = kind
	for _, key := range []string{"url", "port", "name", "run"} {
		if text := c.shown(at(p, kind, key), scriptField); text != "" {
			r.value = kind + " " + text
			break
		}
	}
	r.enter = func() { c.openPage("check", func() []row { return c.checkPage(p, slot) }) }
	if !required {
		r.remove = func() { c.change(func() { c.doc.Delete(p) }) }
	}
	return r
}

func (c *creator) checkMenu(p config.Path, slot bool) *menu {
	m := &menu{title: "What proves that it worked?"}
	for _, k := range checkKinds {
		initial := k.initial
		if slot {
			if k.kind == "compose" {
				continue // refusé dans release
			}
			initial = strings.ReplaceAll(initial, "8080", "${TACK_PORT}")
			if k.kind == "tcp" {
				initial = "{}\n" // le port de l'emplacement
			}
		}
		m.options = append(m.options, option{k.kind, k.help, func() {
			c.change(func() {
				if old := c.checkKind(p); old != "" {
					c.doc.Delete(at(p, old))
				}
				c.must(c.doc.SetYAML(at(p, k.kind), initial))
			})
		}})
	}
	return m
}

func (c *creator) checkPage(p config.Path, slot bool) []row {
	kind := c.checkKind(p)
	state := field{key: "state", label: "State", byDefault: config.StateRunning, help: "State to reach.", choices: []choice{
		{config.StateRunning, "it runs"}, {config.StateHealthy, "its healthcheck succeeds"}}}
	fields := map[string][]field{
		"http": {
			{key: "url", label: "Address", required: true, help: "Address that must respond.", example: "http://127.0.0.1:8080/health"},
			{key: "status", label: "Status", kind: numbersField, byDefault: "200", help: "HTTP status that means it works.", example: "200, 204"},
			{key: "contains", label: "Contains", help: "Text that the response must contain.", example: "ok"},
			{key: "method", label: "Method", byDefault: "GET", help: "HTTP method.", example: "HEAD"},
			{key: "headers", label: "Headers", kind: pairsField, help: "Headers sent with the request."},
			{key: "insecure", label: "Any certificate", kind: flagField, byDefault: "false", help: "true: accepts an invalid HTTPS certificate."},
		},
		"tcp": {
			{key: "port", label: "Port", kind: numberField, help: "Port that must accept connections.", example: "8080"},
			{key: "host", label: "Host", byDefault: "127.0.0.1", help: "Machine to reach.", example: "127.0.0.1"},
		},
		"command":   {{key: "run", label: "Command", kind: scriptField, required: true, help: "Works if the command ends without error.", example: "pg_isready"}},
		"container": {{key: "name", label: "Container", required: true, help: "Name of the container.", example: "shop"}, state},
		"compose":   {{key: "services", label: "Services", kind: listField, byDefault: "all", help: "Services to look at.", example: "api, worker"}, state},
	}
	if slot {
		fields["tcp"][0].byDefault = "of the slot"
	}
	rows := []row{{label: "Kind", value: kind, style: plain, path: p, help: "What proves that it worked.", enter: func() { c.menu = c.checkMenu(p, slot) }}}
	rows = append(rows, c.fields(at(p, kind), fields[kind]...)...)
	return append(rows, c.fields(p,
		field{key: "retries", label: "Tries", kind: numberField, byDefault: "10", help: "Number of tries before giving up.", example: "10"},
		field{key: "interval", label: "Between tries", kind: durationField, byDefault: "3s", help: "Time between two tries.", example: "3s"},
		field{key: "start_period", label: "Wait first", kind: durationField, byDefault: "0s", help: "Time left to the app before the first try.", example: "5s"},
		field{key: "attempt_timeout", label: "Limit of a try", kind: durationField, byDefault: "5s", help: "Longest time for one try.", example: "5s"},
	)...)
}
