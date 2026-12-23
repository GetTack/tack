# Implementation decisions

This document lists the points where the implementation clarifies or changes the MVP v0.4 specification. Every deviation is deliberate. The spec must be updated accordingly, or the code fixed.

## Deviations already identified in the handover document

1. **Rollback time limit.** `timeout` bounds the main steps. The rollback has its own limit, of the same length: otherwise, a rollback triggered by the overall time limit would have no time left to run. The spec said "rollback included".
2. **Target of the automatic rollback.** It is the version that is really live according to the history: last `SUCCEEDED` deploy, target of a `ROLLED_BACK` deploy or of a successful manual rollback, whichever is most recent. It is only used if it differs from the deployed tag. Failing that, tack takes the last `SUCCEEDED` deploy of another tag. The spec only said "last SUCCEEDED deploy".
3. **Git error during preparation** (not a repository, modified tree, divergence, wrong branch): code 1, without a record.
4. **Running as root**: `deploy` and `rollback` warn and wait 5 seconds, long enough to cancel (code 6), even without a terminal. `--allow-root` skips the wait. `door`, which runs permanently without needing root, refuses it without this option (code 4).
5. **Signals during a rollback**: the first warns, the second forces it to stop. They are counted from the start of the rollback.
6. **Default expected state**: `running` for `compose.health`, `check.container.state` and `check.compose.state`.

## Decisions made during the rewrite

7. **`--pull` reads `tack.yml` again.** If the fast-forward changes HEAD, the configuration is reloaded and validated again: the version in the deployed commit is authoritative. Otherwise, a `tack deploy --pull` started by CI would run the `tack.yml` of the previous commit. If the project name changes with the update, tack stops (code 4): the lock and history taken are those of the old name.
8. **Interruption while waiting for the lock** (`--wait`): code 6, without a record.
9. **Manual rollback declined at the confirmation**: code 1, without a record. Without a terminal and without `--yes`, tack also refuses with code 1.
10. **Manual rollback to the version already live**: accepted, after a question that points it out ("Apply … again?").
11. **`uses` step**: it can override `name`, `timeout`, `on_fail`, `check` and `env`. `run`, `workdir` and `reversible` are refused.
12. **Compose shortcuts**: `compose/pull`, `compose/build`, `compose/up` and `compose/prune` are not allowed in the rollback block, and `compose/rollback` is only used there. `compose.services` must list at least one service.
13. **Check of `compose/up`**: it queries the state every 3 s, for `health_timeout` at most, that is `ceil(health_timeout / 3s)` attempts.
14. **`compose/prune`**: it keeps the protected tags (current version, live version, rollback target), then the most recent tags of the history, up to `keep_images` in total. If `keep_images` is lower than the number of protected tags, they are all kept anyway.
15. **Healthcheck**: `health: healthy` requires a healthcheck declared in the compose file. A `HEALTHCHECK` defined only in the Dockerfile is not visible to `docker compose config`.
16. **Docker Compose v2 or later**: any major version ≥ 2 of the `docker compose` plugin is accepted (so v5 is).
17. **`compose` check with `services: all`**, or without `services`: it covers every service of `docker compose config --services`. Each service must have at least one container, and all its containers (including stopped ones) must be in the expected state.
18. **Failure of an `on_fail: abort` step after the activation**: the status is `FAILED`, without rollback, as the spec says. tack adds a warning: production may be running the new version.
19. **Live version**: the statuses `FAILED`, `ABORTED` and `ROLLBACK_FAILED` are ignored when determining it, including when the failure followed an activation.
20. **Retention**: `history.keep` never deletes the record of the live version, the last `SUCCEEDED` deploy, or the last `SUCCEEDED` deploy that differs from the live version (the default target of `tack rollback`).
21. **History that cannot be written midway**: tack finishes the deployment, reports it at once, then exits with code 10, whatever the final status. A wrong history would distort the target of the next rollbacks.
22. **`started` notification**: it is sent in the background. tack waits for all sends to finish before exiting, after showing the summary. Send warnings are shown and logged, but not stored in the record, which is already final by then.
23. **Orphans**: an orphan marked `ABORTED (process_lost)` gets its `aborted` notification at the next run, to respect the rule "exactly one final event per deployment".
24. **`tack status`**: the deployment in progress is deduced from the last record and from the existence of its process. Testing the lock could, for an instant, make a deployment started at the same moment fail.
25. **`--allow-dirty`**: the image is tagged with the short SHA of the commit, even if the tree contains changes. A rollback to that tag therefore restores a version that matches no commit. The record carries `dirty: true`.
26. **Interpolation**: a `$` followed by neither `{` nor `$` stays literal.
27. **`env_file` format**: `KEY=value`, `#` comments, `export` prefix, double quotes (`\"`, `\\`, `\n`) or single quotes (literal text). No variable is expanded, and multi-line values are refused.
28. **URL validation**: the `url` fields (checks and notifications) must give, after interpolation, an `http(s)://` URL with a host. The `TACK_*` variables are replaced with a dummy value during validation.
29. **`git.remote` and `git.branch`** cannot start with `-`, so that they cannot be passed off as a git option.
30. **YAML library**: `go.yaml.in/yaml/v3`, the maintained successor of `gopkg.in/yaml.v3`, which is archived. The API is the same.

