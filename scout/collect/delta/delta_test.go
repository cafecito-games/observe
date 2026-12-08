// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package delta

import (
	"math"
	"sync"
	"testing"
)

func TestTrackerDeltaSequences(t *testing.T) {
	type step struct {
		input      float64
		wantDelta  float64
		wantOK     bool
		wantResets uint64
		wantErrors uint64
	}

	tests := []struct {
		name  string
		steps []step
	}{
		{
			name: "normal monotonic increase and zero delta",
			steps: []step{
				{input: 100, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 0},
				{input: 150, wantDelta: 50, wantOK: true, wantResets: 0, wantErrors: 0},
				{input: 150, wantDelta: 0, wantOK: true, wantResets: 0, wantErrors: 0},
				{input: 220, wantDelta: 70, wantOK: true, wantResets: 0, wantErrors: 0},
			},
		},
		{
			name: "reset drops exactly one sample and recovers",
			steps: []step{
				{input: 100, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 0},
				{input: 150, wantDelta: 50, wantOK: true, wantResets: 0, wantErrors: 0},
				{input: 10, wantDelta: 0, wantOK: false, wantResets: 1, wantErrors: 0},
				{input: 30, wantDelta: 20, wantOK: true, wantResets: 1, wantErrors: 0},
			},
		},
		{
			name: "multiple consecutive and spaced resets",
			steps: []step{
				{input: 500, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 0},
				{input: 200, wantDelta: 0, wantOK: false, wantResets: 1, wantErrors: 0},
				{input: 50, wantDelta: 0, wantOK: false, wantResets: 2, wantErrors: 0},
				{input: 75, wantDelta: 25, wantOK: true, wantResets: 2, wantErrors: 0},
				{input: 0, wantDelta: 0, wantOK: false, wantResets: 3, wantErrors: 0},
				{input: 12, wantDelta: 12, wantOK: true, wantResets: 3, wantErrors: 0},
			},
		},
		{
			name: "reboot starting at zero on first sample",
			steps: []step{
				{input: 0, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 0},
				{input: 50, wantDelta: 50, wantOK: true, wantResets: 0, wantErrors: 0},
			},
		},
		{
			name: "idle zero counter publishes zero delta",
			steps: []step{
				{input: 0, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 0},
				{input: 0, wantDelta: 0, wantOK: true, wantResets: 0, wantErrors: 0},
				{input: 0, wantDelta: 0, wantOK: true, wantResets: 0, wantErrors: 0},
			},
		},
		{
			name: "32-bit wrap treated as reset with no wrap correction",
			steps: []step{
				{input: math.MaxUint32 - 10, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 0},
				{input: math.MaxUint32, wantDelta: 10, wantOK: true, wantResets: 0, wantErrors: 0},
				{input: 42, wantDelta: 0, wantOK: false, wantResets: 1, wantErrors: 0},
				{input: 100, wantDelta: 58, wantOK: true, wantResets: 1, wantErrors: 0},
			},
		},
		{
			name: "invalid readings mid-sequence are rejected without poisoning state",
			steps: []step{
				{input: 100, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 0},
				{input: math.NaN(), wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 1},
				{input: math.Inf(1), wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 2},
				{input: math.Inf(-1), wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 3},
				{input: -1, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 4},
				{input: -0.0001, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 5},
				{input: 160, wantDelta: 60, wantOK: true, wantResets: 0, wantErrors: 5},
			},
		},
		{
			name: "invalid readings before first valid sample do not store key",
			steps: []step{
				{input: math.NaN(), wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 1},
				{input: math.Inf(1), wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 2},
				{input: math.Inf(-1), wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 3},
				{input: -10, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 4},
				{input: 50, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 4},
				{input: 80, wantDelta: 30, wantOK: true, wantResets: 0, wantErrors: 4},
			},
		},
		{
			name: "fractional counter increments preserve float64 precision",
			steps: []step{
				{input: 1.5, wantDelta: 0, wantOK: false, wantResets: 0, wantErrors: 0},
				{input: 2.75, wantDelta: 1.25, wantOK: true, wantResets: 0, wantErrors: 0},
				{input: 2.75, wantDelta: 0, wantOK: true, wantResets: 0, wantErrors: 0},
				{input: 4.0, wantDelta: 1.25, wantOK: true, wantResets: 0, wantErrors: 0},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tracker := New()
			for i, step := range tc.steps {
				gotDelta, gotOK := tracker.Delta("eth0", step.input)
				if gotOK != step.wantOK {
					t.Fatalf("step %d (input=%v): ok = %v, want %v", i, step.input, gotOK, step.wantOK)
				}
				if gotDelta != step.wantDelta {
					t.Fatalf("step %d (input=%v): delta = %v, want %v", i, step.input, gotDelta, step.wantDelta)
				}
				if gotDelta < 0 {
					t.Fatalf("step %d (input=%v): negative delta %v", i, step.input, gotDelta)
				}
				if gotResets := tracker.Resets(); gotResets != step.wantResets {
					t.Fatalf("step %d (input=%v): resets = %d, want %d", i, step.input, gotResets, step.wantResets)
				}
				if gotErrors := tracker.Errors(); gotErrors != step.wantErrors {
					t.Fatalf("step %d (input=%v): errors = %d, want %d", i, step.input, gotErrors, step.wantErrors)
				}
			}
		})
	}
}

