// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package selfmetrics

import (
	"math"
	"slices"
	"sync"
)

// DefaultLatencyBucketsMs defines millisecond histogram bucket boundaries
// suitable for Query API latency, alert evaluation, and archive operations.
var DefaultLatencyBucketsMs = []float64{
	0.5, 1, 2.5, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000, 60000,
}

// HistogramBucket represents one cumulative bucket (observations <= UpperBound).
type HistogramBucket struct {
	UpperBound float64
	Count      uint64
}

// Histogram is an immutable cumulative histogram snapshot.
type Histogram struct {
	Buckets []HistogramBucket
	Count   uint64
	Sum     float64
}

// Clone returns a deep copy of h, or nil when h is nil.
func (h *Histogram) Clone() *Histogram {
	if h == nil {
		return nil
	}
	return &Histogram{
		Buckets: slices.Clone(h.Buckets),
		Count:   h.Count,
		Sum:     h.Sum,
	}
}

// Distribution records numeric observations into cumulative Prometheus
// histogram buckets in a concurrency-safe manner.
type Distribution struct {
	mu     sync.Mutex
	bounds []float64
	counts []uint64 // non-cumulative counts per finite bucket; len == len(bounds)
	count  uint64
	sum    float64
}

// NewDistribution creates a Distribution with the given ascending finite upper
// bounds. When bounds is empty, DefaultLatencyBucketsMs is used.
func NewDistribution(bounds []float64) *Distribution {
	var normalized []float64
	if len(bounds) == 0 {
		normalized = slices.Clone(DefaultLatencyBucketsMs)
	} else {
		normalized = make([]float64, 0, len(bounds))
		for _, bound := range bounds {
			if math.IsNaN(bound) || math.IsInf(bound, 0) {
				continue
			}
			normalized = append(normalized, bound)
		}
		slices.Sort(normalized)
		normalized = slices.Compact(normalized)
		if len(normalized) == 0 {
			normalized = slices.Clone(DefaultLatencyBucketsMs)
		}
	}
	return &Distribution{
		bounds: normalized,
		counts: make([]uint64, len(normalized)),
	}
}

// Observe records a single observation. NaN and +/-Inf values are ignored;
// negative values are clamped to 0.
func (d *Distribution) Observe(value float64) {
	if d == nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	if value < 0 {
		value = 0
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.count++
	d.sum += value
	idx, _ := slices.BinarySearch(d.bounds, value)
	if idx < len(d.counts) {
		d.counts[idx]++
	}
}

// Snapshot returns a cumulative Histogram snapshot suitable for Prometheus text
// exposition and delta self-ingest.
func (d *Distribution) Snapshot() *Histogram {
	if d == nil {
		return nil
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	buckets := make([]HistogramBucket, len(d.bounds))
	var cumulative uint64
	for index, bound := range d.bounds {
		cumulative += d.counts[index]
		buckets[index] = HistogramBucket{
			UpperBound: bound,
			Count:      cumulative,
		}
	}
	return &Histogram{
		Buckets: buckets,
		Count:   d.count,
		Sum:     d.sum,
	}
}

// LabeledDistribution tracks independent Distribution instances keyed by a
// bounded server-controlled label set.
type LabeledDistribution struct {
	mu      sync.RWMutex
	bounds  []float64
	entries map[string]*labeledDistEntry
}

type labeledDistEntry struct {
	attrs map[string]string
	dist  *Distribution
}

// NewLabeledDistribution constructs a LabeledDistribution with the provided
// bucket boundaries (or DefaultLatencyBucketsMs when empty).
func NewLabeledDistribution(bounds []float64) *LabeledDistribution {
	return &LabeledDistribution{
		bounds:  slices.Clone(bounds),
		entries: make(map[string]*labeledDistEntry),
	}
}

// Observe records value under attrs.
func (l *LabeledDistribution) Observe(attrs map[string]string, value float64) {
	if l == nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	key := canonicalAttrKey(attrs)

	l.mu.RLock()
	entry, ok := l.entries[key]
	l.mu.RUnlock()
	if ok {
		entry.dist.Observe(value)
		return
	}

	l.mu.Lock()
	entry, ok = l.entries[key]
	if !ok {
		entry = &labeledDistEntry{
			attrs: cloneAttrs(attrs),
			dist:  NewDistribution(l.bounds),
		}
		l.entries[key] = entry
	}
	l.mu.Unlock()

	entry.dist.Observe(value)
}

// Samples returns a snapshot of all observed label sets as KindDistribution Samples.
func (l *LabeledDistribution) Samples(name, unit string) []Sample {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	samples := make([]Sample, 0, len(l.entries))
	for _, entry := range l.entries {
		samples = append(samples, Sample{
			Name:       name,
			Kind:       KindDistribution,
			Unit:       unit,
			Attributes: cloneAttrs(entry.attrs),
			Histogram:  entry.dist.Snapshot(),
		})
	}
	l.mu.RUnlock()
	return samples
}

// LabeledCounter tracks cumulative process-lifetime counters keyed by a
// bounded server-controlled label set.
type LabeledCounter struct {
	mu      sync.RWMutex
	entries map[string]*labeledCounterEntry
}

type labeledCounterEntry struct {
	attrs map[string]string
	value int64
}

// NewLabeledCounter creates an empty LabeledCounter.
func NewLabeledCounter() *LabeledCounter {
	return &LabeledCounter{
		entries: make(map[string]*labeledCounterEntry),
	}
}

// Ensure initializes a zero-valued series for attrs if it does not exist yet.
func (c *LabeledCounter) Ensure(attrs map[string]string) {
	c.Add(attrs, 0)
}

// Inc increments the counter for attrs by 1.
func (c *LabeledCounter) Inc(attrs map[string]string) {
	c.Add(attrs, 1)
}

// Add adds delta (>= 0) to the counter for attrs.
func (c *LabeledCounter) Add(attrs map[string]string, delta int64) {
	if c == nil || delta < 0 {
		return
	}
	key := canonicalAttrKey(attrs)
	c.mu.Lock()
	entry, ok := c.entries[key]
	if !ok {
		entry = &labeledCounterEntry{
			attrs: cloneAttrs(attrs),
		}
		c.entries[key] = entry
	}
	entry.value += delta
	c.mu.Unlock()
}

// Samples returns a snapshot of all tracked counter series as KindCounter Samples.
func (c *LabeledCounter) Samples(name, unit string) []Sample {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	samples := make([]Sample, 0, len(c.entries))
	for _, entry := range c.entries {
		samples = append(samples, Sample{
			Name:       name,
			Kind:       KindCounter,
			Unit:       unit,
			Attributes: cloneAttrs(entry.attrs),
			Value:      float64(entry.value),
		})
	}
	c.mu.RUnlock()
	return samples
}
