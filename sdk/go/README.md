# Observe Go SDK

[![Go Reference](https://pkg.go.dev/badge/github.com/cafecito-games/observe/sdk/go.svg)](https://pkg.go.dev/github.com/cafecito-games/observe/sdk/go)

The first-party Go producer SDK for [Observe](https://github.com/cafecito-games/observe). It emits
metrics, structured logs, errors, and manually instrumented traces to an Observe ingest server
through an Observe-native API.

- **Independently versioned.** A nested module, tagged `sdk/go/vX.Y.Z`, so your service does not
  take on the server's dependency graph.
- **No third-party runtime dependencies.** Standard library only; nothing is added to your
  service's build. Its own test suite uses `testify`, which never reaches a consumer's build.
- **No Sentry in the public API.** v0.1 uses the server's existing envelope endpoint as a private
  compatibility transport; nothing about that wire format is exported, and a future native endpoint
  will not change your code.
- **Bounded and observable.** Delivery is asynchronous with a bounded queue, explicit sentinel
  errors, and counters. Telemetry is never silently discarded.
- **`log/slog` native.** The `slogobserve` subpackage is a complete `slog.Handler`. For Zap
  applications, see the separate optional
  [`integrations/zapobserve`](../../integrations/zapobserve) module so `sdk/go` keeps zero
  third-party runtime dependencies.

> **Query & Admin API client:** For reading telemetry back or managing alert rule sets and enrolled
> devices from Go, import the self-sufficient `github.com/cafecito-games/observe/sdk/go/client`
> subpackage in this same module (also standard library only at runtime).

## Install

```sh
go get github.com/cafecito-games/observe/sdk/go@latest
```

```go
import observe "github.com/cafecito-games/observe/sdk/go"
```

The module path ends in `go`, so give the import an explicit `observe` name as above; the package
itself is named `observe`.

## Quickstart

```go
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
)

func main() {
	client, err := observe.New(observe.Config{
		Endpoint:    "http://127.0.0.1:8080",
		ProjectID:   "1",
		ProjectKey:  os.Getenv("OBSERVE_PROJECT_KEY"),
		Service:     "game-server",
		ServerID:    "node-1",
		Environment: "production",
		Release:     "game-server@1.4.2",
		OnError:     func(err error) { log.Println("observe:", err) },
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.Shutdown(ctx); err != nil {
			log.Println("observe shutdown:", err)
		}
	}()

	ctx := context.Background()

	if err := client.RecordMetric(ctx, observe.Metric{
		Name:       "game.tick.duration_ms",
		Type:       observe.MetricDistribution,
		Value:      18.4,
		Unit:       "millisecond",
		Attributes: observe.Attributes{"shard": 4},
	}); err != nil {
		log.Println("observe:", err)
	}

	if err := client.Log(ctx, observe.LogRecord{
		Level:      observe.LogWarn,
		Body:       "slow tick detected",
		Attributes: observe.Attributes{"tick": 918_244},
	}); err != nil {
		log.Println("observe:", err)
	}

	if _, err := client.CaptureError(ctx, errors.New("pebble batch commit timed out"), observe.EventOptions{}); err != nil {
		log.Println("observe:", err)
	}
}
```

`Endpoint` is the ingest listener's base URL — **not** a Sentry DSN. `ProjectKey` is the project's
configured public ingestion key (`public_keys_env` in `observe.yaml`), never the Query API bearer
token.

## Configuration

| Field | Default | Meaning |
| --- | --- | --- |
| `Endpoint` | *required* | Absolute `http`/`https` URL of the ingest server, optionally with a reverse-proxy path prefix. Userinfo, query strings, and fragments are rejected. |
| `ProjectID` | *required* | Observe project ID. Rejected if empty, `.`, `..`, or containing `/`, `\`, or a control character. |
| `ProjectKey` | *required unless `CredentialProvider` is set* | The project's public ingestion key for legacy `public`-mode projects. |
| `CredentialProvider` | nil | Refreshable bearer credential provider (`Authorization: Bearer <token>`) for `signed` or `private` ingest projects. Setting both `ProjectKey` and `CredentialProvider` sends both headers for zero-downtime migration. |
| `CredentialRefreshLeeway` | 30s (`DefaultCredentialRefreshLeeway`) when `CredentialProvider` is set | How far before `IngestCredential.ExpiresAt` a cached credential is proactively refreshed. Must be zero when `CredentialProvider` is nil. |
| `Service`, `ServerID`, `Environment`, `Release` | empty | Common values attached to every record, in the fields Observe promotes to queryable columns. |
| `HTTPClient` | private client over `http.DefaultTransport` | Cloned before use, with redirects disabled on the clone. Your client and transport are never mutated or closed. |
| `QueueSize` | 1024 | Maximum accepted records awaiting delivery, counting the batch in flight. |
| `BatchSize` | 100 | Maximum records per envelope. |
| `FlushInterval` | 1s | How long a partial batch waits. |
| `RequestTimeout` | 10s | Bounds one HTTP attempt, not the whole retry sequence. |
| `MaxAttempts` | 3 | Total attempts per envelope, including the first. |
| `OnError` | nil | Receives permanent asynchronous failures. Invoked serially, outside all internal locks; a panic is recovered. |

A per-record attribute or tag naming the same semantic field as a common value wins:

```go
// Reported under environment "canary", not the configured "production".
_ = client.Log(ctx, observe.LogRecord{
	Level:      observe.LogInfo,
	Body:       "canary request",
	Attributes: observe.Attributes{"environment": "canary"},
})
```

### Attributes

Attribute values must be a `string`, a `bool`, any signed integer, an unsigned integer that fits in
`int64`, or a finite `float32`/`float64`. Keys must be non-empty after trimming. Structured values,
NaN, infinity, and overflowing unsigned integers are rejected synchronously. Every map and value is
copied on acceptance, so mutating your map afterwards cannot race with serialization.

## Metrics

```go
_ = client.RecordMetric(ctx, observe.Metric{
	Name: "game.chat.messages", Type: observe.MetricCounter, Value: 3,
})
_ = client.RecordMetric(ctx, observe.Metric{
	Name: "game.players", Type: observe.MetricGauge, Value: 418,
})
_ = client.RecordMetric(ctx, observe.Metric{
	Name: "game.tick.duration_ms", Type: observe.MetricDistribution,
	Value: 18.4, Unit: "millisecond",
})
```

Counter values must be finite and integral; gauge and distribution values must be finite. A zero
`Timestamp` means the SDK's UTC clock at the time of the call.

## Structured logging with `log/slog`

```go
import (
	"log/slog"

	"github.com/cafecito-games/observe/sdk/go/slogobserve"
)

logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
	Level:      slog.LevelInfo,
	AddSource:  true,
	Attributes: observe.Attributes{"component": "worldsim"},
}))

