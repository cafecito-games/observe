// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package selfmetrics

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type recordingIngester struct {
	mu        sync.Mutex
	envelopes []*model.DecodedEnvelope
}

func (r *recordingIngester) Ingest(_ context.Context, env *model.DecodedEnvelope) error {
	r.mu.Lock()
	r.envelopes = append(r.envelopes, env)
	r.mu.Unlock()
	return nil
}

func TestSelfIngester_CounterDeltasAndResetHandling(t *testing.T) {
	reg := NewRegistry()
	var counter atomic.Int64
	var gauge atomic.Int64
	counter.Store(10)
	gauge.Store(4)

	reg.Register("observe.ingest.envelopes_accepted", KindCounter, "", func() []Sample {
		return []Sample{{Value: float64(counter.Load())}}
	})
	reg.Register("observe.ingest.queue_depth", KindGauge, "", func() []Sample {
		return []Sample{{Value: float64(gauge.Load())}}
	})

	rec := &recordingIngester{}
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	ingester := NewSelfIngester(reg, rec, 10*time.Second, WithClock(func() time.Time { return now }))

	// Tick 1: counter delta = 10 - 0 = 10, gauge = 4.
	require.NoError(t, ingester.TickOnce(context.Background()))
	require.Len(t, rec.envelopes, 1)
	assert.True(t, rec.envelopes[0].SelfTelemetry)
	assert.Equal(t, config.SelfTelemetryProjectID, rec.envelopes[0].ProjectID)
	require.Len(t, rec.envelopes[0].Metrics, 2)
	assert.InDelta(t, 10.0, rec.envelopes[0].Metrics[0].Value, 1e-9)
	assert.Equal(t, model.MetricTypeCounter, rec.envelopes[0].Metrics[0].Type)
	assert.InDelta(t, 4.0, rec.envelopes[0].Metrics[1].Value, 1e-9)
	assert.Equal(t, model.MetricTypeGauge, rec.envelopes[0].Metrics[1].Type)

	// Tick 2: counter advances to 17 -> delta = 7; gauge drops to 2 -> gauge = 2.
	counter.Store(17)
	gauge.Store(2)
	now = now.Add(10 * time.Second)
	require.NoError(t, ingester.TickOnce(context.Background()))
	require.Len(t, rec.envelopes, 2)
	require.Len(t, rec.envelopes[1].Metrics, 2)
	assert.InDelta(t, 7.0, rec.envelopes[1].Metrics[0].Value, 1e-9)
	assert.InDelta(t, 2.0, rec.envelopes[1].Metrics[1].Value, 1e-9)

	// Tick 3: counter decreases to 3 (simulated restart) -> NO negative counter sample emitted!
	counter.Store(3)
	now = now.Add(10 * time.Second)
	require.NoError(t, ingester.TickOnce(context.Background()))
	require.Len(t, rec.envelopes, 3)
	require.Len(t, rec.envelopes[2].Metrics, 1, "decreased counter must emit no negative sample")
	assert.Equal(t, "observe.ingest.queue_depth", rec.envelopes[2].Metrics[0].Name)
	assert.InDelta(t, 2.0, rec.envelopes[2].Metrics[0].Value, 1e-9)

	// Tick 4: counter advances from 3 to 8 -> delta = 5.
	counter.Store(8)
	now = now.Add(10 * time.Second)
	require.NoError(t, ingester.TickOnce(context.Background()))
	require.Len(t, rec.envelopes, 4)
	require.Len(t, rec.envelopes[3].Metrics, 2)
	assert.InDelta(t, 5.0, rec.envelopes[3].Metrics[0].Value, 1e-9)
}

