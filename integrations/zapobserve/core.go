// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package zapobserve adapts [go.uber.org/zap] to an Observe [observe.Client],
// so applications already using Zap can ship structured, trace-correlated logs
// to Observe without replacing their existing logger outputs or call sites.
//
// Attach the core to an existing Zap configuration with [WithClient]:
//
//	cfg := zap.NewProductionConfig()
//	logger, err := cfg.Build(zapobserve.WithClient(client, &zapobserve.Options{
//		Level: cfg.Level,
//	}))
//	if err != nil {
//		return err
//	}
//	logger.Named("checkout").With(zapobserve.Context(ctx)).
//		Info("order placed", zap.Int64("order.id", 4711))
//
// Alternatively, attach to an already constructed logger with
// logger.WithOptions(zapobserve.WithClient(client, nil)), or build a
// standalone core with [NewCore].
//
// # Zap Config.Build Ordering
//
// [zap.Config.Build] applies InitialFields and sampling before running user
// options passed to Build. Because [WithClient] wraps the existing core with
// [zapcore.NewTee], fields attached via earlier With calls, Config.InitialFields,
// Config.Sampling, existing level thresholds, and core-specific redaction do
// not automatically propagate to the Observe branch. To share configuration
// across both branches:
//
//   - Pass cfg.Level in Options.Level so dynamic level updates apply to both.
//   - Attach shared fields with logger.With(...) after attaching WithClient.
//   - Sanitize or redact fields before fan-out rather than inside only one core.
//   - Disable Config.Sampling (set Sampling: nil) and wrap the combined core in
//     a single [zapcore.NewSamplerWithOptions] if uniform sampling is required.
//
// # Caller Metadata
//
// When Options.AddSource is true, the core emits code.file.path,
// code.function.name, and code.line.number whenever Zap provides a defined
// caller (e.g. via zap.AddCaller(), which Config.Build enables by default
// unless DisableCaller is set).
//
// # Error Handling, Sync, and Shutdown
//
// Ordinary Write calls enqueue records asynchronously via [observe.Client.Log]
// and return synchronous client errors (validation, queue full, or closed
// client) to Zap unless Options.OnError is configured. When Options.OnError is
// set, it is invoked once per enqueue error and the enqueue error is suppressed
// so Observe backpressure does not disrupt sibling cores. Options.OnError may
// be invoked concurrently from any goroutine that logs and must never log back
// into a logger backed by this core (doing so can recurse indefinitely). The
// same recursion rule applies to [observe.Config.OnError], which receives
// asynchronous delivery failures on the SDK's background worker.
//
// Sync flushes all telemetry previously accepted by the underlying
// [observe.Client] using a fresh background context bounded by
// Options.FlushTimeout (defaulting to 2 seconds when non-positive). Sync
// returns any flush error and never calls [observe.Client.Shutdown].
//
// For accepted DPanic, Panic, and Fatal entries, Write attempts a best-effort
// Sync before returning even if enqueueing the entry itself failed. Note that
// this adds flush latency to DPanic entries even when development mode is
// disabled. Applications still own [observe.Client.Shutdown] and should call
// it after their final logger.Sync().
package zapobserve

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	observe "github.com/cafecito-games/observe/sdk/go"
)

const defaultFlushTimeout = 2 * time.Second

// Options configures an Observe [zapcore.Core].
type Options struct {
	// Level is the minimum level enabled by the Observe core. A nil Level
	// defaults to [zapcore.InfoLevel]. Dynamic enablers such as
	// [zap.AtomicLevel] are retained by reference and evaluated on every
	// Enabled and Check call.
	Level zapcore.LevelEnabler

	// Attributes are static key/value pairs attached to every emitted log
	// record. They are snapshotted when the core is constructed. Metadata,
	// bound With fields, and per-call fields with the same flattened key win.
	Attributes observe.Attributes

	// AddSource attaches code.file.path, code.function.name, and
	// code.line.number when Zap supplies a defined caller on the entry.
	AddSource bool

	// FlushTimeout bounds each Sync call's [observe.Client.Flush] wait using a
	// fresh background context. Non-positive values default to 2 seconds.
	FlushTimeout time.Duration

	// OnError, when non-nil, receives synchronous enqueue errors from
	// [observe.Client.Log] once per failed Write and suppresses returning that
	// enqueue error to Zap. It may be called concurrently from logging
	// goroutines and must not log back into a logger backed by this core.
	OnError func(error)
}