logger.WarnContext(ctx, "slow tick detected",
	slog.Int("tick", 918_244),
	slog.Group("shard", slog.Int("id", 4)),
)
```

- Levels below `Debug` map to `trace`, then `debug`, `info`, `warn`, and `Error` or above to
  `error`.
- Groups are flattened by joining components with `.`, so the group above arrives as `shard.id`.
- Handler attributes apply before record attributes; record attributes win.
- `ReplaceAttr` rewrites or omits (`slog.Attr{}`) non-group attributes following
  `slog.HandlerOptions.ReplaceAttr` semantics, receiving the active group stack.
- `slog.LogValuer` values are resolved. Unsupported kinds are stringified deterministically — never
  as a pointer address, and never by letting a panicking `String` method escape.
- `AddSource` adds `code.file.path`, `code.function.name`, and `code.line.number`.
- Pass a context (`InfoContext`, `WarnContext`, …) to correlate the record with the active span.
- `Handle` returns the client's validation, queue-full, and closed-client errors unless
  `HandlerOptions.OnError` is set, in which case `OnError` receives the error and `Handle` returns
  `nil`.

To fan out logs to both stderr and Observe, wrap both handlers with `slogobserve.NewTeeHandler`:

```go
logger := slog.New(slogobserve.NewTeeHandler(
	slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}),
	slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
		Level:   slog.LevelInfo,
		OnError: func(err error) { localLogger.Error("observe log enqueue failed", "err", err) },
	}),
))
```

> **Avoid `OnError` feedback loops.** Never route `observe.Config.OnError` (or
> `slogobserve.HandlerOptions.OnError`) into a `slogobserve`-backed logger. When Observe delivery
> fails or the queue is full, logging that failure back into Observe can trigger an infinite loop of
> errors. Use a local-only logger such as `slog.New(slog.NewTextHandler(os.Stderr, nil))` for
> `OnError`.

### Structured logging with Zap

Applications already using [`go.uber.org/zap`](https://pkg.go.dev/go.uber.org/zap) can attach the
separate optional [`integrations/zapobserve`](../../integrations/zapobserve) module without adding
Zap to `sdk/go`'s dependency graph:

```sh
go get github.com/cafecito-games/observe/integrations/zapobserve@vX.Y.Z
```

See [`integrations/zapobserve/README.md`](../../integrations/zapobserve/README.md) for usage,
`zap.Config.Build` ordering, trace correlation (`zapobserve.Context`), and flush semantics.

## Errors

```go
eventID, err := client.CaptureError(ctx, err, observe.EventOptions{
	Level:  observe.LogError,
	Tags:   map[string]string{"shard": "4"},
	UserID: "player-4711",
})
```

`CaptureError` captures the call site's Go stack, uses the error's concrete type as the exception
type and its message as the value, and returns the 32-character lowercase hexadecimal event ID the
Query API stores it under (`observe issues`, `observe events get <id>`). A nil error is rejected
synchronously and returns an empty ID; a non-empty ID means the event was accepted into the queue.

### Panic capture and goroutine recovery

For callers that already own `recover()`, `(*Client).CapturePanic` enqueues a panic event with a
stable `"panic"` exception category and the recovered value's concrete Go type without serializing
the panic value or calling `Error()`/`String()` on user objects. Call it synchronously inside the
deferred recovery function so the panicking application frame is preserved in the stack. A `nil`
recovered value is a no-op; `CapturePanic` only enqueues and never flushes on its own.

```go
defer func() {
	if recovered := recover(); recovered != nil {
		if eventID, err := client.CapturePanic(ctx, recovered, observe.EventOptions{
			Tags: map[string]string{"component": "job-runner"},
		}); err == nil && eventID != "" {
			flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = client.Flush(flushCtx)
		}
		panic(recovered)
	}
}()
```

For background goroutines, timers, and scheduled loops outside HTTP recovery, import
`github.com/cafecito-games/observe/sdk/go/observerecovery`:

```go
import "github.com/cafecito-games/observe/sdk/go/observerecovery"

