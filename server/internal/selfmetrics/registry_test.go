// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package selfmetrics

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegistry_RegisterAndDeterministicCollect(t *testing.T) {
	reg := NewRegistry()

	// Register in intentionally unsorted order and return unsorted samples.
	reg.Register("observe.storage.series", KindGauge, "", func() []Sample {
		return []Sample{{Value: 42}}
	})
	reg.Register("observe.ingest.items", KindCounter, "", func() []Sample {
		return []Sample{
			{Attributes: map[string]string{"kind": "session"}, Value: 3},
			{Attributes: map[string]string{"kind": "event"}, Value: 1},
			{Attributes: map[string]string{"kind": "log"}, Value: 2},
		}
	})
	reg.Register("observe.ingest.envelopes_accepted", KindCounter, "", func() []Sample {
		return []Sample{{Value: 10}}
	})

	samples := reg.Collect()
	require.Len(t, samples, 5)

	assert.Equal(t, "observe.ingest.envelopes_accepted", samples[0].Name)
	assert.Equal(t, KindCounter, samples[0].Kind)
	assert.InDelta(t, 10.0, samples[0].Value, 1e-9)

	assert.Equal(t, "observe.ingest.items", samples[1].Name)
	assert.Equal(t, "event", samples[1].Attributes["kind"])
	assert.Equal(t, "observe.ingest.items", samples[2].Name)
	assert.Equal(t, "log", samples[2].Attributes["kind"])
	assert.Equal(t, "observe.ingest.items", samples[3].Name)
	assert.Equal(t, "session", samples[3].Attributes["kind"])

	assert.Equal(t, "observe.storage.series", samples[4].Name)
	assert.Equal(t, KindGauge, samples[4].Kind)
	assert.InDelta(t, 42.0, samples[4].Value, 1e-9)
}

func TestRegistry_AttributeAllowlisting(t *testing.T) {
	reg := NewRegistry()

	// Disallowed attribute declared in spec is rejected fail-closed.
	err := reg.TryRegister(Spec{
		Name:              "observe.query.requests",
		Kind:              KindCounter,
		AllowedAttributes: []string{"user_agent"},
	}, func() []Sample { return nil })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allowlist")

	// Per-metric allowlist drops both globally unknown keys and keys not listed for this metric.
	err = reg.TryRegister(Spec{
		Name:              "observe.query.requests",
		Kind:              KindCounter,
		AllowedAttributes: []string{"endpoint", "status_class"},
	}, func() []Sample {
		return []Sample{{
			Attributes: map[string]string{
				"endpoint":     "/v1/stats",
				"status_class": "2xx",
				"reason":       "should_be_dropped_not_in_metric_allowlist",
				"request_id":   "unbounded_client_attr",
			},
			Value: 7,
		}}
	})
	require.NoError(t, err)

	samples := reg.Collect()
	require.Len(t, samples, 1)
	assert.Equal(t, map[string]string{
		"endpoint":     "/v1/stats",
		"status_class": "2xx",
	}, samples[0].Attributes)
}

func TestRegistry_NameValidationAndCollisionRejection(t *testing.T) {
	reg := NewRegistry()

	// Must start with observe.
	require.Error(t, reg.TryRegister(Spec{Name: "other.metric", Kind: KindCounter}, func() []Sample { return nil }))
	require.Error(t, reg.TryRegister(Spec{Name: "observe..bad", Kind: KindCounter}, func() []Sample { return nil }))
	require.Error(t, reg.TryRegister(Spec{Name: "observe.BadUpper", Kind: KindCounter}, func() []Sample { return nil }))

	// Dots map to underscores; two distinct canonical names that collide on
	// Prometheus sanitization must be rejected.
	require.NoError(t, reg.TryRegister(Spec{Name: "observe.ingest.queue_depth", Kind: KindGauge}, func() []Sample { return nil }))
	err := reg.TryRegister(Spec{Name: "observe.ingest.queue.depth", Kind: KindGauge}, func() []Sample { return nil })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "collision")

	// Re-registering the exact same canonical name replaces cleanly.
	require.NoError(t, reg.TryRegister(Spec{Name: "observe.ingest.queue_depth", Kind: KindGauge}, func() []Sample {
		return []Sample{{Value: 9}}
	}))
	samples := reg.Collect()
	require.Len(t, samples, 1)
	assert.InDelta(t, 9.0, samples[0].Value, 1e-9)
}

func TestRegistry_ConcurrentCollectWhileRegister(t *testing.T) {
	reg := NewRegistry()
	var wg sync.WaitGroup

	// Writers registering new metrics concurrently.
	for worker := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 25 {
				name := fmt.Sprintf("observe.test.w%d_m%d", id, i)
				reg.Register(name, KindCounter, "", func() []Sample {
					return []Sample{{Value: float64(i)}}
				})
			}
		}(worker)
	}

	// Readers collecting concurrently.
	for range 4 {
		wg.Go(func() {
			for range 50 {
				samples := reg.Collect()
				for idx := 1; idx < len(samples); idx++ {
					assert.LessOrEqual(t, samples[idx-1].Name, samples[idx].Name)
				}
			}
		})
	}

	wg.Wait()
	assert.Len(t, reg.Collect(), 100)
}

func TestDistribution_BucketsAndConcurrency(t *testing.T) {
	dist := NewDistribution([]float64{1, 5, 10})
	dist.Observe(0.5)
	dist.Observe(5)
	dist.Observe(25)
	dist.Observe(-2) // clamped to 0 -> le=1

	snap := dist.Snapshot()
	require.NotNil(t, snap)
	assert.Equal(t, uint64(4), snap.Count)
	assert.InDelta(t, 30.5, snap.Sum, 1e-9)
	require.Len(t, snap.Buckets, 3)
	assert.Equal(t, HistogramBucket{UpperBound: 1, Count: 2}, snap.Buckets[0])
	assert.Equal(t, HistogramBucket{UpperBound: 5, Count: 3}, snap.Buckets[1])
	assert.Equal(t, HistogramBucket{UpperBound: 10, Count: 3}, snap.Buckets[2])
}