func TestTrackerNegativeZeroNormalized(t *testing.T) {
	tracker := New()
	negZero := math.Copysign(0, -1)

	if delta, ok := tracker.Delta("k", negZero); ok || delta != 0 || math.Signbit(delta) {
		t.Fatalf("first sample (-0.0): got (%v, %v, signbit=%v), want (+0, false, false)", delta, ok, math.Signbit(delta))
	}
	if delta, ok := tracker.Delta("k", negZero); !ok || delta != 0 || math.Signbit(delta) {
		t.Fatalf("second sample (-0.0): got (%v, %v, signbit=%v), want (+0, true, false)", delta, ok, math.Signbit(delta))
	}
	if tracker.Resets() != 0 || tracker.Errors() != 0 {
		t.Fatalf("unexpected counters: resets=%d errors=%d", tracker.Resets(), tracker.Errors())
	}
}

func TestTrackerInvalidFirstSampleDoesNotAllocateEntry(t *testing.T) {
	tracker := New()
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1} {
		if _, ok := tracker.Delta("bad", bad); ok {
			t.Fatalf("Delta(bad, %v) returned ok=true", bad)
		}
	}
	if tracker.Len() != 0 {
		t.Fatalf("Len() = %d, want 0 after invalid-only samples", tracker.Len())
	}
}

func TestTrackerKeyIndependence(t *testing.T) {
	tracker := New()

	// Prime three independent keys.
	if _, ok := tracker.Delta("eth0", 100); ok {
		t.Fatal("eth0 first sample should return ok=false")
	}
	if _, ok := tracker.Delta("eth1", 200); ok {
		t.Fatal("eth1 first sample should return ok=false")
	}
	if _, ok := tracker.Delta("sda", 300); ok {
		t.Fatal("sda first sample should return ok=false")
	}

	// eth0 resets, eth1 gets NaN, sda advances normally.
	if _, ok := tracker.Delta("eth0", 10); ok {
		t.Fatal("eth0 reset should return ok=false")
	}
	if _, ok := tracker.Delta("eth1", math.NaN()); ok {
		t.Fatal("eth1 NaN should return ok=false")
	}
	if delta, ok := tracker.Delta("sda", 375); !ok || delta != 75 {
		t.Fatalf("sda delta = (%v, %v), want (75, true)", delta, ok)
	}

	// Next samples: eth0 recovers from 10, eth1 recovers from 200, sda advances from 375.
	if delta, ok := tracker.Delta("eth0", 25); !ok || delta != 15 {
		t.Fatalf("eth0 post-reset delta = (%v, %v), want (15, true)", delta, ok)
	}
	if delta, ok := tracker.Delta("eth1", 240); !ok || delta != 40 {
		t.Fatalf("eth1 post-NaN delta = (%v, %v), want (40, true)", delta, ok)
	}
	if delta, ok := tracker.Delta("sda", 400); !ok || delta != 25 {
		t.Fatalf("sda delta = (%v, %v), want (25, true)", delta, ok)
	}

	if tracker.Resets() != 1 {
		t.Fatalf("Resets() = %d, want 1", tracker.Resets())
	}
	if tracker.Errors() != 1 {
		t.Fatalf("Errors() = %d, want 1", tracker.Errors())
	}
}