// contextMarker is an unexported payload carried inside a zapcore.SkipType
// field so sibling Zap cores ignore it while zapobserve extracts the context.
type contextMarker struct {
	ctx context.Context
}

// Context returns a [zap.Field] that attaches ctx to a logger via With or to a
// single log call so Observe correlates emitted records with any active span
// in ctx.
//
// Sibling Zap cores ignore this field. When multiple Context fields are passed,
// the last one wins, and a per-call Context overrides an inherited With
// Context. Passing a nil context resets the active context to
// [context.Background].
func Context(ctx context.Context) zap.Field {
	return zap.Field{
		Type:      zapcore.SkipType,
		Interface: contextMarker{ctx: ctx},
	}
}

// WithClient returns a [zap.Option] that tees an Observe core alongside the
// logger's existing core.
//
// If client is nil, WithClient leaves the existing core unchanged. Options and
// base attributes are snapshotted immediately when WithClient is called.
func WithClient(client *observe.Client, options *Options) zap.Option {
	if client == nil {
		return zap.WrapCore(func(existing zapcore.Core) zapcore.Core {
			return existing
		})
	}
	observeCore := NewCore(client, options)
	return zap.WrapCore(func(existing zapcore.Core) zapcore.Core {
		if existing == nil {
			return observeCore
		}
		return zapcore.NewTee(existing, observeCore)
	})
}

// NewCore returns a standalone [zapcore.Core] that writes structured log
// records to client.
//
// If client is nil, NewCore returns [zapcore.NewNopCore]. Options and base
// attributes are snapshotted at construction time, while Options.Level is
// retained so dynamic level changes take effect immediately.
func NewCore(client *observe.Client, options *Options) zapcore.Core {
	if client == nil {
		return zapcore.NewNopCore()
	}

	level := zapcore.LevelEnabler(zapcore.InfoLevel)
	flushTimeout := defaultFlushTimeout
	var addSource bool
	var onError func(error)
	var base observe.Attributes

	if options != nil {
		if options.Level != nil {
			level = options.Level
		}
		addSource = options.AddSource
		if options.FlushTimeout > 0 {
			flushTimeout = options.FlushTimeout
		}
		onError = options.OnError
		if len(options.Attributes) > 0 {
			base = make(observe.Attributes, len(options.Attributes))
			maps.Copy(base, options.Attributes)
		}
	}

	return &observeCore{
		client:       client,
		level:        level,
		base:         base,
		addSource:    addSource,
		flushTimeout: flushTimeout,
		onError:      onError,
	}
}

type observeCore struct {
	client       *observe.Client
	level        zapcore.LevelEnabler
	base         observe.Attributes
	addSource    bool
	flushTimeout time.Duration
	onError      func(error)

	bound     observe.Attributes
	namespace []string
	ctx       context.Context
}

// Enabled reports whether level is enabled by the configured LevelEnabler.
func (c *observeCore) Enabled(level zapcore.Level) bool {
	return c.level.Enabled(level)
}

// With returns a derived core carrying the snapshotted fields, active
// namespace, and context marker without mutating the parent core.
func (c *observeCore) With(fields []zapcore.Field) zapcore.Core {
	if len(fields) == 0 {
		return c
	}

	cloned := c.clone()
	encoder := &objectEncoder{
		attributes: cloned.bound,
		namespace:  cloned.namespace,
	}

	for _, field := range fields {
		if ctx, ok := extractContext(field); ok {
			cloned.ctx = ctx
			continue
		}
		field.AddTo(encoder)
	}

	cloned.bound = encoder.attributes
	cloned.namespace = encoder.namespace
	return cloned
}

