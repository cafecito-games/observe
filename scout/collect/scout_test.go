// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/delta"
)

func TestScoutCollectorHealthyRunAndSeriesCeiling(t *testing.T) {
	start := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	now := start.Add(42 * time.Second)

	scout := collect.NewScoutCollector(collect.ScoutConfig{
		StartTime: start,
		Now:       func() time.Time { return now },
		SourcesMatched: func() map[string]int {
			return map[string]int{"nginx": 2}
		},
		UnreadableFiles: func() map[string]int {
			return map[string]int{"nginx": 0}
		},
		CollectorErrors: func() map[string]int64 {
			return map[string]int64{}
		},
		CounterResets: func() uint64 { return 0 },
		LogsShipped:   func() int64 { return 15 },
		LinesDropped: func() map[collect.DropReason]int64 {
			return map[collect.DropReason]int64{
				collect.DropReasonOverLength:         0,
				collect.DropReasonValidation:         0,
				collect.DropReasonRotatedWhilePaused: 0,
			}
		},
		QueueDepth: func() uint64 { return 4 },
		ScrapeErrors: func() map[string]int64 {
			return map[string]int64{"postgres": 0}
		},
		FlushFailures: func() int64 { return 0 },
	})

	sink := collect.NewRecordingSink()
	require.NoError(t, scout.Collect(context.Background(), sink))
	require.NoError(t, sink.ValidateNoReservedAttributes())

	// Total self-series must stay <= 12 (here: 5 unattributed + 3 drop reasons + 2 source gauges + 1 scrape target = 11).
	assert.LessOrEqual(t, sink.Len(), 12, "self-observability series must not exceed 12-series budget")

	sample, ok := sink.Find(collect.MetricScoutSourcesMatched, map[string]string{"source": "nginx"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindGauge, sample.Kind)
	assert.Equal(t, float64(2), sample.Value)

	sample, ok = sink.Find(collect.MetricScoutUnreadableFiles, map[string]string{"source": "nginx"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindGauge, sample.Kind)
	assert.Equal(t, float64(0), sample.Value)

	sample, ok = sink.Find(collect.MetricScoutCounterResets, nil)
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, sample.Kind)
	assert.Equal(t, int64(0), sample.Delta)

	sample, ok = sink.Find(collect.MetricScoutLogsShipped, nil)
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, sample.Kind)
	assert.Equal(t, int64(15), sample.Delta)

	for _, reason := range collect.ValidDropReasons() {
		sample, ok = sink.Find(collect.MetricScoutLinesDropped, map[string]string{"reason": string(reason)})
		require.True(t, ok, "missing drop reason %q", reason)
		assert.Equal(t, collect.SampleKindCounter, sample.Kind)
		assert.Equal(t, int64(0), sample.Delta)
	}

	sample, ok = sink.Find(collect.MetricScoutQueueDepth, nil)
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindGauge, sample.Kind)
	assert.Equal(t, float64(4), sample.Value)

	sample, ok = sink.Find(collect.MetricScoutScrapeErrors, map[string]string{"target": "postgres"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, sample.Kind)
	assert.Equal(t, int64(0), sample.Delta)

	sample, ok = sink.Find(collect.MetricScoutFlushFailures, nil)
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, sample.Kind)
	assert.Equal(t, int64(0), sample.Delta)

	sample, ok = sink.Find(collect.MetricScoutUptimeSeconds, nil)
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindGauge, sample.Kind)
	assert.Equal(t, collect.UnitSecond, sample.Unit)
	assert.InDelta(t, 42.0, sample.Value, 1e-9)
}

func TestScoutCollectorDefaultInstallSeriesCeiling(t *testing.T) {
	// Default install has no log sources and no scrape targets.
	scout := collect.NewScoutCollector(collect.ScoutConfig{})
	sink := collect.NewRecordingSink()
	require.NoError(t, scout.Collect(context.Background(), sink))
	require.NoError(t, sink.ValidateNoReservedAttributes())
	assert.Equal(t, 8, sink.Len())
	assert.LessOrEqual(t, sink.Len(), 12)
}

func TestScoutCollectorSilentFailureRegressionZeroSourcesMatchedPublished(t *testing.T) {
	scout := collect.NewScoutCollector(collect.ScoutConfig{
		SourcesMatched: func() map[string]int {
			return map[string]int{"unmatched-app": 0}
		},
		UnreadableFiles: func() map[string]int {
			return map[string]int{"unmatched-app": 0}
		},
	})

	sink := collect.NewRecordingSink()
	require.NoError(t, scout.Collect(context.Background(), sink))

	sample, ok := sink.Find(collect.MetricScoutSourcesMatched, map[string]string{"source": "unmatched-app"})
	require.True(t, ok, "sources_matched=0 must be published, not omitted")
	assert.Equal(t, collect.SampleKindGauge, sample.Kind)
	assert.Equal(t, float64(0), sample.Value)
}

