<img src="docs/logo.svg" width="72" alt="">

# tack

`tack` replaces a series of manual deployment commands with a single one, `tack deploy`.

It reads a versioned `tack.yml` file, runs the steps in order and checks that each one really produced the expected result (HTTP, TCP, container, Compose or command checks). It goes back to the previous version automatically when something fails or is interrupted, then notifies you through Discord, Slack, Telegram, ntfy or a webhook.

```
$ tack deploy
kalendoo · a1b2c3d (main) · srv2
▸ build ................................. OK 1m01s
▸ migrate ............................... OK 3s
▸ up .................................... FAILED 34s
  check http: status 502 (expected: 200) after 10 attempts
↺ rollback to e4f5a6b
  ▸ up-previous ......................... OK 9s
✗ ROLLED_BACK in 1m42s (step_failed) · log: tack logs 20261214-153012-a1b2c3d
```

## Principles

- **One binary, one file, one command.** No agent, no database, no web interface: the interface is in the terminal.
- **The deployment logic lives in the repository** (`tack.yml`). Secrets stay out of it (`env_file`).
- **Explicit rather than magic.** tack never makes up a step. A rollback only exists if you describe it, or if the `compose` or `release` section provides it, and `tack plan` always shows it.
- **Agnostic.** tack runs shell commands. Docker is the main use case, not a requirement.
- **Fail loudly.** Every outcome has its exit code, every deployment has its full log and its notification.

### What about other tools?

