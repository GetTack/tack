package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gettack/tack/internal/config"
)

// section est un bloc de tack.yml, que l'on peut ajouter s'il est absent.
type section struct {
	key, label, help string
	summary          func() string
	rows             func() []row
	// initial est le YAML ajouté quand le bloc est absent, "" s'il s'ouvre
	// directement ; absent dit ce qui se passe sans lui.
	initial, absent string
	also            []config.Path
}

// sections est la première page.
func (c *creator) sections() []row {
	compose, release := c.doc.Has(config.Path{"compose"}), c.doc.Has(config.Path{"release"})
	automatic := "none"
	if compose || release {
		automatic = "automatic"
	}
	list := []section{
		{key: "name", label: "Project", help: "Name of the project, its secrets file and its general limits.",
			summary: func() string { return c.doc.Text(config.Path{"name"}) }, rows: c.projectPage,
			also: []config.Path{{"env_file"}, {"timeout"}, {"history"}}},
		{key: "git", label: "Git", help: "The branch to deploy, and whether each push is deployed by itself.",
			summary: c.gitSummary, rows: c.gitPage},
		{key: "steps", label: "Steps", help: "What a deployment runs, in order. tack stops at the first failure.",
			summary: func() string { return c.stepNames(config.Path{"steps"}) }, rows: func() []row { return c.stepsPage(config.Path{"steps"}) }},
		{key: "compose", label: "Docker Compose", help: "Gives ready-made steps to build, start, check and roll back the services of a compose file.",
			summary: func() string { return strings.Join(c.doc.List(config.Path{"compose", "services"}), ", ") }, rows: c.composePage,
			initial: "services: [app]\nhealth: running\n", absent: "not used"},
		{key: "release", label: "Zero downtime", help: "Starts the new version next to the old one, tests it, then switches the traffic. If it fails, production was never touched.",
			summary: func() string { return "ports " + strings.Join(c.doc.List(config.Path{"release", "ports"}), " and ") }, rows: c.releasePage,
			initial: releaseSection, absent: "not used"},
		{key: "rollback", label: "Rollback", help: "What brings the previous version back when a deployment fails. Docker Compose and Zero downtime provide their own.",
			summary: func() string { return c.stepNames(config.Path{"rollback", "steps"}) }, rows: func() []row { return c.stepsPage(config.Path{"rollback", "steps"}) },
			initial: "steps:\n  - name: start-previous\n    run: REPLACE_ME\n", absent: automatic},
		{key: "down", label: "Stop", help: "What tack down runs to stop the project. Docker Compose and Zero downtime provide their own.",
			summary: func() string { return c.stepNames(config.Path{"down", "steps"}) }, rows: func() []row { return c.stepsPage(config.Path{"down", "steps"}) },
			initial: "steps:\n  - name: stop\n    run: REPLACE_ME\n", absent: automatic},
		{key: "notify", label: "Notifications", help: "Sends a message to Discord, Slack, Telegram, ntfy or a webhook after each deployment.",
			summary: c.channelNames, rows: c.notifyPage,
			initial: "channels:\n  - type: discord\n    url: ${DISCORD_WEBHOOK_URL}\n", absent: "none"},
	}
	rows := make([]row, 0, len(list))
	for _, s := range list {
		rows = append(rows, c.sectionRow(s))
	}
	return rows
}

const releaseSection = `ports: [3001, 3002]
door:
  listen: 127.0.0.1:3000
start: REPLACE_ME
stop: REPLACE_ME
check:
  http:
    url: http://127.0.0.1:${TACK_PORT}/health
`

func (c *creator) sectionRow(s section) row {
	p := config.Path{s.key}
	open := func() { c.openPage(s.label, s.rows) }
	r := row{label: s.label, path: p, also: s.also, help: s.help, style: plain, enter: open}
	if s.initial == "" {
		r.value = s.summary()
		return r
	}
	if c.doc.Has(p) {
		r.value = s.summary()
		r.remove = func() { c.confirm("Remove "+s.label+"?", func() { c.removeSection(s.key) }) }
		return r
	}
	r.value, r.style = s.absent, dim
	r.help += " Press ↵ to add it."
	r.enter = func() {
		if c.doc.Has(config.Path{"release"}) && (s.key == "rollback" || s.key == "down") {
			c.note = "Zero downtime already provides it"
			return
		}
		c.change(func() { c.addSection(s) })
		if c.doc.Has(p) {
			open()
		}
	}
	return r
}

// addSection ajoute un bloc et ce qui doit l'accompagner.
func (c *creator) addSection(s section) {
	c.must(c.doc.SetYAML(config.Path{s.key}, s.initial))
	if s.key == "release" {
		// L'étape release fait la bascule ; elle remplace ces deux blocs.
		c.doc.Delete(config.Path{"rollback"})
		c.doc.Delete(config.Path{"down"})
		c.appendStep(config.Path{"steps"}, "uses: release\n")
	}
}

