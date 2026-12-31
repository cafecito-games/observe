# Observe — Minimal Sentry-Compatible Observability Stack Specification

**Status:** Implemented v1.0  
**Runtime:** Go 1.26 (`CGO_ENABLED=0`), single static binary  
**Module:** `github.com/cafecito-games/observe`

---

## 1. Purpose & Design Goals

Observe is a minimal, cheap-to-run, single-binary observability server, CLI, and TUI that speaks the Sentry ingestion protocol natively. It replaces hosted Sentry fees and heavy self-hosted dependencies (Kafka, ClickHouse, Snuba, Relay, Redis, ZooKeeper) while preserving standard Sentry SDK instrumentation across Go backends, native/Godot clients, and browser frontends.

### Goals
- **Drop-in Sentry SDK compatibility** for modern Sentry SDKs (`sentry-go`, `sentry-go/zap`, `sentry-go/http`, `sentry-native` / `sentry-godot`, and `@sentry/react` / browser SDKs).
- **Logs and metrics as first-class workloads**, optimized for real-time servers (e.g. 20 Hz game-server tick loops and 1 Hz samplers producing `p50`/`p95`/`p99` latency distributions, gauges, counters, and full-text searchable structured logs).
- **Zero external runtime dependencies**: single `CGO_ENABLED=0` Go binary backed by daily-partitioned pure-Go SQLite (`modernc.org/sqlite`), with optional cold archival to S3-compatible object storage.
- **Low infrastructure footprint**: runs comfortably on a single `$5/mo` 1 GB RAM VM (or `$12/mo` 2 GB RAM VM, or a local home server), strictly isolated from production application databases.
- **CLI + TUI first (no custom Web UI):** Cobra CLI with universal `--json`, strict `stdout`/`stderr` separation, `observe send` for smoke testing and demos, and `observe describe --json` schema introspection, paired with a pure-Go interactive TUI (`observe tui` / `observe top`) featuring high-resolution Unicode Braille charts and live log tailing.
- **Grafana-ready without building a frontend:** Built-in Prometheus (`/prom/api/v1/*`) and Loki (`/loki/api/v1/*`) compatible read endpoints let you point Grafana at Observe anytime over a private network without maintaining a custom web app.
- **Discord alerting via `vox`**: declarative metric-threshold, log-rate, new-issue, absence (dead-man), percent-change, and seasonal-baseline alert rules delivered in-process over Discord's REST API through the `github.com/cafecito-games/vox` client library, so alerting needs no external binary and works in the distroless container image.
- **Privacy by default**: strip client IP addresses on ingest (`strip_ip: true`) before persistence.

### Non-Goals (v1)
- Web UI / browser frontend (replaced by CLI + interactive TUI + optional Grafana Prometheus/Loki adapters).
- Multi-tenant SaaS, RBAC, or per-user OAuth/SSO.
- Horizontal clustering or high availability (deliberate single-instance simplicity).
- Server-side minidump symbolication or JavaScript source-map unminification (raw minidumps and stacktraces are stored intact and downloadable via CLI/TUI for offline symbolication).
- Session Replay (`replay_event`) or continuous profiling (`profile`).
- Server-side Prometheus remote-write or OpenTelemetry OTLP ingestion (the server ingest path speaks only the Sentry envelope protocol; optional edge-side Prometheus `/metrics` scraping and translation lives in `observe-scout` — see §2.3).

---

## 2. Supported SDK Producers & Workload Sizing

### 2.1 Producer Compatibility Matrix

| Producer | SDK | Sentry Item Types Emitted | Notes |
|---|---|---|---|
| Real-time / game servers | `sentry-go`, `sentry-go/zap` | `trace_metric`, `log`, `event`, `transaction`, `client_report` | Tags: `service`, `server_id`, `environment`, `release`. Primary high-frequency workload. |
| HTTP / API backends | `sentry-go`, `sentry-go/zap`, `sentry-go/http` | `trace_metric`, `log`, `event`, `transaction`, `client_report` | Panic recovery, worker metrics, route tracing. |
| Native / Godot clients | `sentry-native` / `sentry-godot` | `event`, `attachment`, `feedback` / `user_report`, `session`, `client_report` | Attaches JSON diagnostics and crashpad/breakpad `event.minidump`; user bug feedback; IP stripping enabled. |
| Browser apps | `@sentry/react` / `@sentry/browser` | `event`, `client_report` | Browser CORS preflight + `?sentry_key=` query auth; IP stripping enabled. |

