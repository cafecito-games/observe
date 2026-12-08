# `observe-scout` — Linux Host Telemetry Agent

**Status:** Design approved, not yet implemented
**Date:** 2026-12-07
**Runtime:** Go 1.26 (`CGO_ENABLED=0`), single static binary
**Module:** `github.com/cafecito-games/observe/scout` (nested, independently versioned)

---

## 1. Purpose

`observe-scout` is a resident collector installed on a Linux host. It publishes host metrics
(CPU, memory, load, disk, network, uptime) and tails log files, delivering both to an Observe
server over the Sentry envelope protocol using `sdk/go`.

Observe already supports one-shot pushes through `observe send metric|log`, which is pitched for
shell and cron use. What is missing is a long-lived process that samples continuously and survives
restarts. Scout fills exactly that gap and nothing more.

### Goals

- Cover a Linux box with ~25–35 well-chosen series, inside the ~100–130 series/server budget that
  `SPEC.md` sizes the $5/mo VM around.
- Tail log files with correct rotation handling and at-least-once delivery.
- Bridge the existing Prometheus exporter ecosystem into Observe by scraping `/metrics` endpoints
  and translating them, so services like Postgres and Redis are reachable without per-service code.
- Install and upgrade as a native package with a hardened `systemd` unit.
- Stay pure Go, `CGO_ENABLED=0`, consistent with every other runtime component.

### Non-Goals

- **A plugin system or an extension API.** Scout must never grow toward Telegraf. The line is not
  "only the host" — first-party collectors behind the `Sink` seam are fine, and the Prometheus
  scrape input is precisely how breadth arrives without an input catalog. What scout must not grow
  is a third-party extension interface, or N collectors where one bounded translator suffices.
- **Service-specific drivers.** No database, cache, or broker client libraries. Measured: `pgx/v5`
  with `pgxpool` is 9.1 MB stripped and 6 modules on its own — larger than the whole scout binary —
  so bundling it would roughly double what ships to every host to serve a capability one host needs.
  Service metrics arrive through the scrape input instead.
- **journald reading.** There is no pure-Go journald reader — `coreos/go-systemd`'s `sdjournal`
  wraps `libsystemd` and requires CGO, and the binary journal format is not worth parsing by hand.
  Services that need journald either log to files or use `slogobserve` directly.
- **Windows and macOS.** Linux only. The collectors read `/proc` semantics.
- **Process-level metrics.** Per-process series are unbounded in cardinality.

### Naming

The binary is `observe-scout`; the module directory is `scout/`. "Agent" is deliberately avoided
because this repository already uses that word for coding agents (`AGENTS.md`, `skills/`,
"Agent-friendly"), and overloading it would make every future doc sentence ambiguous. The bare name
`scout` is not used for the binary, since `/usr/bin/scout` is generic enough to collide on a shared
host.

---

## 2. Comparison With Existing Agents

| Agent | Lang | Collects | Transport | Log offset identity | On send failure |
|---|---|---|---|---|---|
| `node_exporter` | Go | metrics only (~379) | pull `/metrics` | n/a | n/a — stateless |
| Promtail (EOL 2026-03-02) | Go | logs only | push → Loki | path | retry then discard |
| Grafana Alloy | Go | metrics, logs, traces | push, many | fingerprint/inode | buffered, WAL |
| Filebeat | Go | logs only | push → Elasticsearch | inode+device, or fingerprint | registry + disk queue |
| Vector | Rust | everything | push, many | fingerprint | memory or disk buffer |
| Telegraf | Go | metrics (~193) | push, many | n/a | per-output buffer |
| Netdata | C | metrics (~1833) | own store + UI | n/a | own database |
| OTel Collector (contrib) | Go | hostmetrics + filelog | push OTLP | fingerprint | queue + retry |
| **scout** | Go | ~30 metrics + files + scraped exporters | push → Sentry envelope | **fingerprint + size** | metrics drop, logs pause |

**Why build rather than reuse.** Every agent above is more capable than scout. None of them can
speak to Observe without a translation layer, and a Sentry-envelope bridge would be more code than
the collectors themselves — Observe is push-based and `SPEC.md` rules out Prometheus remote-write
and OTLP. Pointing `node_exporter` at Observe also fights the storage budget directly: it emits
several hundred to over a thousand series per host against a budget sized for ~120.

The payoff is protocol fit and fleet coherence — one version, one config idiom, one install story as
the server — not feature parity.