func TestSelfIngester_DistributionDeltas(t *testing.T) {
	reg := NewRegistry()
	dist := NewLabeledDistribution([]float64{1, 10, 100})
	reg.RegisterSpec(Spec{
		Name:              "observe.query.request_duration_ms",
		Kind:              KindDistribution,
		Unit:              "millisecond",
		AllowedAttributes: []string{"endpoint", "status_class"},
	}, func() []Sample {
		return dist.Samples("observe.query.request_duration_ms", "millisecond")
	})

	rec := &recordingIngester{}
	ingester := NewSelfIngester(reg, rec, 10*time.Second)

	// No observations yet -> no envelope emitted.
	require.NoError(t, ingester.TickOnce(context.Background()))
	assert.Empty(t, rec.envelopes)

	// Single observation -> exact value emitted.
	dist.Observe(map[string]string{"endpoint": "/v1/stats", "status_class": "2xx"}, 12.5)
	require.NoError(t, ingester.TickOnce(context.Background()))
	require.Len(t, rec.envelopes, 1)
	require.Len(t, rec.envelopes[0].Metrics, 1)
	assert.Equal(t, model.MetricTypeDistribution, rec.envelopes[0].Metrics[0].Type)
	assert.InDelta(t, 12.5, rec.envelopes[0].Metrics[0].Value, 1e-9)

	// No new observations on next tick -> no envelope emitted.
	require.NoError(t, ingester.TickOnce(context.Background()))
	assert.Len(t, rec.envelopes, 1)

	// Two new observations -> two samples whose sum matches deltaSum.
	dist.Observe(map[string]string{"endpoint": "/v1/stats", "status_class": "2xx"}, 0.5)
	dist.Observe(map[string]string{"endpoint": "/v1/stats", "status_class": "2xx"}, 50.0)
	require.NoError(t, ingester.TickOnce(context.Background()))
	require.Len(t, rec.envelopes, 2)
	require.Len(t, rec.envelopes[1].Metrics, 2)
	total := rec.envelopes[1].Metrics[0].Value + rec.envelopes[1].Metrics[1].Value
	assert.InDelta(t, 50.5, total, 1e-6)
}

func TestSelfIngester_IntervalClampedToTenSecondFloor(t *testing.T) {
	reg := NewRegistry()
	rec := &recordingIngester{}

	clamped := NewSelfIngester(reg, rec, 2*time.Second)
	assert.Equal(t, config.MinSelfTelemetryInterval, clamped.Interval())

	defaulted := NewSelfIngester(reg, rec, 0)
	assert.Equal(t, config.DefaultSelfTelemetryInterval, defaulted.Interval())

	custom := NewSelfIngester(reg, rec, 30*time.Second)
	assert.Equal(t, 30*time.Second, custom.Interval())
}

func TestSelfIngester_ZeroSumDistributionAndConcurrentTickOnce(t *testing.T) {
	reg := NewRegistry()
	dist := NewLabeledDistribution([]float64{1, 10})
	var counter atomic.Int64

	reg.Register("observe.ingest.envelopes_accepted", KindCounter, "", func() []Sample {
		return []Sample{{Value: float64(counter.Add(1))}}
	})
	reg.RegisterSpec(Spec{
		Name:              "observe.query.request_duration_ms",
		Kind:              KindDistribution,
		Unit:              "millisecond",
		AllowedAttributes: []string{"endpoint", "status_class"},
	}, func() []Sample {
		return dist.Samples("observe.query.request_duration_ms", "millisecond")
	})

	rec := &recordingIngester{}
	ingester := NewSelfIngester(reg, rec, 10*time.Second)

	// Multiple 0.0 observations must emit 0.0 values (not bucket midpoints).
	dist.Observe(map[string]string{"endpoint": "/v1/stats", "status_class": "2xx"}, 0)
	dist.Observe(map[string]string{"endpoint": "/v1/stats", "status_class": "2xx"}, 0)
	require.NoError(t, ingester.TickOnce(context.Background()))
	require.Len(t, rec.envelopes, 1)
	var zeroDistCount int
	for _, sample := range rec.envelopes[0].Metrics {
		if sample.Name == "observe.query.request_duration_ms" {
			assert.InDelta(t, 0.0, sample.Value, 1e-9)
			zeroDistCount++
		}
	}
	assert.Equal(t, 2, zeroDistCount)

	// Concurrent TickOnce calls must not race on baseline maps.
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 20 {
				assert.NoError(t, ingester.TickOnce(context.Background()))
			}
		})
	}
	wg.Wait()
}
