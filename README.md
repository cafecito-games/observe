<p align="center">
  <img src="docs/assets/logo.svg" alt="Observe" width="180" height="180">
</p>

<h1 align="center">Observe</h1>

<p align="center">
  <em>One eye on everything. One binary, one VM, no moving parts.</em>
</p>

<p align="center">
  <a href="https://github.com/cafecito-games/observe/actions/workflows/pr-checks.yml"><img src="https://github.com/cafecito-games/observe/actions/workflows/pr-checks.yml/badge.svg" alt="PR Checks"></a>
  <a href="https://pkg.go.dev/github.com/cafecito-games/observe"><img src="https://pkg.go.dev/badge/github.com/cafecito-games/observe.svg" alt="Go Reference"></a>
  <img src="https://img.shields.io/badge/go-1.26%2B-00ADD8?logo=go&logoColor=white" alt="Go 1.26+">
  <img src="https://img.shields.io/badge/cgo-disabled-2ea44f" alt="CGO_ENABLED=0">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT License"></a>
</p>

---

**Observe** is a minimal, single-binary, Sentry-compatible observability server, CLI, and interactive
TUI written in pure Go by [Cafecito Games](https://github.com/cafecito-games).

It is designed to run cheaply on one small Linux VM (**$5–$12/mo**) or a home server with **zero
external runtime dependencies** — no Kafka, no ClickHouse, no Redis, no ZooKeeper — while speaking
the protocol your existing Sentry SDKs already speak.

```
    your Go services ─► Observe Go SDK ───┐
                                          │
         Linux hosts ─► observe-scout ────┤
                                          │
   your game servers ─┐                   │
      native clients ─┼─► Sentry SDK ─────┤
           web apps ──┘                   │
                                          ▼
                                 :8080 ingest ─► daily SQLite partitions ─► :8081 query
                                                          │                         │
                                                          ▼                         ▼
                                                  zstd → S3 archive      CLI · TUI · Grafana · Discord
```

## Demo

<p align="center">
  <img src="demo/observe-demo.gif" alt="Observe demo: envelope ingestion, CLI queries, and the interactive TUI" width="100%">
</p>

Ingest over the Sentry envelope protocol, query metrics as Braille charts, search logs with FTS5,
and tour the six-view TUI. Nothing in the recording is staged — it is driven end to end against a
real server by [`demo/record.sh`](demo/record.sh), and you can replay or re-record it yourself:

```sh
asciinema play demo/observe-demo.cast   # replay
demo/record.sh                          # re-record the .cast and .gif
```

See [demo/README.md](demo/README.md) for the storyboard and recording options.

## Why Observe

| | |
| --- | --- |
| **First-party Go SDK** | [`sdk/go`](sdk/go) is an independently versioned producer for metrics, logs, errors, traces, and `log/slog`, with no runtime dependencies. |
| **Linux host telemetry** | [`observe-scout`](docs/scout.md) is a static `CGO_ENABLED=0` Linux agent (`.deb`/`.rpm`/tarball) emitting ~30 host series, tailing log files, and bridging allowlisted Prometheus `/metrics` exporters. |
| **Drop-in protocol** | Point any Sentry DSN at it too: `sentry-go`, `sentry-go/zap`, `sentry-native` / `sentry-godot`, `@sentry/react` and other browser SDKs. |
| **One file, one process** | A static `CGO_ENABLED=0` binary. Copy it to a box, write a YAML file, start a `systemd` unit. That's the whole deployment. |
| **Metrics, logs, errors, traces, sessions** | Not four products glued together — one ingest path, one storage engine, one query API. |
| **Cheap by design** | Daily-partitioned SQLite, O(1) retention pruning, `zstd` cold archival to S3-compatible storage, and offline querying of archived partitions. |
| **Made for the terminal** | Universal `--json`, strict stdout/stderr separation, Braille line charts, and a six-view Bubble Tea TUI. |
| **Agent-friendly** | Ships an agent skill so coding agents can investigate incidents with the same CLI you use. |

## Install

```sh
# Homebrew
brew install cafecito-games/tap/observe

# Go
go install github.com/cafecito-games/observe/cmd/observe@latest

# Go SDK, for producing telemetry from your own service
go get github.com/cafecito-games/observe/sdk/go@latest

# Docker
docker run -d --name observe \
  -p 8080:8080 -p 127.0.0.1:8081:8081 \
  -v observe-data:/var/lib/observe \
  -v "$PWD/observe.yaml:/etc/observe/observe.yaml:ro" \
  -e OBSERVE_QUERY_TOKEN -e OBSERVE_KEY_GAME_SERVER \
  --stop-timeout 30 \
  ghcr.io/cafecito-games/observe:latest
```

See [Docker](#docker) for the volume, port, and config details that matter.

Prebuilt macOS, Linux, and Windows binaries (`amd64` / `arm64`) are attached to every
[release](https://github.com/cafecito-games/observe/releases).

Or hand the whole setup to a coding agent — there is a
[copy-paste prompt](#let-an-agent-set-it-up-for-you) that walks it through installing, configuring,
daemonizing, and verifying a server.

## Quickstart

**1. Write a config.** Start from [`configs/example.yaml`](configs/example.yaml). Secrets are never
inlined — every key is read from the environment:

```yaml
server:
  ingest_addr: ":8080"            # public: Sentry SDKs post envelopes here
  query_addr: "127.0.0.1:8081"    # private: CLI, TUI, and Grafana read from here
  query_token_env: OBSERVE_QUERY_TOKEN

storage:
  data_dir: /var/lib/observe
  retention_days: 14

projects:
  - id: "1"
    slug: game-server
    public_keys_env: [OBSERVE_KEY_GAME_SERVER]
    # upload_keys_env: [OBSERVE_UPLOAD_KEY_GAME_SERVER] # optional: DIF publication only
    strip_ip: true                # privacy by default
```

**2. Serve.**

```sh
observe serve --config /etc/observe/observe.yaml
```

**3. Point a producer at it.**

For a Go service, the recommended path is the first-party SDK — see
[`sdk/go/README.md`](sdk/go/README.md) for the full API:

```sh
go get github.com/cafecito-games/observe/sdk/go@latest
```

```go
client, err := observe.New(observe.Config{
    Endpoint:    "http://127.0.0.1:8080",          // the ingest listener, not a DSN
    ProjectID:   "1",
    ProjectKey:  os.Getenv("OBSERVE_PROJECT_KEY"), // the project's public_keys value
    Service:     "game-server",
    ServerID:    "node-1",
    Environment: "production",
    Release:     "game-server@1.4.2",
})
if err != nil {
    log.Fatal(err)
}
defer func() {
    ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()
    _ = client.Shutdown(ctx)
}()

_ = client.RecordMetric(ctx, observe.Metric{
    Name: "game.tick.duration_ms", Type: observe.MetricDistribution,
    Value: 18.4, Unit: "millisecond",
})

// Route the service's existing log/slog output to Observe as well.
logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelInfo}))
logger.WarnContext(ctx, "slow tick detected", slog.Int("tick", 918_244))
```

Sentry SDKs keep working unchanged and can run side by side, so an existing service can migrate one
producer at a time. The DSN is the usual shape —
`http://<public_key>@<host>:8080/<project_id>`:

```go
sentry.Init(sentry.ClientOptions{
    Dsn:         os.Getenv("OBSERVE_DSN"),
    Release:     "game-server@1.4.2",
    Environment: "production",
})
```

**4. Look at it.**

```sh
# Live dashboard
observe top --url http://127.0.0.1:8081 --token "$OBSERVE_TOKEN" --server node-1

# p50/p95/p99 tick latency as a Braille chart in your terminal
observe metrics query game.tick.duration_ms \
  --project game-server --where server_id=node-1 \
  --agg p50,p95,p99,max --since 1h --step 1m --chart --threshold 50

# Full-text log search, then live tail
observe logs query --project game-server --service gameserver --q "slow tick" --since 2h
observe logs tail  --project game-server --service gameserver --server node-1

# Issues, traces, release health
observe issues list --project game-server --status unresolved --since 24h
observe traces get 4f8c1d2e9a7b4c3d8e5f6a7b8c9d0e1f --json
observe sessions list --project game-server --release game-server@1.4.2

# Query a cold-archived partition, offline, with no server running
observe logs query --db ./2026-12-07.db.zst --q "slow tick" --json
```

**5. Smoke-test without an SDK.**

```sh
observe send metric game.tick.duration_ms 18.4 --dsn "$OBSERVE_DSN" \
  --type distribution --unit millisecond --service gameserver --server node-1
observe send log "slow tick detected" --dsn "$OBSERVE_DSN" --level warn --service gameserver
observe send event "flush timeout" --dsn "$OBSERVE_DSN" \
  --exception-type "*store.TimeoutError" --attach ./bug_report.json
observe send demo --dsn "$OBSERVE_DSN" --server node-1 --live
```

## Ingestion

`POST /api/{project_id}/envelope/` accepts standard Sentry envelopes. Supported item
types:

| Item | What Observe does with it |
| --- | --- |
| `trace_metric` | Counters, gauges, and distributions with 10s/1m rollups and mergeable DDSketch quantiles |
| `log` | Structured logs indexed with SQLite FTS5, plus SSE live tail |
| `event` | Exceptions, stacktraces, breadcrumbs, deterministic issue grouping, regression reopen |
| `attachment` | `bug_report.json`, `telemetry.json`, binary `event.minidump`, content-addressed by SHA-256 |
| `feedback` / `user_report` | User feedback, including the legacy item shape |
| `transaction` | Spans correlated with logs and errors by `trace_id` |
| `session` / `client_report` | Hourly release-health crash-free rates and SDK-side drop accounting |

The first-party Go SDK produces the same item types over the same endpoint, which keeps the server
protocol unchanged; its wire encoding is an internal implementation detail that a future native
ingest endpoint can replace without touching the SDK's public API.

Hardening comes standard: browser CORS preflight with per-project allowed origins, `?sentry_key=`
auth, `gzip`/`deflate` with zip-bomb caps, per-project rate limits (`429` +
`X-Sentry-Rate-Limits`), and IP scrubbing with `strip_ip: true`. For deployment topologies,
upstream DDoS and origin protection, trusted-workload separation, budget sizing, and incident
shedding/recovery runbooks (including what is supported today vs. planned under `#356`), see
[`docs/public-ingress.md`](docs/public-ingress.md). For supported `public`, `signed` (short-lived
Ed25519 JWS), and `private` ingest authentication policies, see
[`docs/ingest-auth.md`](docs/ingest-auth.md); for the ADR evaluating optional issuer-boundary
application attestation (external issuer pattern, zero Observe wire changes in v1), see
[`docs/application-attestation-adr.md`](docs/application-attestation-adr.md).

## Storage

- `meta.db` plus one SQLite partition per day (`partitions/YYYY-MM-DD.db`) on
  [`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite) — pure Go, no CGO.
- Retention is a file delete, not a `VACUUM`: dropping a day is O(1).
- Sealed partitions and their attachments compress with `zstd` and sync to S3-compatible object
  storage (Linode, Backblaze, MinIO, S3).
- Archived partitions stay queryable: every read command accepts `--db <file.db.zst>`.

## Interactive TUI

```sh
observe tui    # full interface
observe top    # same binary, launches straight into the live overview
```

Six Bubble Tea views: **Overview**, **Metrics Explorer**, **Logs & Live Tail**, **Issues &
Feedback**, **Traces & Releases**, and **Alerts & Health** — with Unicode Braille line charts,
sparklines, and horizontal bar charts rendered in pure Go.

## Alerting

Declarative rules evaluated in-process and delivered to Discord through the
[`vox`](https://github.com/cafecito-games/vox) client library. Delivery is a plain HTTPS
call from the server process in both webhook and bot mode, so alerting needs no `vox`
binary on the host and works unchanged in the distroless container image:

```yaml
alerts:
  eval_interval: 15s
  notifier:
    type: vox
    mode: webhook
    webhook_url_env: DISCORD_WEBHOOK_URL
  rules:
    - id: gameserver-tick-overrun-p99
      type: metric_threshold
      severity: critical
      project: game-server
      metric: game.tick.duration_ms
      agg: p99
      window: 1m
      group_by: [server_id]
      op: ">"
      threshold: 45
      for: 2m
      repeat_interval: 30m
      notify_resolved: true
```

Rule types: `metric_threshold`, `log_rate`, `new_issue`, and `absence`. Test one without waiting for
it to fire with `observe alerts test <rule_id>`.

Service repositories can also check in their own `alerts.yaml` (starting from
[`configs/alerts.example.yaml`](configs/alerts.example.yaml)) and publish it with
`observe alerts submit` against named server-side destinations — see
[`docs/alerts.md`](docs/alerts.md) for operator setup, pruning semantics, and CI recipes.

## Grafana

The private Query listener also speaks Prometheus (`/prom/api/v1/*`) and Loki (`/loki/api/v1/*`), so
Grafana can point at Observe with its stock datasources — no plugin, no sidecar.

## Docker

Every release publishes a multi-architecture (`linux/amd64`, `linux/arm64`) image to GHCR:

```sh
docker pull ghcr.io/cafecito-games/observe:latest
```

Tags are `vX.Y.Z` and `X.Y.Z` (immutable), plus `X.Y` and `latest`, which only ever move to the
newest stable release. The runtime stage is `gcr.io/distroless/static:nonroot` — no shell, no
package manager, nothing but the static binary, CA certificates, and zoneinfo — and it runs as
uid `65532`.

The quickest correct deployment is [`docker-compose.yaml`](docker-compose.yaml) with
[`configs/container.yaml`](configs/container.yaml) as `observe.yaml`:

```sh
curl -O https://raw.githubusercontent.com/cafecito-games/observe/main/docker-compose.yaml
curl -o observe.yaml https://raw.githubusercontent.com/cafecito-games/observe/main/configs/container.yaml
cat > .env <<'EOF'
OBSERVE_QUERY_TOKEN=...
OBSERVE_KEY_GAME_SERVER=...
OBSERVE_KEY_WEB_APP=...
EOF
docker compose up -d
```

Four things are easy to get wrong, and all four are silent:

**`query_addr` must not be `127.0.0.1`.** [`configs/example.yaml`](configs/example.yaml) binds the
query listener to loopback, which is right for a host install and unreachable from outside a
container. Use `query_addr: ":8081"` in a container and keep the port private at the *network*
layer instead — publish it on loopback (`-p 127.0.0.1:8081:8081`) or on a private/Tailscale
address, or don't publish it at all. It is guarded only by a static bearer token and serves every
read API, so a container that binds `:8081` and publishes it on `0.0.0.0` has an open door.

**The data volume is required.** `data_dir: /var/lib/observe` holds `meta.db`, every daily SQLite
partition, and all attachments. The image declares `VOLUME`, but a `docker run` without `-v` puts
that data in an anonymous volume that container replacement orphans — all of it, with no warning.

**A bind-mounted data directory needs `chown`.** A named volume inherits the image's `65532`
ownership and works as-is. A host directory bind-mounted over `/var/lib/observe` keeps its own
ownership, and a root-owned one fails to open the database. Run
`sudo chown -R 65532:65532 ./data` first.

**Raise the stop timeout above 10 seconds.** On `SIGTERM` the server drains the ingest queue and
flushes in-memory metric buckets, with a 15-second internal budget. Docker's default 10-second
grace period can `SIGKILL` through that and drop the newest buckets. Pass `--stop-timeout 30`
(compose: `stop_grace_period: 30s`).

Secrets stay in the environment — `query_token_env`, `public_keys_env`, `upload_keys_env`, and the
`*_env` archive and webhook keys — so no ingestion, debug-file upload, or query credential is ever
baked into an image layer. A project upload key is accepted only by that project's debug-file
symcache upload, presigned PUT, and archive confirmation operations; it cannot read telemetry or
call administrative APIs. Pass it to `observe difs upload` through `--upload-token` or
`OBSERVE_DIF_UPLOAD_TOKEN`. For compatibility, that command falls back first to `--admin-token`
and then to the ordinary `--token`; CI should use the scoped upload token. Those three publication
operations are also mounted on the public Ingest listener, so CI can keep the Query listener private
and point `--url` (or `OBSERVE_URL`) at the Ingest base:

```sh
observe difs upload --url https://ingest.example.com --upload-token "$OBSERVE_DIF_UPLOAD_TOKEN" \
  --project game-client ./build/Game.dSYM
```

For **MinGW Windows x86_64** builds, link a DLL or EXE with a CodeView RSDS GUID
(`-Wl,--build-id`) and uncompressed DWARF (`-g`). Upload the full image or pass the stripped
image and its matching `<image>.debug` sibling together. Passing their directory also works.
The CLI checks the GUID and preferred image base of both files, plus the filename and CRC
when the image contains a GNU debuglink. A split pair produces one symcache and the
`.debug` file is the original used for optional archival and rebuilds.

```sh
# CI uses OBSERVE_DIF_UPLOAD_TOKEN on the Ingest listener.
observe difs upload --url https://ingest.example.com --project game-client --json \
  ./build/game.dll ./build/game.dll.debug

# Use a separate Query connection with OBSERVE_TOKEN to check the stored identity.
observe difs list --url https://query.example.com --project game-client --kind pe --arch x86_64
```

Windows events must report `type: "pe"` in `debug_meta.images`, the matching RSDS GUID as a
lowercase UUID in `debug_id` (without the age), and the loaded image address and size. The
writer resolves `instruction_addr` against the load address and preserves the original payload.
MSVC builds, PDBs and minidumps are unsupported.

`ENTRYPOINT` is the binary itself, so the same image runs any CLI command against a running server
for one-off use:

```sh
docker run --rm --network container:observe ghcr.io/cafecito-games/observe:latest \
  stats --url http://127.0.0.1:8081 --token "$OBSERVE_QUERY_TOKEN" --json
```

To build an image from a source checkout instead, [`Dockerfile`](Dockerfile) still works:

```sh
docker build -t observe .
```

([`Dockerfile.goreleaser`](Dockerfile.goreleaser) is the runtime-only variant GoReleaser uses for
releases; it copies the already cross-compiled binaries and is not meant for `docker build`.)

## Opinionated Linode deployment

[`deploy/tofu/`](deploy/tofu/) contains the supported OpenTofu single-node stack for Linode. It
provisions the VM, default-deny firewall, persistent Block Storage, Cloudflare DNS, private Object
Storage archives, Caddy TLS, and a matching native `observe-scout`. The Query API stays private by
default, origin ports are never exposed, and mocked provider contract tests run without cloud
credentials via `task tofu:test`.

The module is secret-manager-neutral. Resolve credentials through Boveda or another system before
invoking OpenTofu, and protect remote state because sensitive inputs and cloud-init user data are
stored there.

## CLI reference

| Command | Purpose |
| --- | --- |
| `serve` | Run the ingest (`:8080`) and query (`:8081`) servers |
| `tui`, `top` | Interactive terminal interface |
| `metrics` | List metric names, query series, render charts |
| `logs` | Full-text search and SSE live tail |
| `issues`, `events` | Grouped errors, single events, attachment download |
| `feedback` | User feedback and legacy user reports |
| `traces`, `sessions` | Span trees and release health |
| `alerts` | Inspect, validate, test, and submit alert rule sets |
| `archive` | `run` cold archival to object storage, `download` an archived partition |
| `send` | Send `metric`, `log`, `event`, `feedback`, or a `demo` stream to any DSN |
| `stats`, `projects` | Server and project inventory |
| `configure` | Create, select, and list CLI connection profiles |
| `describe` | Machine-readable description of the whole CLI surface |
| `version` | Build version, commit, and date |

Global flags: `--profile` (`OBSERVE_PROFILE`), `--url` (`OBSERVE_URL`), `--token`
(`OBSERVE_TOKEN`), `--db`, `--json`, `--log-level`, `--log-format`. Every command supports `--json`,
and JSON always goes to stdout while logs always go to stderr.

### CLI connection profiles

Connection profiles live in `~/.config/observe/config.yaml` (or the platform user config directory).
Set `OBSERVE_CONFIG_FILE` to override that path. The first configured profile becomes the default;
pass `--default` later to change it:

```sh
observe configure --profile region-01 --default \
  --url https://observe.example.com --token "$OBSERVE_QUERY_TOKEN"
observe configure --profile region-02 \
  --url https://region-02.observe.example.com --token "$REGION_02_TOKEN"

observe top                         # region-01
observe top --profile region-02     # region-02
observe configure list             # tokens are never printed
```

The resulting file is written with user-only permissions:

```yaml
default_profile: region-01
profiles:
  region-01:
    url: https://observe.example.com
    token: query-token
  region-02:
    url: https://region-02.observe.example.com
    token: another-query-token
```

For one-off overrides, explicit `--url`/`--token` flags take precedence, followed by
`OBSERVE_URL`/`OBSERVE_TOKEN`, then the selected profile. `OBSERVE_PROFILE` selects a named profile
without adding a flag.

## Go SDK

[`sdk/go`](sdk/go) is the first-party Go producer SDK, published as its own module so your service
does not inherit the server's dependency graph.

```sh
go get github.com/cafecito-games/observe/sdk/go@latest
```

| | |
| --- | --- |
| **Module** | `github.com/cafecito-games/observe/sdk/go`, package `observe` |
| **Dependencies** | None at runtime; `testify` is a test-only dependency |
| **Produces** | Counters, gauges, distributions, structured logs, captured errors with stacks, and manual spans |
| **Integrates** | `log/slog` through `sdk/go/slogobserve`, optional Zap core via [`integrations/zapobserve`](integrations/zapobserve), and W3C `traceparent` propagation |
| **Delivery** | Asynchronous, bounded queue, batched envelopes, retry with jitter, explicit sentinel errors and counters |
| **Guarantee** | At-least-once: a lost response can duplicate telemetry, which the SDK documents rather than hides |
| **Releases** | Tagged `sdk/go/vX.Y.Z` and `integrations/zapobserve/vX.Y.Z` alongside each release (`go get github.com/cafecito-games/observe/sdk/go@vX.Y.Z`, `go get github.com/cafecito-games/observe/integrations/zapobserve@vX.Y.Z`) |

Full API, configuration, operational semantics, and key-handling guidance:
[`sdk/go/README.md`](sdk/go/README.md).

## Host telemetry (`observe-scout`)

`observe-scout` is the resident Linux host telemetry agent ([`scout/`](scout), independently
versioned as `github.com/cafecito-games/observe/scout`). It collects ~30 default host metric
series (CPU including `steal`, memory/swap, load, disk, network, uptime/FDs/processes, plus
always-on `host.scout.*` self-observability), tails log files across rotations, and optionally
scrapes Prometheus `/metrics` endpoints through a mandatory allowlist — delivering everything to
Observe over the Sentry envelope protocol via `sdk/go`.

**1. Install.** Grab the `.deb`, `.rpm`, or `.tar.gz` for `linux/amd64` or `linux/arm64` from the
latest [release](https://github.com/cafecito-games/observe/releases):

```sh
VERSION=$(curl -fsSL https://api.github.com/repos/cafecito-games/observe/releases/latest \
  | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
BASE="https://github.com/cafecito-games/observe/releases/download/v${VERSION}"

# Debian / Ubuntu (.deb)
ARCH=$(dpkg --print-architecture)
curl -fsSLO "${BASE}/observe-scout_${VERSION}_linux_${ARCH}.deb"
curl -fsSLO "${BASE}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
sudo apt-get install -y "./observe-scout_${VERSION}_linux_${ARCH}.deb"

# RHEL / Fedora / Rocky / Alma (.rpm)
# ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
# curl -fsSLO "${BASE}/observe-scout_${VERSION}_linux_${ARCH}.rpm"
# curl -fsSLO "${BASE}/checksums.txt"
# sha256sum --ignore-missing -c checksums.txt
# sudo dnf install -y "./observe-scout_${VERSION}_linux_${ARCH}.rpm"

# Or tarball (.tar.gz) for distros without dpkg/rpm:
# curl -fsSLO "${BASE}/observe-scout_${VERSION}_linux_${ARCH}.tar.gz"
# tar -xzf "observe-scout_${VERSION}_linux_${ARCH}.tar.gz" observe-scout
# sudo install -m 0755 observe-scout /usr/bin/observe-scout
```

**2. Configure.** Ensure a project exists on your Observe server (e.g. `id: "2"`, `slug: host`),
put its public ingestion key in `/etc/observe-scout/observe-scout.env` (mode `0600`, owned by
`observe-scout:observe-scout`), and edit `/etc/observe-scout/observe-scout.yaml`:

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
  sources:
    - name: nginx
      paths: [/var/log/nginx/*.log]
      service: nginx
      format: plain
      default_severity: info
```

**3. Validate and enable the `systemd` unit.**

```sh
sudo sh -c 'set -a; . /etc/observe-scout/observe-scout.env; set +a; observe-scout validate --config /etc/observe-scout/observe-scout.yaml'
sudo systemctl enable --now observe-scout
```

**4. Verify in Observe.** Wait ~15–20 seconds for the first rollup bucket to flush, then read the
data back through the Query API:

```sh
observe metrics query host.cpu.utilization --project host --agg avg --since 15m --step 1m
observe metrics query host.scout.uptime_seconds --project host --agg max --since 15m --step 1m
observe logs query --project host --service nginx --since 15m
```

Three contracts worth knowing up front (all documented in full in
[`docs/scout.md`](docs/scout.md)):

- **Mandatory scrape allowlist:** Every `metrics.scrape` entry requires an explicit, non-wildcard
  `allow` list to stay inside Observe's ~120 series/server budget. Discover metric names first with
  `observe-scout scrape --url <url> --dry-run`.
- **At-least-once logs & asymmetric backpressure:** Log offsets checkpoint only after `sdk.Flush()`
  succeeds (duplicates after a hard crash are expected; see
  [At-least-once delivery](docs/scout.md#at-least-once-delivery-and-duplicate-window)). During an
  outage, logs pause without advancing offsets while metrics drop and gap.
- **Unprivileged log access:** Scout runs as `observe-scout` (added to `adm` on Debian/Ubuntu; use
  a `SupplementaryGroups=` drop-in or ACLs on RHEL-family/custom groups). Unreadable files report
  in `host.scout.unreadable_files` rather than failing startup. Scout reads files only — journald
  is not supported (`sdjournal` requires CGO).

Full configuration reference, `host.scout.*` series meanings, alert rules, and troubleshooting:
[`docs/scout.md`](docs/scout.md).

## Agent skills

Three skills ship in [`skills/`](skills). Install all of them, or pick one:

```sh
npx skills add cafecito-games/observe                              # choose from the list
npx skills add cafecito-games/observe --skill setup-observe        # server installer
npx skills add cafecito-games/observe --skill setup-observe-host   # Linux host scout installer
```

| Skill | What it does |
| --- | --- |
| [`observe`](skills/observe) | Query metrics, search and tail logs, triage issues, events, attachments, feedback, traces, sessions, and alerts, and read offline `.db.zst` archives. |
| [`setup-observe`](skills/setup-observe) | Install and stand up a server: pick an install route, generate secrets, write `observe.yaml`, run it under `systemd`/`launchd`/Docker, and verify ingest and query end to end. |
| [`setup-observe-host`](skills/setup-observe-host) | Install and configure `observe-scout` on a Linux host: choose `.deb`/`.rpm`/tarball, write config and `0600` env file, gate on `observe-scout validate`, enable `systemd`, and verify metrics/logs arrive via the Query API. |

### Let an agent set it up for you

Paste this into Claude Code, Codex, Cursor, or any agent with shell access:

```text
Set up a self-hosted Observe server on this machine.

First read the setup skill and the reference files it links to, all under the same directory:
https://raw.githubusercontent.com/cafecito-games/observe/main/skills/setup-observe/SKILL.md

Then follow it exactly. In particular:
- Ask me what this server is for, which install route I want, and which projects to configure
  before you install anything.
- Generate the query token and the DSN public keys yourself. Put them in a 0600 environment file
  and do not print them back to me.
- Do not tell me it is working until every check in references/verify.md passes, including the
  one where the query API must return 401 without a token.
```

The verification step is the point: it posts a real Sentry envelope, reads it back through the
query API, replaces the process to prove the data is on a volume, and fails loudly if the query
port turns out to be unauthenticated.

To set up `observe-scout` on a Linux host instead, paste this into your agent:

```text
Set up observe-scout on this Linux host to send metrics and logs to my Observe server.

First read the host setup skill and the reference files it links to, all under the same directory:
https://raw.githubusercontent.com/cafecito-games/observe/main/skills/setup-observe-host/SKILL.md

Then follow it exactly. In particular:
- Ask me for the Observe ingest endpoint, project ID/slug, Query API details for verification,
  install route (.deb/.rpm/tarball), and any log paths or Prometheus exporters before installing.
- Put the project key in /etc/observe-scout/observe-scout.env (mode 0600, observe-scout:observe-scout)
  and never echo it back to me.
- Gate on `observe-scout validate` before enabling systemd, and do not tell me it is working until
  a real host metric is read back through the Observe Query API with zero unreadable files.
```

## Development

Requires Go 1.26+, [Task](https://taskfile.dev), and golangci-lint v2.

```sh
task ci          # format check, tidy, license headers, vet, lint, race tests, CGO_ENABLED=0 build
task build       # static build
task test        # full suite, uncached
task test:race   # race detector
task format      # gofmt + go mod tidy
```

The repository holds three modules: the server/CLI at the root, the Go SDK at `sdk/go`, and the
Linux host agent at `scout/`. Every target above covers all three, running each nested module with
`GOWORK=off` so it resolves exactly as an external consumer would. Module-specific targets are also
available:

```sh
task sdk:go:build task sdk:go:test:race task sdk:go:vet task sdk:go:lint task sdk:go:tidy:check
task sdk:integration     # black-box round trip: live server, real SDK producer/client probes (GOWORK=off), retries, and midnight pagination

task scout:build task scout:test:race task scout:vet task scout:lint task scout:tidy:check
task scout:integration   # black-box round trip: live server, real observe-scout binary (GOWORK=off), restarts, and checkpoint recovery

task alerts:integration  # live server alert rule submission, evaluation, notification, and pruning
```

#### Cross-Module Integration, Archive Parity & Contract Fixtures

| Command | Platform & Prerequisites | Coverage |
| --- | --- | --- |
| `task contracts:check` | Linux or macOS (Go 1.26+, Task) | Bounded Go drift & contract suite (~5s): `openapi:check`, `sqlc:check`, live OpenAPI contract & iOS fixture validation, live-server midnight fixture drift, and storage/HTTP archive query parity with failure-focused test & reproduction reporting. |
| `task sdk:integration` | Linux or macOS (Go 1.26+, Task) | Real `sdk/go` producer & client (`GOWORK=off`) against live `observe-server`: telemetry correlation, log predicates/facets, ambiguous HTTP timeout retries & `FlushWithResult` recovery, and UTC-midnight tied-timestamp opaque cursor pagination. |
| `task scout:integration` | Linux or macOS (Go 1.26+, Task) | Real `observe-scout` binary (`GOWORK=off`) against live `observe-server`: collectors, log rotation/multiline, `SIGTERM`/`SIGKILL` restarts, outage recovery, and ambiguous-response recovery with persisted `offsets.json` across restart. |
| `task server:test:race` | Linux or macOS (Go 1.26+, Task) | Server unit suites including sealed live vs restored `.db`/`.db.zst` archive query parity (storage & HTTP Query API) and live-server drift checks for the deterministic iOS midnight log fixtures. |
| `task ios:fixtures` | Linux or macOS (Go 1.26+, Task) | Starts a live `observe-server` and captures populated, cross-midnight (`logs_midnight*.json`), and empty JSON contract fixtures into `ios/Sources/ObserveTestKit/Fixtures/`. Pass `--only-midnight` to `go run ./internal/tools capture-ios-fixtures` to refresh only the deterministic midnight fixtures. |
| `task ios:test` | **macOS only** (Xcode 16+ / Swift 6+, iOS Simulator, Task) | Runs all four Swift Testing suites, including `ObserveContractFixtures` decoding, cross-midnight partition-local ID preservation, opaque cursor continuation, and log merging/deduplication. |
| `task ios:lint` / `task ios:format:check` | **macOS only** (`ios:lint` requires SwiftLint; `ios/scripts/format-swift.sh check` also runs on Linux with `swift-format`) | Enforces `ios/.swiftlint.yml` (`--strict`) and `ios/.swift-format`. |

Contributions follow [AGENTS.md](AGENTS.md): tabs, MixedCaps, no uncommon abbreviations, documented
exported symbols in `pkg/`, `sdk/go`, and `scout/`, an MIT header on every Go file, and pure Go at
runtime.

## Documentation

- [SPEC.md](SPEC.md) — full architecture, protocol compatibility, storage schema, query API, alerting, and deployment specification.
- [docs/logs.md](docs/logs.md) — log identity (`(utc_partition_day, id)` vs. ID-less live tail), UTC daily partitions, nanosecond timestamp precision, composite opaque cursor pagination, and SDK/Scout retry and checkpoint guarantees.
- [docs/scout.md](docs/scout.md) — `observe-scout` operator reference (installation, full config defaults, `host.scout.*` series, alerts, contracts, and troubleshooting).
- [docs/alerts.md](docs/alerts.md) — alert rule submission guide for operators (named destinations, admin token, startup checks) and rule authors (`alerts.yaml`, pruning, CI).
- [docs/public-ingress.md](docs/public-ingress.md) — protected public ingress, trusted telemetry separation, budget sizing, validated anonymous deployment config, and incident shedding/recovery guide.
- [docs/ingest-auth.md](docs/ingest-auth.md) — per-project `public`, `signed` (Ed25519 JWS), and `private` ingest authentication policies and wire contract.
- [docs/application-attestation-adr.md](docs/application-attestation-adr.md) — ADR evaluating optional issuer-boundary application attestation (Apple App Attest, Google Play Integrity, portable fallback) for signed telemetry issuers.
- [docs/runbooks/server-startup.md](docs/runbooks/server-startup.md) — `observe-server serve` startup phases and their logs, why startup is bounded by `meta.db` rather than retained telemetry, the post-bind per-project usage reconciliation and its fail-closed window, `/v1/readyz` warmup reporting, and how to size deploy readiness timeouts.
- [docs/storage-benchmarks.md](docs/storage-benchmarks.md) — deterministic storage and ingestion benchmark suite, fixtures, repeatability baselines, and `storage-bench compare` CLI.
- [docs/ci-performance-and-contracts.md](docs/ci-performance-and-contracts.md) — CI workflow triggers, bounded cross-module contract checks, failure reproduction reporting, scheduled benchmark runs, variance policy, and artifact locations.
- [sdk/go/README.md](sdk/go/README.md) — first-party Go producer SDK documentation.
- [scout/README.md](scout/README.md) — `observe-scout` Go module and package overview.

## License

MIT © Cafecito Games LLC. See [LICENSE](LICENSE).