// Noncritical background writer: explicitly suppress propagation so a panic is
// captured, flushed, and terminates only this goroutine without restarting it.
observerecovery.Go(ctx, client, observerecovery.Options{
	Name:         "noncritical-metrics-writer",
	Suppress:     true,
	FlushTimeout: 2 * time.Second,
	OnError:      func(err error) { localLogger.Error("observe recovery failed", "err", err) },
}, func(workerCtx context.Context) {
	runWriter(workerCtx)
})
```

- `observerecovery.Recover(ctx, client, opts)` must be called directly in a `defer` statement
  (`defer observerecovery.Recover(ctx, client, opts)`). On normal returns it neither captures nor
  flushes.
- By default (`Suppress: false`), `Recover` and `Go` re-panic the exact original recovered value
  after reporting and bounded flushing (even when telemetry fails). An unhandled re-panic on a
  goroutine terminates the Go process.
- `FlushTimeout` defaults to `2s` (`observerecovery.DefaultFlushTimeout`) using a fresh bounded
  background context so delivery still proceeds when the caller's `ctx` is already canceled; a
  negative duration skips flushing. `Recover` never calls `client.Shutdown`.
- Avoid nesting multiple reporting boundaries along the same propagation path: each propagating
  `Recover` (or manual `CapturePanic`) reports independently and can emit duplicate events.

## Tracing and HTTP propagation

```go
ctx, root, err := client.StartSpan(ctx, observe.SpanOptions{
	Name:      "world.tick.step",
	Operation: "game.tick",
})
if err != nil {
	return err
}

childCtx, child, err := client.StartSpan(ctx, observe.SpanOptions{
	Name:      "scan mobs",
	Operation: "ecs.ai.perception",
})
if err != nil {
	return err
}
_ = child.SetAttribute("mobs", 480)

// Metrics, logs, and errors produced under the span inherit its trace and span IDs.
_ = client.Log(childCtx, observe.LogRecord{Level: observe.LogInfo, Body: "scanning"})

_ = child.End(observe.SpanStatusOK)
// Every child must be ended before the root; otherwise End returns ErrOpenSpans.
_ = root.End(observe.SpanStatusOK)
```

Ending the root serializes one transaction containing every finished child span and enqueues it.
`End` is idempotent for the same status; a second call with a different status returns
`ErrSpanEnded`. Identifiers come only from `crypto/rand`, and a failure of that source is returned
rather than worked around.

Propagate the trace across a service boundary with W3C Trace Context (`traceparent`, version `00`
only — `baggage`, sampling, and `tracestate` are out of scope for v0.1):

```go
// Outbound: replace traceparent with the active span.
request, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
if err := observe.InjectHTTP(ctx, request.Header); err != nil {
	// ErrNoSpan means nothing was active; the header is untouched.
}