Crucially, reuse and build are not exclusive here. The scrape input (§4) makes scout a translator in
front of the existing exporter ecosystem, so `node_exporter`, `postgres_exporter`, and the rest stay
available to anyone who wants them. Scout owns the host and the log files; everything else is
borrowed and filtered.

**What the field validates.** Nobody spools log *content* for file sources; they all persist only
offsets, because the file on disk is already the buffer. Vector exposes our exact metrics-vs-logs
split as `when_full: block` versus `drop_newest`. Promtail's "retry then discard" is our metrics
path.

---

## 3. Module Layout

A nested module mirroring `sdk/go`'s conventions, tagged `scout/vX.Y.Z`.

```
scout/
  go.mod                   github.com/cafecito-games/observe/scout
  cmd/observe-scout/       thin main: flags, signals, exit codes
  config/                  YAML load + fail-closed validate, env-referenced secrets
  collect/                 Collector interface + cpu, memory, load, disk, network, host
  collect/promscrape/      Prometheus text-format parser and scrape Collector
  collect/delta/           monotonic-counter delta and reset detection
  tail/                    file tailer: fingerprinting, rotation, multiline, severity parse
  tail/checkpoint/         offset persistence, atomic tmp+rename
  publish/                 sdk/go adapter: naming, tagging, unit constants
```

`collect` depends only on gopsutil; `tail` only on the filesystem; `publish` is the only package
that knows the SDK exists. Neither `collect` nor `tail` imports the SDK, so both are testable with a
fake sink and no network.

### Dependencies

Measured for `GOOS=linux CGO_ENABLED=0` — 8 modules total:

`sdk/go`, `shirou/gopsutil/v4`, `spf13/cobra`, `spf13/pflag`, `tklauser/go-sysconf`,
`tklauser/numcpus`, `golang.org/x/sys`, `gopkg.in/yaml.v3`.

Binary size with `-trimpath -ldflags="-s -w"`: **6.7 MB**, against 15.0 MB for the full `observe`
binary. The separate binary keeps the server, TUI, and S3 archiver off edge hosts.

`gopsutil` is chosen over `prometheus/procfs` because procfs requires more code for the same result,
is Linux-only, and its own documentation warns the API may break backwards-incompatibly without
notice. gopsutil implements all platform work without CGO.

**No `sdk/go` changes are required.** `RecordGauge`, `RecordCounter`, `Log`, `Flush`, `Stats`, and
`Shutdown` already exist, so shipping scout does not require tagging an SDK release first. This
matters because `AGENTS.md` forbids `go.work` and parent-to-child `replace` directives, making scout
strictly a consumer of released SDK versions.

---

## 4. Collection

### The two interfaces that carry the design

```go
type Collector interface {
	Name() string
	Collect(ctx context.Context, sink Sink) error
}

type Sink interface {
	Gauge(name string, value float64, unit string, attributes map[string]string)
	Counter(name string, delta int64, attributes map[string]string)
}
```

`Sink` is the seam. Tests pass a recording sink and assert on exact series; production passes the
`publish` adapter. Collectors never see a `*sdk.Client`.

### Series

| Area | Series |
|---|---|
| CPU | `host.cpu.utilization` (gauge, percent), attribute `mode`: user/system/iowait/steal |
| Memory | `host.memory.used_bytes`, `.available_bytes`, `.utilization`, swap equivalents |
| Load | `host.load.1m`, `.5m`, `.15m`, plus per-core normalized |
| Disk | `host.disk.used_bytes`, `.utilization` by `mountpoint`; `.io.read_bytes`, `.io.write_bytes` counters by `device` |
| Network | `host.network.rx_bytes`, `.tx_bytes`, `.errors`, `.drops` counters by `interface` |
| Host | `host.uptime_seconds`, `host.fd.used`, `host.process.count` (aggregate counts only) |
| Self | `host.scout.*` — see §7 |

Names are prefixed `host.*` rather than `scout.*` because the prefix should describe *what is
measured*, not *what measured it*; `host.cpu.utilization` stays meaningful if collection ever moves.
Scout's own health nests under `host.scout.*` so a single `host.*` filter still catches everything
it publishes.

`steal` is called out explicitly: on cheap shared VMs it is the metric that distinguishes a noisy
neighbour from an application regression.

`server_id` is the hostname (config-overridable), `service` defaults to `host`, and
`environment`/`release` come from config. Dimensions travel as per-sample attributes.

