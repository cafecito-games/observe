// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

// LogLevel is the severity of a log record or captured error.
type LogLevel string

// The log levels Observe stores, from least to most severe.
const (
	LogTrace LogLevel = "trace"
	LogDebug LogLevel = "debug"
	LogInfo  LogLevel = "info"
	LogWarn  LogLevel = "warn"
	LogError LogLevel = "error"
	LogFatal LogLevel = "fatal"
)

// validLevel reports whether level is one of the exported LogLevel constants.
func validLevel(level LogLevel) bool {
	switch level {
	case LogTrace, LogDebug, LogInfo, LogWarn, LogError, LogFatal:
		return true
	default:
		return false
	}
}

// LogRecord is one structured log record.
type LogRecord struct {
	// Timestamp is when the record was produced. The zero value means the
	// SDK's UTC clock at the time of the call.
	Timestamp time.Time
	// Level must be one of the exported LogLevel constants.
	Level LogLevel
	// Body is the log message. It must be non-empty after trimming.
	Body string
	// Attributes are the record's structured fields. They override the
	// client's configured common values for the same semantic field.
	Attributes Attributes
}

// Log validates and enqueues one structured log record. It returns
// immediately: delivery happens on the client's worker.
//
// If ctx carries an active SDK span, the record inherits its trace and span
// IDs. It returns an ErrInvalidTelemetry-wrapping error for invalid input,
// ErrQueueFull when the queue is at capacity, and ErrClosed after Shutdown.
func (c *Client) Log(ctx context.Context, record LogRecord) error {
	if c.isNoop() {
		return nil
	}
	if strings.TrimSpace(record.Body) == "" {
		return invalidTelemetry("log body must not be empty")
	}
	if !validLevel(record.Level) {
		return invalidTelemetry("log: unknown level %q", string(record.Level))
	}

	attributes, err := normalizeAttributes(record.Attributes, "log")
	if err != nil {
		return err
	}

	traceID, spanID := spanIDsFromContext(ctx)
	return c.enqueue(wire.Record{
		Kind: wire.KindLog,
		Log: &wire.Log{
			Timestamp:  c.timestampOrNow(record.Timestamp),
			Level:      string(record.Level),
			Body:       record.Body,
			TraceID:    traceID,
			SpanID:     spanID,
			Attributes: attributes,
		},
	})
}
