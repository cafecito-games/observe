// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package selfmetrics

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const maxDistributionSamplesPerTick = 512

// Ingester accepts decoded envelopes for local persistence (implemented by storage.Store).
type Ingester interface {
	Ingest(ctx context.Context, env *model.DecodedEnvelope) error
}

// SelfIngester periodically collects samples from a Registry, converts
// cumulative counters and histograms into per-interval deltas, and writes them
// directly into local storage under the reserved observe project (id "0").
type SelfIngester struct {
	registry *Registry
	ingester Ingester
	interval time.Duration
	clock    func() time.Time
	logger   *slog.Logger

	mu             sync.Mutex
	prevCounters   map[seriesIdentity]float64
	prevHistograms map[seriesIdentity]*Histogram
}

type seriesIdentity struct {
	name  string
	attrs string
}

// SelfIngestOption configures optional SelfIngester dependencies.
type SelfIngestOption func(*SelfIngester)

// WithClock overrides the timestamp source used when emitting MetricSamples.
func WithClock(clock func() time.Time) SelfIngestOption {
	return func(s *SelfIngester) {
		if clock != nil {
			s.clock = clock
		}
	}
}

// WithLogger sets the structured logger used by SelfIngester.
func WithLogger(logger *slog.Logger) SelfIngestOption {
	return func(s *SelfIngester) {
		if logger != nil {
			s.logger = logger
		}
	}
}

// NewSelfIngester creates a SelfIngester reading from registry and writing to ingester.
// Intervals below config.MinSelfTelemetryInterval (10s) are clamped to the 10s
// floor to match storage's 10-second metric rollup bucket width.
func NewSelfIngester(registry *Registry, ingester Ingester, interval time.Duration, opts ...SelfIngestOption) *SelfIngester {
	if interval <= 0 {
		interval = config.DefaultSelfTelemetryInterval
	}
	if interval < config.MinSelfTelemetryInterval {
		interval = config.MinSelfTelemetryInterval
	}
	si := &SelfIngester{
		registry:       registry,
		ingester:       ingester,
		interval:       interval,
		clock:          func() time.Time { return time.Now().UTC() },
		logger:         slog.Default(),
		prevCounters:   make(map[seriesIdentity]float64),
		prevHistograms: make(map[seriesIdentity]*Histogram),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(si)
		}
	}
	return si
}

// Interval returns the effective collection interval (at least 10s).
func (s *SelfIngester) Interval() time.Duration {
	if s == nil {
		return 0
	}
	return s.interval
}

// Run ticks on each interval until ctx is cancelled.
func (s *SelfIngester) Run(ctx context.Context) {
	if s == nil || s.registry == nil || s.ingester == nil {
		return
	}

	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.TickOnce(ctx); err != nil && ctx.Err() == nil {
				s.logger.Debug("self-telemetry ingest tick failed", "error", err)
			}
		}
	}
}

// TickOnce collects one snapshot from the registry, computes counter and
// histogram deltas relative to the previous tick, and ingests the resulting
// MetricSamples with SelfTelemetry: true.
func (s *SelfIngester) TickOnce(ctx context.Context) error {
	if s == nil || s.registry == nil || s.ingester == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	collected := s.registry.Collect()
	if len(collected) == 0 {
		return nil
	}

	now := s.clock().UTC()
	metrics := make([]model.MetricSample, 0, len(collected))

	for _, sample := range collected {
		id := seriesIdentity{
			name:  sample.Name,
			attrs: canonicalAttrKey(sample.Attributes),
		}

		switch sample.Kind {
		case KindCounter:
			if math.IsNaN(sample.Value) || math.IsInf(sample.Value, 0) {
				continue
			}
			prev := s.prevCounters[id]
			s.prevCounters[id] = sample.Value
			if sample.Value < prev {
				// Counter decreased (e.g. simulated reset): skip emitting a
				// negative delta and use the new reading as the next baseline.
				continue
			}
			delta := sample.Value - prev
			metrics = append(metrics, model.MetricSample{
				Timestamp:  now,
				ProjectID:  config.SelfTelemetryProjectID,
				Name:       sample.Name,
				Type:       model.MetricTypeCounter,
				Value:      delta,
				Unit:       sample.Unit,
				Attributes: toAnyAttributes(sample.Attributes),
			})

		case KindGauge:
			if math.IsNaN(sample.Value) || math.IsInf(sample.Value, 0) {
				continue
			}
			metrics = append(metrics, model.MetricSample{
				Timestamp:  now,
				ProjectID:  config.SelfTelemetryProjectID,
				Name:       sample.Name,
				Type:       model.MetricTypeGauge,
				Value:      sample.Value,
				Unit:       sample.Unit,
				Attributes: toAnyAttributes(sample.Attributes),
			})

		case KindDistribution:
			if sample.Histogram == nil {
				continue
			}
			prev := s.prevHistograms[id]
			s.prevHistograms[id] = sample.Histogram.Clone()
			values := diffHistogramValues(prev, sample.Histogram)
			if len(values) == 0 {
				continue
			}
			attrs := toAnyAttributes(sample.Attributes)
			for _, value := range values {
				metrics = append(metrics, model.MetricSample{
					Timestamp:  now,
					ProjectID:  config.SelfTelemetryProjectID,
					Name:       sample.Name,
					Type:       model.MetricTypeDistribution,
					Value:      value,
					Unit:       sample.Unit,
					Attributes: attrs,
				})
			}
		}
	}

	if len(metrics) == 0 {
		return nil
	}

	env := &model.DecodedEnvelope{
		ProjectID:     config.SelfTelemetryProjectID,
		SentAt:        now,
		SelfTelemetry: true,
		Metrics:       metrics,
	}
	return s.ingester.Ingest(ctx, env)
}