## `release` section

31. **Live slot**: it is deduced from the history (`slot`, `previous_slot`, `confirmed`), without a second state file that could contradict it.
32. **Point of no return**: `confirmed` is written to disk after the watch and before the old version is stopped. A process that disappears earlier leaves the old version running: the next deployment first sends traffic back to it. An interruption later leaves the new version live (`SUCCEEDED`, with a warning).
33. **Target of the automatic return**: always the live version, even when deploying the same tag again, since it is still running.
34. **Manual rollback**: the target version is no longer running. It is therefore tried, switched to and watched like a new version, without the other steps. The exit codes are those of a deployment.
35. **After `release`**, steps must be `on_fail: continue`: the old version is stopped, a failure could no longer go back.
36. **`stop` runs before each trial**, and the port must be free: a leftover trial would answer the check instead of the new version.
37. **Door**: a TCP and UDP relay in a separate process, controlled through a Unix socket reserved for the tack group. No firewall rule or Docker network is changed. An open TCP connection ends on its version; a UDP client changes version when its own stops responding.
38. **Shared outage**: before going back, tack tests the old version with `check` (and not `live_check`, which may target the public address). If it responds, tack tests the new one a last time: a shared outage may have ended between the two. If the old one also fails until the end of `watch`, the status is `FAILED`, but the new version is recorded as live, since traffic goes to it.
39. **`watch_failures`** replaces `retries` during the watch. A `retries` in `live_check` gives a warning.

## Commands

40. **`tack deploy`** is the only way to deploy, by hand or from CI. `tack` without a command opens the interface in a terminal and refuses elsewhere (code 4); followed by options (`tack --pull`), it always refuses and gives the right command.
41. **`config_path`** is added to the records: the absolute path of `tack.yml`. Old records remain readable; `tack list` then shows `-` for the directory, until the next deployment or with `--scan`.
42. **`tack list`** only counts the containers of the `compose` section. With `release`, they are started by the `start` script: tack cannot name them and shows `-`. A project that cannot be read is reported without hiding the others.
43. **`tack list --scan`** explores four levels, without following symbolic links or entering hidden directories, `node_modules` and `vendor`. As the history is stored by name, two directories with the same name are reported.

## Author of a deployment

44. **`triggered_by` is the effective account of the process**, not `$USER`, which anyone can choose. An account missing from `/etc/passwd` is shown as `uid:N`: without cgo, Go would otherwise fall back on `$USER`. `sudo -u deployer` gives `deployer`: `$SUDO_USER` could be forged too.
45. **`origin`** is separate from the account: `user`, or `ci` if `$CI` is set. A record without `origin` is older and is shown as "unverified".
46. **File owner**: the history can be changed by the `tack` group, but only root can give a file to another account. An owner that differs from the author is therefore reported. Recovering an orphan rewrites its file: `recovered_by` records the account that did it. An account deleted since then also triggers the warning, with `uid:N`.

## Interface and updates

47. **The interface does not deploy by itself**: it starts `tack deploy` or `tack rollback --yes` in a separate session, then follows the record and the log. Quitting it, or losing the SSH connection, therefore does not stop a deployment. Deploying always requires going through the plan.
48. **Interrupting from the interface** sends a SIGINT after confirmation, once only, and never during a rollback: a second signal would cut it short.
49. **All displayed text is cleaned** (`internal/tui/canvas.go`): a log or a commit message cannot send a sequence to the terminal.
50. **The ID of a record comes from its file name**, not from its content, which the `tack` group can change and which is used to build paths. The interface shows the path of `tack.yml` before deploying, because that path also comes from the history.
51. **`tack update`** checks the minisign signature in Go: requiring `minisign` would have pushed people to skip it. As the version number is not signed, the binary is run with `version` before replacing the old one. Nothing updates by itself.
52. **Bubble Tea v2** draws the interface. It needs Go 1.26 to compile, which changes nothing for a published binary.

## Projects without Git

53. **Git is not mandatory.** tack needs a unique name per version, not a commit. Without a repository, the tag is the ID of the record, so the UTC date: `sha` stays empty, with no fake SHA. The link between a version and its exact code is lost, and tack says so ("no Git, dated version").
54. **A repository that cannot be read is not a missing repository.** If there is a `.git` in the directory or a parent, tack refuses to deploy rather than silently moving to dated versions.

## Stopping a project

55. **`compose/stop` and not `compose/down`**: `down` deletes the containers and detaches their anonymous volumes. A database would look empty at the next start. The trade-off: a service with `restart: always` starts again with Docker.
56. **A stop is a record** of kind `down`. It clears the live version, and the failure of a later deployment restarts nothing: the user had chosen to stop.
57. **After a stop, the trial avoids the slot the door or proxy still targets**, otherwise visitors would reach a version not tested yet.
58. **The `tack init` template does not deploy as it is** (`REPLACE_ME`): `echo` commands looked like a real deployment. The marker of templates created up to 0.3.0, `A_REMPLACER`, is still refused: it may remain in a rollback block.

