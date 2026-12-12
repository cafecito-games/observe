// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package observerecovery provides explicit panic recovery and bounded flush
// boundaries for functions and goroutines running outside HTTP middleware.
//
// By default (Options.Suppress == false), Recover captures the panic, performs
// a bounded Flush on the Observe client, and re-panics the original value. An
// unhandled re-panic on a background goroutine terminates the Go process. Set
// Options.Suppress to true only when swallowing a panic and terminating the
// failed goroutine without restarting it is explicitly desired.
//
// Avoid nesting multiple reporting boundaries along the same propagation path:
// when a panic propagates through nested Recover calls (or through Recover and
// manual CapturePanic), each boundary reports the panic independently and can
// emit duplicate events.
package observerecovery

import (
	"context"
	"strings"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
)

// DefaultFlushTimeout bounds the client.Flush call after Recover accepts a
// panic event when Options.FlushTimeout is zero.
const DefaultFlushTimeout = 2 * time.Second

// Options configures panic recovery and flush behavior for Recover and Go.
type Options struct {
	// Name is an optional static goroutine name attached as the "goroutine"
	// tag on the captured panic event.
	Name string

	// Suppress controls whether a recovered panic is swallowed instead of
	// re-panicked. The default (false) preserves and re-panics the original
	// value, which can terminate the process when unhandled on a goroutine.
	// Setting Suppress to true stops propagation and lets the failed goroutine
	// exit without restarting it.
	Suppress bool

	// FlushTimeout bounds the client.Flush call after a panic event is
	// accepted into the client's queue. Zero defaults to DefaultFlushTimeout
	// (2s). A negative duration skips flushing.
	FlushTimeout time.Duration

	// OnError receives errors returned by CapturePanic or Flush during
	// recovery. Any panic raised inside OnError is recovered and isolated so
	// it never masks the original panic or escapes Recover.
	OnError func(error)
}

// Recover catches a panic when invoked directly as a deferred function:
//
//	defer observerecovery.Recover(ctx, client, observerecovery.Options{
//		Name: "metrics-writer",
//	})
//
// Because Go's built-in recover only intercepts panics when called directly by
// a deferred function, Recover must not be wrapped in another anonymous
// deferred closure.
//
// On a normal return (recover() == nil), Recover does nothing and neither
// captures nor flushes. On a panic, Recover captures the panic once via
// client.CapturePanic and, if accepted, flushes with a fresh bounded
// background context so delivery still proceeds when ctx is already canceled.
// Recover never calls client.Shutdown; the client remains caller-owned.
//
// Unless opts.Suppress is explicitly true, Recover re-panics the exact
// original recovered value even when telemetry capture, flush, or opts.OnError
// fails. Propagating an unhandled panic on a goroutine can terminate the
// process, and nesting multiple reporting boundaries can produce duplicate
// events.
func Recover(ctx context.Context, client *observe.Client, opts Options) {
	recovered := recover()
	if recovered == nil {
		return
	}

	if !opts.Suppress {
		defer func() {
			panic(recovered)
		}()
	}

	var tags map[string]string
	if name := strings.TrimSpace(opts.Name); name != "" {
		tags = map[string]string{"goroutine": name}
	}

	eventID, err := client.CapturePanic(ctx, recovered, observe.EventOptions{
		Tags: tags,
	})
	if err != nil {
		reportError(opts.OnError, err)
		return
	}
	if eventID == "" || opts.FlushTimeout < 0 {
		return
	}

	timeout := opts.FlushTimeout
	if timeout == 0 {
		timeout = DefaultFlushTimeout
	}

	flushCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if flushErr := client.Flush(flushCtx); flushErr != nil {
		reportError(opts.OnError, flushErr)
	}
}

// Go starts one goroutine, defers Recover inside it, and invokes fn once with
// ctx. If fn is nil, Go returns immediately without starting a goroutine.
//
// By default (opts.Suppress == false), a panic in fn is captured, flushed, and
// re-panicked, which terminates the process. Setting opts.Suppress to true
// terminates only the failed goroutine and never restarts fn.
func Go(ctx context.Context, client *observe.Client, opts Options, fn func(context.Context)) {
	if fn == nil {
		return
	}
	go func() {
		defer Recover(ctx, client, opts)
		fn(ctx)
	}()
}

// reportError invokes onError while isolating any panic it might raise.
func reportError(onError func(error), err error) {
	if onError == nil || err == nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	onError(err)
}
