# Verifying Observe Scout end to end

`systemctl status observe-scout` showing `active (running)` proves only that the process started —
**not** that envelopes reached the Observe server or passed project-key authentication.

**Do not report success until required host telemetry is read back through the Observe Query API.**
If any required data check below returns empty data, or if any health counter reports a non-zero
error/unreadable count, treat the setup as **failed**, diagnose the cause, fix it, and re-run
verification.

## Setup Query CLI environment

Run these commands from a machine that can reach the Observe Query API (the Observe server itself
or an operator workstation with `observe` installed). Never echo `OBSERVE_TOKEN`:

```sh
export OBSERVE_URL="http://127.0.0.1:8081"   # or your private/Tailscale Query URL
export OBSERVE_TOKEN="<query_bearer_token>"
PROJECT_SLUG="<host_project_slug>"           # e.g. host
SERVER_ID="<expected_server_id>"             # hostname or observe.server_id
```

Wait at least `metrics.interval + 10s` (20 seconds for the default `10s` interval) so at least one
host collection tick and 10-second rollup bucket have flushed to SQLite:

```sh
sleep 20
```

## 1. Confirm host metric names exist in Observe

```sh
observe metrics names --project "$PROJECT_SLUG" --json
```

Assert the output includes `host.cpu.utilization` and `host.scout.uptime_seconds`. If the list is
empty or missing those `host.*` series, **stop and fail** — check Troubleshooting below.
(Configured `metrics.scrape` targets may run on a longer interval such as `30s` and are verified
separately in Step 5.)

## 2. Read back host and self-observability metrics for this `server_id`

```sh
observe metrics query host.cpu.utilization \
  --project "$PROJECT_SLUG" --where "server_id=${SERVER_ID}" \
  --agg avg --since 15m --step 1m --json

observe metrics query host.scout.uptime_seconds \
  --project "$PROJECT_SLUG" --where "server_id=${SERVER_ID}" \
  --agg max --since 15m --step 1m --json
```

Assert both queries return at least one non-empty data point for `SERVER_ID`.

## 3. Check self-observability health metrics in Observe

```sh
observe metrics query host.scout.collector_errors \
  --project "$PROJECT_SLUG" --where "server_id=${SERVER_ID}" \
  --agg sum --since 15m --step 1m --json

observe metrics query host.scout.flush_failures \
  --project "$PROJECT_SLUG" --where "server_id=${SERVER_ID}" \
  --agg sum --since 15m --step 1m --json
```

If `logs.sources` is configured, also check:

```sh
observe metrics query host.scout.sources_matched \
  --project "$PROJECT_SLUG" --where "server_id=${SERVER_ID}" \
  --agg min --since 15m --step 1m --json

observe metrics query host.scout.unreadable_files \
  --project "$PROJECT_SLUG" --where "server_id=${SERVER_ID}" \
  --agg max --since 15m --step 1m --json
```

Assert:

- `host.scout.collector_errors`: **empty or sum `0`** (this counter is sparse and only emitted for
  collectors that have recorded an error, so an empty result is the expected healthy state);
- `host.scout.flush_failures` sum is `0`;
- `host.scout.unreadable_files` max is `0`;
- `host.scout.sources_matched` min is `>= 1` for every active log source.

## 4. Verify log ingestion (when `logs.sources` is configured)

```sh
observe logs query --project "$PROJECT_SLUG" --server "$SERVER_ID" --since 15m --limit 5 --json
```

If `logs.sources` is configured on active files and this returns zero rows, wait one
`logs.flush_interval` (default `5s`) and retry once. If still empty, **treat verification as
failed** — check `host.scout.sources_matched`, `host.scout.unreadable_files`, and
`host.scout.flush_failures`.

## 5. Verify Prometheus scrape series (when `metrics.scrape` is configured)

Scrape runners fire on their configured `metrics.scrape[].interval` (for example, `30s`). Wait
until at least `max(metrics.scrape[].interval) + 10s` has elapsed since scout started (or poll
until a sample appears within that window), then query one of the allowlisted metric names and
confirm `host.scout.scrape_errors` is `0`:

```sh
observe metrics query <allowlisted_metric> \
  --project "$PROJECT_SLUG" --where "server_id=${SERVER_ID}" \
  --agg avg --since 15m --step 1m --json

observe metrics query host.scout.scrape_errors \
  --project "$PROJECT_SLUG" --where "server_id=${SERVER_ID}" \
  --agg sum --since 15m --step 1m --json
```

Assert `<allowlisted_metric>` returns at least one non-empty data point and
`host.scout.scrape_errors` is empty or has sum `0`.

## Troubleshooting a failed verification

Work through this checklist in order:

1. **Run local health check as `observe-scout`:**
   ```sh
   sudo -u observe-scout sh -c 'set -a; . /etc/observe-scout/observe-scout.env; set +a; observe-scout health --config /etc/observe-scout/observe-scout.yaml --json'
   ```
   Check `sources_matched` (`0` = bad glob) and `unreadable_files` (`> 0` = permission error).
2. **Inspect `journalctl -u observe-scout -n 100 --no-pager`:**
   Look for HTTP `401`/`403` (wrong project key), `404` (wrong `project_id` or `endpoint`),
   `429` (rate limited), or connection/TLS errors.
3. **Verify `/etc/observe-scout/observe-scout.env`:**
   Confirm mode `0600`, owner `observe-scout:observe-scout`, variable name matches
   `observe.project_key_env`, and the value matches `public_keys_env` for `observe.project_id` on
   the Observe server (not `OBSERVE_QUERY_TOKEN`).
4. **Verify ingest reachability from the host:**
   ```sh
   curl -sS -o /dev/null -w '%{http_code}\n' "<endpoint>/api/<project_id>/envelope/"
   ```
   A `401` or `405` proves network reachability; a timeout or connection refused means firewall,
   DNS, or wrong port (`:8080` ingest vs `:8081` query).