func TestScoutCollectorFailureAttributionAndSiblingIsolation(t *testing.T) {
	sink := collect.NewRecordingSink()

	healthyCollector := funcCollector{
		name: "cpu",
		fn: func(_ context.Context, s collect.Sink) error {
			s.Gauge("host.cpu.utilization", 12.5, collect.UnitPercent, map[string]string{"mode": "user"})
			return nil
		},
	}
	failingCollector := funcCollector{
		name: "disk",
		fn: func(_ context.Context, _ collect.Sink) error {
			return errors.New("stale NFS handle")
		},
	}

	var runner *collect.Runner
	scout := collect.NewScoutCollector(collect.ScoutConfig{
		CollectorErrors: func() map[string]int64 {
			if runner == nil {
				return nil
			}
			return runner.AllCollectorErrors()
		},
	})

	var err error
	runner, err = collect.NewRunner(collect.RunnerConfig{
		Interval:       time.Second,
		Collectors:     []collect.Collector{healthyCollector, failingCollector},
		PostCollectors: []collect.Collector{scout},
		Sink:           sink,
	})
	require.NoError(t, err)

	// Tick 1: disk fails once, cpu succeeds.
	runner.RunOnce(context.Background())

	cpuSample, ok := sink.Find("host.cpu.utilization", map[string]string{"mode": "user"})
	require.True(t, ok, "healthy sibling collector must still publish")
	assert.Equal(t, 12.5, cpuSample.Value)

	errSample, ok := sink.Find(collect.MetricScoutCollectorErrors, map[string]string{"collector": "disk"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, errSample.Kind)
	assert.Equal(t, int64(1), errSample.Delta)

	_, cpuErrFound := sink.Find(collect.MetricScoutCollectorErrors, map[string]string{"collector": "cpu"})
	assert.False(t, cpuErrFound, "healthy collector must not have collector_errors attributed to it")

	// Tick 2: disk fails a second time; delta for tick 2 must be 1 (not cumulative 2).
	sink.Reset()
	runner.RunOnce(context.Background())

	errSample, ok = sink.Find(collect.MetricScoutCollectorErrors, map[string]string{"collector": "disk"})
	require.True(t, ok)
	assert.Equal(t, int64(1), errSample.Delta)
}

func TestScoutCollectorResetVisibilityOnSimulatedReboot(t *testing.T) {
	tracker := delta.New()
	var tick atomic.Int32
	// Simulate monotonic kernel counter: tick 1 = 1000, tick 2 = 1500 (+500), tick 3 = 100 (reboot reset).
	readings := []float64{1000, 1500, 100}

	netCollector := funcCollector{
		name: "network",
		fn: func(_ context.Context, s collect.Sink) error {
			idx := int(tick.Load())
			d, ok := tracker.Delta("network:rx_bytes:eth0", readings[idx])
			if ok {
				s.Counter("host.network.rx_bytes", int64(d), map[string]string{"interface": "eth0"})
			}
			return nil
		},
	}

	scout := collect.NewScoutCollector(collect.ScoutConfig{
		CounterResets: tracker.Resets,
	})

	sink := collect.NewRecordingSink()
	runner, err := collect.NewRunner(collect.RunnerConfig{
		Interval:       time.Second,
		Collectors:     []collect.Collector{netCollector},
		PostCollectors: []collect.Collector{scout},
		Sink:           sink,
		AfterTick:      func() { tracker.Tick() },
	})
	require.NoError(t, err)

	// Tick 1 (first sample): rx_bytes absent, counter_resets = 0.
	tick.Store(0)
	runner.RunOnce(context.Background())
	assert.Empty(t, sink.ByName("host.network.rx_bytes"))
	resetSample, ok := sink.Find(collect.MetricScoutCounterResets, nil)
	require.True(t, ok)
	assert.Equal(t, int64(0), resetSample.Delta)

	// Tick 2 (normal delta): rx_bytes = 500, counter_resets = 0.
	sink.Reset()
	tick.Store(1)
	runner.RunOnce(context.Background())
	rxSample, ok := sink.Find("host.network.rx_bytes", map[string]string{"interface": "eth0"})
	require.True(t, ok)
	assert.Equal(t, int64(500), rxSample.Delta)
	resetSample, ok = sink.Find(collect.MetricScoutCounterResets, nil)
	require.True(t, ok)
	assert.Equal(t, int64(0), resetSample.Delta)

	// Tick 3 (simulated reboot): rx_bytes dropped/absent, counter_resets increments by 1.
	sink.Reset()
	tick.Store(2)
	runner.RunOnce(context.Background())
	assert.Empty(t, sink.ByName("host.network.rx_bytes"), "affected series must be absent on reset tick")
	resetSample, ok = sink.Find(collect.MetricScoutCounterResets, nil)
	require.True(t, ok)
	assert.Equal(t, int64(1), resetSample.Delta)
}

func TestScoutCollectorDropReasonsClosedSet(t *testing.T) {
	assert.Equal(t, []collect.DropReason{
		collect.DropReasonOverLength,
		collect.DropReasonValidation,
		collect.DropReasonRotatedWhilePaused,
	}, collect.ValidDropReasons())

	assert.True(t, collect.IsValidDropReason(collect.DropReasonOverLength))
	assert.True(t, collect.IsValidDropReason(collect.DropReasonValidation))
	assert.True(t, collect.IsValidDropReason(collect.DropReasonRotatedWhilePaused))
	assert.False(t, collect.IsValidDropReason(collect.DropReason("arbitrary_unapproved_reason")))

	scout := collect.NewScoutCollector(collect.ScoutConfig{
		LinesDropped: func() map[collect.DropReason]int64 {
			return map[collect.DropReason]int64{
				collect.DropReasonOverLength:         3,
				collect.DropReasonValidation:         2,
				collect.DropReasonRotatedWhilePaused: 1,
				collect.DropReason("bogus_reason"):   99,
			}
		},
	})

	sink := collect.NewRecordingSink()
	require.NoError(t, scout.Collect(context.Background(), sink))

	droppedSamples := sink.ByName(collect.MetricScoutLinesDropped)
	require.Len(t, droppedSamples, len(collect.ValidDropReasons()))
	for _, sample := range droppedSamples {
		reason := collect.DropReason(sample.Attributes["reason"])
		assert.True(t, collect.IsValidDropReason(reason), "emitted drop reason %q must be in closed set", reason)
	}

	overLen, ok := sink.Find(collect.MetricScoutLinesDropped, map[string]string{"reason": string(collect.DropReasonOverLength)})
	require.True(t, ok)
	assert.Equal(t, int64(3), overLen.Delta)

	validation, ok := sink.Find(collect.MetricScoutLinesDropped, map[string]string{"reason": string(collect.DropReasonValidation)})
	require.True(t, ok)
	assert.Equal(t, int64(2), validation.Delta)

	rotated, ok := sink.Find(collect.MetricScoutLinesDropped, map[string]string{"reason": string(collect.DropReasonRotatedWhilePaused)})
	require.True(t, ok)
	assert.Equal(t, int64(1), rotated.Delta)

	_, bogusFound := sink.Find(collect.MetricScoutLinesDropped, map[string]string{"reason": "bogus_reason"})
	assert.False(t, bogusFound, "unknown drop reasons must never be emitted")
}

func TestScoutCollectorEnqueuedStrictlyAfterHostTelemetry(t *testing.T) {
	sink := collect.NewRecordingSink()

	hostCollectorA := funcCollector{
		name: "cpu",
		fn: func(_ context.Context, s collect.Sink) error {
			time.Sleep(5 * time.Millisecond)
			s.Gauge("host.cpu.utilization", 25.0, collect.UnitPercent, map[string]string{"mode": "user"})
			return nil
		},
	}
	hostCollectorB := funcCollector{
		name: "memory",
		fn: func(_ context.Context, s collect.Sink) error {
			s.Gauge("host.memory.used_bytes", 1024, collect.UnitByte, nil)
			return nil
		},
	}

	var queueDepth atomic.Uint64
	queueDepth.Store(512)

	scout := collect.NewScoutCollector(collect.ScoutConfig{
		QueueDepth: queueDepth.Load,
	})

	runner, err := collect.NewRunner(collect.RunnerConfig{
		Interval:       time.Second,
		Collectors:     []collect.Collector{hostCollectorA, hostCollectorB},
		PostCollectors: []collect.Collector{scout},
		Sink:           sink,
	})
	require.NoError(t, err)

	runner.RunOnce(context.Background())

	samples := sink.Samples()
	require.GreaterOrEqual(t, len(samples), 3)

	// Find the last non-scout sample and the first host.scout.* sample.
	lastHostIndex := -1
	firstScoutIndex := -1
	for i, sample := range samples {
		if strings.HasPrefix(sample.Name, "host.scout.") {
			if firstScoutIndex == -1 {
				firstScoutIndex = i
			}
		} else {
			lastHostIndex = i
		}
	}

	require.NotEqual(t, -1, lastHostIndex, "expected host telemetry samples")
	require.NotEqual(t, -1, firstScoutIndex, "expected host.scout.* self-observability samples")
	assert.Less(t, lastHostIndex, firstScoutIndex, "all host telemetry must be enqueued before self-metrics")

	qdSample, ok := sink.Find(collect.MetricScoutQueueDepth, nil)
	require.True(t, ok)
	assert.Equal(t, float64(512), qdSample.Value)
}

func TestScoutCollectorConcurrentRaceSafety(t *testing.T) {
	var logsShipped atomic.Int64
	scout := collect.NewScoutCollector(collect.ScoutConfig{
		LogsShipped: logsShipped.Load,
	})
	sink := collect.NewRecordingSink()

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				logsShipped.Add(1)
				_ = scout.Collect(context.Background(), sink)
				_ = scout.Snapshot()
			}
		})
	}
	wg.Wait()

	var totalDelta int64
	for _, sample := range sink.ByName(collect.MetricScoutLogsShipped) {
		totalDelta += sample.Delta
	}
	assert.Equal(t, logsShipped.Load(), totalDelta, "sum of emitted deltas must equal total cumulative logs shipped")
}
