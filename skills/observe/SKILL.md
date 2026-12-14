---
name: observe
description: Query metrics, search structured logs, inspect Sentry issues, events, attachments, feedback, traces, release sessions, and alerts, author declarative dashboards and alert rule sets, or send test/demo telemetry with the Observe CLI (github.com/cafecito-games/observe). Use when investigating server performance, tailing logs, triaging errors, writing or applying an Observe dashboard or alerts.yaml, choosing a metric aggregation or step, inspecting offline .db/.db.zst archives, or operating an Observe server.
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
- **`observe version` reports the local CLI, never the server.** No read endpoint
  carries the server's version: `/v1/healthz` answers `{"status":"ok"}` and
  `/v1/readyz` adds only warmup progress. So an upgraded CLI will happily report
  the new version while the server still runs the old one. Prove the server's
  version with a capability probe instead — dry-run a document using a field
  that release added and see whether it is accepted:
  ```sh
  observe dashboards apply -f board.yaml --dry-run   # 400 unknown field "<new_field>" => older server
  ```
  Where the server runs in a container, its image tag is the other reliable
  source.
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

**Pick the aggregation from the metric's `type`, not its name.** Summing a
`counter` over a window answers "how many in the range"; summing a `gauge` adds
unrelated instants and is wrong. Points are returned as
`points[].values.<agg>`, never `points[].value`, and a `--group-by` naming an
attribute the metric does not carry yields one series with an empty label,
which looks exactly like no data. See
[aggregation semantics](references/aggregations.md) before writing any reading
that is meant to be an absolute total, and cross-check it against
`observe stats --json`.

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

## Dashboards and alert rules as code

Both are declarative YAML, strictly decoded — an unknown field is rejected
rather than ignored, which is what makes a dry run a usable probe of what the
server supports.

```sh
observe dashboards validate -f board.yaml                 # offline, no server
observe dashboards apply    -f board.yaml --dry-run       # server-side check; prints the diff
observe dashboards apply    -f board.yaml
observe dashboards list --json
observe dashboards get <name> --json                      # what the server actually stored
observe dashboards delete <name>

observe alerts validate --file alerts.yaml                # offline
observe alerts submit   --file alerts.yaml --dry-run
observe alerts submit   --file alerts.yaml
observe alerts rulesets --json
```

- **Validate offline, then dry-run.** `validate` checks the document against the
  CLI's own schema; only `--dry-run` tells you whether *this server* accepts it.
  A newer CLI validates fields an older server rejects.
- **Read back what was stored.** `dashboards get --json` returns the server's
  copy, which is how you confirm a field was accepted rather than silently
  dropped by an older release.
- **Pruning defaults differ between the two, which is easy to get backwards.**
  `alerts submit` has `--prune` **on** by default: it deletes stored rules in
  that rule set which are absent from the file, so the file is the whole truth
  for its `ruleset` name. `dashboards apply` has `--prune` **off** by default,
  and turning it on deletes server boards absent from the submitted set, so it
  also wants `-y` to confirm non-interactively. Rules declared in the server's
  own config are never touched by either.
- Widget readings follow the two-stage reduction in
  [aggregation semantics](references/aggregations.md). A board that validates,
  applies and renders can still be numerically wrong, so check any absolute
  total against `observe stats --json`.

## Check alerts and send test telemetry

- Inspect alert rule states and transition history, list destinations, or
  trigger a test notification:
  ```sh
  observe alerts list --limit 50 --json
  observe alerts notifiers --json
  observe alerts test <rule_id>
  ```
  `alerts list --json` returns its rows under a **`states`** key, each carrying
  `state`, `severity`, `last_eval`, `last_value` and `last_message`. A server
  with no reachable destination configures only the built-in `noop` notifier
  and refuses `submit` with `422` — which is the one failure mode that cannot
  be mistaken for working.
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
