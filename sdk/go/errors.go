// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"errors"
	"fmt"
)

// The sentinel errors the SDK returns. Every error from a producer call,
// Flush, FlushWithResult, Shutdown, or a tracing helper can be classified with
// errors.Is against one of these.
var (
	// ErrQueueFull is returned when the delivery queue is at capacity. The
	// record was not accepted and nothing already queued was evicted.
	ErrQueueFull = errors.New("observe: delivery queue is full")

	// ErrClosed is returned once Shutdown has been called. No further
	// telemetry is accepted.
	ErrClosed = errors.New("observe: client is closed")

	// ErrInvalidTelemetry wraps every synchronous validation failure of a
	// metric, log record, captured error, span, or attribute.
	ErrInvalidTelemetry = errors.New("observe: invalid telemetry")

	// ErrInvalidConfig is returned by New when the configuration cannot be
	// used. No goroutine is started.
	ErrInvalidConfig = errors.New("observe: invalid configuration")

	// ErrInvalidTraceparent is returned by ExtractHTTP when the inbound
	// traceparent header is malformed or ambiguous.
	ErrInvalidTraceparent = errors.New("observe: invalid traceparent header")

	// ErrNoSpan is returned by InjectHTTP when the context carries no active
	// span.
	ErrNoSpan = errors.New("observe: no active span in context")

	// ErrSpanEnded is returned when a span is ended twice with different
	// statuses.
	ErrSpanEnded = errors.New("observe: span already ended")

	// ErrOpenSpans is returned when a root span is ended while one or more of
	// its children are still open. The root stays open.
	ErrOpenSpans = errors.New("observe: root span still has open child spans")

	// ErrFlushIncomplete is returned by FlushWithResult when the caller's
	// context is canceled or its deadline expires while one or more records in
	// the covered range are still queued or in flight (FlushResult.Pending > 0).
	// The returned error also wraps the caller's context error. Pending records
	// are not discarded; a later flush can continue waiting for them.
	ErrFlushIncomplete = errors.New("observe: flush incomplete")

	// ErrDeliveryFailed is returned by FlushWithResult when one or more records
	// in the covered range permanently failed delivery (FlushResult.Failed > 0),
	// or when bounded failure history eviction reached into the covered range
	// (FlushResult.HistoryTruncated is true).
	ErrDeliveryFailed = errors.New("observe: delivery failed")

	// ErrFailureHistoryTruncated is returned by FlushWithResult together with
	// ErrDeliveryFailed when bounded failure history eviction reached into the
	// covered range (FlushResult.HistoryTruncated is true), so evicted batch
	// error details are no longer retained.
	ErrFailureHistoryTruncated = errors.New("observe: failure history truncated")

	// ErrInvalidFlushRange is returned by FlushWithResult when FlushOptions
	// specifies an AfterSequence or Watermark outside the client's accepted
	// sequence range, or a non-zero Watermark smaller than AfterSequence.
	ErrInvalidFlushRange = errors.New("observe: invalid flush range")
)

// invalidTelemetry builds an ErrInvalidTelemetry-wrapping error.
func invalidTelemetry(format string, args ...any) error {
	return &telemetryError{message: fmt.Sprintf(format, args...)}
}

type telemetryError struct {
	message string
}

func (e *telemetryError) Error() string {
	return ErrInvalidTelemetry.Error() + ": " + e.message
}

func (e *telemetryError) Unwrap() error {
	return ErrInvalidTelemetry
}

// invalidConfig builds an ErrInvalidConfig-wrapping error.
func invalidConfig(format string, args ...any) error {
	return &configError{message: fmt.Sprintf(format, args...)}
}

type configError struct {
	message string
}

func (e *configError) Error() string {
	return ErrInvalidConfig.Error() + ": " + e.message
}

func (e *configError) Unwrap() error {
	return ErrInvalidConfig
}
