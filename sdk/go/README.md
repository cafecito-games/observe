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
- **`log/slog` native.** The `slogobserve` subpackage is a complete `slog.Handler`.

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
| `ProjectKey` | *required* | The project's public ingestion key. |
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
  delivered or permanently failed, returning the failures covering that range. A context timeout
  returns the context's error and deletes no pending work; a later `Flush` can continue waiting.
- `Shutdown` stops accepting telemetry, flushes what was accepted, and terminates the worker. It is
  safe to call concurrently and repeatedly. If its context expires it returns the context's error
  without discarding work or reporting completion, and a later `Shutdown` can finish the job.
- Producer calls after `Shutdown` return `ErrClosed`.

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
  every remaining attempt on certain rejections. Each wait is cancelled by the caller's `Flush` or
  `Shutdown` context, so a long advertised delay cannot outlast a shutdown deadline. Malformed
  delay headers fall back to exponential backoff and are never treated as success.
- **Exhaustion:** the batch is marked failed, `OnError` is called, `Stats().Failed` rises, and the
  covering `Flush` reports it. Nothing is silently dropped.

> **Delivery is at-least-once.** If a response is lost after the server has already accepted an
> envelope, the retry can store the same telemetry twice: the ingest server offers no general
> idempotency ledger. Treat counters as approximate across a delivery failure, and prefer gauges and
> distributions where an exact count matters.

## Key security

- `ProjectKey` is redacted from every returned error, `OnError` argument, and `Stats` value, and the
  authentication header is never included in an error message.
- Redirects are never followed, including same-origin ones, so the key cannot be forwarded to
  another origin. A 3xx is classified as a permanent failure.
- Read the key from the environment or a secret manager; do not commit it. It only grants write
  access to one project's ingest endpoint, but it is still a credential.

```go
client, err := observe.New(observe.Config{
	Endpoint:   os.Getenv("OBSERVE_ENDPOINT"),
	ProjectID:  os.Getenv("OBSERVE_PROJECT_ID"),
	ProjectKey: os.Getenv("OBSERVE_PROJECT_KEY"),
})
```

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
