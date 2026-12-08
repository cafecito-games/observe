// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// RunnerConfig configures a metric collection Runner.
type RunnerConfig struct {
	// Interval is how often the runner invokes registered collectors. Must be > 0.
	Interval time.Duration

	// CollectorTimeout bounds each individual collector invocation. If zero, it
	// defaults to Interval. Must not be negative.
	CollectorTimeout time.Duration

	// Collectors is the set of collectors invoked concurrently on each tick.
	// May be empty.
	Collectors []Collector

	// PostCollectors is an optional set of collectors invoked sequentially
	// after all Collectors have finished on each tick (for example, the scout
	// self-observability collector so self-metrics are enqueued after host
	// telemetry and observe the tick's collector errors and counter resets).
	PostCollectors []Collector

	// Sink receives metric samples emitted by collectors. Must not be nil.
	Sink Sink

	// OnError is an optional callback invoked whenever a collector returns an
	// error, panics, or exceeds CollectorTimeout. Callbacks may be invoked
	// concurrently from multiple collector goroutines.
	OnError func(collector string, err error)

	// AfterTick is an optional callback invoked once after all collectors in a
	// tick complete (for example, to advance a shared delta.Tracker eviction
	// clock).
	AfterTick func()
}

// Runner ticks at a fixed interval, executing each registered Collector within
// its own panic-recovered boundary and per-collector timeout while tracking
// per-collector error counts.
type Runner struct {
	interval         time.Duration
	collectorTimeout time.Duration
	collectors       []Collector
	postCollectors   []Collector
	sink             Sink
	onError          func(collector string, err error)
	afterTick        func()

	mu              sync.RWMutex
	collectorErrors map[string]int64
}

// NewRunner validates cfg and returns a ready Runner.
func NewRunner(cfg RunnerConfig) (*Runner, error) {
	if cfg.Interval <= 0 {
		return nil, fmt.Errorf("collect: runner interval must be greater than 0, got %s", cfg.Interval)
	}
	if cfg.CollectorTimeout < 0 {
		return nil, fmt.Errorf("collect: runner collector timeout must not be negative, got %s", cfg.CollectorTimeout)
	}
	if cfg.Sink == nil {
		return nil, errors.New("collect: runner sink must not be nil")
	}

	timeout := cfg.CollectorTimeout
	if timeout == 0 {
		timeout = cfg.Interval
	}

	collectors := slices.Clone(cfg.Collectors)
	for i, collector := range collectors {
		if collector == nil {
			return nil, fmt.Errorf("collect: collector[%d] must not be nil", i)
		}
		if strings.TrimSpace(collector.Name()) == "" {
			return nil, fmt.Errorf("collect: collector[%d] name must not be empty", i)
		}
	}

	postCollectors := slices.Clone(cfg.PostCollectors)
	for i, collector := range postCollectors {
		if collector == nil {
			return nil, fmt.Errorf("collect: postCollector[%d] must not be nil", i)
		}
		if strings.TrimSpace(collector.Name()) == "" {
			return nil, fmt.Errorf("collect: postCollector[%d] name must not be empty", i)
		}
	}

	return &Runner{
		interval:         cfg.Interval,
		collectorTimeout: timeout,
		collectors:       collectors,
		postCollectors:   postCollectors,
		sink:             cfg.Sink,
		onError:          cfg.OnError,
		afterTick:        cfg.AfterTick,
		collectorErrors:  make(map[string]int64),
	}, nil
}

// Run ticks at the configured interval, invoking RunOnce on each tick until
// ctx is cancelled. Run waits for any in-flight tick to finish before
// returning, ensuring no collector goroutines leak after cancellation.
func (r *Runner) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.RunOnce(ctx)
		}
	}
}

// RunOnce executes all registered collectors concurrently for a single tick,
// followed by any PostCollectors in order. Each collector runs with its own
// panic recovery boundary and per-collector timeout so a failing, panicking, or
// slow collector cannot prevent sibling collectors from completing.
func (r *Runner) RunOnce(ctx context.Context) {
	if len(r.collectors) == 0 && len(r.postCollectors) == 0 {
		return
	}

	if len(r.collectors) > 0 {
		var wg sync.WaitGroup
		for _, collector := range r.collectors {
			c := collector
			wg.Go(func() {
				r.runCollector(ctx, c)
			})
		}
		wg.Wait()
	}

	for _, postCollector := range r.postCollectors {
		r.runCollector(ctx, postCollector)
	}

	if r.afterTick != nil {
		r.afterTick()
	}
}

func (r *Runner) runCollector(parentCtx context.Context, collector Collector) {
	name := collector.Name()
	collectorCtx, cancel := context.WithTimeout(parentCtx, r.collectorTimeout)
	defer cancel()

	var collectErr error
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				collectErr = fmt.Errorf("collector %q panicked: %v", name, recovered)
			}
		}()
		collectErr = collector.Collect(collectorCtx, r.sink)
	}()

	if collectErr == nil && errors.Is(collectorCtx.Err(), context.DeadlineExceeded) && parentCtx.Err() == nil {
		collectErr = collectorCtx.Err()
	}

	if collectErr == nil {
		return
	}

	// Ignore clean shutdown cancellations when the parent context itself ended.
	if errors.Is(collectErr, context.Canceled) && parentCtx.Err() != nil {
		return
	}

	r.recordError(name, collectErr)
}

func (r *Runner) recordError(collector string, err error) {
	r.mu.Lock()
	r.collectorErrors[collector]++
	r.mu.Unlock()

	if r.onError != nil {
		r.onError(collector, err)
	}
}

// CollectorErrors returns the total number of errors (including panics and
// timeouts) recorded for the named collector.
func (r *Runner) CollectorErrors(name string) int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.collectorErrors[name]
}

// AllCollectorErrors returns a snapshot copy of all per-collector error counts.
func (r *Runner) AllCollectorErrors() map[string]int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return maps.Clone(r.collectorErrors)
}
