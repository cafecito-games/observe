// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"errors"
	"fmt"
)

// The sentinel errors the SDK returns. Every error from a producer call,
// Flush, Shutdown, or a tracing helper can be classified with errors.Is
// against one of these.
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