> **Go SDK Logging Note:** In `sentry-go v0.46+`, `sentryzap.NewSentryCore` uses `sentry.NewLogger(ctx)`, which returns a no-op logger unless `EnableLogs: true` is set in `sentry.ClientOptions`.

### 2.2 Estimated Ingestion Volume & Storage Budget

For a 20 Hz real-time game server + 1 Hz metrics sampler:
- **Raw metric samples:** ~150–250 raw samples/s (~100–130 distinct active series).
- **After 10-second rollup aggregation (stored in SQLite):**
  - ~120 series × 1 row / 10 s = **12 rows/s** (~1.04M rows/day per server).
  - Row size (~90 bytes for counters/gauges, ~220 bytes for distributions with DDSketch) → **~140–220 MB/day** uncompressed in SQLite (~30–60 MB/day `zstd`-compressed for cold archive).
  - With 1-minute rollups built on daily seal, multi-week queries scan **120 × 1,440 = 172k rows/day** (<15 ms).
- **Logs:** Warn/error only: <1–5 logs/s (~1–10 MB/day); info-level: ~10–50 logs/s (~150–500 MB/day including FTS5 index).
- **Error events, transactions, feedback, sessions, attachments:** Low steady-state volume (<5 MB/day), bounded by per-project rate limits and max attachment caps.
- **Derived span metrics (`span.calls`, `span.duration`):** With the default dimension set (`service`, `environment`, `release`, `span.op`, and `span.outcome` on `span.calls`; `server_id` excluded unless `span_metrics.include_server_id: true`, route excluded until route bucketing lands), writer-stage derivation adds roughly `3 × ops` series per `(service, environment, release)` tuple, with `storage.max_series_per_project` bounding the worst case.

**Capacity summary:**
- 1–2 game servers + API/web/client, 14-day local hot retention: **~5–10 GB disk** → fits easily on a **1 GB RAM / 25 GB SSD VM** (`$5/mo`).
- 5+ game servers or 30-day local hot retention + info logs: **~20–35 GB disk** → fits comfortably on a **2 GB RAM / 50 GB SSD VM** (`$12/mo`).

### 2.3 Linux Host Telemetry (`observe-scout`)

Observe ships an optional Linux host telemetry agent, `observe-scout`, as an independently versioned nested Go module (`github.com/cafecito-games/observe/scout`, `CGO_ENABLED=0`, tagged `scout/vX.Y.Z`). Keeping it in a separate module and static binary keeps the server, SQLite engine, TUI, and S3 archiver off edge hosts.

- **Budget fit:** A default installation emits ~30 host series (CPU, memory/swap, load, disk, network, host uptime/FDs/processes, and always-on `host.scout.*` self-observability) plus rotation-safe file-based log tailing (journald is intentionally out of scope because `sdjournal` requires CGO). This fits well within the ~120 series/server sizing budget in §2.2.
- **Why edge-side Prometheus scraping does not reopen the remote-write/OTLP non-goal:** `observe-scout` includes an optional Prometheus text exposition (`/metrics`) scrape input with a mandatory, non-wildcard `allow` list and `keep_labels` allowlist. Scout pulls and translates selected series at the edge and delivers them to Observe as standard `trace_metric` items inside Sentry envelopes via `sdk/go`. The Observe server's ingest path remains completely untouched and still speaks only the Sentry envelope protocol — no second server ingestion protocol, remote-write handler, or OTLP receiver is introduced.

---

## 3. System Architecture