func TestTrackerEvictionTickAtEndOfCycle(t *testing.T) {
	tracker := New(WithEvictAfterTicks(2))

	// Cycle 1: both keys seen.
	tracker.Delta("active", 100)
	tracker.Delta("ephemeral", 500)
	if evicted := tracker.Tick(); evicted != 0 {
		t.Fatalf("cycle 1 Tick() evicted %d, want 0", evicted)
	}

	// Cycle 2: only active is seen (ephemeral absent for 1 cycle).
	if delta, ok := tracker.Delta("active", 120); !ok || delta != 20 {
		t.Fatalf("cycle 2 active = (%v, %v), want (20, true)", delta, ok)
	}
	if evicted := tracker.Tick(); evicted != 0 {
		t.Fatalf("cycle 2 Tick() evicted %d, want 0", evicted)
	}

	// Cycle 3: only active is seen (ephemeral absent for 2 cycles -> evicted).
	if delta, ok := tracker.Delta("active", 150); !ok || delta != 30 {
		t.Fatalf("cycle 3 active = (%v, %v), want (30, true)", delta, ok)
	}
	if evicted := tracker.Tick(); evicted != 1 {
		t.Fatalf("cycle 3 Tick() evicted %d, want 1", evicted)
	}
	if tracker.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", tracker.Len())
	}

	// Cycle 4: ephemeral reappears with a lower value; must behave as first sample, NOT a reset.
	if delta, ok := tracker.Delta("ephemeral", 10); ok || delta != 0 {
		t.Fatalf("ephemeral reappearance = (%v, %v), want (0, false)", delta, ok)
	}
	if tracker.Resets() != 0 {
		t.Fatalf("Resets() = %d, want 0 (evicted key must not count as reset)", tracker.Resets())
	}
	if delta, ok := tracker.Delta("ephemeral", 25); !ok || delta != 15 {
		t.Fatalf("ephemeral second sample after eviction = (%v, %v), want (15, true)", delta, ok)
	}
	if delta, ok := tracker.Delta("active", 200); !ok || delta != 50 {
		t.Fatalf("active unaffected = (%v, %v), want (50, true)", delta, ok)
	}
}

func TestTrackerEvictionTickAtStartOfCycle(t *testing.T) {
	tracker := New(WithEvictAfterTicks(1))

	// Cycle 1: Tick then sample.
	if evicted := tracker.Tick(); evicted != 0 {
		t.Fatalf("cycle 1 Tick() evicted %d, want 0", evicted)
	}
	tracker.Delta("veth0", 100)

	// Cycle 2: Tick then sample -> key must survive across adjacent cycles even with window=1.
	if evicted := tracker.Tick(); evicted != 0 {
		t.Fatalf("cycle 2 Tick() evicted %d, want 0", evicted)
	}
	if delta, ok := tracker.Delta("veth0", 140); !ok || delta != 40 {
		t.Fatalf("cycle 2 veth0 = (%v, %v), want (40, true)", delta, ok)
	}

	// Cycle 3: Tick, veth0 is NOT sampled (missed 1 cycle).
	if evicted := tracker.Tick(); evicted != 0 {
		t.Fatalf("cycle 3 Tick() evicted %d, want 0", evicted)
	}

	// Cycle 4: Tick evicts veth0 because it missed cycle 3.
	if evicted := tracker.Tick(); evicted != 1 {
		t.Fatalf("cycle 4 Tick() evicted %d, want 1", evicted)
	}
	if _, ok := tracker.Delta("veth0", 200); ok {
		t.Fatal("veth0 after eviction should behave as first sample")
	}
}

