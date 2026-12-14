# Observe Scout Operator Reference

`observe-scout` is the resident Linux host telemetry agent for Observe. It publishes host metrics,
tails log files with rotation handling, and optionally scrapes Prometheus `/metrics` endpoints
through a mandatory allowlist — delivering everything to an Observe ingest server over the Sentry
envelope protocol via `sdk/go`.

This document is the authoritative operator reference for `observe-scout`: installation,
configuration defaults, series budget, delivery and backpressure contracts, log permissions,
Prometheus scraping, `host.scout.*` self-observability, alert rules, and troubleshooting.

---

## Series budget

A default `observe-scout` installation (all six host collectors plus always-on `host.scout.*`
self-observability) publishes **roughly 30 series per host**. That fits well inside Observe's
**~120 series/server** sizing budget documented in [SPEC.md](../SPEC.md#22-estimated-ingestion-volume--storage-budget),
leaving headroom for application metrics and selective Prometheus scrape targets.

Default host series:

| Collector | Series | Type | Attributes / notes |
| --- | --- | --- | --- |
| `cpu` | `host.cpu.utilization` | gauge (`percent`) | `mode` (`user`, `system`, `iowait`, `steal`) — `steal` isolates noisy-neighbor VM contention |
| `memory` | `host.memory.used_bytes`, `host.memory.available_bytes`, `host.memory.utilization`, `host.swap.used_bytes`, `host.swap.utilization` | gauge (`byte` / `percent`) | Swap series are omitted when swap total is 0 |
| `load` | `host.load.1m`, `host.load.5m`, `host.load.15m`, `host.load.1m_per_core` | gauge | Per-core normalized load is emitted when core count >= 1 |
| `disk` | `host.disk.used_bytes`, `host.disk.utilization`, `host.disk.inodes_used`, `host.disk.inodes_utilization`, `host.disk.io.read_bytes`, `host.disk.io.write_bytes` | gauge / counter | Usage by `mountpoint` (filtered by `ignore_fs_types`); I/O deltas by `device`. Inode series are omitted for a filesystem that reports no inode total, such as btrfs or XFS |
| `network` | `host.network.rx_bytes`, `host.network.tx_bytes`, `host.network.errors`, `host.network.drops` | counter | Deltas by `interface` (filtered by `ignore_interfaces`) |
| `host` | `host.uptime_seconds`, `host.fd.used`, `host.process.count` | gauge (`second` / none) | Aggregate host counts only — no per-process series |
| `scout` (always on) | `host.scout.*` | gauge / counter | Self-observability — see [Self-observability (`host.scout.*`)](#self-observability-hostscout) |

> **Why `ignore_fs_types` and `ignore_interfaces` matter:** On hosts running Docker or containerd,
> `veth*` interfaces and ephemeral `overlay`/`tmpfs` mounts churn continuously. Each unique label
> value creates a new series in Observe's dictionary (`max_series_per_project` defaults to 50,000
> and drops silently beyond the cap). Keep the default exclusions and add any host-specific
> ephemeral interface prefixes.

---

## Installation

Prebuilt Linux (`amd64` / `arm64`) `.deb`, `.rpm`, and `.tar.gz` artifacts are attached to every
Observe [release](https://github.com/cafecito-games/observe/releases) with a `checksums.txt`.

### Debian / Ubuntu (`.deb`)

```sh
VERSION=$(curl -fsSL https://api.github.com/repos/cafecito-games/observe/releases/latest \
  | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
ARCH=$(dpkg --print-architecture) # amd64 | arm64
BASE="https://github.com/cafecito-games/observe/releases/download/v${VERSION}"

curl -fsSLO "${BASE}/observe-scout_${VERSION}_linux_${ARCH}.deb"
curl -fsSLO "${BASE}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
sudo apt-get install -y "./observe-scout_${VERSION}_linux_${ARCH}.deb"
```

### RHEL / Fedora / Rocky / Alma (`.rpm`)

```sh
VERSION=$(curl -fsSL https://api.github.com/repos/cafecito-games/observe/releases/latest \
  | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
BASE="https://github.com/cafecito-games/observe/releases/download/v${VERSION}"

curl -fsSLO "${BASE}/observe-scout_${VERSION}_linux_${ARCH}.rpm"
curl -fsSLO "${BASE}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
sudo dnf install -y "./observe-scout_${VERSION}_linux_${ARCH}.rpm"
```

Both packages install:

- `/usr/bin/observe-scout` — static `CGO_ENABLED=0` binary
- `/etc/observe-scout/observe-scout.yaml` — default config (`0644`, `root:root`, `noreplace`)
- `/etc/observe-scout/observe-scout.env` — secret env file (`0600`, `observe-scout:observe-scout`, `noreplace`)
- `/lib/systemd/system/observe-scout.service` — hardened `systemd` unit
- `/var/lib/observe-scout` — state directory for log checkpoints (`0750`, `observe-scout:observe-scout`)
- system user/group `observe-scout` (added to `adm` when that group exists)

Package upgrades preserve both `/etc/observe-scout/observe-scout.yaml` and
`/etc/observe-scout/observe-scout.env` (`noreplace`), preserve `/var/lib/observe-scout/offsets.json`,
and restart the service only if it was already running.

### Tarball (`.tar.gz`)

```sh
VERSION=$(curl -fsSL https://api.github.com/repos/cafecito-games/observe/releases/latest \
  | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
BASE="https://github.com/cafecito-games/observe/releases/download/v${VERSION}"

curl -fsSLO "${BASE}/observe-scout_${VERSION}_linux_${ARCH}.tar.gz"
curl -fsSLO "${BASE}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
tar -xzf "observe-scout_${VERSION}_linux_${ARCH}.tar.gz" observe-scout
sudo install -m 0755 observe-scout /usr/bin/observe-scout
```

When installing from a tarball, create the `observe-scout` user, `/etc/observe-scout/`,
`/var/lib/observe-scout/`, and the `systemd` unit from
[`scout/packaging/observe-scout.service`](../scout/packaging/observe-scout.service) manually.

---

## Configuration reference

Configuration is loaded from YAML with strict unknown-field rejection and fail-closed validation.
Secrets are never inlined — `observe.project_key_env` names the environment variable holding the
project's public ingestion key (the same key configured in `public_keys_env` on the Observe
server, never the Query API bearer token).

Validate any change before restarting:

```sh
sudo sh -c 'set -a; . /etc/observe-scout/observe-scout.env; set +a; observe-scout validate --config /etc/observe-scout/observe-scout.yaml'
```

The `systemd` unit also runs `observe-scout validate` in `ExecStartPre`, so a broken config fails
fast before replacing a running process.

### YAML fields and defaults

<!-- config-defaults:start -->
| Field | Default | Notes |
| --- | --- | --- |
| `observe.endpoint` | *(required)* | Absolute `http` or `https` URL of the Observe ingest listener (not a Sentry DSN). |
| `observe.project_id` | *(required)* | Observe project ID (e.g. `"1"`). |
| `observe.project_key_env` | *(required)* | Environment variable name holding the project's public ingestion key. Must be set and non-empty. |
| `observe.environment` | `""` | Optional environment tag (e.g. `prod`, `staging`). |
| `observe.release` | `""` | Optional release tag attached to emitted telemetry. |
| `observe.service` | `host` | Default `service` tag for host metrics and log/scrape entries that omit `service`. |
| `observe.server_id` | `os.Hostname()` | Host identifier promoted to Observe's `server_id` column. |
| `metrics.interval` | `10s` | Host metric collection cadence. Matches Observe's 10-second rollup bucket size. |
| `metrics.collectors` | `[cpu, memory, load, disk, network, host]` | Enabled host collectors. `scout` is always enabled and cannot be listed or disabled. |
| `metrics.disk.ignore_fs_types` | `[tmpfs, devtmpfs, overlay, squashfs]` | Filesystem types excluded from `host.disk.*` usage series. |
| `metrics.network.ignore_interfaces` | `[lo, veth*, docker*]` | Interface glob patterns excluded from `host.network.*` series. |
| `metrics.scrape` | `[]` | Optional Prometheus `/metrics` scrape targets. |
| `metrics.scrape[].name` | *(required)* | Unique target name (used as `target` attribute on `host.scout.scrape_errors`). |
| `metrics.scrape[].url` | *(required)* | Absolute `http` or `https` URL of the Prometheus `/metrics` endpoint. |
| `metrics.scrape[].service` | `observe.service` | Optional `service` tag override for scraped series. |
| `metrics.scrape[].interval` | `metrics.interval` | Optional per-target scrape interval (must be `>= 0`; `0` inherits `metrics.interval`). |
| `metrics.scrape[].allow` | *(required)* | Mandatory exact-name allowlist of Prometheus metrics to publish. Empty lists and `*` wildcards are rejected. |
| `metrics.scrape[].keep_labels` | `[]` | Explicit label allowlist; all other labels are dropped. Wildcards and reserved semantic attributes (`service`, `server_id`, `environment`, `release`) are rejected. |
| `logs.checkpoint_path` | `/var/lib/observe-scout/offsets.json` | Atomic JSON checkpoint file storing fingerprinted file offsets. Required when `logs.sources` is non-empty. |
| `logs.fingerprint_bytes` | `1024` | Number of opening bytes hashed with file size to identify a log file across rotations. |
| `logs.batch_size` | `100` | Maximum log records buffered before calling `sdk.Flush()` and checkpointing. |
| `logs.flush_interval` | `5s` | Maximum time a partial log batch waits before flushing and checkpointing. |
| `logs.backoff_initial` | `250ms` | Initial retry delay when log delivery pauses on backpressure or flush failure. |
| `logs.backoff_max` | `30s` | Maximum exponential backoff delay between log delivery retries (must be `>= logs.backoff_initial`). |
| `logs.sources` | `[]` | Optional log file tail sources. |
| `logs.sources[].name` | *(required)* | Unique source name (used as `source` attribute on `host.scout.sources_matched` and `host.scout.unreadable_files`). |
| `logs.sources[].paths` | *(required)* | Non-empty list of file paths or `filepath.Glob` patterns to tail. |
| `logs.sources[].service` | `observe.service` | Optional `service` tag override for log records from this source. |
| `logs.sources[].format` | `plain` | Parser format: `plain`, `json`, or `logfmt`. Unparseable lines fall back to `default_severity`. |
| `logs.sources[].default_severity` | `info` | Fallback severity: `trace`, `debug`, `info`, `warn`, `error`, or `fatal`. |
| `logs.sources[].multiline_start_pattern` | `""` | Optional Go regexp matching the first line of a multiline record (empty disables multiline joining). |
<!-- config-defaults:end -->

At least one of `metrics.collectors`, `metrics.scrape`, or `logs.sources` must be non-empty.

### Internal runtime bounds

These defaults are compiled constants in `scout/config` and `scout/collect/promscrape`:

<!-- runtime-bounds:start -->
| Constant | Default | Purpose |
| --- | --- | --- |
| `DefaultShutdownTimeout` | `10s` | Graceful drain budget on `SIGINT`/`SIGTERM` |
| `DefaultMaxLineBytes` | `65536` | Single log line cap (64 KiB); longer lines increment `host.scout.lines_dropped{reason="over_length"}` |
| `DefaultRescanInterval` | `5s` | Glob rescan cadence for newly created or rotated log files |
| `DefaultPollInterval` | `250ms` | Active file poll interval for appended lines |
| `DefaultMultilineFlushTimeout` | `500ms` | Wait before flushing a buffered multiline record when no new start line arrives |
| `DefaultMultilineMaxBytes` | `262144` | Maximum joined multiline record size (256 KiB) |
| `promscrape.DefaultTimeout` | `10s` | Per-request HTTP timeout for Prometheus scrapes |
| `promscrape.DefaultMaxBodyBytes` | `4194304` | Maximum Prometheus `/metrics` response body (4 MiB) |
| `promscrape.DefaultMaxSamples` | `1000` | Maximum surviving samples accepted per scrape |
<!-- runtime-bounds:end -->

### Example full configuration

<!-- example-config:start -->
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
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
      service: postgres
      interval: 30s
      allow:
        - pg_up
        - pg_stat_database_numbackends
        - pg_stat_database_xact_commit
        - pg_stat_database_xact_rollback
        - pg_stat_database_blks_hit
        - pg_stat_database_blks_read
        - pg_stat_database_deadlocks
        - pg_database_size_bytes
      keep_labels: [datname]

logs:
  checkpoint_path: /var/lib/observe-scout/offsets.json
  fingerprint_bytes: 1024
  batch_size: 100
  flush_interval: 5s
  backoff_initial: 250ms
  backoff_max: 30s
  sources:
    - name: nginx
      paths: [/var/log/nginx/*.log]
      service: nginx
      format: plain
      default_severity: info
```
<!-- example-config:end -->

---

## Operational contracts

Three deliberate design choices are visible to operators in production. They are documented here
once as the authoritative contract and cross-referenced from other docs.

### At-least-once delivery and duplicate window

Log delivery is **at-least-once**. `observe-scout` persists file offsets to `logs.checkpoint_path`
(via atomic temp-file write + rename) **only after `sdk.Flush()` succeeds** — never on enqueue.

**State machine and recovery guarantees:** `scout/publish.LogPublisher` tracks delivery durability
through explicit serialized states (`queued`, `flushing`, `retrying`, `delivered_save_pending`, and
terminal `closed`):

- **Ambiguous flush wait timeout vs. terminal delivery failure:** Each flush attempt is bounded by
  `publish.DefaultLogFlushTimeout` (`30s`). If the wait timeout or caller context expires while
  delivery is still ambiguous, `observe-scout` leaves the checkpoint untouched and keeps the batch
  in the active SDK client without resetting the client or duplicating records, then retries
  `Flush()` with exponential backoff (`logs.backoff_initial` to `logs.backoff_max`). If `Flush()`
  returns a terminal delivery error while the wait context is healthy (for example, the SDK
  exhausted `MaxAttempts` under `RequestTimeout` or HTTP `5xx`), `observe-scout` leaves the
  checkpoint untouched, replaces the underlying SDK client via `ResetClient` (so retained
  historical SDK failures cannot poison subsequent flushes), and replays the uncheckpointed batch
  from the start. Partial re-enqueue tracks the per-record progress cursor so mid-replay
  backpressure (`ErrQueueFull`) never duplicates already-accepted records.
- **Checkpoint save retry (`delivered_save_pending`):** Once `sdk.Flush()` returns `nil`, the
  delivered batch is cleared *before* `checkpoint.Store.Save()` writes `offsets.json`. If the disk
  write fails transiently, the publisher enters `delivered_save_pending` and retries `Save()` alone
  without re-enqueuing or re-flushing already-delivered logs.

**Duplicate window:** If `observe-scout` crashes, is `SIGKILL`ed, or loses power after the Observe
server accepts a batch but before the checkpoint rename completes on disk — or if an HTTP response
is lost after the server persisted the envelope and retries exhaust `RequestTimeout` — the recovery
replay (or next restart from the last committed checkpoint) replays at most one batch (up to
`logs.batch_size` records or `logs.flush_interval` worth of lines, whichever flushed the batch).
Expect occasional duplicate log lines across ambiguous timeouts and hard crashes; this is
intentional and matches Filebeat and Vector's durability tradeoff, avoiding silent agent-side data
loss (note that Observe's ingest HTTP `200` acknowledges in-memory ingest queue acceptance rather
than an fsync'd SQLite commit, so an abrupt server crash before the writer drains its queue can
still drop queued envelopes). See
[`docs/logs.md`](logs.md#example-3-ambiguous-timeout-with-possible-duplicate-delivery-and-safe-checkpointing)
for a step-by-step walkthrough of ambiguous timeouts, replay duplicates, and persisted log identity.

Partial lines at EOF are never shipped — lines are only framed and emitted on newline (`\n`).
File identity is keyed on the hash of the first `logs.fingerprint_bytes` plus file size (not inode
or path), so log rotation drains the old file to EOF and truncation resets the offset to zero.

### Metrics gap vs. logs pause

When the Observe server is unreachable or the SDK queue fills (`ErrQueueFull`), metrics and logs
behave asymmetrically by design:

- **Logs pause without advancing offsets.** On `ErrQueueFull` or flush failure, the tailer stops
  advancing the file offset and retries with exponential backoff (`logs.backoff_initial` to
  `logs.backoff_max`). The log file on disk *is* the buffer — no separate write-ahead log (WAL) or
  disk spool is needed. If a source file rotates or truncates while delivery is paused, scout
  increments `host.scout.lines_dropped{reason="rotated_while_paused"}`.
- **Metrics drop and gap.** Stale CPU or load readings from an outage have little operational
  value, and Observe's `absence` alert rule already detects a silent host. Dropping metric samples
  under backpressure keeps memory bounded and eliminates a WAL on every edge host.

### Log permissions (`adm`, RHEL-family, and `unreadable_files`)

`observe-scout` runs unprivileged as `observe-scout:observe-scout` under a hardened `systemd` unit
(`NoNewPrivileges=yes`, `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes`,
`ReadWritePaths=/var/lib/observe-scout`, `RestrictAddressFamilies=AF_INET AF_INET6`).

- **Debian / Ubuntu:** The package `preinstall.sh` adds `observe-scout` to the `adm` group when
  `adm` exists. That grants read access to most standard logs under `/var/log` (including
  `/var/log/syslog`, `/var/log/auth.log`, `/var/log/nginx/*.log`).
- **RHEL / Fedora / Rocky / Alma and custom log groups:** Distributions where `adm` does not exist
  or where application logs are owned by another group (such as `nginx`, `postgres`, or
  `systemd-journal`) are skipped silently during package install so the unit never fails to start
  on a missing group. Grant read access explicitly using a `systemd` drop-in or POSIX ACLs:

  ```sh
  sudo systemctl edit observe-scout
  ```

  ```ini
  [Service]
  SupplementaryGroups=nginx
  ```

  Or grant read-only ACLs on a specific directory without adding group membership:

  ```sh
  sudo setfacl -m u:observe-scout:rx /var/log/myapp
  sudo setfacl -m u:observe-scout:r  /var/log/myapp/*.log
  ```

- **`host.scout.unreadable_files` is the signal.** An unreadable log file does **not** crash
  `observe-scout` at startup (files and permissions legitimately change during deploys and
  rotations). Instead, scout logs a warning to stderr and sets
  `host.scout.unreadable_files{source="<name>"}` to the count of matched files it could not open.
  Alert on `host.scout.unreadable_files > 0` so permission regressions are caught immediately.

### Prometheus scrape allowlist and `--dry-run`

The `metrics.scrape` input lets a designated `observe-scout` instance bridge any Prometheus text
exposition (`0.0.4`) `/metrics` endpoint into Observe without adding per-service drivers to scout
or adding Prometheus remote-write to the Observe server.

- **`allow` is mandatory with no wildcard default.** A scrape target with an empty `allow` list or
  any `*` wildcard fails validation. Unfiltered exporters (`postgres_exporter`, `node_exporter`)
  emit hundreds to thousands of series and would blow through Observe's ~120 series/server budget.
- **`keep_labels` is an allowlist too.** Every Prometheus label not listed in `keep_labels` is
  dropped (omitting `keep_labels` drops all labels). Reserved semantic attributes (`service`,
  `server_id`, `environment`, `release`) cannot be placed in `keep_labels`.
- **Type mapping:** Prometheus gauges and untyped metrics map to Observe gauges; counters are
  converted to per-interval deltas via `collect/delta` (with reset detection); histograms and
  summaries publish `_sum` and `_count` as counters and ignore `_bucket` and `quantile` series in
  v1 (Observe computes quantiles from DDSketch on its own ingest path).
- **Deployment shape:** Scrape targets are *not* per-host fan-out. Configure a service exporter
  on one designated scout instance (usually on the service's own host scraping `127.0.0.1`), not in
  a fleet-wide config.
- **Discovery with `--dry-run`:** Before editing `observe-scout.yaml`, inspect an exporter and
  preview your `allow` and `keep_labels` filters without publishing anything:

  ```sh
  # Discover all metric names exposed by an exporter
  observe-scout scrape --url http://127.0.0.1:9187/metrics --dry-run

  # Preview exact series count with an allowlist and label filter
  observe-scout scrape \
    --url http://127.0.0.1:9187/metrics \
    --dry-run \
    --allow pg_up,pg_stat_database_numbackends,pg_database_size_bytes \
    --keep-labels datname \
    --json
  ```

  Watch the `prospective` count in the output and keep your total per-host series (30 base +
  scraped series) inside your server budget.

### Why journald is not supported

`observe-scout` reads log files only; it does **not** read from `systemd-journald`. There is no
pure-Go journald reader — `coreos/go-systemd/sdjournal` wraps `libsystemd` and requires CGO, and
Observe stays strictly `CGO_ENABLED=0` across all runtime binaries. For services whose logs only go
to journald today, either configure the service (or rsyslog/syslog-ng) to write a log file that
scout tails, or emit structured logs directly from Go services with
[`sdk/go/slogobserve`](../sdk/go/README.md#structured-logging-with-logslog).

---

## Self-observability (`host.scout.*`)

The `scout` collector is **always enabled** and cannot be disabled in `metrics.collectors`. It
publishes ten series so silent misconfiguration, permission errors, and delivery stalls are visible
in Observe:

| Series | Type | Attributes / Unit | Normal | Abnormal value means |
| --- | --- | --- | --- | --- |
| `host.scout.sources_matched` | gauge | `source` | `>= 1` per configured source | `0` means the glob matches no files (typo, wrong directory, or app not writing yet). Also logs a warning to stderr every rescan. |
| `host.scout.unreadable_files` | gauge | `source` | `0` | `> 0` means files matched the glob but `open()` failed (permissions). Grant group membership (`adm` or `SupplementaryGroups`) or ACLs. |
| `host.scout.collector_errors` | counter | `collector` | `0` | `> 0` means a host collector (`cpu`, `memory`, `load`, `disk`, `network`, `host`) returned an error or panicked (isolated per collector; other collectors keep running). |
| `host.scout.counter_resets` | counter | — | `0` (rarely `> 0` on reboot/NIC replug) | Frequent increases indicate a flapping interface, container churn, or exporter restarts causing monotonic counter resets (reset samples are dropped rather than spiking). |
| `host.scout.logs_shipped` | counter | — | `> 0` when logs are active | `0` while files are growing indicates a parsing/newline issue or paused delivery; cross-check `flush_failures` and `queue_depth`. |
| `host.scout.lines_dropped` | counter | `reason` (`over_length`, `validation`, `rotated_while_paused`) | `0` | `over_length`: line exceeded 64 KiB cap; `validation`: record rejected by SDK validation; `rotated_while_paused`: file rotated/truncated while delivery was paused under backpressure. |
| `host.scout.queue_depth` | gauge | — | `0` or low steady value | Sustained growth indicates the Observe server is slow, rate-limiting (`429`), or unreachable. |
| `host.scout.scrape_errors` | counter | `target` | `0` | `> 0` means a Prometheus scrape target failed (connection refused, non-200, timeout, body > 4 MiB, or > 1000 surviving samples). |
| `host.scout.flush_failures` | counter | — | `0` | `> 0` means `sdk.Flush()` failed for a log batch; offsets are paused and retrying with backoff. Check server reachability, project key, and journald logs. |
| `host.scout.uptime_seconds` | gauge (`second`) | — | Monotonically increasing | Frequent resets to near `0` indicate crash-looping (`systemctl status observe-scout` / `journalctl -u observe-scout`). Ideal target for a dead-man `absence` alert. |

### Local inspection when Observe is unreachable

When the host cannot reach Observe (or during initial setup), run `observe-scout health --json`
locally **as the `observe-scout` user** (running as `root` masks log file permission failures). It
evaluates the configured host collectors and log source globs without contacting the Observe server
and prints the same `ScoutHealthSnapshot` fields:

```sh
sudo -u observe-scout sh -c 'set -a; . /etc/observe-scout/observe-scout.env; set +a; observe-scout health --config /etc/observe-scout/observe-scout.yaml --json'
```

---

## Suggested alert rules

Add these rules under `alerts.rules` in your Observe server's `observe.yaml` (replace `project: host`
with your host project's slug):

<!-- example-alerts:start -->
```yaml
alerts:
  eval_interval: 15s
  notifier:
    type: vox
    mode: webhook
    webhook_url_env: DISCORD_WEBHOOK_URL
  rules:
    # Dead-man switch: add one absence rule per expected host (the absence
    # evaluator checks total samples across all matching series, so filter by
    # server_id to alert when an individual host stops reporting).
    - id: host-scout-absent-node-1
      type: absence
      severity: critical
      project: host
      metric: host.scout.uptime_seconds
      where:
        server_id: node-1
      for: 2m
      repeat_interval: 30m
      notify_resolved: true

    # Silent glob mismatch: configured log source matches zero files.
    - id: host-scout-sources-unmatched
      type: metric_threshold
      severity: warning
      project: host
      metric: host.scout.sources_matched
      agg: min
      window: 5m
      group_by: [server_id]
      op: "=="
      threshold: 0
      for: 5m
      repeat_interval: 1h
      notify_resolved: true

    # Permission regression: matched log files cannot be opened by observe-scout.
    - id: host-scout-unreadable-files
      type: metric_threshold
      severity: warning
      project: host
      metric: host.scout.unreadable_files
      agg: max
      window: 5m
      group_by: [server_id]
      op: ">"
      threshold: 0
      for: 2m
      repeat_interval: 1h
      notify_resolved: true

    # Delivery stall: log batches are failing to flush to Observe.
    - id: host-scout-flush-failures
      type: metric_threshold
      severity: critical
      project: host
      metric: host.scout.flush_failures
      agg: sum
      window: 5m
      group_by: [server_id]
      op: ">"
      threshold: 0
      for: 2m
      repeat_interval: 30m
      notify_resolved: true

    # Collector or scrape errors on any host.
    - id: host-scout-collector-errors
      type: metric_threshold
      severity: warning
      project: host
      metric: host.scout.collector_errors
      agg: sum
      window: 5m
      group_by: [server_id]
      op: ">"
      threshold: 0
      for: 2m
      repeat_interval: 1h
      notify_resolved: true
```
<!-- example-alerts:end -->

Test any rule without waiting for it to fire using `observe alerts test <rule_id>`.

---

## Troubleshooting

### 0. Confirm startup finished

Once configuration is loaded, collectors are built and clients are connected, `observe-scout run`
writes one line to stderr (the journal, under systemd) and is otherwise quiet while healthy:

```
observe-scout running: endpoint=https://observe.internal:8080 project=2 collectors=6 interval=10s
```

Its absence means startup has not finished: the agent is still loading configuration, building
collectors, or constructing clients, or it failed before reaching that point. Check for an earlier
`warning:` or error line, and `systemctl status observe-scout`. The project key is read from the
environment and is never printed.

### 1. Scout is running, but I see no data

Work through this checklist in order:

1. **Check `host.scout.sources_matched` (or run `observe-scout health --json` locally).**
   - If you are missing *logs* while host metrics arrive:
     ```sh
     observe metrics query host.scout.sources_matched --project <slug> --agg min --since 15m --json
     ```
     A value of `0` means your `logs.sources[].paths` glob matches no files.
   - If *nothing* arrives in Observe at all, run the local health check on the host as
     `observe-scout` (not `root`, so permission failures are not masked):
     ```sh
     sudo -u observe-scout sh -c 'set -a; . /etc/observe-scout/observe-scout.env; set +a; observe-scout health --config /etc/observe-scout/observe-scout.yaml --json'
     ```
2. **Check `host.scout.unreadable_files`.**
   - In `observe-scout health --json` (or `observe metrics query host.scout.unreadable_files`), any
     value `> 0` means the glob matched files that `observe-scout` cannot open. Verify group
     membership (`id observe-scout`) and file permissions (`namei -l /path/to/file.log`), then add
     a `SupplementaryGroups=` drop-in or ACL (see [Log permissions](#log-permissions-adm-rhel-family-and-unreadable_files)).
3. **Check `journalctl` for startup, config, or delivery errors.**
   ```sh
   sudo journalctl -u observe-scout -n 100 --no-pager
   ```
   Look for `ExecStartPre` validation failures, HTTP `401`/`403` (bad project key), HTTP `404`
   (wrong `project_id` or `endpoint`), HTTP `429` (rate limit), or TLS/DNS errors.
4. **Verify the project key environment variable is set and matches the server.**
   - Confirm `/etc/observe-scout/observe-scout.env` exists, is mode `0600`, is owned by
     `observe-scout:observe-scout`, and defines the exact variable named in
     `observe.project_key_env` (default `OBSERVE_SCOUT_PROJECT_KEY`) with no surrounding quotes or
     trailing spaces.
   - Confirm its value matches one of `public_keys_env` for `observe.project_id` in the server's
     `observe.yaml` (not `OBSERVE_QUERY_TOKEN`).
5. **Verify config validity and network reachability from the host.**
   ```sh
   sudo sh -c 'set -a; . /etc/observe-scout/observe-scout.env; set +a; observe-scout validate --config /etc/observe-scout/observe-scout.yaml --json'
   ```
   Confirm `observe.endpoint` points at the Observe **ingest** listener (`:8080`, or your HTTPS
   reverse proxy) and is reachable from the host (`curl -sS -o /dev/null -w '%{http_code}\n' <endpoint>/api/<project_id>/envelope/` should return `401`/`405`, not connection refused or timeout).

### 2. Other common issues

| Symptom | Cause and fix |
| --- | --- |
| `metrics.scrape[0].allow (...) must not be empty` | `allow` is mandatory with no wildcard default. Run `observe-scout scrape --url <url> --dry-run` to list available metric names, then add only the series you need. |
| `metrics.collectors: "scout" self-observability collector is always enabled` | Remove `scout` (and any `!scout`/`-scout`) from `metrics.collectors`. Self-observability is always on. |
| `logs.checkpoint_path directory "..." is not writable` | Under `systemd`, `ProtectSystem=strict` makes the filesystem read-only outside `ReadWritePaths=/var/lib/observe-scout`. Keep `checkpoint_path` under `/var/lib/observe-scout/` or add a drop-in with `ReadWritePaths=`. |
| Duplicate log lines after a hard reboot or crash | Expected under the [at-least-once delivery contract](#at-least-once-delivery-and-duplicate-window). |
| Metric gaps after a server outage while logs caught up | Expected under the [metrics gap vs. logs pause contract](#metrics-gap-vs-logs-pause). |
| Missing tail of a log file until next write | Expected: partial lines without a trailing newline (`\n`) are buffered until the line completes so mid-write records are never shipped. |
| High series count / silently dropped series | Check `observe metrics names --project <slug>` for churning `veth*` interfaces or container mounts, and add patterns to `metrics.network.ignore_interfaces` or `metrics.disk.ignore_fs_types`. |