### Counters are deltas

`internal/storage/store_test.go` sends counter values 15 then 45 and asserts `sum == 60` and
`rate == 6/s`. Observe counters are **deltas, summed per bucket**. `/proc/net/dev` and
`/proc/diskstats` are monotonic, so `collect/delta` has exactly one job:

```go
// Delta returns the increase since the last sample. ok is false on the first
// sample and on reset (current < previous), in which case the caller publishes
// nothing and increments host.scout.counter_resets.
func (t *Tracker) Delta(key string, current float64) (delta float64, ok bool)
```

Dropping the sample on reset — rather than publishing the absolute value, or a negative — is what
keeps a reboot or a NIC replug from drawing a terabyte spike across the network graph. This is the
single easiest thing to get wrong in a host agent, and it produces graphs that look plausible but
are garbage.

### Cardinality control

`metrics.network.ignore_interfaces` and `metrics.disk.ignore_fs_types` are not cosmetic. On a host
running Docker, `veth*` interfaces appear and disappear constantly; each one is a series that never
repeats. Unbounded churn is the one way a 30-series agent becomes a 3,000-series one.
`max_series_per_project` defaults to 50,000 and drops silently beyond the cap.

### Failure isolation

The run loop calls each collector with its own recovered panic boundary, its own timeout, and its
own error counter published as `host.scout.collector_errors{collector}`. A host with an unreadable
NFS mount still reports CPU.

### Prometheus scrape input

A `Collector` that fetches Prometheus text-format `/metrics` endpoints and republishes them as
Observe metrics. This is how service metrics — Postgres, Redis, nginx, or any first-party service
already exposing `/metrics` — reach Observe, without scout holding a single service driver.

```yaml
metrics:
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
      service: postgres
      interval: 30s
      allow:                                  # REQUIRED; no implicit "scrape everything"
        - pg_up
        - pg_stat_database_numbackends
        - pg_stat_database_xact_commit
        - pg_stat_database_xact_rollback
        - pg_stat_database_blks_hit
        - pg_stat_database_blks_read
        - pg_stat_database_deadlocks
        - pg_database_size_bytes
        - pg_stat_replication_lag_bytes
      keep_labels: [datname, state]           # all other labels are dropped
```

**Design properties that make this a bounded feature rather than a plugin slope:**

- **One translator, not N collectors.** Every current and future exporter is covered by the same
  ~150 lines. Prometheus text format is parseable with stdlib alone — **zero new dependencies.**
- **It reuses `collect/delta` unchanged.** Prometheus counters are monotonic and Observe counters
  are deltas — the identical problem the network and disk collectors already solve. Reset detection
  comes free from a package the design already has.