// Check adds this core to checked when entry.Level is enabled.
func (c *observeCore) Check(entry zapcore.Entry, checked *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Enabled(entry.Level) {
		return checked.AddCore(entry, c)
	}
	return checked
}

// Write encodes entry and fields into an [observe.LogRecord] and enqueues it
// on the Observe client. For DPanic, Panic, and Fatal entries it also attempts
// a best-effort Sync before returning.
func (c *observeCore) Write(entry zapcore.Entry, fields []zapcore.Field) error {
	if !c.Enabled(entry.Level) {
		return nil
	}

	capacity := len(c.base) + len(c.bound) + len(fields) + 4
	attributes := make(observe.Attributes, capacity)

	// Precedence: base attributes -> metadata -> bound fields -> call fields.
	maps.Copy(attributes, c.base)

	if entry.LoggerName != "" {
		attributes["logger.name"] = entry.LoggerName
	}
	if c.addSource && entry.Caller.Defined {
		attributes["code.file.path"] = entry.Caller.File
		attributes["code.function.name"] = entry.Caller.Function
		attributes["code.line.number"] = int64(entry.Caller.Line)
	}

	maps.Copy(attributes, c.bound)

	ctx := c.ctx
	encoder := &objectEncoder{
		attributes: attributes,
		namespace:  slices.Clone(c.namespace),
	}
	for _, field := range fields {
		if fieldCtx, ok := extractContext(field); ok {
			ctx = fieldCtx
			continue
		}
		field.AddTo(encoder)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	timestamp := entry.Time
	if !timestamp.IsZero() {
		timestamp = timestamp.UTC()
	}

	enqueueErr := c.client.Log(ctx, observe.LogRecord{
		Timestamp:  timestamp,
		Level:      mapLevel(entry.Level),
		Body:       entry.Message,
		Attributes: attributes,
	})
	if enqueueErr != nil && c.onError != nil {
		c.onError(enqueueErr)
		enqueueErr = nil
	}

	if entry.Level >= zapcore.DPanicLevel {
		syncErr := c.Sync()
		return joinErrors(enqueueErr, syncErr)
	}

	return enqueueErr
}

// Sync flushes all previously accepted telemetry on the Observe client using a
// fresh background context bounded by FlushTimeout. It never calls Shutdown.
func (c *observeCore) Sync() error {
	ctx, cancel := context.WithTimeout(context.Background(), c.flushTimeout)
	defer cancel()
	return c.client.Flush(ctx)
}

func (c *observeCore) clone() *observeCore {
	cloned := *c
	if len(c.bound) > 0 {
		cloned.bound = make(observe.Attributes, len(c.bound))
		maps.Copy(cloned.bound, c.bound)
	} else {
		cloned.bound = make(observe.Attributes)
	}
	if len(c.namespace) > 0 {
		cloned.namespace = slices.Clone(c.namespace)
	}
	return &cloned
}

func extractContext(field zapcore.Field) (context.Context, bool) {
	if field.Type != zapcore.SkipType {
		return nil, false
	}
	marker, ok := field.Interface.(contextMarker)
	if !ok {
		return nil, false
	}
	if marker.ctx == nil {
		return context.Background(), true
	}
	return marker.ctx, true
}

func mapLevel(level zapcore.Level) observe.LogLevel {
	switch {
	case level <= zapcore.DebugLevel:
		return observe.LogDebug
	case level == zapcore.InfoLevel:
		return observe.LogInfo
	case level == zapcore.WarnLevel:
		return observe.LogWarn
	case level == zapcore.ErrorLevel || level == zapcore.DPanicLevel:
		return observe.LogError
	default:
		return observe.LogFatal
	}
}

func joinErrors(first, second error) error {
	if first != nil && second != nil {
		return errors.Join(first, second)
	}
	if first != nil {
		return first
	}
	return second
}