// removeSection retire un bloc et les étapes qui n'ont plus de sens sans lui.
func (c *creator) removeSection(key string) {
	c.doc.Delete(config.Path{key})
	for _, list := range []config.Path{{"steps"}, {"rollback", "steps"}, {"down", "steps"}} {
		for i := c.doc.Len(list) - 1; i >= 0; i-- {
			uses := c.doc.Text(at(list, i, "uses"))
			if uses == key || strings.HasPrefix(uses, key+"/") {
				c.doc.Delete(at(list, i))
			}
		}
	}
}

// must signale un morceau de YAML mal écrit dans tack lui-même.
func (c *creator) must(err error) {
	if err != nil {
		c.note = err.Error()
	}
}

func (c *creator) projectPage() []row {
	rows := c.fields(nil,
		field{key: "name", label: "Name", required: true, help: "Name of the project on the server. Its history is stored under it: do not change it afterwards.", example: "shop"},
		field{key: "env_file", label: "Secrets file", help: "Absolute path of a KEY=value file, kept out of Git. Its values are given to each step.", example: "/etc/tack/shop.env"},
		field{key: "timeout", label: "Time limit", kind: durationField, byDefault: "30m", help: "Longest time all the steps may take together.", example: "30m"},
	)
	return append(rows, c.field(config.Path{"history"}, field{key: "keep", label: "History", kind: numberField, byDefault: "20", help: "Number of deployments kept, with their logs.", example: "20"}))
}

func (c *creator) gitSummary() string {
	branch := c.doc.Text(config.Path{"git", "branch"})
	if branch == "" {
		branch = "main"
	}
	if c.doc.Text(config.Path{"git", "autodeploy"}) == "true" {
		return branch + ", autodeploy"
	}
	return branch
}

func (c *creator) gitPage() []row {
	return c.fields(config.Path{"git"},
		field{key: "branch", label: "Branch", byDefault: "main", help: "Branch that this server deploys.", example: "main"},
		field{key: "autodeploy", label: "Autodeploy", kind: flagField, byDefault: "false", help: "true: each new commit pushed to the branch is pulled and deployed by itself."},
		field{key: "check", label: "Look every", kind: numberField, byDefault: "10", help: "Seconds between two looks at the branch, 10 at least. Only used by autodeploy.", example: "60"},
		field{key: "pull", label: "Pull first", kind: flagField, byDefault: "false", help: "true: tack deploy gets the latest commit before deploying."},
		field{key: "remote", label: "Remote", byDefault: "origin", help: "Git remote where the branch is.", example: "origin"},
	)
}

func (c *creator) composePage() []row {
	return c.fields(config.Path{"compose"},
		field{key: "services", label: "Services", kind: listField, required: true, help: "Services built from this repository. Their image must end with ${TACK_TAG}: that is what makes a rollback possible.", example: "api, worker"},
		field{key: "file", label: "Compose file", help: "Found by itself if it is next to tack.yml.", example: "compose.yml"},
		field{key: "health", label: "Expected state", byDefault: "running", help: "What the services must reach for the deployment to succeed.", choices: []choice{
			{"running", "the containers run"}, {"healthy", "their healthcheck succeeds"}}},
		field{key: "health_timeout", label: "Wait at most", kind: durationField, byDefault: "2m", help: "Time given to the services to reach that state.", example: "2m"},
		field{key: "keep_images", label: "Images kept", kind: numberField, byDefault: "5", help: "Versions kept on disk, to roll back without building again.", example: "5"},
	)
}

func (c *creator) releasePage() []row {
	base := config.Path{"release"}
	rows := c.fields(base,
		field{key: "ports", label: "Ports", kind: numbersField, help: "One local port for each of the two slots. The new version starts on the one that is free: ${TACK_PORT}.", example: "3001, 3002"},
		field{key: "start", label: "Start", kind: scriptField, required: true, help: "Starts the new version in its slot, without touching the other. Use ${TACK_SLOT} and ${TACK_PORT}.", example: "systemctl start shop@${TACK_SLOT}"},
		field{key: "stop", label: "Stop", kind: scriptField, required: true, help: "Stops the version of the slot ${TACK_SLOT}.", example: "systemctl stop shop@${TACK_SLOT}"},
	)
	rows = append(rows, c.switchRow())
	if c.doc.Has(at(base, "door")) {
		rows = append(rows, c.fields(at(base, "door"),
			field{key: "listen", label: "Door address", required: true, help: "Where tack door receives the traffic. Point your web server to it.", example: "127.0.0.1:3000"},
			field{key: "protocols", label: "Protocols", kind: listField, byDefault: "tcp", help: "What the door relays: tcp, udp or both.", example: "tcp, udp"})...)
	} else {
		rows = append(rows, c.field(base, field{key: "switch", label: "Switch script", kind: scriptField, help: "Sends the traffic to the slot ${TACK_SLOT}, on ${TACK_PORT}.", example: "./switch.sh ${TACK_PORT}"}))
	}
	rows = append(rows, c.checkRow(at(base, "check"), "Check", true, true),
		c.checkRow(at(base, "live_check"), "Live check", true, false))
	return append(rows, c.fields(base,
		field{key: "watch", label: "Watch", kind: durationField, byDefault: "30s", help: "Time during which tack watches the new version after the switch, before stopping the old one.", example: "1m"},
		field{key: "watch_failures", label: "Failures allowed", kind: numberField, byDefault: "3", help: "Failed checks in a row that send the traffic back to the old version.", example: "3"},
	)...)
}

