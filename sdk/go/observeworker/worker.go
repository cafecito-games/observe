// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package observeworker traces individual background work items such as
// scheduled batches, queue deliveries, and PostgreSQL LISTEN/NOTIFY handlers.
//
// Each call to Run or RunWithOptions creates one finite span with operation
// "worker.run", passes the span's context synchronously to the callback, and
// ends the span before returning. Independent invocations produce distinct
// transactions; invocations called with a context that already carries an
// active Observe span become child spans in that trace.
//
// Do not wrap an entire worker loop or idle wait (such as waiting on a ticker
// or a notification channel) in a single Run call. Call Run once per work item
// after the idle wait completes, and use a static, low-cardinality job kind as
// the name (for example "billing.invoice_sync", never an item ID).
//
// Joining work and closing resources: every child span started inside fn (such
// as database queries or nested worker runs) must finish before fn returns.
// Close database rows and join any goroutines that use the span context before
// returning from fn; otherwise Span.End on a root span returns
// observe.ErrOpenSpans and leaves the root span open.
package observeworker

import (
	"context"
	"errors"

	observe "github.com/cafecito-games/observe/sdk/go"
)

const operationName = "worker.run"

// Options configures RunWithOptions.
type Options struct {
	// CaptureErrors, when true, records non-cancellation, non-deadline errors
	// returned by the callback once inside the active span via
	// (*observe.Client).CaptureError. Defaults to false so expected or retried
	// job failures do not automatically create Observe issues.
	//
	// Error-message sensitivity: CaptureError records the error's concrete type
	// and Error() string as the exception value. Ensure returned errors do not
	// contain secrets, tokens, or sensitive user data when CaptureErrors is
	// enabled.
	CaptureErrors bool

	// CapturePanics, when true, records a recovered panic synchronously inside
	// the active span via (*observe.Client).CapturePanic before ending the span
	// and re-panicking the identical value. Defaults to false.
	//
	// Choose one panic reporting boundary: if an outer goroutine wrapper (such
	// as observerecovery.Recover or observerecovery.Go) also captures panics,
	// leave CapturePanics false here to avoid duplicate panic events.
	CapturePanics bool

	// OnError, when non-nil, receives SDK-originated errors from StartSpan,
	// CaptureError, CapturePanic, or Span.End (including observe.ErrOpenSpans).
	// Application errors returned by the callback are never passed to OnError.
	// Panics inside OnError are recovered so diagnostic callback failures never
	// alter the application result or mask a re-panicked value.
	//
	// Do not route OnError into an Observe-backed logger, which can trigger a
	// feedback loop when delivery fails or the queue is full.
	OnError func(error)
}

// Run traces a single synchronous background work item using default options.
//
// It is equivalent to RunWithOptions(ctx, client, name, Options{}, fn).
// The name must be a static, low-cardinality job kind (never an item ID).
// A nil fn returns an error without starting a span. A nil or no-op client
// invokes fn directly with ctx.
func Run(ctx context.Context, client *observe.Client, name string, fn func(context.Context) error) error {
	return RunWithOptions(ctx, client, name, Options{}, fn)
}

// RunWithOptions traces a single synchronous background work item with the
// given options.
//
// RunWithOptions starts a span with operation "worker.run" using the SDK's
// normal parenting rules, preserves ctx deadlines, cancellation, values, and
// parentage, runs fn synchronously exactly once, ends the span before
// returning, and returns fn's original error unchanged.
//
// If fn is nil, RunWithOptions returns an error without starting a span. If
// client is nil or a no-op client, fn runs directly with ctx. If StartSpan
// fails (for example due to a blank name), OnError receives the SDK error and
// fn still runs synchronously once with the original ctx.
//
// A nil return from fn ends the span with observe.SpanStatusOK. Errors matching
// context.Canceled or context.DeadlineExceeded map to
// observe.SpanStatusCanceled and observe.SpanStatusDeadlineExceeded; all other
// errors map to observe.SpanStatusInternalError. On panic, the span is ended
// with observe.SpanStatusInternalError (after optional synchronous CapturePanic
// inside the active span) and the identical recovered value is re-panicked.
//
// RunWithOptions never force-closes unrelated spans, never flushes per item,
// and never shuts down client.
func RunWithOptions(ctx context.Context, client *observe.Client, name string, opts Options, fn func(context.Context) error) error {
	if fn == nil {
		return errors.New("observeworker: callback must not be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		return fn(ctx)
	}

	spanCtx, span, startErr := client.StartSpan(ctx, observe.SpanOptions{
		Name:      name,
		Operation: operationName,
	})
	if startErr != nil {
		reportError(opts.OnError, startErr)
		return fn(ctx)
	}
	if span == nil {
		return fn(ctx)
	}

	completed := false
	defer func() {
		if completed {
			return
		}
		recovered := recover()
		if recovered != nil && opts.CapturePanics {
			if _, captureErr := client.CapturePanic(spanCtx, recovered, observe.EventOptions{}); captureErr != nil {
				reportError(opts.OnError, captureErr)
			}
		}
		if endErr := span.End(observe.SpanStatusInternalError); endErr != nil {
			reportError(opts.OnError, endErr)
		}
		if recovered != nil {
			panic(recovered)
		}
	}()

	workErr := fn(spanCtx)
	completed = true

	status := spanStatusForError(workErr)
	if workErr != nil && opts.CaptureErrors && status == observe.SpanStatusInternalError {
		if _, captureErr := client.CaptureError(spanCtx, workErr, observe.EventOptions{}); captureErr != nil {
			reportError(opts.OnError, captureErr)
		}
	}
	if endErr := span.End(status); endErr != nil {
		reportError(opts.OnError, endErr)
	}
	return workErr
}

func spanStatusForError(err error) observe.SpanStatus {
	if err == nil {
		return observe.SpanStatusOK
	}
	if errors.Is(err, context.Canceled) {
		return observe.SpanStatusCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return observe.SpanStatusDeadlineExceeded
	}
	return observe.SpanStatusInternalError
}

func reportError(onError func(error), err error) {
	if onError == nil || err == nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	onError(err)
}