func TestTrackerInvalidSampleDoesNotRefreshEvictionClock(t *testing.T) {
	tracker := New(WithEvictAfterTicks(1))

	tracker.Delta("broken", 100)
	tracker.Tick() // end of cycle 1

	// Cycle 2: only invalid readings arrive.
	tracker.Delta("broken", math.NaN())
	tracker.Delta("broken", -5)

	if evicted := tracker.Tick(); evicted != 1 {
		t.Fatalf("Tick() evicted %d, want 1 (invalid samples must not refresh liveness)", evicted)
	}
	if tracker.Len() != 0 {
		t.Fatalf("Len() = %d, want 0", tracker.Len())
	}
}

func TestTrackerZeroValueAndNonPositiveOption(t *testing.T) {
	var zero Tracker
	if _, ok := zero.Delta("k", 10); ok {
		t.Fatal("zero-value Tracker first sample should return ok=false")
	}
	if delta, ok := zero.Delta("k", 25); !ok || delta != 15 {
		t.Fatalf("zero-value Tracker second sample = (%v, %v), want (15, true)", delta, ok)
	}
	for range DefaultEvictAfterTicks {
		if evicted := zero.Tick(); evicted != 0 {
			t.Fatalf("unexpected early eviction: %d", evicted)
		}
	}
	if evicted := zero.Tick(); evicted != 1 {
		t.Fatalf("expected eviction after DefaultEvictAfterTicks+1 ticks, got %d", evicted)
	}

	for _, badWindow := range []int{0, -1, -100} {
		tracker := New(WithEvictAfterTicks(badWindow), nil)
		tracker.Delta("k", 1)
		for range DefaultEvictAfterTicks {
			if evicted := tracker.Tick(); evicted != 0 {
				t.Fatalf("window=%d: unexpected early eviction", badWindow)
			}
		}
		if evicted := tracker.Tick(); evicted != 1 {
			t.Fatalf("window=%d: expected fallback to DefaultEvictAfterTicks", badWindow)
		}
	}
}

func TestTrackerNoNegativeDeltaInvariant(t *testing.T) {
	tracker := New(WithEvictAfterTicks(3))
	inputs := []float64{
		0, 1, 1, 1e18, 0, math.MaxFloat64, 0,
		math.NaN(), math.Inf(1), math.Inf(-1), -1, -math.MaxFloat64,
		math.SmallestNonzeroFloat64, 0, 500, 499.999999, 500,
	}

	for round := range 5 {
		for _, v := range inputs {
			delta, ok := tracker.Delta("series", v)
			if delta < 0 || math.IsNaN(delta) || math.IsInf(delta, 0) {
				t.Fatalf("round %d input %v produced invalid delta=%v (ok=%v)", round, v, delta, ok)
			}
			if !ok && delta != 0 {
				t.Fatalf("round %d input %v returned ok=false with non-zero delta=%v", round, v, delta)
			}
		}
		tracker.Tick()
	}
}

func TestTrackerConcurrentAccess(t *testing.T) {
	tracker := New(WithEvictAfterTicks(5))
	keys := []string{"eth0", "eth1", "sda", "nvme0n1", "shared"}

	var wg sync.WaitGroup
	const workers = 16
	const iterations = 200

	for workerID := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range iterations {
				key := keys[(id+i)%len(keys)]
				val := float64(i * 10)
				if i%17 == 0 {
					val = 1 // trigger resets
				}
				if i%23 == 0 {
					val = math.NaN() // trigger errors
				}
				if i%29 == 0 {
					val = -1 // trigger negative error
				}
				delta, ok := tracker.Delta(key, val)
				if delta < 0 || math.IsNaN(delta) || math.IsInf(delta, 0) {
					t.Errorf("invalid delta %v (ok=%v) for key=%s val=%v", delta, ok, key, val)
				}
				if i%40 == 0 {
					tracker.Tick()
				}
				_ = tracker.Resets()
				_ = tracker.Errors()
				_ = tracker.Len()
			}
		}(workerID)
	}
	wg.Wait()
}