```text
  Go Backends        Native / Godot Clients        Browser Frontends
       \                       |                          /
        +----------------------+-------------------------+
                               |
               POST /api/{project}/envelope/
                               v
+-----------------------------------------------------------------------------+
|                         observe serve (single binary)                       |
|                                                                             |
|  [Ingest HTTP :8080]                    [Query HTTP :8081]                  |
|   - DSN public_key auth                  - Bound to Tailscale / loopback    |
|   - CORS + gzip/deflate                  - Bearer token auth                |
|   - IP scrubber (default ON)             - Observe REST Query API (/v1/*)   |
|   - Envelope decoder                     - SSE Live Log Tail                |
|   - Rate limiter (429)                   - Prom/Loki API (Grafana)          |
|          |                                          ^                       |
|          v                                          |                       |
|  [Bounded Ingest Queue]                             |                       |
|    ├── Metric Aggregator (10s buckets + DDSketch)   |                       |
|    └── Batch Writer Goroutine (flush 500ms / 2000)  |                       |
|          |                                          |                       |
|          v                                          |                       |
|  +--------------------------------------------------+--------------------+  |
|  | Storage Layer (pure-Go modernc.org/sqlite, WAL mode)                  |  |
|  |  - meta.db (projects, series dictionary, issue groups, alert state)   |  |
|  |  - partitions/YYYY-MM-DD.db (active day RW, past days RO + 1m rollup) |  |
|  |  - attachments/YYYY-MM-DD/<event_id>/<file>                           |  |
|  +--------------------------------------------------+--------------------+  |
|          |                                          |                       |
|          v                                          v                       |
|  [Partition Lifecycle & Archiver]         [Alert Evaluator (every 15s)]     |
|   - Seal past UTC days (checkpoint + 1m)   - Metric threshold / log rate /  |
|   - Optional zstd upload to S3 storage       new issue / absence rules      |
|   - O(1) retention prune (os.Remove)       - VoxNotifier -> vox client lib  |
+-----------------------------------------------------------------------------+
                                                      |
                                                      v
                                                Discord Channel
```

### Deployment & Network Boundary
- **Ingest Listener (`:8080`, configurable):** Accepts Sentry SDK envelopes over private mesh (Tailscale/VPC) or behind HTTPS reverse proxy / Cloudflare Tunnel. Protected by per-project DSN `public_key`, strict payload limits, per-project rate limiting, and CORS origin allowlists.
- **Query Listener (`:8081`, configurable):** Serves the Query REST API (`/v1/*`), SSE live log tail, and Grafana-compatible Prometheus/Loki endpoints. Bound strictly to a private/Tailscale interface (or `127.0.0.1`) and authenticated with a static **Bearer token** (`Authorization: Bearer <token>`, constant-time comparison).

---

## 4. Sentry Protocol Compatibility

### 4.1 DSN & Project Resolution
Standard Sentry DSNs:
```text
https://<public_key>@<ingest_host>/<project_id>
```
Each project declared in `observe.yaml` configures:
- `id`: project identifier matched in `/api/{project_id}/envelope/`.
- `slug`: human-readable name for CLI/TUI filtering.
- `public_keys` / `public_keys_env`: one or more public keys (zero-downtime key rotation).
- `strip_ip`: boolean, **default `true`**.
- `allowed_origins`: optional CORS origins for browser SDKs.
- `rate_limits`: optional ingestion budgets, all defaulting to unlimited —
  `metrics_per_sec`, `logs_per_sec`, `events_per_min`, plus `bytes_per_sec`
  (envelope wire bytes, which is what bounds attachment, feedback, transaction,
  session, and client report volume) and `items_per_sec` (total decoded records
  across every category). Per-second budgets carry a **burst capacity of 10
  seconds of sustained rate**; a batch costing more than that capacity is
  rejected with `413` rather than admitted against a full bucket. The sustained
  rate is unchanged, but the instantaneous burst ceiling is higher than a
  capacity equal to one second of rate would allow — required so that ordinary
  SDK batching is not permanently refused.

### 4.2 HTTP Endpoints & Authentication
- `POST /api/{project_id}/envelope/` — Ingestion endpoint.
- `OPTIONS /api/{project_id}/envelope/` — CORS preflight honoring `allowed_origins`.
- **Auth extraction order:**
  1. `X-Sentry-Auth` header (`Sentry sentry_version=7, sentry_key=<key>, ...`).
  2. Query parameter `sentry_key=<key>` (used by browser transports to avoid CORS preflight).
  3. Envelope header `dsn` field (self-authenticated envelopes).
