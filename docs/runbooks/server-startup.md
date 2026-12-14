# Server startup: what `observe-server serve` does before it binds

This runbook describes the startup sequence of `observe-server serve`, what it
logs, how long each phase takes as a function of store size, and how to size
deploy readiness timeouts from something other than observation.

## Startup phases

`serve` logs every pre-bind phase twice: `startup phase started` before the
phase runs, and `startup phase finished` with its `duration` when it completes.
The last line printed therefore always names the work currently in progress, so
a slow start is distinguishable from a stuck one. A phase that aborts startup
logs `startup phase failed` with the failing phase and the error.

| Phase | Work | Scales with |
| --- | --- | --- |
| `load config` | Parse and fail-closed validate `observe.yaml` and environment secrets | Config size (milliseconds) |
| `open storage` | Create the data directory tree, tighten permissions, open and migrate `meta.db`, preload the metric series cache | Number of metric series in `meta.db`, not telemetry volume |
| `initialize s3 archiver` | Construct the S3 client (only when `storage.archive.enabled`) | Nothing; no network round trip |
| `initialize alert notifiers` | Build the Discord and APNs notifier registry | Number of configured notifiers |
| `initialize server` | Wire the Ingest and Query routers | Number of projects and alert rules |

None of these phases scan daily partitions. Startup is bounded by `meta.db` and
configuration, not by retained telemetry volume, so it stays in the sub-second
range on stores of any size.

Startup is also interruptible: the signal context is installed before any
filesystem or database work, so `SIGINT` and `SIGTERM` stop a start in progress
rather than being ignored until the listeners bind.

## Per-project usage reconciliation runs after bind

Per-project retained byte accounting (which enforces
`projects[].storage_quota`) is rebuilt by scanning aggregate totals from every
daily partition. That work *is* proportional to retained data: roughly
2-3 MB/s of page reads on a 1-vCPU host, so a 1.8 GB store across six daily
partitions takes on the order of ten minutes.

It therefore runs in a background goroutine **after** `storage.Open` returns and
the listeners bind. Ingest and every query are served normally while it runs.
It logs:

```
INFO reconciling project usage partitions=6 note="quota accounting is unavailable until this completes; it may take several minutes on a large store"
INFO reconciled project usage partition partition=2026-12-14 progress=1/6 partition_duration=1m42s elapsed=1m42s
...
INFO project usage reconcile complete partitions=6 elapsed=9m51s
```

Until it completes, per-project retained usage accounting is **unavailable**,
and projects that configure `storage_quota` **fail closed**: their ingest is
rejected with `429` and `project storage quota accounting unavailable`.
Projects without a storage quota are unaffected. This is deliberate — reporting
partially rebuilt totals as exact would let a quota-enforced project
over-ingest on every restart.

The rebuild scans each partition without holding the writer barrier, so ingest
is never stalled by a multi-minute scan. Each partition's accounting generation
is sampled before the scan and rechecked when the recomputed snapshot is
installed; a snapshot invalidated by concurrent ingest is rescanned rather than
applied, so the rebuilt totals are exact. Shutdown cancels the rebuild.

## Readiness

`GET /v1/readyz` answers `200` as soon as the server is started, not shutting
down, and able to query storage. It reports the background rebuild's progress
alongside, so readiness is a signal to poll rather than a connection refusal:

```json
{
  "status": "ready",
  "project_usage": {
    "state": "reconciling",
    "partitions_total": 6,
    "partitions_complete": 3,
    "elapsed_seconds": 134
  }
}
```

`state` is one of `pending`, `reconciling`, `ready`, or `unavailable`;
`unavailable` carries an `error` explaining why the rebuild failed.

A reconciling state does **not** make the server unready: it serves queries and
ingest, and only per-project storage quota enforcement is waiting. Readiness
probes and deploy gates should use `status`, and treat `project_usage` as
diagnostic detail. Alert on `state` sitting at `unavailable`, or at
`reconciling` for far longer than the store's size predicts.

## Sizing deploy timeouts

Size a readiness timeout from the pre-bind phases only — seconds, not minutes.
If a deploy's readiness probe times out, the server is not reconciling
telemetry; look for a failure in the last `startup phase started` line printed.

## Diagnosing a start that never binds

1. Read the last `startup phase started` line. It names the phase in progress.
2. `open storage` hanging points at `meta.db`: a stale lock from a previous
   process, or a data directory on unresponsive storage.
3. No log output at all means the process never reached `PersistentPreRunE` —
   check that `--config` is passed and that stderr is not being discarded.
