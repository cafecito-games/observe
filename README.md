# Observe

Minimal, single-binary, Sentry-compatible observability server, CLI, and interactive TUI built in pure Go 1.26 (`CGO_ENABLED=0`) by [Cafecito Games](https://github.com/cafecito-games).

Designed to run cheaply on a single small Linux VM (`$5–$12/mo`) or home server with zero external runtime dependencies (no Kafka, ClickHouse, Redis, or ZooKeeper), while supporting standard Sentry SDKs (`sentry-go`, `sentry-go/zap`, `sentry-native` / `sentry-godot`, and `@sentry/react` / browser SDKs).

## Features

- **Sentry Envelope Ingestion (`POST /api/{project_id}/envelope/` & `/store/`):**
  - `trace_metric` (counters, gauges, distributions with 10s/1m rollups and mergeable DDSketch quantiles)
  - `log` (structured logs indexed with SQLite FTS5 + SSE live tail)
  - `event` (exceptions, stacktraces, breadcrumbs, deterministic issue grouping, regression reopen)
  - `attachment` (`bug_report.json`, `telemetry.json`, binary `event.minidump`)
  - `feedback` & legacy `user_report`
  - `transaction` (spans & `trace_id` correlation across spans, logs, and errors)
  - `session` (hourly release-health crash-free rates) & `client_report`
  - Browser CORS preflight, `?sentry_key=` auth, `gzip`/`deflate` with zip-bomb caps, per-project rate limits (`429` + `X-Sentry-Rate-Limits`), and privacy-by-default IP scrubbing (`strip_ip: true`)
- **Daily-Partitioned Pure-Go SQLite Storage (`modernc.org/sqlite`):**
  - `meta.db` + daily `partitions/YYYY-MM-DD.db` + atomic SHA-256 attachment store
  - O(1) retention pruning without `VACUUM`
  - Optional `zstd` cold archival to S3-compatible object storage, queryable offline with `--db <file.db.zst>`
- **CLI & Interactive TUI (`observe tui` / `observe top`):**
  - Universal `--json` output, strict stdout/stderr separation, and `observe describe --json`
  - High-resolution Unicode Braille line charts (`--chart`), sparklines, and horizontal bar charts
  - 6-view Bubble Tea TUI: Overview, Metrics Explorer, Logs & Live Tail, Issues & Feedback, Traces & Releases, Alerts & Health
- **Discord Alerting via `vox`:** Declarative `metric_threshold`, `log_rate`, `new_issue`, and `absence` rules delivered through [`vox`](https://github.com/cafecito-games/vox)
- **Grafana-Ready:** Built-in Prometheus (`/prom/api/v1/*`) and Loki (`/loki/api/v1/*`) read APIs on the private Query listener

## Quickstart

```sh
# Build static CGO_ENABLED=0 binary
task build

# Run full CI checks (format, tidy, headers, vet, lint, race tests, build)
task ci

# Start Observe with a config file
observe serve --config configs/example.yaml

# Launch the interactive TUI
observe top --url http://127.0.0.1:8081 --token "$OBSERVE_TOKEN" --server node-1

# Query latency with a terminal Braille chart
observe metrics query game.tick.duration_ms \
  --project game-server --where server_id=node-1 \
  --agg p50,p95,p99,max --since 1h --step 1m --chart --threshold 50

# Search structured logs or tail live
observe logs query --project game-server --service gameserver --server node-1 --q "slow tick" --since 2h
observe logs tail --project game-server --service gameserver --server node-1

# Send telemetry directly (smoke tests, scripts, or live demos)
observe send metric game.tick.duration_ms 18.4 --dsn "$OBSERVE_DSN" --type distribution --unit millisecond --service gameserver --server node-1
observe send log "slow tick detected" --dsn "$OBSERVE_DSN" --level warn --service gameserver --server node-1
observe send event "flush timeout" --dsn "$OBSERVE_DSN" --exception-type "*store.TimeoutError" --attach ./bug_report.json
observe send demo --dsn "$OBSERVE_DSN" --server node-1 --live

# Query a cold-archived SQLite partition offline
observe logs query --db ./2026-12-07.db.zst --q "slow tick" --json
```

## Agent Skill (`npx skills`)

Install the Observe agent skill so coding agents know how to query metrics, logs, issues, traces, archives, and alerts with `observe`:

```sh
npx skills add cafecito-games/observe
```

See [SPEC.md](SPEC.md) for the complete architecture, storage schema, and deployment guide.