- **Compression:** Uncompressed, `Content-Encoding: gzip`, and `Content-Encoding: deflate` with bounded decompression capped at `max_envelope_bytes` (default `20 MiB`). A compressed body is charged the larger of its wire and decompressed size against both the admission budget and `bytes_per_sec`, so neither a compression bomb nor a tiny stream followed by large trailing data can bypass them; Go's `zlib` reader stops at the stream checksum without consuming trailing bytes, so the wire size is what the connection actually cost. When the DSN arrives in the `X-Sentry-Auth` header or `sentry_key` parameter the request is authenticated **before** decompression; only a self-authenticated envelope (DSN in the envelope header) is decompressed first, because its key cannot be read otherwise.
- **Admission control:** Admission is denominated in **bytes, not envelope count**. The reservation is claimed *as the body is read*, never after: a declared `Content-Length` is reserved before a byte is read, and an absent or dishonest length grows the reservation one 64 KiB chunk ahead of the reader. Reserving afterwards would leave `max_ingest_connections` x `max_envelope_bytes` of bodies allocated by unauthenticated peers before any of them could be refused. The reservation is held until storage accepts the envelope, bounded globally (`max_inflight_bytes`) and per project (`max_project_inflight_bytes`); the storage writer queue carries its own byte bound (`storage.max_queued_bytes`), charged to the write batch so it is released when the batch is flushed rather than when an envelope is folded into it. Envelope shape is bounded by `max_envelope_items`, `max_envelope_records`, and `max_attachments_total_bytes`. `max_envelope_items` is applied while the envelope is framed and the batch arrays (`trace_metric`, `log`, and a `client_report`'s `discarded_events`) are decoded one record at a time and refused the moment `max_envelope_records` is spent. An envelope-wide bound on JSON structure (`max_envelope_json_nodes`, with `max_envelope_json_object_members`, `max_envelope_json_array_elements`, and `max_envelope_json_depth`) is charged by an allocation-free byte scan before any item is decoded, because neither the item nor the record count limits decode memory: turning JSON into Go values costs between roughly 250 and 1000 bytes per node, so one item, or one record with a large enough attribute map, can expand about 70x. Objects are bounded far tighter than arrays, since a record batch legitimately arrives as a wide array while real telemetry carries few attributes per record. Both bounds have to precede the expansion they limit, because a payload well inside `max_envelope_bytes` can otherwise occupy orders of magnitude more memory than it does on the wire: an implicitly framed item can be as short as `{}` and a discard entry as short as `{"quantity":1}`.
- **Request-body deadline:** `max_request_body_duration` (default `60s`) bounds how long a client may take to deliver a body, applied only to body-carrying methods so SSE and the Loki tail WebSocket stream uninterrupted. `max_ingest_connections` caps simultaneously served ingest connections.
- **Backpressure:** Returns `429 Too Many Requests` with `Retry-After` and `X-Sentry-Rate-Limits` headers per Sentry's rate-limit spec. Rejection reasons and current reserved bytes are reported via `/v1/stats` (`ingest_rejections`, `ingest_inflight_bytes`, `ingest_queued_bytes`).

### 4.3 Envelope Framing
The decoder handles **both** framing modes:
1. **Explicit length:** When `item_header.length` is present, reads exact byte count (supporting binary minidumps and payloads containing newlines), consuming optional trailing `\n`.
2. **Implicit newline:** When `item_header.length` is omitted (used by `sentry-go` legacy batch encoders), reads up to `\n` or EOF.

### 4.4 Supported Envelope Item Types
- `trace_metric` (`application/vnd.sentry.items.trace-metric+json`)
- `log` (`application/vnd.sentry.items.log+json`)
- `event` (exceptions, stacktraces, `debug_meta.images`, breadcrumbs, tags, contexts; enriched downstream with native symbolication and fingerprinting in the ingest worker stage)
- `attachment` (sanitized filename, SHA-256, bounded by `max_attachment_bytes`)
- `feedback` & legacy `user_report`
- `transaction` (root span + child spans correlated by `trace_id`)
- `session` (hourly release-health rollups: `ok`, `errored`, `crashed`, `abnormal`)
- `client_report` (SDK discard self-metrics)
- Unknown item types increment `unknown_items` without failing sibling items.

### 4.5 Privacy Scrubbing (`strip_ip`)
When `strip_ip: true` (default):
- Observe never populates `user.ip_address` from `RemoteAddr`, `X-Forwarded-For`, or `CF-Connecting-IP`.
- Any `user.ip_address` (including `"{{auto}}"`), `request.env.REMOTE_ADDR`, or IP-bearing request headers inside incoming payloads are recursively stripped before storage.
- Ingest access logs omit client IP addresses.

---

## 5. Backend Storage Design

### 5.1 Daily-Partitioned Pure-Go SQLite
- Embedded `modernc.org/sqlite` compiles with `CGO_ENABLED=0` across `darwin`, `linux`, and `windows` (`amd64`/`arm64`).
- Daily UTC partitions (`partitions/YYYY-MM-DD.db`) give O(1) retention pruning via `os.Remove` with zero `VACUUM` stalls.
- Built-in SQLite FTS5 powers full-text log search.
- A single dedicated writer goroutine batches commits in WAL mode (`synchronous=NORMAL`, `busy_timeout=5000`, bounded cache `-16000`, `mmap_size=0`).
- Sealed daily `.db` files compress 4–6× with `zstd`, upload to S3-compatible object storage, and can be queried offline with `--db <file.db.zst>`.

### 5.2 On-Disk Layout
```text
<data_dir>/
├── meta.db                         # Series dictionary, issue groups, alerts, archive + rollup manifests
├── partitions/
│   ├── 2026-12-07.db               # Active UTC day (WAL RW + RO reader pool)
│   └── 2026-12-06.db               # Sealed UTC day (RO, 1m rollups, checkpointed)
├── rollups/
│   ├── 1h/
│   │   └── 2026-12.db              # Hourly buckets for December 2026 (one file per calendar month)
│   └── 1d/
│       └── 2026.db                 # Daily buckets for 2026 (one file per calendar year)
└── attachments/
    └── 2026-12-07/
        └── <event_id>/
            └── bug_report.json
```

Directories are created `0700` and SQLite databases, WAL, and SHM files `0600`,
enforced explicitly rather than left to the process umask, because these files
hold telemetry, device records, enrollment code hashes, alert rules, and APNs
push tokens: a local filesystem reader would otherwise bypass API authorization
entirely. A store left group- or world-readable by an earlier release is
tightened at startup.

Coarse rollup partitions under `rollups/` hold the long-horizon metric resolutions and
deliberately sit outside `partitions/`, because they must outlive the daily partitions they
are derived from. Each file carries a `rollup_meta` row declaring its resolution and period
and a `rollup_source_days` ledger of the UTC days folded into it, so production and backfill
are idempotent and a file's identity never has to be inferred from its name. They are
created `0700`/`0600` under the same explicit-permission rule as everything else here.

### 5.3 Metric Aggregation & DDSketch Quantiles
- Incoming `trace_metric` items fold in memory into `(series_id, bucket_ts_10s)` accumulators tracking `count`, `sum`, `min`, `max`, `last`, and—for distributions—a mergeable **DDSketch** (`relative_accuracy = 0.01`, sparse logarithmic bins, max 512 bins, varint binary codec). Incoming `trace_metric` items are not the only source of metric series: the writer also derives `span.calls` and `span.duration` from decoded `transaction` items when `span_metrics` is enabled, and derived samples fold into the same `(series_id, bucket_ts_10s)` accumulators, DDSketch included.
- Dirty buckets flush periodically and on `Flush`/`Close` into `metric_buckets_10s`.
- Daily seal rolls `metric_buckets_10s` into `metric_buckets_1m` within the same partition (merging sketches) for fast multi-day queries (`> 6h`), and then rolls that day's `metric_buckets_1m` into the configured coarse resolutions — 1 hour and 1 day — in long-lived partition files under `rollups/`. Every coarse bucket nests exactly inside one UTC day, so each is derived from exactly one daily partition and is complete the moment that day is sealed.
- DDSketch merging is exact on bin counts and order-independent (the bin-collapse rule is associative and commutative), so merging 1m sketches into an hour and then into a day yields the same sketch as merging them into a day directly, and `p50`/`p95`/`p99` keep their 1% relative-accuracy bound at every resolution. `min` and `max` are carried exactly rather than estimated. Encoded sketch size grows with a series' observed dynamic range rather than with sample count — measured at ~330 bytes for a minute, ~813 bytes for a day and ~972 bytes for a week of 20 Hz samples — and is hard-bounded by the 512-bin cap at 4,630 bytes. A series spanning a dynamic range wider than roughly 2.8 × 10⁴ collapses its lowest bins into a floor bin, degrading sub-percentile low-tail quantiles only.
- A metric query is served at exactly one stored resolution. For an explicit step, Observe chooses the finest equally-complete resolution that both tiles the requested step and covers the requested range; when the step is omitted, Observe derives the default step from the range and prefers the coarsest equally-complete eligible coarse tier (while raw-covered windows select `10s` or `1m` by step divisibility). The serving resolution and, where the range was clipped to what is retained or has interior gaps, the covered start and partial flag are stated in every metric response. A request whose explicit step no covering resolution can tile is refused with the minimum workable step rather than answered at a resolution that would misplace a bucket's mass.
- Volatile SDK attributes (`sentry.sdk.name`, `sentry.sdk.version`, `trace_id`, `span_id`) are excluded from series identity and `max_series_per_project` guards against cardinality explosions.

### 5.4 Writer-Stage Enrichment, Issue Grouping & Regression Detection
Decoded events pass through a writer-stage enrichment step ahead of storage persistence (off the `:8080` HTTP ingest hot path):
- Native stack frames are symbolicated against uploaded `symcache` indexes via a bounded reader LRU without overwriting `events.payload_zstd`, recording `symbolication_status` (`not_applicable`, `symbolicated`, `partial`, `missing_symbols`, `failed`) alongside any resolved frames. Symbolication degrades fail-closed and never drops or delays an event.
- Events are fingerprinted deterministically (16-hex SHA-256 prefix) from explicit `fingerprint`, else `(project, exception.type, selected frame)`, else `(project, exception.type, normalized value)`, else `(project, logger, normalized message)` with UUID/ULID/hex/number normalization. When symbolication succeeds (`symbolicated` or `partial`), frame selection prefers (1) the topmost resolved in-app frame with a non-empty function, (2) the topmost resolved frame with a non-empty function (relying on Apple/Android system symbols remaining unresolved), and (3) the pre-symbolication fallback (topmost in-app non-empty frame, then topmost non-empty frame). Resolved source paths strip `DW_AT_comp_dir` when present and matching, falling back to basename and never emitting an absolute path or line number; non-native stacks (Go, browser) produce byte-identical `group_id`s. Events for a `resolved` issue carrying a newer `release` automatically reopen the issue to `unresolved`.
- **One-time native grouping discontinuity:** Switching native events from raw frames to resolved frames changes their computed `group_id`. Existing pre-cutover native issue groups (which collapsed crashes per signal type) are left orphaned alongside newly grouped native issues; no historical migration runs, and `observe events resymbolicate` repairs individually unsymbolicated events rather than migrating legacy groups.
- Decoded transactions derive RED metric series (`span.calls` counter, `span.duration` distribution) keyed by service, environment, release, `span.op` and `span.outcome`, folded into the same 10-second metric accumulators as ingested `trace_metric` items, so transaction data is alertable through the existing `metric_threshold` and `absence` rule types. Derivation is bounded by `max_series_per_project` and degrades by dropping derived samples, never by dropping or delaying the transaction itself. An in-memory, writer-local recent-`event_id` set (capacity 20,000, oldest-first eviction) suppresses double-counting on SDK retries within that window; replays beyond the window or across a process restart are additive.

### 5.5 Retention & Cold Archival (S3-Compatible Object Storage)
Hourly and daily maintenance seals past UTC days (`10s -> 1m` rollup, `1m -> 1h` and `1m -> 1d` coarse rollups into `rollups/`, `metric_series` snapshot for standalone offline queries, `PRAGMA wal_checkpoint(TRUNCATE)`, `PRAGMA optimize`), optionally uploads `zstd`-compressed partitions and `.tar.zst` attachment bundles via AWS Signature V4, records idempotent completion in `archive_manifest`, and prunes local partitions older than `storage.retention_days`.

Each metric resolution carries its own retention. `storage.retention_days` (default 14) governs the daily partitions, hence the 10s and 1m resolutions; each entry under `storage.metric_rollups.tiers` carries its own `retention_days` (defaults: 400 days for 1h, 1095 days for 1d). A coarse period is pruned by unlinking its whole file once it falls outside its tier's horizon, preserving the zero-`VACUUM` property daily partitioning was chosen for. Completed coarse periods are sealed and uploaded under a `rollups/` key prefix and tracked in `rollup_manifest`, and can be queried offline with `--db` like any daily archive. Under disk-budget pressure, coarse partitions are the last candidates: they are two to three orders of magnitude smaller than the days they summarize and are frequently the only remaining online copy, so every prunable daily partition goes first. An existing installation populates its tiers from history it already holds with `observe-server rollup backfill`, which reads local or archived daily partitions and is resumable and idempotent.

### 5.6 Partition Admission Control (Writable Window)
Before any decoded envelope produces an observable storage effect (metric series creation, live log SSE broadcast, issue group upsert, or daily partition creation), the writer evaluates every timestamped item in the envelope against a single writable-window predicate using the server's trusted UTC clock (never the producer's `SentAt`):
- **Reject, do not clamp:** Any violation rejects the entire envelope rather than clamping timestamps into current aggregates or splitting related records (such as an event and its attachment) across an admission boundary.
- **Writable bounds:** Exact timestamps strictly before the UTC retention cutoff (`today_utc_start - storage.retention_days`) or beyond the positive clock-skew tolerance (`5m`, additionally capped strictly before the next UTC midnight so a fast clock near `23:59:59 UTC` cannot create tomorrow's partition) are rejected. Ordinary late arrivals into an unsealed, non-pruned past day within `storage.retention_days` remain permitted.
- **Sealed, closing, and pruned days:** Sealing linearizes with the writer via a writer-side closing state drained through a writer barrier before rollups begin, transitioning atomically at durable `SealPartition`. Pruning persists an idempotent per-day tombstone in `meta.db` (`pruned_partition_days`) before unlinking files on every prune path, including disk-pressure pruning without an archiver, so a pruned day is never recreated across restarts. Partition state is loaded strictly from `meta.db`; if the manifest or tombstone state cannot be loaded, in-window writes fail closed.
- **Operator-visible semantics and limitations:** HTTP `200` on `/api/{project_id}/envelope/` signifies ingest queue acceptance, not storage admission. Envelopes rejected at storage admission are counted in `observe.storage.envelopes_rejected` (`project_id`, `reason`) and `observe.storage.items_rejected` (`project_id`, `reason`, `kind`) — valid items sacrificed alongside a violating item in the same envelope are counted under the distinct `envelope_rejected` reason. Loss after HTTP acceptance is irrecoverable: Observe does not rewrite or replay late telemetry into sealed partitions or cold archives (a bounded, scrubbed, opt-in late-event recovery path is future work only). Disk-pressure deletions performed before `pruned_partition_days` existed leave no tombstone and are indistinguishable from never-seen days, so admission control cannot retroactively protect pre-upgrade pressure prunes.

---

## 6. Query API, CLI, Interactive TUI & Grafana Compatibility

### 6.1 Query REST API (`/v1/*`)
Authenticated with `Authorization: Bearer <token>` (exempting `/v1/healthz` and `/v1/readyz`):
- `GET /v1/healthz`, `/v1/readyz`, `/v1/stats`, `/v1/projects`
- `GET /v1/metrics/names`, `/v1/metrics/query`
- `GET /v1/logs`, `/v1/logs/tail` (SSE)
- `GET /v1/issues`, `GET/PATCH /v1/issues/{group_id}`
- `GET /v1/events/{event_id}`, `/v1/events/{event_id}/attachments/{name}`
- `GET /v1/feedback`, `/v1/transactions`, `/v1/traces/{trace_id}`, `/v1/sessions`
- `GET /v1/alerts`, `POST /v1/alerts/{rule_id}/test`

Metric queries are bounded by a server-side work budget, because scanning,
grouping, and aggregation all happen before a result limit could take effect:
`storage.max_query_window`, `max_query_matched_series`, and `max_query_points`.
The point budget also bounds the response body and is bracketed from both
sides: above a 90-day single-series query at a 1-minute step (129,600 points),
which the window setting permits, and far enough below the first-party client's
own 64 MiB read limit that caller-controlled label lengths have room — a design
margin rather than a guarantee, since label values are unbounded. `top` is
capped server-side. A request above any budget is refused
with `400` naming the limit to change, and the Prometheus and Loki handlers map
the same condition to `400 bad_data` rather than a retryable `5xx`.

### 6.2 CLI (`cmd/observe`, Cobra)
- Global flags: `--url` (`OBSERVE_URL`), `--token` (`OBSERVE_TOKEN`), `--db` (offline `.db`/`.db.zst`), `--json`, `--log-level`, `--log-format`.
- Strict stdout/stderr separation and machine-readable `observe describe --json`.
- Subcommands: `serve`, `tui`, `top`, `describe`, `version`, `stats`, `projects`, `metrics`, `logs`, `issues`, `events`, `feedback`, `traces`, `sessions`, `alerts`, `archive`, and `send` (`metric`, `log`, `event`, `feedback`, `demo`).

### 6.3 Interactive TUI (`observe tui` / `observe top`)
Pure-Go Bubble Tea + Lip Gloss TUI with Unicode Braille line charts (`2×4` sub-pixel per cell), sparklines, and horizontal bar charts across 6 keyboard-driven views: Overview (`top`), Metrics Explorer, Logs & Live Tail, Issues & Feedback (with inline JSON attachment preview), Traces & Releases, and Alerts & Health. Works against both live servers and offline `--db` archives.

### 6.4 Grafana Compatibility
Mounted on the Query listener under the same Bearer auth:
- **Prometheus Data Source (`/prom/api/v1/*`):** `query_range`, `query`, `labels`, `label/{name}/values`, `series` with `_`↔`.` translation, matchers, aggregations (`sum`/`avg`/`min`/`max`/`count`/`topk` `by`), `rate`/`increase`, arithmetic, and DDSketch quantiles (`quantile_over_time` and `:p50`/`:p90`/`:p95`/`:p99`).
- **Loki Data Source (`/loki/api/v1/*`):** `query_range`, `labels`, `label/{name}/values`, `series`, `index/volume_range`, and `tail` (WebSocket via `coder/websocket`, with a 4 KiB inbound read limit; the tail protocol is server-to-client, so client application data closes the connection with a policy-violation status). A WebSocket handshake is not subject to CORS, so the tail verifies `Origin` against the request host and accepts a request that sends none, which is what a server-side Grafana data source does; `server.query_tail_origin_patterns` names additional origins for a genuine browser client. This is the only cross-origin control on that endpoint, and it cannot be delegated to bearer authentication because `query_auth: none` is supported.

---

## 7. Alerting via `vox` (Discord)

Declarative rules in `observe.yaml` evaluated on `alerts.eval_interval` (default `15s`):
- Rule types: `metric_threshold` (with optional `group_by`), `log_rate`, `new_issue`, and `absence` (dead-man's switch).
- State machine: `ok -> pending -> firing -> ok`, honoring `for`, `repeat_interval`, and `notify_resolved`, persisted in `meta.db`.
- `VoxNotifier` posts color-coded Discord embeds with a triage CLI command and mention suppression by default, using the `vox` client library (`github.com/cafecito-games/vox/pkg/vox`). Webhook mode uses its `WebhookClient`, bot mode its HTTP-only `BotClient`; neither opens a Discord Gateway session nor executes a subprocess, so both work in the distroless image.
- Embeds are clipped to Discord's documented limits and markdown is escaped in every embed text slot, because summaries and group keys carry untrusted telemetry such as captured issue titles and label values. The alert time is delivered as Discord's native embed timestamp.
- Discord credentials are resolved and validated when notifiers are built at startup, so a bad webhook URL, a missing bot token, or an unsupported mode refuses to boot instead of failing on every notification once an alert finally fires.

---

## 8. Configuration & Deployment

See [configs/example.yaml](configs/example.yaml) for a host install and [configs/container.yaml](configs/container.yaml) plus [docker-compose.yaml](docker-compose.yaml) for a container install. Secrets are referenced via `*_env` keys rather than hardcoded in YAML. Query API authentication is fail-closed: `server.query_token_env` (or literal `server.query_token`) must resolve to a non-empty bearer token at startup, or the server refuses to start. To intentionally run without Query API authentication (for example on loopback or a private mesh), set `server.query_auth: none` without a token; Observe logs a startup warning whenever query authentication is disabled. Observe runs as a single static binary under `systemd` or Docker, with graceful `SIGINT`/`SIGTERM` shutdown draining the ingest queue and flushing all in-memory metric buckets before exit; the shutdown budget is 15s, so container runtimes need a stop timeout above their usual 10s default.

Long-horizon coarse metric tiers are configured under `storage.metric_rollups`:

```yaml
storage:
  retention_days: 14
  metric_rollups:
    enabled: true
    tiers:
      - resolution: 1h
        retention_days: 400
      - resolution: 1d    # 24h is accepted as an alias for 1d
        retention_days: 1095
```

An existing `observe.yaml` with only `storage.retention_days` and no `storage.metric_rollups` block (or with `tiers` omitted) remains valid: Observe defaults to the `1h` (400 days) and `1d` (1095 days) tiers, raising each default tier's retention monotonically as needed so every active tier retains at least `storage.retention_days` while keeping raw daily retention unchanged. Setting `storage.metric_rollups.enabled: false` or `tiers: []` disables coarse rollups without deleting existing files on disk. Supported coarse resolutions are defined in the compiled-in registry (`1h`, `1d`/`24h`), must appear in strictly increasing resolution and non-decreasing retention order, and must retain at least as long as `storage.retention_days`.

Every release publishes a multi-architecture `linux/amd64` / `linux/arm64` image to `ghcr.io/cafecito-games/observe`, built by GoReleaser from the same cross-compiled binaries as the release archives on a `gcr.io/distroless/static:nonroot` runtime stage (uid 65532). `data_dir` must be a persistent volume writable by that uid, and `query_addr` must bind a container-reachable address while the port itself is kept private by the network layer.
