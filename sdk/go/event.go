// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

// maxStackFrames bounds how deep a captured stack may be.
const maxStackFrames = 64

// panicExceptionCategory is the stable exception type recorded for recovered
// panics so issue grouping never depends on user panic value text.
const panicExceptionCategory = "panic"

// sdkPackagePrefix is this module's package path. Frames inside it are not
// application frames.
const sdkPackagePrefix = "github.com/cafecito-games/observe/sdk/go"

// EventID is the 32-character lowercase hexadecimal identifier of a captured
// error, usable to look the event up through the Query API.
type EventID string

// EventOptions are the optional details attached to a captured error.
type EventOptions struct {
	// Timestamp is when the error occurred. The zero value means the SDK's
	// UTC clock at the time of the call.
	Timestamp time.Time
	// Level is the event's severity. The zero value means LogError.
	Level LogLevel
	// Tags are the event's indexed string dimensions. They override the
	// client's configured common values for the same semantic field.
	Tags map[string]string
	// UserID optionally associates the event with a user.
	UserID string
}

// CaptureError validates and enqueues one error event, returning the event ID
// the Query API will store it under.
//
// The call site's Go stack is captured and the error's concrete type and
// message become the event's exception type and value. If ctx carries an
// active SDK span, the event inherits its trace and span IDs.
//
// A nil error is rejected synchronously with an ErrInvalidTelemetry-wrapping
// error and an empty EventID. A non-empty EventID is returned only once the
// event has been accepted into the delivery queue.
func (c *Client) CaptureError(ctx context.Context, cause error, options EventOptions) (EventID, error) {
	if c.isNoop() {
		return "", nil
	}
	if cause == nil {
		return "", invalidTelemetry("CaptureError requires a non-nil error")
	}

	return c.captureEvent(ctx, exceptionType(cause), cause.Error(), options, 3)
}

// CapturePanic validates and enqueues one error event for an already recovered
// panic value, returning the event ID the Query API will store it under.
//
// A nil recovered value is a no-op and returns an empty EventID and nil error
// without touching the delivery queue. Under standard Go semantics (Go 1.21+),
// panic(nil) produces a non-nil *runtime.PanicNilError from recover(), which
// CapturePanic records like any other recovered value.
//
// CapturePanic records a stable panic category ("panic") and the recovered
// value's concrete Go type without serializing the value or calling Error or
// String on user objects, so panic value text never leaks and hostile
// Stringer/error implementations or non-comparable values cannot fail capture.
//
// Call CapturePanic synchronously inside a deferred recovery function to
// preserve the panicking application frame in the captured stack. If ctx
// carries an active SDK span, the event inherits its trace and span IDs.
//
// CapturePanic only enqueues the event; callers that need bounded delivery
// before re-panicking or exiting should call Flush separately or use package
// observerecovery.
func (c *Client) CapturePanic(ctx context.Context, recovered any, options EventOptions) (EventID, error) {
	if c.isNoop() || recovered == nil {
		return "", nil
	}

	return c.captureEvent(ctx, panicExceptionCategory, panicType(recovered), options, 3)
}

func (c *Client) captureEvent(
	ctx context.Context,
	exceptionName string,
	exceptionValue string,
	options EventOptions,
	skip int,
) (EventID, error) {
	level := options.Level
	if level == "" {
		level = LogError
	}
	if !validLevel(level) {
		return "", invalidTelemetry("event: unknown level %q", string(options.Level))
	}

	tags, err := copyStringMap(options.Tags, "event")
	if err != nil {
		return "", err
	}

	eventID, err := c.randomHex(16)
	if err != nil {
		return "", err
	}

	traceID, spanID := spanIDsFromContext(ctx)
	record := wire.Record{
		Kind: wire.KindEvent,
		Event: &wire.Event{
			EventID:        eventID,
			Timestamp:      c.timestampOrNow(options.Timestamp),
			Level:          string(level),
			ExceptionType:  exceptionName,
			ExceptionValue: exceptionValue,
			Frames:         captureStack(skip),
			Tags:           tags,
			UserID:         options.UserID,
			TraceID:        traceID,
			SpanID:         spanID,
		},
	}

	if err := c.enqueue(record); err != nil {
		return "", err
	}
	return EventID(eventID), nil
}

// exceptionType renders an error's concrete Go type, matching the convention
// Observe's issue grouping expects.
func exceptionType(cause error) string {
	return fmt.Sprintf("%T", cause)
}

// panicType renders a recovered panic value's concrete Go type without
// invoking Error, String, or equality checks on the value.
func panicType(recovered any) string {
	return reflect.TypeOf(recovered).String()
}

// captureStack collects the caller's stack in the bottom-to-top frame order
// the ingest server reads, skipping skip frames plus this function.
func captureStack(skip int) []wire.Frame {
	programCounters := make([]uintptr, maxStackFrames)
	count := runtime.Callers(skip+1, programCounters)
	if count == 0 {
		return nil
	}

	collected := make([]wire.Frame, 0, count)
	frames := runtime.CallersFrames(programCounters[:count])
	for {
		frame, more := frames.Next()
		if frame.Function != "" || frame.File != "" {
			module, function := splitFunction(frame.Function)
			collected = append(collected, wire.Frame{
				Module:   module,
				Function: function,
				File:     frame.File,
				Line:     frame.Line,
				InApp:    isApplicationFrame(module, function),
			})
		}
		if !more {
			break
		}
	}

	// runtime reports the innermost frame first; the server reads stacks
	// bottom-to-top, so the order is reversed before encoding.
	for low, high := 0, len(collected)-1; low < high; low, high = low+1, high-1 {
		collected[low], collected[high] = collected[high], collected[low]
	}
	return collected
}

// splitFunction separates a runtime function name into its package path and
// the function or method name within it.
func splitFunction(qualified string) (module, function string) {
	if qualified == "" {
		return "", ""
	}
	lastSlash := strings.LastIndex(qualified, "/")
	dot := strings.Index(qualified[lastSlash+1:], ".")
	if dot < 0 {
		return "", qualified
	}
	split := lastSlash + 1 + dot
	return qualified[:split], qualified[split+1:]
}

// isApplicationFrame reports whether a frame belongs to the instrumented
// application rather than to the Go runtime, the testing package, or this SDK.
func isApplicationFrame(module, function string) bool {
	switch {
	case module == "" && strings.HasPrefix(function, "runtime."):
		return false
	case module == "runtime" || strings.HasPrefix(module, "runtime/"):
		return false
	case module == "testing" || strings.HasPrefix(module, "testing/"):
		return false
	case module == sdkPackagePrefix || strings.HasPrefix(module, sdkPackagePrefix+"/"):
		return false
	default:
		return true
	}
}