- [Kamal](https://kamal-deploy.org) drives containers on remote servers, from your machine, with its own proxy.
- [Coolify](https://coolify.io) is a self-hosted platform with a web interface.
- Tako CLI installs an agent on each server and manages a proxy, a WireGuard mesh network and several servers.

tack stays smaller: it runs **on** the server, on demand (by hand, or over SSH from CI), and leaves nothing running between two deployments, except the [door](docs/blue-green.md) if you use it. It does not manage several servers.

## Installation

tack runs on Linux, macOS and Windows, amd64 or arm64. It needs `git`.

### Linux and macOS

Run the command as root or with an account that has `sudo`:

```sh
curl -fsSL https://tack.naosis.me/install.sh | sh
# pinned version:
curl -fsSL https://tack.naosis.me/install.sh | sh -s -- --version 0.1.0
```

The script installs `/usr/local/bin/tack`. On Linux, it also creates the `tack` system group, `/etc/tack` (`root:tack 0750`, for secrets) and `/var/lib/tack` (`root:tack 2770`, for the history), then offers to add your account to the `tack` group.

### Windows

Windows 10 version 1803 or later. In PowerShell, without administrator rights:

```powershell
irm https://tack.naosis.me/install.ps1 | iex
# pinned version:
& ([scriptblock]::Create((irm https://tack.naosis.me/install.ps1))) -Version 0.5.0
```

The script installs `%LOCALAPPDATA%\Programs\tack\tack.exe` and adds that directory to the `PATH` of your account.

Both scripts check the SHA-256 sum of the archive. If `minisign` is installed, they also check the signature of `SHA256SUMS`. They never install Docker and never touch SSH, the firewall or services.

### What changes between systems

| | Linux | macOS | Windows |
|---|---|---|---|
| Commands of `tack.yml` | `/bin/sh` | `/bin/sh` | Windows PowerShell 5.1 |
| History | `/var/lib/tack` | `~/.tack/state` | `%LOCALAPPDATA%\tack\state` |
| Suggested place for secrets | `/etc/tack` | `~/.tack` | `%LOCALAPPDATA%\tack` |
| Who shares the history | the `tack` group | your account only | your account only |
| Stopping a step | `SIGTERM`, then `SIGKILL` after 10 s | same as Linux | immediate |
| Closing the terminal | the deployment goes on | the deployment goes on | the deployment is interrupted, unless it was started from the interface |

On Windows, `run`, `start`, `stop` and `switch` are PowerShell. As with `sh`, a step stops at its first failure, including when a program returns a non-zero code. To accept a failure, write `try { program } catch { }`. `${TACK_TAG}` and the other `TACK_*` variables read the same way as in `sh`; for the rest of the environment, write `$env:NAME`. A script file that you call follows its own rules: end it with `exit 1` when it fails.

### Updating

```sh
sudo tack update          # installs the latest version (Windows: without sudo)
tack update --check       # only says whether there is one
```

`tack update` downloads the version from GitHub Releases and always checks its signature, without needing `minisign`. If anything looks wrong, the old version stays in place. A `tack door` that is already running keeps the old version until it restarts. Running the installation script again also updates tack; it is the only way from 0.1.0.

The interface asks GitHub, each time it opens, whether there is a newer version. `TACK_NO_UPDATE_CHECK=1` prevents that.

`curl | sh` and `irm | iex` mean trusting `tack.naosis.me`.

### Manual installation

If you would rather not trust the download server, on Linux:

```sh
# 1. Read the script and check its signature
curl -fsSLO https://tack.naosis.me/install.sh
curl -fsSLO https://tack.naosis.me/install.sh.minisig
minisign -Vm install.sh -P RWQ2x6DLm0vW6V/SOdFXOrSk+cgV5ZWn29xQtwWEjRyLfxybgveMHU1U
less install.sh
sh install.sh

# 2. Or without the script, from GitHub Releases
curl -fsSLO https://github.com/gettack/tack/releases/latest/download/tack_linux_amd64.tar.gz
curl -fsSLO https://github.com/gettack/tack/releases/latest/download/SHA256SUMS
curl -fsSLO https://github.com/gettack/tack/releases/latest/download/SHA256SUMS.minisig
minisign -Vm SHA256SUMS -P RWQ2x6DLm0vW6V/SOdFXOrSk+cgV5ZWn29xQtwWEjRyLfxybgveMHU1U
sha256sum -c --ignore-missing SHA256SUMS
tar -xzf tack_linux_amd64.tar.gz tack
sudo install -m 0755 -o root -g root tack /usr/local/bin/tack
sudo groupadd --system tack
sudo install -d -m 0750 -o root -g tack /etc/tack
sudo install -d -m 2770 -o root -g tack /var/lib/tack
sudo usermod -aG tack "$USER"
```

On macOS, take `tack_darwin_arm64.tar.gz` (or `amd64`), check it with `shasum -a 256` and stop after installing the binary. On Windows, check `install.ps1` with `install.ps1.minisig`, or take `tack_windows_amd64.tar.gz` (or `arm64`) and put `tack.exe` in a directory of your `PATH`.

To uninstall: `sudo tack uninstall` (Windows: without `sudo`). With `--purge`, the command also deletes secrets, history and logs, after confirmation.

## Quick start with Docker Compose

In `compose.yml`, the image of each versioned service must be tagged with `${TACK_TAG}`. This is what makes it possible to go back to a previous version without rebuilding:

```yaml
services:
  api:
    build: .
    image: kalendoo-api:${TACK_TAG:-dev}
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://localhost:3000/health"]
  db:
    image: postgres:16
```

Then, in the repository:

```sh
tack init        # generates tack.yml from compose.yml
tack validate    # checks tack.yml, env_file and the compose file
tack plan        # shows what would be done, without running anything
tack deploy      # deploys
```

The minimal `tack.yml` for Compose:

```yaml
version: 1
name: kalendoo
env_file: /etc/tack/kalendoo.env

compose:
  services: [api]
  health: healthy
  keep_images: 5

steps:
  - uses: compose/build
  - name: migrate
    run: docker compose run --rm api npm run migrate
    reversible: false
  - uses: compose/up
  - uses: compose/prune
# No rollback block: compose/rollback is used by default.
```

## tack.yml

```yaml
version: 1                        # required, only accepted value
name: kalendoo                    # required: a-z, 0-9, -, 2 to 40 characters, unique per server
env_file: /etc/tack/kalendoo.env  # KEY=value, absolute path, never readable by everyone
timeout: 30m                      # time limit for all steps (default 30m)

git:
  remote: origin                  # default
  branch: main                    # default
  pull: false                     # true: fetch + merge --ff-only before deploying
  autodeploy: false               # true: pulls and deploys each new commit by itself, whatever pull says
  check: 10                       # seconds between two looks at the branch, 10 at least

steps:
  - name: build
    run: docker compose build     # run by /bin/sh with set -e (Windows: PowerShell)
    timeout: 10m                  # run + check (default 10m)

  - name: migrate
    run: docker compose run --rm api npm run migrate
    reversible: false             # the rollback will warn that it does not undo it

  - name: up
    run: docker compose up -d
    check:
      http:
        url: http://127.0.0.1:3000/health
        status: 200               # integer or list
        contains: ok              # optional
      retries: 10                 # default 10
      interval: 3s                # default 3s
      start_period: 5s            # default 0s
      attempt_timeout: 5s         # default 5s
    on_fail: rollback             # activation step

  - name: cleanup
    run: docker image prune -f
    on_fail: continue             # a warning, and it goes on

rollback:
  steps:
    - name: up-previous
      run: docker compose up -d --no-build
      check:
        http: { url: http://127.0.0.1:3000/health, status: 200 }

down:                             # what tack down runs
  steps:
    - name: stop
      run: docker compose stop

notify:
  on: [succeeded, failed, rolled_back, rollback_failed, aborted]
  channels:
    - type: discord
      url: ${DISCORD_WEBHOOK_URL}

history:
  keep: 20
```

Fields of a step:

| Field | Default | Purpose |
|---|---|---|
| `name` | required, except with `uses` | unique, `[a-z0-9-]` |
| `run` | | shell script (`set -e`). Optional if the step has a `check` or a `uses` |
| `uses` | | `compose/*` shortcut, cannot be combined with `run` |
| `workdir` | project directory | relative or absolute |
| `env` | | variables for this step only |
| `timeout` | `10m` | time limit for `run` + `check` |
| `check` | | only runs if `run` succeeded |
| `on_fail` | `abort` | `abort`, `rollback` (activation step) or `continue` |
| `reversible` | `true` | informative: the rollback reports that a `false` step that ran is not undone |

Checks: each check contains exactly one type.

| Type | Parameters | Succeeds if |
|---|---|---|
| `http` | `url`, `method` (`GET`), `status` (`200`), `contains`, `headers`, `insecure` | the status is expected and the body contains `contains`. Redirects are not followed, no proxy is used |
| `tcp` | `host` (`127.0.0.1`), `port` | the connection is established |
| `container` | `name`, `state` (`running` or `healthy`) | state read with `docker inspect` |
| `compose` | `services` (list or `all`), `state` | every container of the services is in the expected state |
| `command` | `run` | exit code 0 |

### Variables

Each step receives the process environment, then `env_file`, then the built-in variables, then the `env` of the step. When they conflict, the last source wins.

| Variable | Value |
|---|---|
| `TACK_NAME` | project name |
| `TACK_ID` | deployment identifier (`20261214-153012-a1b2c3d`) |
| `TACK_SHA`, `TACK_SHA_SHORT` | deployed commit; empty without a Git repository |
| `TACK_TAG` | short SHA, or the deployment date without a Git repository (`20261223-021500`); during a rollback, the tag of the restored version; during a stop, that of the stopped version |
| `TACK_PREVIOUS_TAG` | replaced version |
| `TACK_BRANCH` | current branch |
| `TACK_KIND` | `deploy`, `rollback` or `down` |
| `TACK_TRIGGERED_BY` | account that started tack, established by the system (`$USER` is ignored) |
| `TACK_ENV_FILE` | path of the `env_file` in use; empty without one |

tack does not interpolate `run`: the shell expands `$VAR`. tack only interpolates `${VAR}` in non-shell fields, meaning the parameters of `check` (except `command`) and the fields of `notify`. There, `$$` gives a literal `$`, and an unknown variable is a validation error.

### Compose shortcuts

| Shortcut | Effect | Default `on_fail` |
|---|---|---|
| `compose/pull` | `docker compose pull <services>` | `abort` |
| `compose/build` | `docker compose build <services>` (images tagged with `TACK_TAG`) | `abort` |
| `compose/up` | `up -d --no-build`, then waits for the services to reach the `compose.health` state (limit `health_timeout`, 2m by default). Activation step | `rollback` |
| `compose/rollback` | like `up`, with `TACK_TAG` = the target. Reserved for the `rollback` block | |
| `compose/stop` | `docker compose stop`: stops every service in the file, without deleting anything. Reserved for the `down` block | `abort` |
| `compose/prune` | deletes images of the services beyond `keep_images` | `continue` |

A `uses` step can override `name`, `timeout`, `on_fail`, `check` and `env`, but not `run`.

`tack validate` refuses a versioned service whose image is not tagged with `${TACK_TAG}`. It also refuses `health: healthy` for a service without a healthcheck declared in the compose file: a `HEALTHCHECK` defined in the Dockerfile is not detected.

`compose/prune` only deletes tags built by tack, meaning those present in the history. It always keeps the current version, the live version and the rollback target.

> ⚠ **`docker image prune -a` breaks rollback**: it deletes the images of previous versions. Use `compose/prune`, or `docker image prune` without `-a`.

### Trial alongside production: `release`

With the `release` section, the new version starts **alongside** the old one, without receiving traffic. If it responds, tack switches the traffic without restarting anything, watches it, then stops the old one. Otherwise it removes it: production was never touched.

```yaml
steps:
  - uses: release

release:
  ports: [3001, 3002]             # one local port per slot (a, b)
  door:                           # tack's door, started by "tack door"
    listen: 0.0.0.0:3000
    protocols: [tcp]              # tcp (default), udp or both
  # switch: ./deploy/switch.sh    # instead of door: your own switch
  start: ./deploy/start.sh        # receives TACK_SLOT, TACK_PORT and TACK_TAG
  stop: ./deploy/stop.sh          # must succeed even when nothing is running
  check:                          # on the trial, before the switch
    http: { url: "http://127.0.0.1:${TACK_PORT}/health" }
  watch: 30s                      # watch after the switch (default 30s)
  watch_failures: 3               # failures in a row before going back (default 3)
  # live_check: ...               # check used by the watch (default: check)
```

`uses: release` produces four steps: `trial`, `switch`, `watch`, `stop-old`. During `watch`, tack keeps running its check. After `watch_failures` failures in a row, it also tests the old version, which is still running: if it responds, traffic goes back to it; otherwise nothing moves, because the cause is elsewhere. tack does not look at the errors your visitors receive. `TACK_SLOT` and `TACK_PORT` only exist in this section. The full guide, with and without Docker, is in [docs/blue-green.md](docs/blue-green.md).

## Commands

| Command | Purpose |
|---|---|
| `tack` | opens the interface |
| `tack deploy` | deploys the current commit, or the directory as it is without a Git repository |
| `tack list [--scan DIR]` | projects on this server: live version, last deployment, containers of the `compose` section; `--scan` adds those never deployed |
| `tack forget NAME [--yes]` | removes a project whose `tack.yml` no longer exists, with its history and logs (asks for confirmation) |
| `tack plan` | simulation: source, live version, rollback target, expanded steps, checks, notifications |
| `tack validate` | checks `tack.yml` and `env_file` |
| `tack create` | creates or edits `tack.yml` on screen, with an explanation and an example for each field |
| `tack init` | generates a `tack.yml` (Compose template if there is a compose file). The generic template contains `REPLACE_ME` markers: tack refuses to deploy while any remain |
| `tack rollback [id\|sha] [--yes]` | goes back to a version that was deployed successfully (asks for confirmation). `--list` shows the possible versions, without changing anything |
| `tack down [--yes]` | stops what the project deployed (asks for confirmation) |
| `tack status [--json]` | live version, last deployment, deployment in progress; `--json` for scripts |
| `tack history [-n N]` | lists the deployments |
| `tack logs [id]` | log of a deployment (the latest by default). `-f` prints it as it is written; without an id, it then goes on with the next deployments |
| `tack door` | runs the door of `release.door` (to be run as a service) |
| `tack follow [--install\|--uninstall]` | deploys each new commit of `git.branch`; with an option, creates or deletes its service |
| `tack notify test` | sends a test message to each channel |
| `tack version`, `tack uninstall [--purge]` | |
| `tack update [--check]` | installs the latest published version, after checking its signature |

Options: `-f/--file` (only `--file` with `tack logs`), `-p/--project`, `--dry-run`, `--list`, `--json`, `--pull`, `--allow-dirty`, `--wait <duration>`, `--every <duration>`, `--no-notify`, `--allow-root`, `-v`, `-y/--yes`, `-n`, `--scan`.

`tack -p shop status` works from any directory: `-p` finds the project by the name it was deployed under. `tack COMMAND --help` lists the options of a command.

`tack` without a command never deploys: in a terminal, it opens the interface; without a terminal (CI, cron), it refuses with code 4.

### Interface

`tack` shows every project on the server: live version, commits to deploy, containers and their usage, latest deployments and who started them. From there you can deploy (`d`), roll back (`r`), stop a project (`x`) and read the logs (`l`); `?` lists the keys. It needs a terminal of at least 80 × 24.

CPU and memory are measured for the containers of the `compose` section. For any other app, tack looks at the port where the live version answers: that of `release.ports`, or that of the last `tcp` or `http` check on `127.0.0.1`. It measures the container that publishes this port, or the process that listens on it and its children (Linux only). An app that runs under another account needs `sudo tack`.

Deploying always goes through the plan, then a confirmation. The deployment runs separately: quitting the interface or losing the SSH connection does not stop it. `s` looks for projects never deployed in a directory.

If the `tack.yml` of a project no longer exists, the interface shows **PROJECT NOT FOUND**, with the containers it left running. `x` removes it from the list, after a confirmation, with its history and logs; `tack forget NAME` does the same. This stops nothing and keeps its secrets file. If you moved the project, deploy it from its new folder instead: its history follows.

The address shown is that of the door, or the ports published by Docker (`compose` section). Otherwise, tack only knows the address of the last check, and shows it as "tested on".

### Following a branch

```yaml
git:
  autodeploy: true
  check: 10        # seconds between two looks at the branch: 10 by default, and at least
```

With `git.autodeploy`, tack looks at `git.branch` on `git.remote` and deploys its latest commit, as `tack deploy --pull` would and whatever `git.pull` says. It opens no port and needs no CI. If several commits arrive together, only the latest is deployed.

On Linux with systemd, the first successful `tack deploy` as root creates the service `tack-follow-<name>`. If another account deploys, run `sudo tack follow --install` once: the service runs with that account. Elsewhere, run `tack follow --autodeploy` as a service yourself: use the launchd agent or the scheduled task of [the door](docs/blue-green.md#the-door), with `follow --autodeploy` instead of `door`.

- **A commit is only tried once**, whether it succeeds or not. After a failure or a `tack rollback`, tack waits for the next commit. To try the same one again, run `tack deploy`.
- **It pauses after `tack down` and after a failed rollback**, until someone deploys or rolls back by hand.
- **It never overwrites local work**: modified files, commits not pushed or a diverged branch stop it from deploying until you fix them.
- **It stops with `autodeploy: false`**: that commit is still deployed, then tack pauses. To start again, set it to `true` and deploy by hand once.
- An invalid `tack.yml` is not deployed; the next commit can repair it. If the project name changes, delete the service before pushing, then deploy by hand.
- Deployments send the usual notifications, and the history shows `(follow)`. The `push` event announces a new commit before its deployment. Whatever prevents a deployment from starting is shown by `tack status` and the interface.

The account must be able to read the remote without typing a password: use a read-only deploy key. `tack follow` does the same in the foreground, with or without `autodeploy`.

### Stopping a project

`tack down` runs the `down` block. Without this block, the `release` section stops its two slots with `release.stop`, and the `compose` section stops every service in the file. Without any of these, tack refuses and shows what to write.

- tack deletes no image, container or volume by itself; a `down` block does what you write in it.
- `tack deploy` or `tack rollback` bring the project back. If that deployment fails, tack does not restart the stopped version.
- The door stays open and closes the connections it receives: it is a separate service.
- With `restart: always`, Docker restarts a stopped container when the server reboots. Prefer `restart: unless-stopped`.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | `SUCCEEDED` |
| 1 | `FAILED`: failure without rollback, refused by Git, no previous version |
| 2 | `ROLLED_BACK`: failure or interruption, then a successful rollback |
| 3 | `ROLLBACK_FAILED`: **manual action required** |
| 4 | invalid configuration, missing or unknown command, `tack door` or `tack follow` as root |
| 5 | lock held by another deployment (`--wait 5m` to wait) |
| 6 | `ABORTED`: interrupted before the activation |
| 10 | internal error, for example a history that cannot be written |

## How a deployment runs

1. Validation of `tack.yml` (code 4 on error, without a record).
2. Project lock (code 5 if it is already taken).
3. Recovery after a crash: a deployment left in progress whose process is gone (`kill -9`, reboot) becomes `ABORTED` with `reason: process_lost`.
4. Git source. A modified tree is refused without `--allow-dirty`, and tack lists the modified files. With `--pull`, tack runs `fetch` then `merge --ff-only`, never `reset`, and refuses a diverged history without changing anything. If the commit changed, `tack.yml` is read again. Without a Git repository, the version carries the deployment date: everything works, except `--pull`, the list of commits to deploy and the refusal of a modified tree. A repository that exists but cannot be read is still an error.
5. Steps. Each script runs in its own process group.

**Activation step**: a step with `on_fail: rollback`. As soon as it starts, production may have changed: a failure or an interruption then triggers the rollback.

**Rollback target**: the version that is really live according to the history, if it differs from the one being deployed. Failing that, the last successful deployment of another tag. If there is none, the deployment is `FAILED` with "no previous version".

**Interruptions.**
- On the first `Ctrl-C` or `SIGTERM`, or when `timeout` is exceeded, the current step receives SIGTERM, then SIGKILL 10 s later. What follows is a rollback if the activation had started, `ABORTED` otherwise.
- During a rollback, a first signal only warns; a second one forces it to stop (`ROLLBACK_FAILED`).
- `SIGHUP` is ignored: a dropped SSH connection does not leave a deployment half done.
- On Windows, `Ctrl-C` works the same way, but the step is stopped at once.

**The rollback undoes nothing in the database.** A migration must never break the previous version: add columns before using them, remove them one deployment later. The rollback also runs with the files of the **current** commit (`compose.yml` included).

## History, logs and secrets

```
/var/lib/tack/<name>/           (Linux; $TACK_STATE_DIR to change the root)
  lock                          lock
  deployments/<id>.json         one record per deployment, written atomically
  logs/<id>.log                 timestamped log: command output, check attempts
```

`history.keep` sets how many records are kept. The live version and the last successful deployment are never deleted.

If the secrets are somewhere else on one server, do not edit `tack.yml` there: tack refuses to deploy modified tracked files. Create `tack.local.yml` next to it instead:

```yaml
env_file: /srv/secrets/kalendoo.env
```

It replaces the `env_file` of `tack.yml` on this server, and can set nothing else: the steps always come from the commit. Do not commit it, and add it to `.gitignore`. `tack plan` says which file is used.

If a service of the compose file also reads the secrets, give it the same file with `TACK_ENV_FILE`; the value after `:-` is for Compose commands run by hand:

```yaml
    env_file: ${TACK_ENV_FILE:-/etc/tack/kalendoo.env}
```

Any value of `env_file` of at least 6 characters is replaced with `***` in the console, the logs, the history and the notifications. This is a last line of defence: an encoded (base64…) or split secret gets through.

By default, command output is folded, and only its last 20 lines are shown on failure. With `-v`, or when `$CI` is set, it is shown in full.

## Notifications

```yaml
notify:
  on: [succeeded, failed, rolled_back, rollback_failed, aborted]   # global filter; push and started are off by default
  channels:
    - type: discord
      url: ${DISCORD_WEBHOOK_URL}
    - type: slack
      url: ${SLACK_WEBHOOK_URL}
    - type: telegram
      bot_token: ${TG_BOT_TOKEN}
      chat_id: ${TG_CHAT_ID}
    - type: ntfy
      url: https://ntfy.sh          # default
      topic: ${NTFY_TOPIC}
      token: ${NTFY_TOKEN}          # optional
    - type: webhook
      url: ${WEBHOOK_URL}
      secret: ${WEBHOOK_SECRET}     # optional: HMAC signature
      on: [failed, rollback_failed] # replaces the global filter for this channel
```

A failed notification changes neither the status nor the exit code: it becomes a warning. Each channel gets 3 attempts of at most 5 s, and channels are notified in parallel. An unreachable channel adds about twenty seconds at most.

The generic webhook sends a JSON `POST` with the fields `event`, `project`, `deployment_id`, `kind`, `status`, `reason`, `host`, `sha`, `branch`, `triggered_by`, `origin` (`user`, `ci` or `follow`), `failed_step`, `error`, `warnings`, `rollback{target_id,target_tag}`, `started_at`, `finished_at` and `duration_ms`. The `push` event only has `event`, `project`, `host`, `remote`, `branch` and `sha`: nothing is deployed yet. The request comes with the headers `X-Tack-Event` and `X-Tack-Signature: sha256=<hex HMAC-SHA256 of the body>`. The receiver must compare the signature in constant time; see [SECURITY.md](SECURITY.md).

## Continuous integration

CI reaches the server (here through Tailscale) and runs `tack deploy` over SSH. The exit code turns the job green or red. If the job is cancelled, SSH drops the connection, but the deployment runs to the end.

```yaml
name: deploy
on: { push: { branches: [main] } }
concurrency: { group: deploy-prod, cancel-in-progress: false }
jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: tailscale/github-action@v3
        with:
          oauth-client-id: ${{ secrets.TS_OAUTH_CLIENT_ID }}
          oauth-secret: ${{ secrets.TS_OAUTH_SECRET }}
          tags: tag:ci
      - name: SSH key
        run: |
          install -m 700 -d ~/.ssh
          echo "${{ secrets.TACK_SSH_KEY }}" > ~/.ssh/id_ed25519
          chmod 600 ~/.ssh/id_ed25519
          echo "${{ secrets.TACK_KNOWN_HOSTS }}" > ~/.ssh/known_hosts
      - run: ssh deployer@srv2 'cd /opt/kalendoo && tack deploy --pull --wait 5m'
```

Check the versions of the actions before copying this example.

## Blue-green

The `release` section does blue-green with tack's door or with your own proxy. See [docs/blue-green.md](docs/blue-green.md).

## Security

Read this before installing tack: [SECURITY.md](SECURITY.md). In short:
- `tack.yml` runs commands: pushing to the deployed branch amounts to running code on the server. Protect that branch.
- Being in the `docker` group is equivalent to being root.
- As root, tack warns and waits 5 seconds before deploying; `--allow-root` skips the wait.

## Development

```sh
make build   # static binary ./tack
make test    # go test -race ./...
make lint    # go vet + golangci-lint
```

Go 1.26 or later. The direct dependencies are `go.yaml.in/yaml/v3`, `charm.land/bubbletea/v2`, `github.com/charmbracelet/x/ansi` and `github.com/charmbracelet/x/term` (interface), `golang.org/x/crypto` (update signatures) and `golang.org/x/sys` (Windows). The end-to-end tests of the engine (`internal/engine`) run real scripts in real Git repositories, with a fake `docker` placed in the `PATH`. The decisions made during the implementation are in [docs/decisions.md](docs/decisions.md).

## License

[MIT](LICENSE)