// Inbound: join the caller's trace, failing closed on untrusted input.
func handler(w http.ResponseWriter, r *http.Request) {
	ctx, err := observe.ExtractHTTP(r.Context(), r.Header)
	if err != nil {
		// ErrInvalidTraceparent: ctx is returned unchanged, so a bad header
		// simply starts a new trace.
		ctx = r.Context()
	}
	ctx, span, _ := client.StartSpan(ctx, observe.SpanOptions{
		Name: r.URL.Path, Operation: "http.server",
	})
	defer func() { _ = span.End(observe.SpanStatusOK) }()
	// ...
}
```

### HTTP server middleware with Chi v5

For [`github.com/go-chi/chi/v5`](https://pkg.go.dev/github.com/go-chi/chi/v5) routers, wire
`observehttp.Middleware` inside the Chi router before registering handlers and supply a
`RouteNamer` that reads `chi.RouteContext(request.Context()).RoutePattern()` after dispatch:

```go
import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observehttp"
)

func chiRouteNamer(request *http.Request) string {
	routeContext := chi.RouteContext(request.Context())
	if routeContext == nil {
		return ""
	}
	return strings.TrimSpace(routeContext.RoutePattern())
}

func newRouter(client *observe.Client) http.Handler {
	router := chi.NewRouter()

	router.Use(observehttp.Middleware(client, &observehttp.MiddlewareOptions{
		RouteNamer: chiRouteNamer,
		Skip: func(request *http.Request) bool {
			return request.URL.Path == "/healthz"
		},
	}))
	router.Use(middleware.Recoverer)

	router.Get("/healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("ok"))
	})

	router.Get("/accounts/{id}", handleGetAccount(client))
	router.Mount("/api/v1/accounts", newAccountsRouter(client))

	return router
}

func handleGetAccount(client *observe.Client) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		_, childSpan, err := client.StartSpan(request.Context(), observe.SpanOptions{
			Name:      "accounts.load",
			Operation: "db.query",
		})
		if err == nil {
			_ = childSpan.SetAttribute("db.system", "sqlite")
			_ = childSpan.End(observe.SpanStatusOK)
		}

		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("account ok"))
	}
}
```

- **Route template and span name:** Return the Chi route template alone (for example
  `"/accounts/{id}"` or `"/api/v1/accounts/{id}"`) so `http.route` stays a low-cardinality template
  while `http.request.method` records the HTTP verb. Note that `MiddlewareOptions.RouteNamer`
  currently sets **both** `http.route` and the span (transaction) name when it returns a non-empty
  string.
- **Unmatched routes and missing context:** Always return `""` when `chi.RouteContext` is nil or
  `RoutePattern()` is empty — never fall back to `request.URL.Path`. When `RouteNamer` returns `""`,
  `observehttp.Middleware` falls back to the HTTP method alone and omits `http.route`, keeping raw
  paths and query strings out of traces. Top-level 404/405 requests use the method-only fallback;
  unmatched requests inside a `Mount` resolve to the mount's low-cardinality wildcard template
  (such as `"/api/v1/accounts/*"`).
- **Recovery middleware placement:** Register `middleware.Recoverer` **after**
  `observehttp.Middleware` so recovered panics write HTTP `500` through the middleware's wrapped
  `http.ResponseWriter`, recording `http.response.status_code = 500`, `SpanStatusInternalError`,
  and the matched `http.route` without crashing the server.
- **Child spans and `Skip`:** Handlers receive the active server span on `request.Context()`, so
  `client.StartSpan(request.Context(), ...)` attaches child spans to the request trace. Use `Skip`
  to bypass tracing for health checks such as `/healthz`.

See the complete, tested example module in [`examples/go/chi`](../../examples/go/chi) (kept outside
`sdk/go/go.mod` so the SDK retains zero third-party runtime dependencies).

### PostgreSQL tracing with `pgx/v5`

Applications using [`github.com/jackc/pgx/v5`](https://pkg.go.dev/github.com/jackc/pgx/v5) can
attach the separate optional [`integrations/pgxobserve`](../../integrations/pgxobserve) module to
record PostgreSQL queries, pool acquisition, connection dialing, batches, and copy operations as
child spans with automatic `sqlc` query naming and no raw SQL payloads:

```sh
go get github.com/cafecito-games/observe/integrations/pgxobserve@vX.Y.Z
```

See [`integrations/pgxobserve/README.md`](../../integrations/pgxobserve/README.md) for pool and
direct connection setup, `multitracer.New` composition, and explicit row/`BatchResults` lifecycle
rules.

## Background workers (`observeworker`)

Use `github.com/cafecito-games/observe/sdk/go/observeworker` to give each scheduled batch, queue
delivery, or PostgreSQL `LISTEN`/`NOTIFY` handler its own finite trace (`operation: "worker.run"`).
Wait on tickers, queues, or notification channels **outside** `observeworker.Run` so idle waits are
not traced, and pass a static, low-cardinality job kind as the name (never an item ID):

```go
import "github.com/cafecito-games/observe/sdk/go/observeworker"

