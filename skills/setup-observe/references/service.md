# Keeping Observe running

Pick the section matching the install route. All three set a stop timeout above the server's
**15-second** graceful shutdown budget, during which it stops the listeners, drains the ingest
queue, and flushes in-memory metric buckets. Cut that short and you lose the newest metric
buckets — silently.

All three also pass `--log-level info`, because the default `warn` level means a healthy server
prints nothing and you cannot tell it apart from one that never started.

## systemd (Linux)

Create a dedicated system user that owns only the data directory:

```sh
sudo useradd --system --no-create-home --shell /usr/sbin/nologin observe
sudo install -d -o observe -g observe -m 0750 /var/lib/observe
sudo install -d -m 0755 /etc/observe
sudo install -o observe -g observe -m 0600 /dev/null /etc/observe/observe.env
```

`/etc/observe/observe.yaml` stays root-owned and world-readable — it holds no secrets. The
environment file holds all of them and is `0600`.

`/etc/systemd/system/observe.service`:

```ini
[Unit]
Description=Observe observability server
Documentation=https://github.com/cafecito-games/observe
After=network-online.target
Wants=network-online.target

[Service]
Type=exec
User=observe
Group=observe
EnvironmentFile=/etc/observe/observe.env
ExecStart=/usr/local/bin/observe serve --config /etc/observe/observe.yaml --log-level info
Restart=on-failure
RestartSec=5s

# Must exceed the 15s graceful drain.
TimeoutStopSec=30s
KillSignal=SIGTERM

NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
ReadWritePaths=/var/lib/observe

[Install]
WantedBy=multi-user.target
```

`ProtectSystem=strict` makes the whole filesystem read-only, so `ReadWritePaths` must name
`data_dir`. If you changed `data_dir`, change this too — otherwise the server fails to create
`meta.db` with a permission error on a path that looks perfectly writable from a root shell.

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now observe
systemctl status observe
journalctl -u observe -n 50 --no-pager
```

`Type=exec` means `systemctl start` reports success once the process has execed, not once the
listeners are up. Confirm with the readiness probe in [verify.md](verify.md), not with
`systemctl status`.

## launchd (macOS)

launchd has no `EnvironmentFile`, and putting secrets in the plist spreads them across a file
that is awkward to lock down. Use a wrapper that sources one `0600` env file:

`~/.local/bin/observe-serve`:

```sh
#!/bin/sh
set -eu
set -a
. "$HOME/.config/observe/env"
set +a
exec /opt/homebrew/bin/observe serve \
  --config "$HOME/.config/observe/observe.yaml" --log-level info
```

```sh
chmod 0755 ~/.local/bin/observe-serve
chmod 0600 ~/.config/observe/env
```

Resolve the binary path with `command -v observe` rather than assuming it — Homebrew is
`/opt/homebrew/bin` on Apple silicon and `/usr/local/bin` on Intel, and launchd starts with a
minimal `PATH` that includes neither reliably.

`~/Library/LaunchAgents/games.cafecito.observe.plist`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>games.cafecito.observe</string>
  <key>ProgramArguments</key>
  <array><string>/Users/YOU/.local/bin/observe-serve</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key>
  <dict><key>SuccessfulExit</key><false/></dict>
  <key>ExitTimeOut</key><integer>30</integer>
  <key>StandardOutPath</key><string>/Users/YOU/Library/Logs/observe.log</string>
  <key>StandardErrorPath</key><string>/Users/YOU/Library/Logs/observe.log</string>
</dict>
</plist>
```

`ProgramArguments` will not expand `~` or `$HOME`; write the absolute path.

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/games.cafecito.observe.plist
launchctl print gui/$(id -u)/games.cafecito.observe | head -20
tail -f ~/Library/Logs/observe.log
```

To reload after an edit: `launchctl bootout gui/$(id -u)/games.cafecito.observe` then bootstrap
again. A **LaunchAgent runs only while the user is logged in**; if the Mac must serve telemetry
across reboots with nobody logged in, use a LaunchDaemon in `/Library/LaunchDaemons` owned by
`root:wheel` and mode `0644`, with the env file owned by the service user.

## Docker

Prefer the repo's [`docker-compose.yaml`][compose] over a hand-written `docker run` — it already
has the volume, both port bindings, and the stop grace period right.

```sh
curl -O https://raw.githubusercontent.com/cafecito-games/observe/main/docker-compose.yaml
curl -o observe.yaml https://raw.githubusercontent.com/cafecito-games/observe/main/configs/container.yaml
# write .env with the generated secrets, chmod 0600
docker compose up -d
docker compose logs -f
```

Edit the compose file to list exactly the projects in `observe.yaml`; the `${VAR:?}` syntax makes
compose refuse to start when a secret is missing, which is the behaviour you want.

Straight `docker run`, if compose is not available:

```sh
docker run -d --name observe --restart unless-stopped \
  -p 8080:8080 -p 127.0.0.1:8081:8081 \
  -v observe-data:/var/lib/observe \
  -v /etc/observe/observe.yaml:/etc/observe/observe.yaml:ro \
  --env-file /etc/observe/observe.env \
  --stop-timeout 30 \
  ghcr.io/cafecito-games/observe:vX.Y.Z \
  serve --config /etc/observe/observe.yaml --log-level info
```

Four details that are each a silent failure if dropped:

- `-v observe-data:/var/lib/observe` — without it, every partition goes to an anonymous volume
  that the next `docker run` orphans.
- `-p 127.0.0.1:8081:8081` — a bare `-p 8081:8081` publishes the entire read API on every
  interface, behind one static token.
- `--stop-timeout 30` — Docker's default is 10s, under the 15s drain.
- `query_addr: ":8081"` in the config — `127.0.0.1` inside a container is unreachable from
  outside it.

Upgrades are `docker compose pull && docker compose up -d`, or a `docker pull` plus
`docker rm -f` and re-run. The named volume survives; that is the entire point of it.

## Backups

The data directory is plain SQLite files. The partition for the current day is open and being
written, so a naive `cp` of it can capture a torn page. Either stop the server for the copy, or
copy only sealed partitions (`partitions/*.db` for days before today) plus `attachments/`, or
enable `storage.archive` so sealed days are compressed and pushed to S3-compatible storage on
their own. `meta.db` is small and holds issue state and alert history — do not forget it.

[compose]: https://github.com/cafecito-games/observe/blob/main/docker-compose.yaml
