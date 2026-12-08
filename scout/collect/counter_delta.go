// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"fmt"
	"math"

	"github.com/cafecito-games/observe/scout/collect/delta"
)

const (
	unitByte    = "byte"
	unitPercent = "percent"

	// maxInt64Float is 2^63. In IEEE-754 float64, float64(math.MaxInt64) rounds
	// up to 2^63, so any float64 delta >= maxInt64Float cannot be represented as
	// a non-negative int64 without overflowing.
	maxInt64Float = float64(uint64(1) << 63)
)

// deltaToInt64 converts a non-negative float64 counter delta from delta.Tracker
// into an int64 suitable for Sink.Counter.
//
// gopsutil exposes kernel counters as uint64 while Sink.Counter takes int64.
// Any rounded delta >= 2^63 exceeds int64 range and is rejected fail-closed so
// callers skip publishing and record a collector error rather than overflowing
// to a negative counter delta.
func deltaToInt64(rawDelta float64) (int64, error) {
	if math.IsNaN(rawDelta) || math.IsInf(rawDelta, 0) || rawDelta < 0 {
		return 0, fmt.Errorf("invalid counter delta %v", rawDelta)
	}
	rounded := math.Round(rawDelta)
	if rounded >= maxInt64Float {
		return 0, fmt.Errorf("counter delta %.0f exceeds int64 range", rounded)
	}
	return int64(rounded), nil
}

// recordCounterDelta advances tracker for key and emits the resulting int64
// delta to sink. When tracker reports ok == false (first sample or counter
// reset), nothing is published and nil is returned. If the delta exceeds int64
// range, nothing is published and an error is returned so the caller counts a
// collector error.
func recordCounterDelta(
	tracker *delta.Tracker,
	sink Sink,
	trackerKey string,
	metricName string,
	current float64,
	attributes map[string]string,
) error {
	rawDelta, ok := tracker.Delta(trackerKey, current)
	if !ok {
		return nil
	}
	intDelta, err := deltaToInt64(rawDelta)
	if err != nil {
		return fmt.Errorf("%s: %w", metricName, err)
	}
	sink.Counter(metricName, intDelta, attributes)
	return nil
}
