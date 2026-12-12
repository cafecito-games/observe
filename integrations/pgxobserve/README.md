# Observe PostgreSQL Integration (`pgxobserve`)

[![Go Reference](https://pkg.go.dev/badge/github.com/cafecito-games/observe/integrations/pgxobserve.svg)](https://pkg.go.dev/github.com/cafecito-games/observe/integrations/pgxobserve)

An optional, pure-Go [`github.com/jackc/pgx/v5`](https://pkg.go.dev/github.com/jackc/pgx/v5) tracer
and pool metrics collector for the [Observe Go SDK](../../sdk/go). Applications using `pgx/v5`
(with `sqlc` or handwritten SQL) can observe pool acquisition, queries, connection dialing, batches,
and `CopyFrom` operations as timed child spans under the caller's active Observe span — and emit
continuous pool gauges, acquire counts, latency distributions, and error/slow query counters even
outside sampled requests — with stable query names, bounded metric labels, no raw SQL payloads, and
without adding `pgx` to `sdk/go`'s dependency graph.

## Install

```sh
go get github.com/cafecito-games/observe/integrations/pgxobserve@vX.Y.Z
```

Or track the latest release:

```sh
go get github.com/cafecito-games/observe/integrations/pgxobserve@latest
```

## Quickstart

### Connection pool (`pgxpool`) with metrics

Attach the tracer with `RecordMetrics: true` before calling `pgxpool.NewWithConfig`, and start one
`PoolCollector` per pool with the **same `PoolName`** label:

```go
cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
if err != nil {
	return err
}
cfg.ConnConfig.Tracer = pgxobserve.NewTracer(client, &pgxobserve.Options{
	PoolName:           "primary",
	TraceAcquire:       true,
	RecordMetrics:      true,
	SlowQueryThreshold: 250 * time.Millisecond,
})

pool, err := pgxpool.NewWithConfig(ctx, cfg)
if err != nil {
	return err
}
defer pool.Close()

collector := pgxobserve.NewPoolCollector(client, pool, &pgxobserve.PoolOptions{
	PoolName: "primary",
	Interval: 15 * time.Second,
})
go func() {
	if runErr := collector.Run(ctx); runErr != nil && !errors.Is(runErr, context.Canceled) {
		log.Printf("pgx pool collector stopped: %v", runErr)
	}
}()
```

The caller owns the goroutine, `ctx`, `pool`, and `client`. Canceling `ctx` stops the collector
ticker promptly and returns `ctx.Err()` without closing or reconfiguring `pool` or `client`.

### Direct connection (`pgx.ConnectConfig`)

```go
cfg, err := pgx.ParseConfig(os.Getenv("DATABASE_URL"))
if err != nil {
	return err
}
cfg.Tracer = pgxobserve.NewTracer(client, &pgxobserve.Options{
	PoolName:     "direct",
	TraceConnect: true,
})

conn, err := pgx.ConnectConfig(ctx, cfg)
if err != nil {
	return err
}
defer func() { _ = conn.Close(ctx) }()
```

### Composing with existing tracers (`multitracer.New`)

To keep an existing `pgx` tracer (such as a query logger) alongside Observe, combine them with
`github.com/jackc/pgx/v5/multitracer`:

```go
cfg.ConnConfig.Tracer = multitracer.New(
	existingTracer,
	pgxobserve.NewTracer(client, &pgxobserve.Options{
		PoolName:     "primary",
		TraceAcquire: true,
		TraceBatch:   true,
	}),
)
```

## Options and defaults

| Option | Nil `*Options` default | Meaning |
| --- | --- | --- |
| Query tracing | Always enabled | Records `db.query` spans for `Query`, `QueryRow`, and `Exec`. |
| `PoolName` | `""` (omitted on spans; `"default"` on metrics) | Optional static label emitted as `db.client.connection.pool.name` on spans and `pool` on metrics. |
| `TraceAcquire` | `true` | Records `db.pool.acquire` spans for `pgxpool.Acquire`. |
| `TraceConnect` | `false` | Records `db.connect` spans for `pgx.Connect` / `pgx.ConnectConfig`. |
| `TraceBatch` | `false` | Records one aggregate `db.batch` span with `db.batch.size` (no fabricated per-item durations). |
| `TraceCopyFrom` | `false` | Records `db.copy` spans for `pgx.CopyFrom`. |
| `RecordMetrics` | `false` | Emits `db.pool.acquire.duration`, `db.query.duration`, `db.query.errors`, and `db.query.slow` independent of active spans and `TraceAcquire`. |
| `SlowQueryThreshold` | `250ms` | Minimum query duration (`>=`) that increments `db.query.slow` when `RecordMetrics` is `true`. Positive values override `250ms`. |
| `OnError` | `nil` | Receives Observe SDK instrumentation errors without altering `pgx` driver errors. |

### `PoolOptions` defaults

| Option | Nil `*PoolOptions` default | Meaning |
| --- | --- | --- |
| `PoolName` | `"default"` | Static `pool` dimension attached to every emitted pool metric. |
| `Interval` | `15s` | Polling cadence between `pgxpool.Pool.Stat()` snapshots. Negative values fail `Run` with `ErrInvalidInterval` before allocating a timer. |
| `OnError` | `nil` | Receives Observe SDK enqueue errors without stopping collection or replaying past deltas. |

When a non-nil `*Options` is passed, its explicit boolean values are used as-is and copied at
construction time. Passing a `nil` `*observe.Client` returns a safe no-op tracer.

## Span lifecycle and explicit row ownership

- **No orphan roots:** Spans are only started when `ctx` carries an active local Observe span per
  `observe.SpanFromContext`. Calls without a local parent — including background pool maintenance —
  are skipped.
- **Client duration includes row consumption:** `pgx` invokes `TraceQueryEnd` when rows are
  exhausted or closed, not when the first packet arrives.
- **Close `pgx.Rows` before ending the parent span:** Always call `rows.Close()` (including on early
  exit) before ending the parent Observe span; closing rows after the parent root has already ended
  reports `observe.ErrSpanEnded` via `Options.OnError` and drops that query span.
- **`QueryRow` requires `Scan`:** `pgx` does not invoke `TraceQueryEnd` for `QueryRow` until `Scan`
  is called on the returned `pgx.Row`.
- **Close `pgx.BatchResults` before ending the parent span:** `pgx` invokes `TraceBatchEnd` when
  `results.Close()` runs.
- **Transaction statements:** `BEGIN`, `COMMIT`, `ROLLBACK`, `SAVEPOINT`, and `RELEASE` are recorded
  as individual `db.query` statements rather than inferred enclosing transactions.

## Query naming and SQL template trust model

SQL templates passed to `pgx` must be application-owned; never interpolate untrusted user input into
SQL comments or statement text.

`pgxobserve` never collects raw SQL text, arguments, table names, column names, or row contents:

1. **Trusted `sqlc` declaration:** If the complete first line matches
   `-- name: Identifier :command` (ASCII identifier up to 80 characters, known `sqlc` command, and
   no conflicting `-- name:` declaration in leading comments), `db.query.summary` and the span name
   are set to `Identifier`.
2. **Fallback:** Missing, malformed, oversized, or conflicting declarations fall back to an
   allowlisted leading SQL operation keyword (e.g. `SELECT`, `INSERT`, `UPDATE`, `DELETE`, `BEGIN`,
   `COMMIT`, `ROLLBACK`, `SAVEPOINT`, `RELEASE`), or `QUERY`.

## Attributes and error sanitization

| Attribute | Values / notes |
| --- | --- |
| `db.system.name` | Always `"postgresql"` |
| `db.operation.name` | Allowlisted SQL keyword (`SELECT`, `INSERT`, …), `QUERY`, `ACQUIRE`, `CONNECT`, `BATCH`, or `COPY` |
| `db.query.summary` | Validated `sqlc` identifier or allowlisted operation (`db.query` spans) |
| `db.client.connection.pool.name` | Static `Options.PoolName` when non-empty |
| `db.response.returned_rows` | Emitted only when `CommandTag.Select()` is true |
| `db.batch.size` | Number of queued queries on `db.batch` spans |
| `db.response.status_code` | Five uppercase alphanumeric PostgreSQL SQLSTATE characters only; malformed codes, messages, details, DSNs, and identifiers are omitted |

Context cancellation maps to `observe.SpanStatusCanceled`, context deadlines map to
`observe.SpanStatusDeadlineExceeded`, and all other driver failures map to
`observe.SpanStatusInternalError`.

## Metrics and PostgreSQL dashboard

Metrics are emitted by two complementary producers with bounded dimensions only (`pool` on all
series, plus `operation` — allowlisted SQL keyword or `QUERY` — on query series only; never query
names, SQL text, arguments, DSNs, IDs, or error messages):

| Metric | Producer | Type / Unit | Dimensions |
| --- | --- | --- | --- |
| `db.pool.connections.{total,idle,acquired,max,constructing}` | `PoolCollector` (`pgxpool.Stat` snapshots) | Gauge | `pool` |
| `db.pool.acquire`, `db.pool.acquire.canceled`, `db.pool.acquire.empty` | `PoolCollector` (`pgxpool.Stat` count deltas) | Counter | `pool` |
| `db.pool.acquire.duration` | `Tracer` (`RecordMetrics: true`) | Distribution (`millisecond`) | `pool` |
| `db.query.duration` | `Tracer` (`RecordMetrics: true`) | Distribution (`millisecond`) | `pool`, `operation` |
| `db.query.errors`, `db.query.slow` | `Tracer` (`RecordMetrics: true`) | Counter | `pool`, `operation` |

- **No active trace required:** Hook metrics (`RecordMetrics: true`) measure elapsed time with Go's
  monotonic clock and emit samples even when `ctx` has no active parent span, without creating
  orphan root transactions.
- **No synthesized durations:** `PoolCollector` never synthesizes `db.pool.acquire.duration` from
  cumulative `pgxpool.Stat` averages; attach `Tracer` with `RecordMetrics: true` for distributions.
- **Starter dashboard:** Validate and apply the shipped PostgreSQL dashboard in
  [`server/configs/dashboards.postgresql.example.yaml`](../../server/configs/dashboards.postgresql.example.yaml):

```sh
observe dashboards validate --file server/configs/dashboards.postgresql.example.yaml
observe dashboards apply    --file server/configs/dashboards.postgresql.example.yaml --dry-run
observe dashboards apply    --file server/configs/dashboards.postgresql.example.yaml
```

See [`docs/dashboards.md`](../../docs/dashboards.md#postgresql-example-dashboard) for dashboard
schema and CLI details.

## Testing

```sh
# Deterministic callback and classifier unit tests
go test -race -count=1 ./integrations/pgxobserve/...

# Live PostgreSQL integration tests (requires a disposable database)
PGXOBSERVE_TEST_DSN="postgres://user:pass@127.0.0.1:5432/testdb?sslmode=disable" \
  go test -race -count=1 -tags=integration ./integrations/pgxobserve/...
```

## License

MIT. See [LICENSE](../../LICENSE).