// Scheduled batch: one Run per tick after the idle wait.
for {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ticker.C:
		err := observeworker.Run(ctx, client, "billing.invoice_sync", func(workCtx context.Context) error {
			// Pass workCtx to logs, database queries (e.g. pgxobserve), and outbound HTTP calls.
			// Close rows and join any child goroutines before returning.
			return syncInvoices(workCtx)
		})
		if err != nil {
			localLogger.Error("invoice sync failed", "err", err)
		}
	}
}
```

```go
// Notification handler: one Run per notification after WaitForNotification returns.
for {
	notification, err := conn.WaitForNotification(ctx)
	if err != nil {
		return err
	}
	err = observeworker.Run(ctx, client, "pg.notify.invoices", func(workCtx context.Context) error {
		return handleNotification(workCtx, notification.Payload)
	})
	if err != nil {
		localLogger.Error("notification handler failed", "err", err)
	}
}
```

- **Parenting and correlation:** Independent invocations produce distinct transactions; nested runs
  or runs called under an existing span become child spans in that trace. `ctx` deadlines,
  cancellation, values, and parentage are preserved, and `fn` runs synchronously exactly once even
  if `StartSpan` fails (receiving the original `ctx`). A `nil` or no-op client passes through.
- **Joining work and closing rows:** Every child span started under `workCtx` (such as database
  queries or nested worker runs) must end before `fn` returns. Close `sql.Rows`/`pgx.Rows` and join
  any goroutines using `workCtx` before returning; otherwise ending a root span returns
  `observe.ErrOpenSpans` to `Options.OnError` and leaves the root open. `observeworker` never
  force-closes unrelated spans, flushes per item, or shuts down the client.
- **Status mapping and opt-in capture (`RunWithOptions`):** Returning `nil` marks the span `ok`.
  Errors matching `context.Canceled` or `context.DeadlineExceeded` map to `cancelled` and
  `deadline_exceeded`; other errors map to `internal_error`. Application errors are always returned
  unchanged and are never passed to `OnError`.
  - `CaptureErrors` (default `false`): when `true`, captures non-cancellation, non-deadline errors
    once inside the active span via `CaptureError`. Because `CaptureError` records the error's
    concrete type and `Error()` string, ensure returned errors do not embed secrets, credentials, or
    sensitive user data when `CaptureErrors` is enabled.
  - `CapturePanics` (default `false`): on panic, `observeworker` always marks the span
    `internal_error`, ends it, and re-panics the identical value. When `CapturePanics` is `true`, it
    also calls `CapturePanic` synchronously inside the active span before ending the span. **Choose
    one panic reporting boundary:** if an outer goroutine wrapper (`observerecovery.Recover` or
    `observerecovery.Go`) already captures panics, leave `CapturePanics` `false` here to avoid
    duplicate panic events.
  - `OnError`: receives only SDK failures (`StartSpan`, `CaptureError`, `CapturePanic`, `Span.End`,
    including `ErrOpenSpans`). Panics inside `OnError` are recovered so diagnostic callback failures
    never alter application results or mask re-panicked values. Do not route `OnError` into an
    Observe-backed logger.

## Flush, shutdown, and stats

```go
// Wait for everything accepted before this call.
if err := client.Flush(ctx); err != nil {
	log.Println("observe flush:", err)
}

stats := client.Stats()
log.Printf("enqueued=%d sent=%d retried=%d queue_full=%d failed=%d",
	stats.Enqueued, stats.Sent, stats.Retried, stats.QueueFull, stats.Failed)
