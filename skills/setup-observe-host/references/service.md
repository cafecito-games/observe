# Running Observe Scout under systemd

## Package installs (`.deb` / `.rpm`)

The package already installed `/lib/systemd/system/observe-scout.service`, created the
`observe-scout` system user/group, and created `/var/lib/observe-scout` (`0750`).

## Tarball installs (manual unit setup)

If you installed from a `.tar.gz` tarball instead of `.deb`/`.rpm`, create the user, state
directory, and unit:

```sh
sudo groupadd --system observe-scout
sudo useradd --system --gid observe-scout --home-dir /var/lib/observe-scout \
  --no-create-home --shell /usr/sbin/nologin --comment "Observe Scout telemetry agent" observe-scout
if getent group adm >/dev/null 2>&1; then sudo usermod -aG adm observe-scout; fi
sudo install -d -o observe-scout -g observe-scout -m 0750 /var/lib/observe-scout
```

Install `/etc/systemd/system/observe-scout.service` matching
[`scout/packaging/observe-scout.service`](../../../scout/packaging/observe-scout.service):

```ini
[Unit]
Description=Observe Scout Linux host telemetry agent
Documentation=https://github.com/cafecito-games/observe
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=observe-scout
Group=observe-scout
EnvironmentFile=/etc/observe-scout/observe-scout.env
ExecStartPre=/usr/bin/observe-scout validate --config /etc/observe-scout/observe-scout.yaml
ExecStart=/usr/bin/observe-scout run --config /etc/observe-scout/observe-scout.yaml
Restart=always
RestartSec=5s

NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=/var/lib/observe-scout
RestrictAddressFamilies=AF_INET AF_INET6

[Install]
WantedBy=multi-user.target
```

If you changed `logs.checkpoint_path` to a directory outside `/var/lib/observe-scout`, add a
`ReadWritePaths=` entry for that directory or `ProtectSystem=strict` will block checkpoint writes.

## Log file permissions (`adm` vs. RHEL-family / custom groups)

- **Debian / Ubuntu:** `observe-scout` is added to `adm` automatically, covering most `/var/log`
  files.
- **RHEL / Fedora / Rocky / Alma or custom app log groups:** `adm` may not exist or may not own
  your application logs. Add a `systemd` drop-in instead of editing the packaged unit:

  ```sh
  sudo mkdir -p /etc/systemd/system/observe-scout.service.d
  sudo tee /etc/systemd/system/observe-scout.service.d/groups.conf >/dev/null <<'EOF'
  [Service]
  SupplementaryGroups=nginx
  EOF
  sudo systemctl daemon-reload
  ```

  Alternatively, grant read-only POSIX ACLs with `setfacl`.

## Enable and start the unit

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now observe-scout
systemctl status observe-scout --no-pager
sudo journalctl -u observe-scout -n 30 --no-pager
```

Because the unit sets `ExecStartPre=/usr/bin/observe-scout validate ...`, a bad config or missing
env var causes `systemctl start` to fail immediately with the exact error in `journalctl`.

## Local health check before Query API verification

Run `observe-scout health --json` as the `observe-scout` user so permission checks reflect the
real service user (not `root`):

```sh
sudo -u observe-scout sh -c 'set -a; . /etc/observe-scout/observe-scout.env; set +a; observe-scout health --config /etc/observe-scout/observe-scout.yaml --json'
```

Confirm:

- every collector in `collector_errors` is `0`;
- every configured log source has `sources_matched >= 1` (if files exist) and
  `unreadable_files == 0`.

If `unreadable_files > 0`, fix permissions now and restart `observe-scout` before moving to
[verify.md](verify.md).
