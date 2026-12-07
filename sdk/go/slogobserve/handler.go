// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package slogobserve adapts the standard library's log/slog to an Observe
// client, so that an application's existing structured logging is delivered to
// Observe without a second logging API.
//
//	client, err := observe.New(observe.Config{ /* ... */ })
//	if err != nil {
//		return err
//	}
//	logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
//		Level:     slog.LevelInfo,
//		AddSource: true,
//	}))
//	logger.InfoContext(ctx, "order placed", "order.id", 4711)
//
// Passing a context that carries an active Observe span correlates the record
// with that span's trace.
package slogobserve

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
)

// HandlerOptions configures a Handler.
type HandlerOptions struct {
	// Level is the minimum level the handler reports as enabled. A nil Level
	// means slog.LevelInfo.
	Level slog.Leveler
	// AddSource adds the call site as the code.file.path,
	// code.function.name, and code.line.number attributes.
	AddSource bool
	// Attributes are attached to every record the handler emits. Record and
	// WithAttrs attributes with the same key win.
	Attributes observe.Attributes
	// ReplaceAttr is called to rewrite each non-group attribute before it is
	// emitted, following the semantics of slog.HandlerOptions.ReplaceAttr.
	// The first argument is a slice of currently open group names (nil when
	// no groups are open). If ReplaceAttr returns an empty slog.Attr{}, the
	// attribute is omitted. ReplaceAttr is not called on slog.KindGroup
	// attributes themselves (it is called on their non-group members with the
	// group name appended to groups), nor on the record's built-in timestamp,
	// level, or message body, which map to top-level Observe log fields.
	ReplaceAttr func(groups []string, attr slog.Attr) slog.Attr
	// OnError, when non-nil, receives any error returned by the Observe client
	// when enqueueing a record (such as ErrInvalidTelemetry, ErrQueueFull, or
	// ErrClosed), and Handle returns nil so Observe backpressure does not
	// disrupt sibling handlers. When nil, Handle returns the client error
	// directly. Do not route OnError into a logger backed by this handler.
	OnError func(error)
}

// Handler is a slog.Handler that delivers records through an Observe client.
// A Handler is safe for concurrent use and never mutates a slice shared with
// a handler it was derived from.
type Handler struct {
	client      *observe.Client
	level       slog.Leveler
	source      bool
	base        map[string]any
	replaceAttr func([]string, slog.Attr) slog.Attr
	onError     func(error)
	groups      []string
	preset      []groupedAttr
	nothing     bool
}

// groupedAttr is one attribute captured by WithAttrs, together with the group
// path in force when it was added.
type groupedAttr struct {
	groups []string
	attr   slog.Attr
}

// NewHandler returns a slog.Handler that writes to client. A nil client
// produces a handler that reports itself disabled and drops every record, so
// that a logger can be constructed before a client is available without
// panicking.
func NewHandler(client *observe.Client, options *HandlerOptions) slog.Handler {
	handler := &Handler{client: client, level: slog.LevelInfo, nothing: client == nil}
	if options != nil {
		if options.Level != nil {
			handler.level = options.Level
		}
		handler.source = options.AddSource
		handler.replaceAttr = options.ReplaceAttr
		handler.onError = options.OnError
		if len(options.Attributes) > 0 {
			handler.base = make(map[string]any, len(options.Attributes))
			maps.Copy(handler.base, options.Attributes)
		}
	}
	return handler
}

// Enabled reports whether a record at level should be handled.
func (h *Handler) Enabled(_ context.Context, level slog.Level) bool {
	if h.nothing {
		return false
	}
	return level >= h.level.Level()
}

// WithAttrs returns a handler whose records carry attrs in addition to the
// handler's existing attributes.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	cloned := h.clone()
	var groups []string
	if len(h.groups) > 0 {
		groups = slices.Clone(h.groups)
	}
	for _, attr := range attrs {
		cloned.preset = append(cloned.preset, groupedAttr{groups: groups, attr: attr})
	}
	return cloned
}

// WithGroup returns a handler that qualifies subsequent attribute keys with
// name, joined by ".".
func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	cloned := h.clone()
	cloned.groups = append(cloned.groups, name)
	return cloned
}

// clone copies the handler with independent slices so that appending to a
// derived handler can never be observed by its parent.
func (h *Handler) clone() *Handler {
	cloned := *h
	cloned.groups = append(make([]string, 0, len(h.groups)+1), h.groups...)
	cloned.preset = append(make([]groupedAttr, 0, len(h.preset)+1), h.preset...)
	return &cloned
}