func toAnyAttributes(attrs map[string]string) map[string]any {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string]any, len(attrs))
	for key, value := range attrs {
		out[key] = value
	}
	return out
}

// diffHistogramValues reconstructs per-interval distribution observations from
// two cumulative Histogram snapshots. It returns nil on reset or when no new
// observations arrived.
func diffHistogramValues(prev, curr *Histogram) []float64 {
	if curr == nil {
		return nil
	}
	var prevCount uint64
	var prevSum float64
	if prev != nil {
		if curr.Count < prev.Count {
			// Counter reset: do not emit negative or fabricated samples.
			return nil
		}
		prevCount = prev.Count
		prevSum = prev.Sum
	}
	deltaCount := curr.Count - prevCount
	if deltaCount == 0 {
		return nil
	}
	deltaSum := curr.Sum - prevSum
	if deltaSum < 0 || math.IsNaN(deltaSum) || math.IsInf(deltaSum, 0) {
		deltaSum = 0
	}

	// Exact single observation: deltaSum is the exact recorded value.
	if deltaCount == 1 {
		return []float64{deltaSum}
	}

	// Compute non-cumulative per-bucket delta counts.
	type bucketSlice struct {
		count uint64
		rep   float64
	}
	slicesOut := make([]bucketSlice, 0, len(curr.Buckets)+1)
	var prevCumDelta uint64
	var lowerBound float64

	for index, bucket := range curr.Buckets {
		var prevBucketCount uint64
		if prev != nil && index < len(prev.Buckets) && prev.Buckets[index].UpperBound == bucket.UpperBound {
			prevBucketCount = prev.Buckets[index].Count
		}
		if bucket.Count < prevBucketCount {
			return nil
		}
		cumDelta := bucket.Count - prevBucketCount
		if cumDelta < prevCumDelta {
			return nil
		}
		inBucket := cumDelta - prevCumDelta
		prevCumDelta = cumDelta
		if inBucket > 0 {
			midpoint := (lowerBound + bucket.UpperBound) / 2
			slicesOut = append(slicesOut, bucketSlice{count: inBucket, rep: midpoint})
		}
		lowerBound = bucket.UpperBound
	}

	// Any observations above the highest finite upper bound fall into +Inf.
	if deltaCount > prevCumDelta {
		overflowCount := deltaCount - prevCumDelta
		rep := lowerBound
		if rep <= 0 {
			rep = deltaSum / float64(deltaCount)
		}
		slicesOut = append(slicesOut, bucketSlice{count: overflowCount, rep: rep})
	}

	if len(slicesOut) == 0 {
		mean := deltaSum / float64(deltaCount)
		emitCount := int(min(deltaCount, uint64(maxDistributionSamplesPerTick)))
		values := make([]float64, emitCount)
		for index := range values {
			values[index] = mean
		}
		return values
	}

	// Scale representative bucket values so their total matches deltaSum when
	// all observations are emitted without downsampling.
	var estSum float64
	for _, slice := range slicesOut {
		estSum += float64(slice.count) * slice.rep
	}
	scale := 1.0
	if estSum > 0 {
		scale = deltaSum / estSum
	}

	if deltaCount <= uint64(maxDistributionSamplesPerTick) {
		values := make([]float64, 0, deltaCount)
		for _, slice := range slicesOut {
			val := slice.rep * scale
			for range slice.count {
				values = append(values, val)
			}
		}
		return values
	}

	// Downsample proportionally while capping allocation at maxDistributionSamplesPerTick.
	values := make([]float64, 0, maxDistributionSamplesPerTick)
	for _, slice := range slicesOut {
		emit := max(int(math.Round(float64(slice.count)/float64(deltaCount)*float64(maxDistributionSamplesPerTick))), 1)
		val := slice.rep * scale
		for range emit {
			if len(values) >= maxDistributionSamplesPerTick {
				break
			}
			values = append(values, val)
		}
	}
	return values
}
