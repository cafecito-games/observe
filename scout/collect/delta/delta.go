// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package delta converts monotonic counters into per-interval deltas with
// reset detection and stale-key eviction.
//
// Observe counters are deltas summed per rollup bucket, whereas kernel and
// Prometheus counters are monotonic totals. Tracker holds the sole in-memory
// previous-sample state for each series so collectors never duplicate reset
// detection or publish an absolute counter value as a delta.
package delta

import (
	"math"
	"sync"
)

// DefaultEvictAfterTicks is the default number of consecutive missed ticks
// after which an unseen key is evicted from a Tracker.
const DefaultEvictAfterTicks = 60

// Option configures a Tracker created with New.
type Option func(*Tracker)

// WithEvictAfterTicks sets how many consecutive ticks a key may go unseen
// before Tick evicts it. Non-positive values fall back to
// DefaultEvictAfterTicks so eviction cannot be accidentally disabled.
func WithEvictAfterTicks(ticks int) Option {
	return func(tracker *Tracker) {
		if ticks > 0 {
			tracker.evictAfterTicks = ticks
		}
	}
}

type seriesState struct {
	previous     float64
	lastSeenTick uint64
}

// Tracker converts monotonic counter readings into non-negative deltas,
// detecting counter resets and evicting stale keys.
//
// A zero-value Tracker is ready to use with DefaultEvictAfterTicks.
// All methods are safe for concurrent use.
type Tracker struct {
	mu              sync.Mutex
	entries         map[string]seriesState
	currentTick     uint64
	evictAfterTicks int
	resets          uint64
	errors          uint64
}

// New returns a Tracker configured with the given options.
func New(options ...Option) *Tracker {
	tracker := &Tracker{
		entries:         make(map[string]seriesState),
		evictAfterTicks: DefaultEvictAfterTicks,
	}
	for _, option := range options {
		if option != nil {
			option(tracker)
		}
	}
	return tracker
}

// Delta returns the increase in a monotonic counter since the previous sample
// for key.
//
// ok is false on the first sample for a key and on counter reset
// (current < previous), in which case the caller must publish nothing. On a
// reset, Resets is incremented and current is stored as the new previous value
// so only one sample is dropped. Counter wraps are intentionally treated as
// resets with no wrap correction attempted.
//
// When current == previous, Delta returns (0, true) so idle series remain
// distinguishable from missing ones.
//
// Invalid readings (NaN, +Inf, -Inf, or negative values) return (0, false),
// increment Errors (not Resets), and leave stored state untouched so a single
// bad read cannot poison a series or refresh a stale key.
//
// Delta returns the exact float64 difference without rounding. Callers
// converting the delta to int64 for Sink.Counter should round with
// int64(math.Round(delta)) (half away from zero) rather than truncating with
// int64(delta), keeping in mind that fractional deltas below 0.5 round to 0
// and values above math.MaxInt64 must be bounded before conversion.
func (t *Tracker) Delta(key string, current float64) (delta float64, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if math.IsNaN(current) || math.IsInf(current, 0) || current < 0 {
		t.errors++
		return 0, false
	}
	if current == 0 {
		// Normalize -0.0 to +0.0 so negative zero is never stored or returned.
		current = 0
	}

	if t.entries == nil {
		t.entries = make(map[string]seriesState)
	}

	state, exists := t.entries[key]
	if !exists {
		t.entries[key] = seriesState{
			previous:     current,
			lastSeenTick: t.currentTick,
		}
		return 0, false
	}

	if current < state.previous {
		t.resets++
		t.entries[key] = seriesState{
			previous:     current,
			lastSeenTick: t.currentTick,
		}
		return 0, false
	}

	delta = current - state.previous
	if delta == 0 {
		delta = 0
	}
	t.entries[key] = seriesState{
		previous:     current,
		lastSeenTick: t.currentTick,
	}
	return delta, true
}

// Tick advances the eviction clock by one tick and removes any key that has
// not received a valid sample for more than the configured eviction window.
// It returns the number of evicted keys.
//
// Calling Tick once per collection cycle (either at the start or end of the
// cycle) evicts keys that were absent for the configured number of consecutive
// cycles. After eviction, a key's next sample behaves as a first sample.
func (t *Tracker) Tick() int {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.currentTick++
	window := uint64(t.effectiveEvictAfterTicks())

	evicted := 0
	for key, state := range t.entries {
		if t.currentTick-state.lastSeenTick > window {
			delete(t.entries, key)
			evicted++
		}
	}
	return evicted
}

// Resets returns the total number of counter resets observed across all keys.
func (t *Tracker) Resets() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.resets
}

// Errors returns the total number of invalid readings (NaN, ±Inf, or negative)
// rejected across all keys.
func (t *Tracker) Errors() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.errors
}

// Len returns the number of keys currently tracked.
func (t *Tracker) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.entries)
}

func (t *Tracker) effectiveEvictAfterTicks() int {
	if t.evictAfterTicks > 0 {
		return t.evictAfterTicks
	}
	return DefaultEvictAfterTicks
}
