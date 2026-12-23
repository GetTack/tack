package main

import (
	"fmt"
	"slices"
	"strings"
)

// command décrit une commande dans l'aide. options cite des entrées de
// optionHelps ; les options communes s'y ajoutent.
type command struct {
	name, args, summary string
	options             []string
	// noProject indique que la commande ne lit pas de tack.yml.
	noProject bool
	// longFile indique que -f y a un autre sens que --file.
	longFile bool
}

var commands = []command{
	{name: "deploy", args: "[options]", summary: "deploys the current commit",
		options: []string{"--dry-run", "--pull", "--allow-dirty", "--wait", "--no-notify", "--allow-root", "-v"}},
	{name: "plan", summary: "simulates the deployment, without running anything", options: []string{"--pull", "--allow-dirty"}},
	{name: "validate", summary: "checks tack.yml and env_file"},
	{name: "create", summary: "creates or edits tack.yml on screen, with help for each field"},
	{name: "init", summary: "generates a tack.yml to edit by hand"},
	{name: "follow", summary: "deploys each new commit of git.branch, until stopped",
		options: []string{"--install", "--uninstall", "--autodeploy", "--every", "--no-notify", "--allow-root", "-v"}},
	{name: "rollback", args: "[id|sha]", summary: "goes back to a version that was deployed successfully",
		options: []string{"--list", "-y", "--wait", "--no-notify", "--allow-root", "-v"}},
	{name: "down", summary: "stops what the project deployed", options: []string{"-y", "--wait", "--no-notify", "--allow-root", "-v"}},
	{name: "forget", args: "NAME", summary: "removes a project whose tack.yml is gone, with its history", options: []string{"-y"}, noProject: true},
	{name: "list", summary: "projects on this server, with their version and containers", options: []string{"--scan"}, noProject: true},
	{name: "status", summary: "live version, last deployment, lock", options: []string{"--json"}},
	{name: "history", summary: "lists the deployments", options: []string{"-n"}},
	{name: "logs", args: "[id]", summary: "prints a log (the latest by default)", options: []string{"-f, --follow"}, longFile: true},
	{name: "door", summary: "relays traffic to the live version", options: []string{"--allow-root"}},
	{name: "notify", args: "test", summary: "sends a test message to each channel"},
	{name: "version", summary: "prints the version", noProject: true},
	{name: "update", summary: "installs the latest version", options: []string{"--check"}, noProject: true},
	{name: "uninstall", summary: "uninstalls tack", options: []string{"--purge", "-y"}, noProject: true},
	{name: "help", args: "[command]", summary: "prints this help, or that of a command", noProject: true},
}

// optionHelps décrit chaque option, dans l'ordre de l'aide générale.
var optionHelps = []struct{ name, value, help string }{
	{"-f, --file", "FILE", "configuration (default: tack.yml); only --file with logs"},
	{"-p, --project", "NAME", "project already deployed on this server, from any directory"},
	{"--dry-run", "", "shows the plan, without running anything (deploy)"},
	{"--pull", "", "fetch + merge --ff-only of git.branch before deploying"},
	{"--allow-dirty", "", "accepts modified tracked files"},
	{"--wait", "DURATION", "waits for the lock to be released (e.g. 5m)"},
	{"--list", "", "lists the versions to go back to, and changes nothing (rollback)"},
	{"-f, --follow", "", "prints the log as it is written, then waits for the next deployments (logs)"},
	{"--json", "", "prints JSON, for scripts (status)"},
	{"--every", "DURATION", "time between two looks at the branch (follow, default: git.check)"},
	{"--install", "", "creates the service that follows the branch (follow, git.autodeploy)"},
	{"--uninstall", "", "deletes that service (follow)"},
	{"--autodeploy", "", "pauses while git.autodeploy is not true (follow, used by that service)"},
	{"--no-notify", "", "sends no notification"},
	{"--allow-root", "", "runs as root (or administrator) without waiting; required for door and follow"},
	{"-v", "", "prints all command output (default in CI)"},
	{"-y, --yes", "", "does not ask for confirmation"},
	{"-n", "N", "number of deployments listed (history)"},
	{"--scan", "DIR", "adds the projects of this directory never deployed (list)"},
	{"--check", "", "only says whether there is a new version (update)"},
	{"--purge", "", "also deletes the secrets files, the history and the logs (uninstall)"},
}

const exitCodes = `
Exit codes: 0 success · 1 failure · 2 rolled back · 3 rollback failed ·
4 invalid configuration · 5 lock held · 6 interrupted · 10 internal error.
`

func isCommand(name string) bool {
	return slices.ContainsFunc(commands, func(c command) bool { return c.name == name })
}

// usage renvoie l'aide générale.
func usage() string {
	var b strings.Builder
	b.WriteString("tack deploys a project described by tack.yml.\n\nUsage:\n")
	fmt.Fprintf(&b, "  %-26s %s\n", "tack", "opens the interface: projects, logs, deploy, rollback")
	for _, c := range commands {
		fmt.Fprintf(&b, "  %-26s %s\n", strings.TrimRight("tack "+c.name+" "+c.args, " "), c.summary)
	}
	b.WriteString("\nOptions:\n")
	writeOptions(&b, func(string) bool { return true })
	b.WriteString("\ntack COMMAND --help lists the options of one command.\n")
	return b.String() + exitCodes
}

// commandUsage renvoie l'aide d'une commande.
func commandUsage(name string) string {
	i := slices.IndexFunc(commands, func(c command) bool { return c.name == name })
	if i < 0 || name == "help" {
		return usage()
	}
	c := commands[i]
	options := slices.Clone(c.options)
	if !c.noProject {
		options = append(options, "-f, --file", "-p, --project")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n", strings.TrimRight("tack "+c.name+" "+c.args, " "), c.summary)
	if len(options) > 0 {
		b.WriteString("\nOptions:\n")
		writeOptions(&b, func(option string) bool {
			return slices.ContainsFunc(options, func(o string) bool { return o == option || strings.HasPrefix(option, o+",") })
		})
	}
	if c.longFile {
		return strings.Replace(b.String(), "-f, --file FILE", "--file FILE    ", 1)
	}
	return b.String()
}

func writeOptions(b *strings.Builder, wanted func(name string) bool) {
	for _, o := range optionHelps {
		if wanted(o.name) {
			fmt.Fprintf(b, "  %-20s %s\n", strings.TrimRight(o.name+" "+o.value, " "), o.help)
		}
	}
}