- **`allow` is mandatory and has no wildcard default.** A config with a `scrape` entry and no
  `allow` list fails validation. This is load-bearing, not hygiene: `postgres_exporter`'s own
  tracker carries "pg_stat_statement metrics have unreasonable cardinality" (#549), and unfiltered
  exporters emit several hundred to over a thousand series — the same budget violation that rules
  out pointing `node_exporter` at Observe directly.
- **`keep_labels` is an allowlist too.** Exporter labels are the other unbounded axis; dropping all
  but the named ones prevents per-query or per-connection label churn.

**Type mapping.** Gauge → gauge. Counter → delta via `collect/delta`. Untyped → gauge. Histogram
and summary: publish `_sum` and `_count` as counters and **ignore buckets and quantiles** in v1 —
Observe computes quantiles from DDSketch on its own ingest path, so pre-bucketed Prometheus
histograms have no faithful target. This costs almost nothing for the exporters that matter, since
`postgres_exporter` and friends emit nearly all gauges and counters.

**Deployment shape.** Scrape targets are *not* per-host fan-out. Host metrics are inherently one
instance per box; a service exporter needs exactly one scraper anywhere with network reach. Scrape
config therefore belongs to a single designated scout instance (typically the one on the service's
own host, scraping `127.0.0.1`), never to the default per-host config shipped by the package.

**Relationship to `SPEC.md`.** This does not reopen the "no Prometheus remote-write, no OTLP"
non-goal. Scout pulls and translates at the edge; the server's ingest path is untouched and still
speaks only Sentry envelopes. The entire Prometheus exporter ecosystem becomes usable with Observe
without the server learning a second protocol.

---

## 5. Log Tailing

### Offset identity: content fingerprint

Checkpoints are keyed on a hash of the file's first `fingerprint_bytes` (default 1024) plus its
size — **not** on `(dev, inode)` and not on path.

This follows three independent projects converging on the same answer. Elastic documents
inode-keying as a defect: when an inode is recycled to a new file, the agent assumes it is the same
file and resumes at the old offset, silently skipping lines. Filebeat shipped fingerprint mode to
escape inode dependence; Vector and Alloy fingerprint as well. Promtail's path-keying is worse
still, since rotation makes `app.log` a different file under the same key. Fingerprinting resolves
rotation, rename, and inode reuse correctly, and the one failure mode — two files with identical
opening bytes — is disambiguated by size.

### Reader behaviour

- A **partial line at EOF is never shipped**; the writer may be mid-write. Lines ship only on
  newline.
- Rotation is detected by fingerprint change. The old handle is drained to EOF before switching.
- Truncation (size < stored offset) resets the offset to zero.
- `format` is `plain`, `json`, or `logfmt`; unparsed records fall back to `default_severity`.
- Optional multiline joining by start-pattern.

### Durability: checkpoint after flush

The checkpoint is written **only after `sdk.Flush()` succeeds**, not after enqueue. This makes logs
genuinely at-least-once: if scout dies between delivery and checkpoint, lines replay as duplicates
on restart — the same tradeoff Filebeat and Vector make. Checkpointing on enqueue would instead
create a silent, unbounded loss window covering every record the SDK accepted but had not
delivered.

### Backpressure

On `ErrQueueFull` the tailer **pauses and does not advance the offset**, retrying with backoff. The
source file is the buffer, so no spool is needed — this is Vector's `when_full: block` applied to
logs. Metrics take the opposite path (`drop_newest`): dropped on queue-full, gaps expected, because
a stale CPU reading has little value and `internal/alerts`' absence rule already detects a silent
host.

That asymmetry — offsets on disk, metrics may gap — is the single largest simplification in the
design. It removes a write-ahead log from every host.

---

## 6. Data Flow

```
ticker (metrics.interval, default 10s)
  └─ for each Collector — panic-isolated, per-collector timeout
       └─ Sink → publish.Adapter → sdk.Client.RecordGauge / RecordCounter
                                      └─ SDK queue → batch → POST envelope

tail.Watcher (rescan for new glob matches)
  └─ per-source reader goroutine
       ├─ read to newline (partial line at EOF never shipped)
       ├─ multiline join → severity/timestamp parse
       ├─ publish.Adapter → sdk.Client.Log
       │    └─ ErrQueueFull → pause, do not advance offset, retry with backoff
       └─ sdk.Flush() → on success, checkpoint (atomic tmp+rename)
```

`metrics.interval` defaults to 10s because the server rolls metrics up in 10-second buckets.
Sampling faster is averaged away into the same row, costing CPU and envelope volume for no
additional resolution.

---

## 7. Self-Observability

A misconfigured agent that silently collects nothing is the dominant operational failure mode for
this category — the Alloy migration guides warn about it explicitly. Since scout runs unprivileged,
unreadable log files are a live risk. Both conditions are therefore observable:

| Series | Meaning |
|---|---|
| `host.scout.sources_matched{source}` | Files matched per source. **Zero logs a warning to stderr every scan.** |
| `host.scout.unreadable_files` | Glob matched but open failed (permissions) |
| `host.scout.collector_errors{collector}` | Per-collector failures |
| `host.scout.counter_resets` | Monotonic counter resets observed |
| `host.scout.logs_shipped` | Log records delivered |
| `host.scout.lines_dropped` | Log records dropped |
| `host.scout.queue_depth` | From `sdk.Stats()` |

Zero glob matches is a warning, not a fatal error — log files legitimately appear after boot.

---

## 8. Configuration

Secrets are never inlined, matching `observe.yaml`'s `*_env` convention.

```yaml
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
  environment: prod
  service: host                                 # server_id defaults to os.Hostname()

metrics:
  interval: 10s
  collectors: [cpu, memory, load, disk, network, host]
  disk:    { ignore_fs_types: [tmpfs, devtmpfs, overlay, squashfs] }
  network: { ignore_interfaces: [lo, "veth*", "docker*"] }

logs:
  checkpoint_path: /var/lib/observe-scout/offsets.json
  fingerprint_bytes: 1024
  sources:
    - name: nginx
      paths: [/var/log/nginx/*.log]
      service: nginx
      format: plain                             # plain | json | logfmt
      default_severity: info
```

`sdk/go`'s `Config` takes explicit `Endpoint`, `ProjectID`, and `ProjectKey` — it has no DSN
parsing, and the DSN parser in `cmd/observe/send_cmd.go` lives in the root module and is unreachable
from a nested module. Scout therefore uses the three explicit fields rather than reimplementing DSN
parsing.

Configuration is validated fail-closed at startup; an invalid config exits non-zero with the error
on stderr, matching `internal/config`.

### CLI

Cobra, for consistency with the main CLI's conventions:

- `observe-scout run` — the daemon
- `observe-scout validate` — fail-closed check, exits non-zero; for CI and the setup skill
- `observe-scout version`

All commands support `--json`, with strict stdout/stderr separation.

---

## 9. Packaging and Deployment

Add an `nfpms` block to `.goreleaser.yaml` producing `deb` and `rpm` packages that ship the binary,
a default config, the `systemd` unit, and a service user. Upgrades become a package upgrade, which
is the operation performed most often over a fleet's life.

```ini
[Service]
User=observe-scout
SupplementaryGroups=adm                 # Debian/Ubuntu: read /var/log
EnvironmentFile=/etc/observe-scout/observe-scout.env    # mode 0600, holds the project key
ExecStart=/usr/bin/observe-scout run --config /etc/observe-scout/observe-scout.yaml
Restart=always
RestartSec=5s
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=/var/lib/observe-scout
RestrictAddressFamilies=AF_INET AF_INET6
```

Scout runs unprivileged, with `adm` covering most of `/var/log` on Debian and Ubuntu. Any path
requiring root is a documented opt-in, surfaced through `host.scout.unreadable_files` rather than
left to guesswork.

A sibling agent skill alongside `skills/setup-observe` covers host installation, matching the
existing onboarding pattern.

---

## 10. Testing

| Target | Method |
|---|---|
| `collect/*` | `HOST_PROC` / `HOST_SYS` fixture trees in `testdata`, including a high-`steal` fixture |
| `collect/delta` | Table-driven: first sample, normal, reset, wrap, missing key |
| `tail` | Temp-dir scenarios: append, rotate+recreate, truncate, rename, partial line at EOF, unreadable file, fingerprint collision |
| `tail/checkpoint` | Atomic replace, corrupt file recovery, unknown-key pruning |
| `collect/promscrape` | Golden parse of captured `postgres_exporter` and `node_exporter` output; allowlist and label filtering; counter delta reuse; malformed input; histogram and summary skipping |
| `publish` | Recording sink; assert exact names, units, attributes |
| End to end | `task scout:integration`, mirroring `internal/sdkintegration`: real binary, live server, read back through the Query API |

gopsutil honours `HOST_PROC` and `HOST_SYS` (`internal/common/common.go:397`), so collectors are
tested against checked-in `/proc` fixture trees as real golden tests — no mocking of gopsutil, and
an AWS-style `steal` reading is testable on macOS.

**Repo-specific constraint:** `scout/` is a publishable module, so `testdata` ships inside the
module zip. `/proc` fixtures must stay lean, and must never be tracked in Git LFS — LFS pointers
inside a module zip break `go.sum` verification on `proxy.golang.org`.

### Task lanes

`task scout:build`, `scout:test`, `scout:test:race`, `scout:vet`, `scout:lint`,
`scout:header:check`, `scout:tidy:check`, `scout:integration` — all with `GOWORK=off`, mirroring the
existing `sdk:*` lanes, and wired into `task ci`.

---

## 11. Open Questions

None blocking. Deferred by decision, not by uncertainty:

- journald support — blocked on a pure-Go reader existing; a supervised `journalctl -o json` child
  process is the fallback if demand justifies it.
- A declarative SQL collector as a sibling module (`scoutsql/` → `observe-scout-sql`), importing
  scout's `collect`, `publish`, and `config` as a library so `pgx` stays isolated from the per-host
  binary. This would trade breadth for curation: ~20 hand-chosen Postgres series and no foreign
  process, against owning the SQL and the metric mapping permanently. Build it only if filtering
  `postgres_exporter` proves insufficient or the extra process proves unacceptable — not before.
- Prometheus histogram and summary buckets, if a scraped exporter ever emits something whose
  distribution matters and cannot be re-derived from Observe's own DDSketch path.