// switchRow choisit entre la porte de tack et un script.
func (c *creator) switchRow() row {
	base := config.Path{"release"}
	r := row{label: "Traffic", style: plain, value: "tack door", path: at(base, "door"), help: "How the traffic goes from one version to the other."}
	if !c.doc.Has(r.path) {
		r.value, r.path = "my script", at(base, "switch")
	}
	r.enter = func() {
		c.menu = &menu{title: "How does the traffic switch?", options: []option{
			{"tack door", "a small relay run by tack, nothing else to install", func() {
				c.change(func() {
					c.doc.Delete(at(base, "switch"))
					c.must(c.doc.SetYAML(at(base, "door"), "listen: 127.0.0.1:3000\n"))
				})
			}},
			{"my script", "for example a reload of nginx or Caddy", func() {
				c.change(func() {
					c.doc.Delete(at(base, "door"))
					c.doc.SetText(at(base, "switch"), config.Placeholder)
				})
			}},
		}}
	}
	return r
}

func (c *creator) channelNames() string {
	var names []string
	for i := range c.doc.Len(config.Path{"notify", "channels"}) {
		names = append(names, c.doc.Text(config.Path{"notify", "channels", i, "type"}))
	}
	return strings.Join(names, ", ")
}

const eventsHelp = "Among push, started, succeeded, failed, rolled_back, rollback_failed and aborted. By default, all but push and started."

func (c *creator) notifyPage() []row {
	base := config.Path{"notify"}
	list := at(base, "channels")
	rows := []row{c.field(base, field{key: "on", label: "Events", kind: listField, byDefault: "all results", help: eventsHelp, example: "failed, rolled_back"})}
	for i := range c.doc.Len(list) {
		p := at(list, i)
		kind := c.doc.Text(at(p, "type"))
		rows = append(rows, row{label: fmt.Sprintf("Channel %d", i+1), value: kind, style: plain, path: p, help: "Where the messages go.",
			enter:  func() { c.openPage(kind, func() []row { return c.channelPage(p) }) },
			remove: func() { c.confirm("Remove this channel?", func() { c.doc.Delete(p) }) }})
	}
	return append(rows, row{label: "+ Add a channel", style: dim, help: "Discord, Slack, Telegram, ntfy or a webhook.", enter: func() {
		c.menu = &menu{title: "Add a channel"}
		for _, kind := range config.ChannelTypes() {
			c.menu.options = append(c.menu.options, option{kind, "", func() {
				c.change(func() {
					i, err := c.doc.Append(list, "type: "+kind+"\n")
					c.must(err)
					required, _ := config.ChannelFields(kind)
					for _, name := range required {
						c.doc.SetText(at(list, i, name), "${"+strings.ToUpper(kind+"_"+name)+"}")
					}
				})
			}})
		}
	}})
}

var channelLabels = map[string]field{
	"url":       {label: "Address", help: "Address that receives the messages. It is a secret: write ${NAME} here and the value in the secrets file.", example: "${DISCORD_URL}"},
	"bot_token": {label: "Bot token", help: "Token given by @BotFather. Write ${NAME} here and the value in the secrets file.", example: "${TELEGRAM_BOT_TOKEN}"},
	"chat_id":   {label: "Chat", help: "Number of the Telegram chat that receives the messages.", example: "-1001234567890"},
	"topic":     {label: "Topic", help: "ntfy topic. Anyone who knows its name can read it.", example: "shop-deployments"},
	"token":     {label: "Token", help: "Access token of a protected topic. Write ${NAME} here.", example: "${NTFY_TOKEN}"},
	"secret":    {label: "Secret", help: "Signs the messages, so that the receiver can check them. Write ${NAME} here.", example: "${WEBHOOK_SECRET}"},
}

func (c *creator) channelPage(p config.Path) []row {
	required, optional := config.ChannelFields(c.doc.Text(at(p, "type")))
	var rows []row
	for _, name := range slices.Concat(required, optional) {
		f := channelLabels[name]
		f.key, f.required = name, slices.Contains(required, name)
		rows = append(rows, c.field(p, f))
	}
	return append(rows, c.field(p, field{key: "on", label: "Events", kind: listField, byDefault: "as above", help: eventsHelp, example: "failed"}))
}