```

- `Flush` establishes a sequence watermark and waits until every record accepted before the call is
  delivered or permanently failed, returning the retained failures covering `<= watermark`. Because
  failures are retained across the client's lifetime (up to `256` batches), a permanent failure on an
  earlier batch will continue to be returned by subsequent `Flush` calls on the same `Client`; use
  `FlushWithResult` with an advancing `AfterSequence` cursor when you need per-batch recovery on one
  `Client`. A context timeout returns the context's error and deletes no pending work; a later
  `Flush` can continue waiting.
- `FlushWithResult` evaluates a defined half-open sequence range `(AfterSequence, Watermark]` and
  returns a `FlushResult` with `Delivered`, `Failed`, and `Pending` counts alongside a classified
  error. See [Range-scoped flush outcomes and recovery](#range-scoped-flush-outcomes-and-recovery)
  below.
- `Shutdown` stops accepting telemetry, flushes what was accepted, and terminates the worker. It is
  safe to call concurrently and repeatedly. If its context expires it returns the context's error
  without discarding work or reporting completion, and a later `Shutdown` can finish the job.
- Producer calls after `Shutdown` return `ErrClosed`.

### Range-scoped flush outcomes and recovery

Each record accepted into the delivery queue receives a monotonically increasing 1-based sequence
number (`Client.Sequence()` returns the highest accepted sequence so far). `FlushWithResult`
evaluates the half-open sequence interval `(AfterSequence, Watermark]`:

- **Range boundaries:** Passing `FlushOptions{}` covers `(0, currentWatermark]` (every record
  accepted before the call). Passing `AfterSequence` from a prior `FlushResult.Watermark` or
  `Client.Sequence()` covers only records accepted after that point, so older historical failures
  outside the range do not poison subsequent flushes. Passing a prior `FlushResult.Watermark` in
  `FlushOptions.Watermark` fixes the upper bound so a caller can resume waiting on the exact same
  range after `ErrFlushIncomplete` even while concurrent producers enqueue later records. When
  `AfterSequence == Watermark`, the range is empty and `FlushWithResult` returns immediately with
  zero counts and a `nil` error. Passing an `AfterSequence` or `Watermark` past the client's
  current sequence (or a non-zero `Watermark < AfterSequence`) fails closed with
  `ErrInvalidFlushRange`.
- **Concurrent callers and watermark-spanning batches:** `FlushWithResult` does not mutate any
  shared client cursor. Concurrent callers observe the objective delivery outcomes of their own
  `(AfterSequence, Watermark]` ranges independently without consuming or erasing each other's
  failures. When a single delivered or failed batch spans `AfterSequence` or `Watermark`, only the
  records falling inside `(AfterSequence, Watermark]` are counted.
- **Error classification and timeouts:**
  - `err == nil` guarantees every record in `(AfterSequence, Watermark]` was confirmed delivered
    (`Pending == 0`, `Failed == 0`, `!HistoryTruncated`).
  - `errors.Is(err, observe.ErrFlushIncomplete)` is true if and only if the caller's context
    expired or was canceled while `result.Pending > 0` (the error also wraps `ctx.Err()`).
    Pending records are kept in the queue; callers should keep waiting on the same
    `(AfterSequence, Watermark]` range rather than re-enqueuing.
  - `errors.Is(err, observe.ErrDeliveryFailed)` is true when one or more records in the range
    permanently failed delivery (`result.Failed > 0`) or bounded failure history eviction reached
    into the range (`result.HistoryTruncated`, which also wraps `observe.ErrFailureHistoryTruncated`).
    Always distinguish caller wait expiry from an exhausted HTTP attempt under `RequestTimeout`
    using `ErrFlushIncomplete` vs `ErrDeliveryFailed` (never bare `errors.Is(err, context.DeadlineExceeded)`).
  - If earlier records in the range permanently failed before the caller's context expired while
    later records remained pending, `err` wraps both `ErrFlushIncomplete` and `ErrDeliveryFailed`,
    and `FlushResult` reports `Delivered`, `Failed`, and `Pending` at return time (`Delivered +
    Failed + Pending == Total()` unless the range splits a mixed evicted failure window, in which
    case `HistoryTruncated` is true and records in the split evicted slice are excluded from
    `Delivered` and `Failed` while `Pending` remains exact). Keep waiting on the same range until
    `Pending == 0` before re-enqueuing.
- **Recovery and bounded failure history:** After a permanent delivery failure, advance your cursor
  to `result.Watermark`, re-enqueue the failed batch on the same `Client`, and call
  `FlushWithResult(ctx, observe.FlushOptions{AfterSequence: cursor})`. A `nil` error confirms every
  record in the retry range was delivered, even if earlier failures overflowed the client's bounded
  retained failure buffer (`256` batches).

```go
cursor := client.Sequence()
batch := []observe.LogRecord{
	{Level: observe.LogInfo, Body: "checkpointed line 1"},
	{Level: observe.LogInfo, Body: "checkpointed line 2"},
}

