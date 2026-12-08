// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"fmt"
	"maps"
	"sort"
	"sync"
)

// SampleKind distinguishes gauge samples from counter samples captured by
// RecordingSink.
type SampleKind string

const (
	// SampleKindGauge identifies a sample recorded through Sink.Gauge.
	SampleKindGauge SampleKind = "gauge"
	// SampleKindCounter identifies a sample recorded through Sink.Counter.
	SampleKindCounter SampleKind = "counter"
)

// Sample is one metric call captured by RecordingSink.
//
// For SampleKindGauge samples, Value and Unit hold the recorded gauge reading
// and unit label. For SampleKindCounter samples, Delta holds the recorded
// counter delta.
type Sample struct {
	Kind       SampleKind
	Name       string
	Value      float64
	Delta      int64
	Unit       string
	Attributes map[string]string
}

// RecordingSink is an exported thread-safe Sink test double that captures every
// Gauge and Counter call in arrival order. Its zero value is ready to use.
type RecordingSink struct {
	mu      sync.Mutex
	samples []Sample
}

// NewRecordingSink returns a new empty RecordingSink.
func NewRecordingSink() *RecordingSink {
	return &RecordingSink{}
}

// Gauge records a gauge sample.
func (s *RecordingSink) Gauge(name string, value float64, unit string, attributes map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.samples = append(s.samples, Sample{
		Kind:       SampleKindGauge,
		Name:       name,
		Value:      value,
		Unit:       unit,
		Attributes: cloneStringMap(attributes),
	})
}

// Counter records a counter delta sample.
func (s *RecordingSink) Counter(name string, delta int64, attributes map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.samples = append(s.samples, Sample{
		Kind:       SampleKindCounter,
		Name:       name,
		Delta:      delta,
		Attributes: cloneStringMap(attributes),
	})
}

// Samples returns a defensive copy of all recorded samples in call order.
func (s *RecordingSink) Samples() []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]Sample, len(s.samples))
	for i, sample := range s.samples {
		out[i] = cloneSample(sample)
	}
	return out
}

// ByName returns all recorded samples with the given series name in call order.
func (s *RecordingSink) ByName(name string) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()

	var matched []Sample
	for _, sample := range s.samples {
		if sample.Name == name {
			matched = append(matched, cloneSample(sample))
		}
	}
	return matched
}

// Filter returns all recorded samples matching name and the exact attributes
// map (treating nil and empty maps as equivalent) in call order.
func (s *RecordingSink) Filter(name string, attributes map[string]string) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()

	var matched []Sample
	for _, sample := range s.samples {
		if sample.Name == name && mapsEqualEmpty(sample.Attributes, attributes) {
			matched = append(matched, cloneSample(sample))
		}
	}
	return matched
}

// Find returns the most recently recorded sample matching name and exact
// attributes, or false if no sample matches.
func (s *RecordingSink) Find(name string, attributes map[string]string) (Sample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := len(s.samples) - 1; i >= 0; i-- {
		sample := s.samples[i]
		if sample.Name == name && mapsEqualEmpty(sample.Attributes, attributes) {
			return cloneSample(sample), true
		}
	}
	return Sample{}, false
}

// Len returns the total number of recorded samples.
func (s *RecordingSink) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.samples)
}

// Reset discards all recorded samples.
func (s *RecordingSink) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.samples = nil
}

// ValidateNoReservedAttributes checks every recorded sample and returns an
// ErrReservedAttribute-wrapping error if any sample set a semantic attribute
// reserved for Observe client configuration (service, server_id, environment,
// or release).
func (s *RecordingSink) ValidateNoReservedAttributes() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, sample := range s.samples {
		if len(sample.Attributes) == 0 {
			continue
		}
		keys := make([]string, 0, len(sample.Attributes))
		for key := range sample.Attributes {
			if IsReservedSemanticAttribute(key) {
				keys = append(keys, key)
			}
		}
		if len(keys) > 0 {
			sort.Strings(keys)
			return fmt.Errorf("%w: metric %q set reserved attribute(s) %v", ErrReservedAttribute, sample.Name, keys)
		}
	}
	return nil
}

func cloneStringMap(source map[string]string) map[string]string {
	if len(source) == 0 {
		return nil
	}
	return maps.Clone(source)
}

func cloneSample(sample Sample) Sample {
	sample.Attributes = cloneStringMap(sample.Attributes)
	return sample
}

func mapsEqualEmpty(left, right map[string]string) bool {
	if len(left) == 0 && len(right) == 0 {
		return true
	}
	return maps.Equal(left, right)
}
