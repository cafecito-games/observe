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
| `observe alerts validate\|submit --file <yaml>` | Check a rule set offline, or publish it (`--dry-run` previews; `--prune` defaults **on**, so the file is the whole truth for its rule set) |
| `observe alerts notifiers\|rulesets` | Configured destinations; submitted rule sets (`rulesets` also inspects and deletes) |
| `observe dashboards validate\|apply -f <yaml>` | Check a board offline, or publish it (`--dry-run` previews the diff and probes server support; `--prune` defaults **off** and needs `-y` non-interactively) |
| `observe dashboards list\|get <name>\|delete <name>` | Stored boards, the server's own copy of one, removal |
| `observe devices list\|revoke` | Enrolled client devices |
| `observe enroll` | Mint a single-use device enrollment code, QR, or deep link (needs the admin token) |
| `observe difs upload\|list\|rebuild` | Native debug information files for symbolication (dSYM, ELF, MinGW PE x86_64). Upload a full DLL/EXE or pass the stripped image and its `<image>.debug` sibling together. Filter with `--kind pe --arch x86_64` on `list`. |
| `observe github` | GitHub App integration, account connection, project linking |
| `observe configure --profile <name>` | Create or update a stored CLI connection profile |
| `observe send metric\|log\|event\|feedback\|demo` | Send Sentry envelopes directly to `--dsn` / `OBSERVE_DSN` / `SENTRY_DSN` |
| `observe archive run\|download --config <yaml>` | Run partition seal/upload/prune maintenance or download an S3 archive |
| `observe tui` / `observe top` | Interactive 6-view Bubble Tea TUI (for human terminals; do not run non-interactively) |
| `observe serve --config <yaml>` | Start split Ingest (`:8080`) and Query (`:8081`) HTTP servers |

## Grafana-Compatible Endpoints (on Query Listener)

Authenticated with `Authorization: Bearer <OBSERVE_TOKEN>`:

- **Prometheus Data Source (`/prom/api/v1/*`):** `query_range`, `query`, `labels`, `label/{name}/values`, `series`. Sentry dot-names map to underscores (`game.tick.duration_ms` -> `game_tick_duration_ms`). Distribution quantiles support `quantile_over_time(0.99, ...)` or `:p50` / `:p90` / `:p95` / `:p99` suffixes.
- **Loki Data Source (`/loki/api/v1/*`):** `query_range`, `labels`, `label/{name}/values`, `series`, `index/volume_range`, `tail` (WebSocket). Supports `{service="api", level=~"warn|error"} |= "timeout"`, `count_over_time(...)`, and `rate(...)`.

## Health and Readiness Endpoints

On the Query listener, and the only two routes that report server state:

| Route | Auth | Answers |
|---|---|---|
| `GET /v1/healthz` | none | `{"status":"ok"}` once the listener is bound — liveness only |
| `GET /v1/readyz` | bearer | `status`, plus `project_usage` warmup progress (`state` of `pending`/`reconciling`/`ready`/`unavailable`, `partitions_total`, `partitions_complete`, `elapsed_seconds`) |

**Neither reports the server's version**, and no other route does either, so the
running version has to come from a capability probe or the container image tag.

`readyz` reporting `ready` while `project_usage.state` is `reconciling` is
normal and not a fault: per-project retained-byte accounting is rebuilt in the
background after the listeners bind, taking minutes on a large store. Ingest
and queries are served throughout. Only projects configuring `storage_quota`
are affected — they fail closed with `429` until the state is `ready`.

## Safety & Hygiene

- Never print or echo `OBSERVE_TOKEN`, `OBSERVE_DSN`, `SENTRY_DSN`, or project public keys in summaries.
- Prefer `--json` over human tables/charts when parsing fields programmatically.
- Avoid launching `observe tui` or `observe top` from non-interactive agent shells; use `metrics`, `logs`, `issues`, `traces`, `alerts`, and `stats` with `--json` instead.
