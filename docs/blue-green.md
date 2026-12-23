# Test alongside, then switch

With the `release` section, two versions run side by side during the deployment. Each has its **slot**, `a` or `b`, and its local port. Production uses one, the trial happens in the other.

1. `trial`: tack cleans the free slot, starts the new version in it and tests it. No visitor sees it. If it fails, tack removes it: production has not moved.
2. `switch`: new connections go to the new version. Nothing is restarted.
3. `watch`: tack watches it with its check. After three failures in a row (`watch_failures`), traffic goes back to the old version, which is still running, provided it responds.
4. `stop-old`: the old version is stopped.

`tack plan` shows the slot that will be used, and `tack status` the one that is live.

## Before you start

- **Your application must be able to run twice.** This is not the case with an SQLite database, or a game server that owns its world: keep classic steps then.
- **Migrations compatible with both versions.** They share the same database. Add first, remove one deployment later.
- **Never run workers or crons twice.** Run them separately, as a single copy.
- **Memory ×2** during the deployment.

## When does tack go back?

Only tack's check counts, not the errors your visitors receive.

| During the watch | tack |
|---|---|
| an isolated failure | goes on: a success resets the counter |
| `watch_failures` failures in a row, the old version responds | goes back (`ROLLED_BACK`, code 2) |
| both versions fail, then the new one recovers | goes on |
| both are still failing at the end of `watch` | leaves traffic on the new one, keeps the old one running and warns you (`FAILED`, code 1) |

After `watch`, tack no longer watches: use `tack rollback`.

To spot a version that responds but is often wrong, give `live_check` your own command:

```yaml
  watch: 2m
  live_check:
    command: { run: ./deploy/error-rate.sh "$TACK_SLOT" }   # code 0: all is well
    interval: 10s
```

## The door

The door listens on the public address and relays traffic, TCP or UDP, to the live version. It is a permanent process:

```ini
# /etc/systemd/system/kalendoo-door.service
[Unit]
Description=tack door of kalendoo
After=network.target

[Service]
User=deployer
Group=tack
ExecStart=/usr/local/bin/tack door -f /opt/kalendoo/tack.yml
Restart=always
LimitNOFILE=65536
# Only for a port below 1024:
AmbientCapabilities=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
```

On macOS, use a launchd agent, which runs while you are logged in:

```xml
<!-- ~/Library/LaunchAgents/kalendoo-door.plist -->
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>kalendoo-door</string>
  <key>ProgramArguments</key><array>
    <string>/usr/local/bin/tack</string><string>door</string>
    <string>-f</string><string>/Users/me/kalendoo/tack.yml</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
```

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/kalendoo-door.plist
```

On Windows, use a scheduled task, which starts when you log in:

```powershell
$action = New-ScheduledTaskAction -Execute "$env:LOCALAPPDATA\Programs\tack\tack.exe" -Argument "door -f C:\kalendoo\tack.yml"
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit 0 -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask kalendoo-door -Action $action -Trigger $trigger -Settings $settings
Start-ScheduledTask kalendoo-door
```

Good to know:

- **The application sees `127.0.0.1` as the client address.** If it needs the real one, put your web proxy in front and use `switch` (below).
- **An open TCP connection ends on its version**, until `stop-old`. To give long connections more time, increase `watch`.
- **UDP**: a client in the middle of an exchange stays on the old version until it stops, then moves to the new one. It never reaches a trial. A packet can be lost at that moment.
- **Restarting the door cuts open connections.** Deploying never requires it; only changing `listen`, `protocols` or `ports`, or updating tack, does.
- The application must listen in IPv4 on `127.0.0.1` or `0.0.0.0`.

**First setup**: your current version probably already uses the public port. You have to stop it before opening the door, then run `tack deploy`: this is the only downtime.

## Without Docker

With one systemd service per slot (`kalendoo@a`, `kalendoo@b`) that reads its port and its directory from a file:

```yaml
release:
  ports: [3001, 3002]
  door: { listen: "0.0.0.0:3000" }
  start: |
    mkdir -p "/opt/kalendoo/slots/$TACK_SLOT"
    cp -R build/. "/opt/kalendoo/slots/$TACK_SLOT/"
    echo "PORT=$TACK_PORT" > "/opt/kalendoo/slots/$TACK_SLOT.env"
    sudo systemctl start "kalendoo@$TACK_SLOT"
  stop: |
    sudo systemctl stop "kalendoo@$TACK_SLOT"
    rm -rf "/opt/kalendoo/slots/$TACK_SLOT"
  check:
    http: { url: "http://127.0.0.1:${TACK_PORT}/health" }
```

`tack rollback` runs `start` again with the `TACK_TAG` to restore. For it to work here, keep one directory per version (`builds/$TACK_TAG`) and copy that one.

On Windows, the same idea in PowerShell:

```yaml
  start: |
    $server = Start-Process .\kalendoo.exe -ArgumentList "--port", $TACK_PORT -WindowStyle Hidden -PassThru
    Set-Content "$TACK_SLOT.pid" $server.Id
  stop: |
    if (Test-Path "$TACK_SLOT.pid") {
      Stop-Process -Id (Get-Content "$TACK_SLOT.pid") -Force -ErrorAction SilentlyContinue
      Remove-Item "$TACK_SLOT.pid"
    }
```

## With Docker Compose

Each slot is a separate Compose project, so a separate virtual network. The database lives in another project and shares an external network (`docker network create kalendoo-data`).

```yaml
# compose.yml: the application only
services:
  api:
    build: .
    image: kalendoo-api:${TACK_TAG:-dev}
    restart: unless-stopped
    ports: ["127.0.0.1:${TACK_PORT:-0}:3000"]
    networks: [default, data]
networks:
  data: { name: kalendoo-data, external: true }
```

```yaml
# tack.yml
version: 1
name: kalendoo
compose:
  services: [api]
steps:
  - uses: compose/build
  - uses: release
  - uses: compose/prune
release:
  ports: [3001, 3002]
  door: { listen: "0.0.0.0:3000" }
  start: docker compose -p "kalendoo-$TACK_SLOT" up -d --no-build
  stop: docker compose -p "kalendoo-$TACK_SLOT" down
  check:
    http: { url: "http://127.0.0.1:${TACK_PORT}/health" }
```

For a UDP service, add `/udp` to the published port.

## With your own proxy

`switch` replaces `door`. The script receives the slot that must get the traffic. tack runs it again with the old slot to go back: it must therefore be safe to replay. Example with nginx:

```yaml
release:
  ports: [3001, 3002]
  switch: |
    echo "server 127.0.0.1:$TACK_PORT;" > /etc/nginx/kalendoo-upstream.conf
    sudo nginx -t
    sudo nginx -s reload
  # start, stop, check: as above
  live_check:                     # watches through nginx
    http: { url: "http://127.0.0.1/health" }
```

```nginx
upstream kalendoo { include /etc/nginx/kalendoo-upstream.conf; }
server {
    listen 80;
    location / { proxy_pass http://kalendoo; }
}
```

Always try your configuration with `tack plan`, then on a test server, before production.
