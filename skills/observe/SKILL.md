---
name: observe
description: Query metrics, search structured logs, inspect Sentry issues, events, attachments, feedback, traces, release sessions, and alerts, or send test/demo telemetry with the Observe CLI (github.com/cafecito-games/observe). Use when investigating server performance, tailing logs, triaging errors, inspecting offline .db/.db.zst archives, or operating an Observe server.
---

# Observe CLI

Use `observe` to query telemetry from a live Observe server or offline archived SQLite partitions (`.db` / `.db.zst`), and to send Sentry envelopes for smoke tests or demos.

## Orient first

Always inspect the installed binary when exact flags or schema matter:

```sh
observe version --json
observe describe --json
observe stats --json
observe projects --json
```

- Always pass `--json` for structured, deterministic output on `stdout`. Diagnostics and errors go strictly to `stderr`.
- Exit codes: `0` success, `1` runtime/API failure, `2` usage/flag error.
- Connection flags: `--url` (`OBSERVE_URL`, default `http://127.0.0.1:8081`) and `--token` (`OBSERVE_TOKEN`).
- Offline archive mode: pass `--db <path.db|path.db.zst>` to run read queries directly against a local or cold-archived daily SQLite partition without a running server.

## Query metrics

1. Discover available metric names, types, units, and attribute values first:
   ```sh
   observe metrics names --project <project> --json
   ```
2. Query aggregated time series (`avg`, `sum`, `min`, `max`, `last`, `count`, `rate`, `p50`, `p90`, `p95`, `p99`):
   ```sh
   observe metrics query game.tick.duration_ms \
     --project <project> --where server_id=node-1 \
     --agg p50,p95,p99,max --since 1h --step 1m --json
   ```
3. Rank high-cost dimensions with `--group-by` and `--top`:
   ```sh
   observe metrics query game.tick.system_ms \
     --project <project> --where server_id=node-1 \
     --agg p99 --group-by system --top 10 --since 30m --json
   ```
4. Add `--chart` (without `--json`) when producing human-readable terminal Braille line charts (`--threshold 50`) or horizontal bar charts.

## Search and tail logs

- Query structured logs using SQLite FTS5 full-text search (`--q`) plus indexed filters (`--service`, `--server`, `--level`, `--env`, `--release`, `--trace`, `--attr key=val`):
  ```sh
  observe logs query --project <project> --service gameserver --server node-1 \
    --level warn,error --q "slow tick" --since 2h --limit 100 --json
  ```
- Paginate large results with `--cursor <next_cursor>` from the previous response.
- Stream live logs as NDJSON over SSE (cancel when enough samples are collected):
  ```sh
  observe logs tail --project <project> --service gameserver --level warn,error --json
  ```

## Triage issues, events, attachments, feedback, and traces

- List and update grouped issues:
  ```sh
  observe issues list --project <project> --status unresolved --json
  observe issues get <group_id> --events 5 --json
  observe issues resolve <group_id>
  observe issues ignore <group_id>
  observe issues reopen <group_id>
  ```
- Inspect full event payloads (stacktraces, breadcrumbs, tags, contexts) and download attachments (`bug_report.json`, `telemetry.json`, minidumps):
  ```sh
  observe events get <event_id> --json
  observe events attachment <event_id> bug_report.json -o ./bug_report.json
  ```
- Inspect user feedback and release health:
  ```sh
  observe feedback list --project <project> --since 7d --json
  observe sessions list --project <project> --since 24h --json
  ```
- Correlate transactions, child spans, logs, and error events for a trace ID:
  ```sh
  observe traces list --project <project> --min-ms 50 --since 1h --json
  observe traces get <trace_id> --json
  ```

## Check alerts and send test telemetry

- Inspect alert rule states and transition history, or trigger a test notification:
  ```sh
  observe alerts list --limit 50 --json
  observe alerts test <rule_id>
  ```
- Send Sentry envelopes directly to an ingest DSN (`--dsn`, `OBSERVE_DSN`, or `SENTRY_DSN`) for smoke testing or demos:
  ```sh
  observe send metric app.latency_ms 18.4 --type distribution --unit millisecond --service api --server node-1 --json
  observe send log "deployment verified" --level info --service api --server node-1 --json
  observe send event "smoke check error" --exception-type "*app.CheckError" --attach ./state.json --json
  observe send feedback "test report" --name "tester" --json
  observe send demo --server node-1 --points 30 --json
  ```

See [command reference](references/commands.md) for duration syntax, archive commands, Grafana Prometheus/Loki endpoints, and server configuration details.

To install or stand up a server rather than query one, use the **`setup-observe`** skill instead.