// Handle converts a record and enqueues it through the Observe client. When
// HandlerOptions.OnError is nil, it returns the client's validation,
// queue-full, and closed-client errors unchanged; otherwise it passes the
// error to OnError and returns nil. It passes ctx through so an active span
// correlates the record with its trace.
func (h *Handler) Handle(ctx context.Context, record slog.Record) error {
	if h.nothing {
		return nil
	}

	attributes := make(observe.Attributes, len(h.base)+len(h.preset)+record.NumAttrs()+3)
	maps.Copy(attributes, h.base)
	for _, preset := range h.preset {
		appendAttr(attributes, preset.groups, preset.attr, h.replaceAttr)
	}

	record.Attrs(func(attr slog.Attr) bool {
		appendAttr(attributes, h.groups, attr, h.replaceAttr)
		return true
	})

	if h.source {
		if frame, ok := callerFrame(record.PC); ok {
			appendAttr(attributes, nil, slog.String("code.file.path", frame.File), h.replaceAttr)
			appendAttr(attributes, nil, slog.String("code.function.name", frame.Function), h.replaceAttr)
			appendAttr(attributes, nil, slog.Int64("code.line.number", int64(frame.Line)), h.replaceAttr)
		}
	}

	timestamp := record.Time
	if !timestamp.IsZero() {
		timestamp = timestamp.UTC()
	}

	err := h.client.Log(ctx, observe.LogRecord{
		Timestamp:  timestamp,
		Level:      mapLevel(record.Level),
		Body:       record.Message,
		Attributes: attributes,
	})
	if err != nil && h.onError != nil {
		h.onError(err)
		return nil
	}
	return err
}

// mapLevel maps a slog level onto an Observe log level. Levels between two
// slog constants take the lower constant's level, matching slog's own
// "Info+2" reading.
func mapLevel(level slog.Level) observe.LogLevel {
	switch {
	case level < slog.LevelDebug:
		return observe.LogTrace
	case level < slog.LevelInfo:
		return observe.LogDebug
	case level < slog.LevelWarn:
		return observe.LogInfo
	case level < slog.LevelError:
		return observe.LogWarn
	default:
		return observe.LogError
	}
}

// appendAttr resolves one attribute into attributes, applying replaceAttr to
// non-group attributes and flattening groups by joining their components with
// ".".
func appendAttr(attributes observe.Attributes, groups []string, attr slog.Attr, replaceAttr func([]string, slog.Attr) slog.Attr) {
	attr.Value = attr.Value.Resolve()
	if attr.Equal(slog.Attr{}) {
		return
	}

	if attr.Value.Kind() != slog.KindGroup && replaceAttr != nil {
		var groupCopy []string
		if len(groups) > 0 {
			groupCopy = slices.Clone(groups)
		}
		attr = replaceAttr(groupCopy, attr)
		attr.Value = attr.Value.Resolve()
		if attr.Equal(slog.Attr{}) {
			return
		}
	}

	if attr.Value.Kind() == slog.KindGroup {
		members := attr.Value.Group()
		if len(members) == 0 {
			// slog.Handler contract: an empty group is elided, including its
			// name.
			return
		}
		nextGroups := groups
		if attr.Key != "" {
			nextGroups = append(slices.Clone(groups), attr.Key)
		}
		for _, member := range members {
			appendAttr(attributes, nextGroups, member, replaceAttr)
		}
		return
	}

	if attr.Key == "" {
		// slog.Handler contract: an empty non-group attribute is elided.
		return
	}
	prefix := strings.Join(groups, ".")
	attributes[joinKey(prefix, attr.Key)] = scalarValue(attr.Value)
}

func joinKey(prefix, key string) string {
	if prefix == "" {
		return key
	}
	if key == "" {
		return prefix
	}
	return prefix + "." + key
}

// scalarValue converts a resolved slog value into one of the scalar types the
// Observe client accepts. Unsupported kinds are stringified deterministically;
// no pointer address or panic value is ever emitted.
func scalarValue(value slog.Value) any {
	switch value.Kind() {
	case slog.KindString:
		return value.String()
	case slog.KindBool:
		return value.Bool()
	case slog.KindInt64:
		return value.Int64()
	case slog.KindUint64:
		unsigned := value.Uint64()
		if unsigned > math.MaxInt64 {
			// The client's attribute contract is int64-bounded, so an
			// overflowing value is preserved as its decimal text rather than
			// rejected or truncated.
			return strconv.FormatUint(unsigned, 10)
		}
		return int64(unsigned)
	case slog.KindFloat64:
		return value.Float64()
	case slog.KindDuration:
		return value.Duration().String()
	case slog.KindTime:
		return value.Time().UTC().Format(time.RFC3339Nano)
	default:
		return stringifyAny(value.Any())
	}
}

// stringifyAny renders an arbitrary value without leaking an address and
// without letting a panicking String or Error method escape.
func stringifyAny(value any) (rendered string) {
	if value == nil {
		return "<nil>"
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			rendered = fmt.Sprintf("<panic rendering %T>", value)
		}
	}()

	switch typed := value.(type) {
	case error:
		return typed.Error()
	case fmt.Stringer:
		return typed.String()
	}

	// JSON marshals through pointers and sorts map keys, so the result is
	// stable across runs and never contains an address.
	if encoded, err := json.Marshal(value); err == nil {
		return string(encoded)
	}
	return fmt.Sprintf("<unrenderable %T>", value)
}

// callerFrame resolves a slog record's program counter to its source frame.
func callerFrame(programCounter uintptr) (runtime.Frame, bool) {
	if programCounter == 0 {
		return runtime.Frame{}, false
	}
	frame, _ := runtime.CallersFrames([]uintptr{programCounter}).Next()
	if frame.File == "" && frame.Function == "" {
		return runtime.Frame{}, false
	}
	return frame, true
}
