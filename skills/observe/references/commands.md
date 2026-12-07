# Observe Command & API Reference

## Duration & Timestamp Formats

- `--since` accepts Go durations (`30s`, `15m`, `1h30m`) plus day/week suffixes (`7d`, `14d`, `2w`, `1w2d3h`).
- `--from` / `--to` accept `RFC3339`, `RFC3339Nano`, or `YYYY-MM-DD` (UTC midnight).
- Offline `--db <file.db|file.db.zst>` queries without explicit time bounds automatically scan the full archive day.

## Command Summary

| Command | Purpose |
|---|---|
| `observe describe --json` | Machine-readable CLI schema, flags, aggregations, exit codes |
| `observe version --json` | Binary version, commit, build date, Go version |
| `observe stats --json` | Ingest counters, queue depth, series count, partition disk usage |
| `observe projects --json` | Configured projects, IP-stripping policy, allowed CORS origins |
| `observe metrics names` | Discover metric names, types, units, and attribute values |
| `observe metrics query <name>` | Time-series query (`--agg`, `--where`, `--group-by`, `--top`, `--step`, `--chart`) |
| `observe logs query` | FTS5 + structured attribute log search with cursor pagination |
| `observe logs tail` | Live SSE log stream (`--json` emits NDJSON) |
| `observe issues list\|get\|resolve\|ignore\|reopen` | Issue group triage and lifecycle updates |
| `observe events get <id>` | Full event JSON payload and attachment list |
| `observe events attachment <id> <file>` | Download raw attachment bytes (`-o <path>` or `stdout`) |
| `observe feedback list` | User feedback entries linked to `associated_event_id` |
| `observe traces list\|get <trace_id>` | Transactions and correlated spans + logs + events |
| `observe sessions list` | Hourly release-health crash-free rates |
| `observe alerts list\|test <rule_id>` | Alert rule states, transition history, synthetic `vox` test alert |
| `observe send metric\|log\|event\|feedback\|demo` | Send Sentry envelopes directly to `--dsn` / `OBSERVE_DSN` / `SENTRY_DSN` |
| `observe archive run\|download --config <yaml>` | Run partition seal/upload/prune maintenance or download an S3 archive |
| `observe tui` / `observe top` | Interactive 6-view Bubble Tea TUI (for human terminals; do not run non-interactively) |
| `observe serve --config <yaml>` | Start split Ingest (`:8080`) and Query (`:8081`) HTTP servers |

## Grafana-Compatible Endpoints (on Query Listener)

Authenticated with `Authorization: Bearer <OBSERVE_TOKEN>`:

- **Prometheus Data Source (`/prom/api/v1/*`):** `query_range`, `query`, `labels`, `label/{name}/values`, `series`. Sentry dot-names map to underscores (`game.tick.duration_ms` -> `game_tick_duration_ms`). Distribution quantiles support `quantile_over_time(0.99, ...)` or `:p50` / `:p90` / `:p95` / `:p99` suffixes.
- **Loki Data Source (`/loki/api/v1/*`):** `query_range`, `labels`, `label/{name}/values`, `series`, `index/volume_range`, `tail` (WebSocket). Supports `{service="api", level=~"warn|error"} |= "timeout"`, `count_over_time(...)`, and `rate(...)`.

## Safety & Hygiene

- Never print or echo `OBSERVE_TOKEN`, `OBSERVE_DSN`, `SENTRY_DSN`, or project public keys in summaries.
- Prefer `--json` over human tables/charts when parsing fields programmatically.
- Avoid launching `observe tui` or `observe top` from non-interactive agent shells; use `metrics`, `logs`, `issues`, `traces`, `alerts`, and `stats` with `--json` instead.
