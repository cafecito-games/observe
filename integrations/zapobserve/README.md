# Observe Zap Integration (`zapobserve`)

[![Go Reference](https://pkg.go.dev/badge/github.com/cafecito-games/observe/integrations/zapobserve.svg)](https://pkg.go.dev/github.com/cafecito-games/observe/integrations/zapobserve)

An optional, pure-Go [Zap](https://pkg.go.dev/go.uber.org/zap) core for the
[Observe Go SDK](../../sdk/go). Applications already using Zap can keep their
existing logger, outputs, and call sites while shipping structured,
trace-correlated logs to Observe — without adding a Zap dependency to `sdk/go`.

## Install

```sh
go get github.com/cafecito-games/observe/integrations/zapobserve@vX.Y.Z
```

Or track the latest release:

```sh
go get github.com/cafecito-games/observe/integrations/zapobserve@latest
```

## Quickstart

Attach Observe to a `zap.Config` with `zapobserve.WithClient`:

```go
package main

import (
	"context"
	"log"
	"os"
	"time"

	"go.uber.org/zap"

	"github.com/cafecito-games/observe/integrations/zapobserve"
	observe "github.com/cafecito-games/observe/sdk/go"
)

func main() {
	client, err := observe.New(observe.Config{
		Endpoint:   os.Getenv("OBSERVE_ENDPOINT"),
		ProjectID:  os.Getenv("OBSERVE_PROJECT_ID"),
		ProjectKey: os.Getenv("OBSERVE_PROJECT_KEY"),
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	}()

	cfg := zap.NewProductionConfig()
	logger, err := cfg.Build(zapobserve.WithClient(client, &zapobserve.Options{
		Level: cfg.Level,
	}))
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = logger.Sync() }()

	ctx := context.Background()
	logger.Named("checkout").With(zapobserve.Context(ctx)).
		Info("order placed", zap.Int64("order.id", 4711))
}
```

### Other construction styles

- **Attach to an existing logger:**
  `logger = existingLogger.WithOptions(zapobserve.WithClient(client, nil))`
- **Standalone core or custom tee:**
  `logger := zap.New(zapobserve.NewCore(client, nil))`
- **Sugared logger:**
  `logger.Sugar().Infow("order placed", "order.id", 4711)`

Passing a `nil` client leaves an existing core unchanged (`WithClient`) or
returns `zapcore.NewNopCore()` (`NewCore`). Passing `nil` options defaults to
`zapcore.InfoLevel` and a 2-second flush timeout.

## Trace correlation (`zapobserve.Context`)

Attach a `context.Context` carrying an active Observe span via `With` or on a
single log call:

```go
reqLogger := logger.With(zapobserve.Context(ctx))
reqLogger.Info("processing request")

// Override for one call:
reqLogger.Info("child step", zapobserve.Context(childCtx))

// Reset to background:
reqLogger.Info("uncorrelated", zapobserve.Context(nil))
```

`zapobserve.Context` uses an unexported `zapcore.SkipType` marker, so sibling
Zap cores ignore it and never emit raw context values into console or JSON
outputs.

## `zap.Config.Build` ordering, sampling, and redaction

`zap.Config.Build` applies `InitialFields` and `Sampling` before running user
options passed to `Build`. Because `WithClient` tees the Observe core onto the
existing core:

- Earlier `With` fields, `Config.InitialFields`, `Config.Sampling`, existing
  level thresholds, and core-specific redaction do **not** automatically
  propagate to the Observe branch.
- **Dynamic levels:** pass `cfg.Level` in `Options.Level` so `AtomicLevel`
  updates apply to both outputs.
- **Shared fields:** attach them with `logger.With(...)` **after** `WithClient`
  is applied.
- **Redaction:** sanitize or redact sensitive values before fan-out rather than
  inside only one core.
- **Uniform sampling:** set `cfg.Sampling = nil` and wrap the combined core in
  a single `zapcore.NewSamplerWithOptions(zapcore.NewTee(localCore, observeCore), ...)`.

## Field conversion and precedence

Attributes are flattened with `.` separators. When the same flattened key
appears more than once, the last value wins in this order:

1. `Options.Attributes` (snapshotted at construction)
2. Metadata (`logger.name`, and `code.file.path` / `code.function.name` /
   `code.line.number` when `Options.AddSource` is true and Zap captures a
   defined caller, e.g. via `zap.AddCaller()`)
3. Bound `With` fields (snapshotted with their active namespace at `With` time)
4. Per-call fields

Automatic Zap stack traces (`entry.Stack`) are omitted; each accepted Zap entry
emits exactly one Observe log record and never creates an Observe issue.

| Zap input | Observe attribute value |
| --- | --- |
| Strings, bools, signed ints, finite floats, unsigned ints fitting `int64` | Native SDK scalars |
| Larger unsigned ints, nonfinite floats, complex numbers | Decimal text, Go nonfinite tokens (`NaN`, `+Inf`, `-Inf`), Go complex text |
| Times, durations, errors | UTC RFC3339Nano, `duration.String()`, error message under original key |
| Namespace, Object, Inline | Dotted path, nested dotted members, members at current path |
| Arrays, reflected composites, binary, byte strings | Compact JSON text, base64, string |

`zap.Skip()` fields are ignored. Failed object, array, or reflected marshaling
preserves valid sibling fields and surfaces the failure as `<key>Error` without
dumping raw contexts or pointer addresses.

## Error handling, `Sync`, and `Shutdown`

- **Enqueue errors:** Ordinary `Write` calls enqueue asynchronously via
  `client.Log` and return synchronous SDK errors (`ErrInvalidTelemetry`,
  `ErrQueueFull`, `ErrClosed`) to Zap. Setting `Options.OnError` invokes the
  callback once per failed `Write` and suppresses the enqueue error.
- **Callback constraints:** `Options.OnError` may be called concurrently from
  any goroutine that logs. Never route `Options.OnError` or
  `observe.Config.OnError` (asynchronous delivery failures) into a logger
  backed by this core, as doing so can recurse indefinitely.
- **`Sync`:** Calls `client.Flush` with a fresh background context bounded by
  `Options.FlushTimeout` (2 seconds when non-positive). It flushes all prior
  telemetry on the client, returns any flush error, retains pending work on
  timeout so a later `Sync` can finish delivery, and **never** calls
  `client.Shutdown`.
- **Terminal writes (`DPanic`, `Panic`, `Fatal`):** Accepted `DPanic` (mapped
  to `error`), `Panic`, and `Fatal` (mapped to `fatal`) entries attempt a
  best-effort `Sync` inside `Write` even if enqueueing failed, joining any
  unsuppressed errors. Note that this adds flush latency to `DPanic` entries
  even outside development mode. Zap still owns panic/exit behavior.
- **Shutdown:** Applications own `client.Shutdown(ctx)` and should call it
  after their final `logger.Sync()`.

## License

MIT. See [LICENSE](../../LICENSE).