## Language

59. **tack only speaks English**, since 0.4.0. Statuses, JSON fields and file formats have always been in English, so the history of older versions stays readable; the messages already stored in it remain in French.
60. **macOS and Windows**, since 0.5.0: tack deploys on the machine where it runs, as on Linux. There, history and secrets belong to one account: those machines have no equivalent of the `tack` group worth creating, and installing on Windows needs no administrator rights.
61. **PowerShell 5.1 on Windows**, because it is always there: `sh` would have required Git Bash. It does not stop when a program fails, so tack adds a check after each statement that runs one (`internal/runner/step.ps1`). The syntax tree is used, not the text: conditions and `try` keep their meaning, as with `set -e`.
62. **Interrupting on Windows**: `Ctrl+C` cannot be sent to a process that has its own console. Each deployment waits for a named event carrying its process number, and the interface triggers it. Steps are stopped through a job object, at once: there is no `SIGTERM`.

## Following a branch

63. **`tack follow` asks the remote** instead of receiving a webhook: no port to open, no secret to share, and it works with any Git host. The cost is a delay of `--every` at most. It is not called `watch`, which already names the watch of a release.
64. **A commit is tried once.** The history says so: a `deploy` record with its SHA, whatever its status. A failure therefore does not loop, and a manual rollback is not undone.
65. **It pauses after a `down` and after `ROLLBACK_FAILED`**: a stop is a choice, and an uncertain production needs someone.
66. **It updates the repository itself**, holding the lock, then runs `tack deploy`: `tack deploy --pull` refuses an invalid `tack.yml` before pulling, so it could never fetch the commit that repairs it.
67. **Each deployment is a separate process**, as from the interface: stopping the service does not interrupt it, the interface can interrupt it without stopping the service, and it uses the version installed by the last `tack update`.

## Settings of one server

68. **`tack.local.yml` only moves `env_file`.** The place of the secrets depends on the server, but editing `tack.yml` there blocks deployments, and ignoring such an edit would deploy steps other than those of the commit shown. Everything else therefore stays in Git.
69. **`TACK_ENV_FILE` gives that path to the compose file**, which often names the secrets file too.

## Automatic deployment

70. **`git.autodeploy` lives in `tack.yml`**, and the first deployment as root creates the service. The file asks for it, the output says it, and `tack uninstall` removes it. An account without root rights cannot create a system service: tack prints the command instead of calling `sudo`.
71. **One service per project**, with the rights of the account that deploys: a project never gains those of another. It pauses when `autodeploy` is removed, rather than deleting its own service.
72. **`tack follow` holds its own lock**, separate from the deployments': two of them could deploy the same commit twice. The file also says what blocks it, so that the interface can show it without reading the journal.
73. **`push` is off by default**: with it, every deployment sends two messages.

## Projects that are gone

74. **tack never forgets a project by itself**: a missing directory may be a disk not mounted, and its history is what makes a rollback possible. It says so and offers to remove it. `tack forget` refuses while `tack.yml` exists.
75. **It lists the containers left running** through the label Compose puts on them, but does not stop them: without `tack.yml`, nothing says how.

## Updating a server

76. **`tack update` restarts the services of `tack follow`**, but never one that was stopped, nor `tack door`, which carries the traffic.

## Usage without Docker

77. **An app is found by the port where it answers**: that of the live slot, or that of the last network check when it targets this machine. tack never guesses from a name. The container that publishes this port is measured, otherwise the process that listens on it with its descendants.
78. **Not by its systemd unit**: an app started by `tack follow` shares the unit of `tack follow`, and pm2 puts every app in its own.
79. **Linux only**, by reading `/proc`: no dependency, no external program. Elsewhere, the interface says so.

## Editing tack.yml

80. **`tack create` edits the YAML tree, not the decoded configuration**: comments, order and blank lines stay. It refuses a file with anchors or several documents rather than rewriting it wrongly.
81. **It may save a file with problems**, and says so: a draft is useful, and `tack deploy` refuses it anyway. A missing `env_file` is only a warning there, since it lives on the server.
82. **`tack init` stays**, for scripts and machines without a terminal.

## Options

83. **`-f` follows the log in `tack logs`**, as with `docker logs` and `tail`; everywhere else it names the configuration. `tack logs -f x.yml`, which used to choose a file, is refused with the right command rather than misread.
84. **`tack logs -f` without an id goes on with the next deployments**: with autodeploy, they start by themselves.
85. **`-p` reads the path in the history**: only a project already deployed on this server can be named. It is refused together with `--file`.

## Open question

- **Rollback from a git worktree** at the target SHA, so that the rollback uses the compose files of the old version. Outside the MVP. To be brought forward if the compose files change often.
