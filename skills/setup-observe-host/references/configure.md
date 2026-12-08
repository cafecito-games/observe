# Configuring Observe Scout

Configuration is one YAML file (`/etc/observe-scout/observe-scout.yaml`) plus one `0600`
environment file (`/etc/observe-scout/observe-scout.env`). Unknown YAML keys are rejected and
validation fails closed.

## 1. Ensure a project and key exist on the Observe server

If the Observe server does not already have a project for host telemetry, add one to the server's
`observe.yaml` (for example, `id: "2"`, `slug: host`, `public_keys_env: [OBSERVE_KEY_HOST]`),
generate a 32-hex-character key with `openssl rand -hex 16`, add `OBSERVE_KEY_HOST=<key>` to the
server's `0600` env file, and restart the Observe server.

Never reuse the server's `OBSERVE_QUERY_TOKEN` as a project ingestion key.

## 2. Write `/etc/observe-scout/observe-scout.env`

Keep the key strictly in the `0600` env file owned by `observe-scout:observe-scout`. Never echo
the secret into the transcript or shell history:

```sh
sudo install -d -m 0755 /etc/observe-scout
sudo install -o observe-scout -g observe-scout -m 0600 /dev/null /etc/observe-scout/observe-scout.env
# Write OBSERVE_SCOUT_PROJECT_KEY=<project_key> into /etc/observe-scout/observe-scout.env
```

Verify permissions without printing the contents:

```sh
stat -c '%a %U:%G %n' /etc/observe-scout/observe-scout.env
# Expected: 600 observe-scout:observe-scout /etc/observe-scout/observe-scout.env
```

## 3. Write `/etc/observe-scout/observe-scout.yaml`

Minimal host metrics configuration:

```yaml
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
  environment: prod
  service: host

metrics:
  interval: 10s
  collectors: [cpu, memory, load, disk, network, host]
  disk:
    ignore_fs_types: [tmpfs, devtmpfs, overlay, squashfs]
  network:
    ignore_interfaces: [lo, "veth*", "docker*"]

logs:
  checkpoint_path: /var/lib/observe-scout/offsets.json
  fingerprint_bytes: 1024
  sources: []
```

Key notes:

- `observe.endpoint` is the Observe **ingest** URL (`:8080` or HTTPS reverse proxy), not a Sentry
  DSN and not the `:8081` query listener.
- `observe.server_id` defaults to `os.Hostname()`. Set it explicitly if the hostname is generic.
- `metrics.collectors` must **not** list `scout` — self-observability is always enabled and
  listing or negating it fails validation.
- Keep `ignore_fs_types` and `ignore_interfaces` so Docker/container churn does not exhaust
  `max_series_per_project`.

### Adding log file sources (optional)

Add entries under `logs.sources`:

```yaml
logs:
  checkpoint_path: /var/lib/observe-scout/offsets.json
  fingerprint_bytes: 1024
  sources:
    - name: nginx
      paths: [/var/log/nginx/*.log]
      service: nginx
      format: plain            # plain | json | logfmt
      default_severity: info   # trace | debug | info | warn | error | fatal
```

Do not configure journald — scout tails files only (`sdjournal` requires CGO).

### Adding Prometheus scrape targets (optional)

Before adding a `metrics.scrape` entry, run `--dry-run` to inspect available metric names and
preview the exact series count:

```sh
observe-scout scrape --url http://127.0.0.1:9187/metrics --dry-run
observe-scout scrape \
  --url http://127.0.0.1:9187/metrics \
  --dry-run \
  --allow pg_up,pg_stat_database_numbackends \
  --keep-labels datname \
  --json
```

Every `metrics.scrape` target **requires** a non-empty `allow` list with no `*` wildcards.
`keep_labels` is also an allowlist (all other labels are dropped; reserved semantic attributes
`service`, `server_id`, `environment`, `release` are rejected). Only configure a service scrape
target on one designated host (usually scraping `127.0.0.1`), not fleet-wide.

## 4. Gate on `observe-scout validate`

Do **not** enable or start the `systemd` unit until `observe-scout validate` exits `0`:

```sh
sudo sh -c 'set -a; . /etc/observe-scout/observe-scout.env; set +a; observe-scout validate --config /etc/observe-scout/observe-scout.yaml --json'
```

Expected output:

```json
{
  "valid": true,
  "config": "/etc/observe-scout/observe-scout.yaml"
}
```

Inspect any `warnings` array in the JSON output:

- A checkpoint directory warning means `/var/lib/observe-scout` is missing or not writable by
  `observe-scout` — fix ownership before proceeding.
- A zero-match glob warning means a configured `logs.sources[].paths` pattern matches no files
  right now — confirm the path is not a typo before continuing.