enqueue := func() error {
	for _, record := range batch {
		if err := client.Log(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

if err := enqueue(); err != nil {
	return err
}

var waitWatermark uint64
for {
	flushCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	result, err := client.FlushWithResult(flushCtx, observe.FlushOptions{
		AfterSequence: cursor,
		Watermark:     waitWatermark,
	})
	cancel()

	switch {
	case err == nil:
		// All records in (cursor, result.Watermark] were confirmed delivered.
		// Safe to advance any external checkpoint and move the cursor forward.
		cursor = result.Watermark
		waitWatermark = 0
		return nil

	case errors.Is(err, observe.ErrFlushIncomplete):
		// Caller stopped waiting while result.Pending records are still queued
		// or in flight. Keep waiting on the exact same range until Pending
		// reaches 0 before re-enqueuing, even if earlier records in the range
		// already failed.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		waitWatermark = result.Watermark

	case errors.Is(err, observe.ErrDeliveryFailed):
		// Every record in (cursor, result.Watermark] is now terminal (Pending == 0),
		// and delivery permanently failed for part or all of the range (or history
		// was truncated). Move past the failed range, re-enqueue, and retry.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cursor = result.Watermark
		waitWatermark = 0
		if err := enqueue(); err != nil {
			return err
		}

	default:
		return err
	}
}
```

### Sentinel errors

Classify every error with `errors.Is`:

| Error | Meaning |
| --- | --- |
| `ErrInvalidConfig` | `New` rejected the configuration. No goroutine was started. |
| `ErrInvalidTelemetry` | Synchronous validation failure. Queue state is unchanged and no HTTP was emitted. |
| `ErrQueueFull` | The queue is at capacity. Nothing already accepted was evicted. |
| `ErrClosed` | The client has been shut down. |
| `ErrNoSpan` | `InjectHTTP` found no active span; the header is unchanged. |
| `ErrInvalidTraceparent` | `ExtractHTTP` rejected the inbound header; the context is unchanged. |
| `ErrSpanEnded` | A span was ended twice with different statuses, or mutated after ending. |
| `ErrOpenSpans` | A root span was ended while a child was still open. The root stays open. |
| `ErrFlushIncomplete` | `FlushWithResult` stopped waiting because the caller's context expired or was canceled while `Pending > 0`. Wraps `ctx.Err()`. |
| `ErrDeliveryFailed` | `FlushWithResult` observed permanent delivery failures (`Failed > 0`) or truncated failure history in the covered range. |
| `ErrFailureHistoryTruncated` | Bounded failure history eviction reached into the range covered by `FlushWithResult` (returned together with `ErrDeliveryFailed`). |
| `ErrInvalidFlushRange` | `FlushWithResult` was given an `AfterSequence` or `Watermark` outside the client's accepted sequence range, or a non-zero `Watermark < AfterSequence`. |

## Delivery, retry, and duplicates

Workers drain the queue first-in-first-out in envelopes of at most `BatchSize`, triggered by batch
size, the flush interval, `Flush`, or `Shutdown`. Each envelope's bytes, identifiers, and timestamps
are serialized once and reused byte-for-byte across retries.

- **Retried:** HTTP 408, 425, 429, and 5xx, and transient network failures: a refused, reset, or
  unreachable connection, a dial or read timeout, a DNS timeout or temporary resolver failure, and
  a response the server cut short.
- **Permanent:** every other 3xx and 4xx (including redirects), and network failures that will not
  resolve themselves, such as an unresolvable host or a certificate the SDK cannot verify. These
  fail on the first attempt rather than consuming the retry budget.
- **Backoff:** exponential with jitter, capped at 30 seconds. A delay the server advertises is
  honored **in full and uncapped** — a valid `Retry-After`, and on a 429 the longest applicable
  `X-Sentry-Rate-Limits` delay — because retrying inside the window the server named would spend
  every remaining attempt on certain rejections. Canceling a `Flush`, `FlushWithResult`, or
  `Shutdown` context ends the caller's wait immediately without canceling the background delivery
  worker or discarding pending retries, so a long advertised delay cannot block a caller past its
  own deadline. Malformed delay headers fall back to exponential backoff and are never treated as
  success.
- **Exhaustion:** the batch is marked failed, `OnError` is called, `Stats().Failed` rises, and the
  covering `Flush` reports it. Nothing is silently dropped.

> **Delivery is at-least-once.** If a response is lost after the server has already accepted an
> envelope (an ambiguous HTTP timeout), a retry or caller replay after `ErrDeliveryFailed` can store
> the same telemetry twice: the ingest server offers no general idempotency ledger. Treat counters
> as approximate across a delivery failure, prefer gauges and distributions where an exact count
> matters, and never advance an external checkpoint until `Flush` or `FlushWithResult` confirms
> delivery (`err == nil`). See
> [`docs/logs.md`](../../docs/logs.md#delivery-retries-flush-guarantees-and-checkpointing) for a
> full ambiguous-timeout walkthrough and for Query API log identity (`(utc_partition_day, id)`) and
> opaque cursor pagination details.

## Key security and refreshable credentials

- `ProjectKey` and every bearer token returned by `CredentialProvider` (both active and recently rotated or expired tokens) are redacted from every returned error, `OnError` argument, and `Stats` value, and authentication headers are never included in error messages.
- Redirects are never followed, including same-origin ones, so neither `X-Sentry-Auth` nor `Authorization: Bearer` can be forwarded to another origin. A 3xx is classified as a permanent failure.
- Read static keys from the environment or a secret manager; do not commit them.

```go
client, err := observe.New(observe.Config{
	Endpoint:   os.Getenv("OBSERVE_ENDPOINT"),
	ProjectID:  os.Getenv("OBSERVE_PROJECT_ID"),
	ProjectKey: os.Getenv("OBSERVE_PROJECT_KEY"),
})
```

### Signed and private ingest projects (`CredentialProvider`)

For Observe projects configured with `ingest_policy.mode: signed` or `ingest_policy.mode: private`
(see [docs/ingest-auth.md](../../docs/ingest-auth.md)), supply a `CredentialProvider` (or adapt a
function with `CredentialProviderFunc`) instead of embedding a static `ProjectKey`:

```go
client, err := observe.New(observe.Config{
	Endpoint:  os.Getenv("OBSERVE_ENDPOINT"),
	ProjectID: os.Getenv("OBSERVE_PROJECT_ID"),
	CredentialProvider: observe.CredentialProviderFunc(func(ctx context.Context) (observe.IngestCredential, error) {
		token, expiresAt, err := fetchShortLivedIngestToken(ctx)
		if err != nil {
			return observe.IngestCredential{}, err
		}
		return observe.IngestCredential{
			Token:     token,
			ExpiresAt: expiresAt,
		}, nil
	}),
	CredentialRefreshLeeway: observe.DefaultCredentialRefreshLeeway, // 30s default
})
```

- **Proactive refresh & coalescing:** Cached credentials are proactively refreshed
  `CredentialRefreshLeeway` before `ExpiresAt`. Concurrent callers racing on an initial fetch,
  expiry, or `401` invalidation share a single in-flight `Token(ctx)` call while honoring each
  waiter's cancellation independently.
- **Short-TTL & non-expiring credentials:** If a freshly minted credential's remaining lifetime is
  within `CredentialRefreshLeeway`, the SDK uses it for the current attempt without looping and
  refreshes at half its remaining lifetime. Leaving `ExpiresAt` zero caches a rotatable key until a
  `401` response invalidates it.
- **Fail-closed validation & refusal handling:** Empty, malformed (whitespace/control characters),
  oversized (`> 4096` bytes), or already-expired tokens fail closed without sending an HTTP
  request. On HTTP `401`, the SDK invalidates the rejected token and performs at most one forced
  refresh-and-retry within `MaxAttempts` (failing fast if the provider returns the same token).
  HTTP `403` never retries, and HTTP `429` preserves `Retry-After` and `X-Sentry-Rate-Limits`
  backoff.
- **Zero-downtime migration:** Setting both `ProjectKey` and `CredentialProvider` sends both
  `X-Sentry-Auth` and `Authorization: Bearer <token>` so clients can roll out ahead of switching a
  project from `public` to `signed` or `private`.

## Compatibility transport

v0.1 posts to the ingest server's existing `POST /api/{project_id}/envelope/` endpoint, which is
unchanged and fully supported. That framing lives entirely in the SDK's internal `wire` package:
no envelope, item, or header name appears in any exported identifier. Observe's Sentry-compatible
ingestion keeps working side by side, so a service can migrate one producer at a time.

## Versioning

The SDK is released independently of the server:

- Tags are `sdk/go/v0.1.0`, then `sdk/go/v0.x.y`.
- A future v2 would use the matching `/v2` module suffix
  (`github.com/cafecito-games/observe/sdk/go/v2`).
- `go get github.com/cafecito-games/observe/sdk/go@vX.Y.Z` resolves those tags; the repository root
  module's own tags are separate.

While the SDK is at v0, minor releases may change the API. The compatibility transport is an
implementation detail and may be replaced in a minor release without changing this API.

## Development

From the repository root:

```sh
task sdk:build          # CGO_ENABLED=0 build with GOWORK=off
task sdk:test:race      # unit tests with the race detector
task sdk:lint           # golangci-lint
task sdk:tidy:check     # verify go.mod/go.sum are tidy and list the module graph
task sdk:integration    # black-box round trip against a live Observe server
task ci                 # everything above for both modules
```

`task sdk:integration` starts a real Observe server, runs the SDK producer as a separate process
built from this module with `GOWORK=off`, and verifies through the Query API that the metrics, slog
record, captured error, root transaction, and child span were stored and share one trace ID. The
modules are never joined by a `replace` directive.

## License

MIT. See [LICENSE](../../LICENSE).
