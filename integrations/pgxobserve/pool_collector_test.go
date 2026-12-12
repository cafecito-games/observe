// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

type fakePoolTicker struct {
	ch      chan time.Time
	stopped atomic.Bool
}

func newFakePoolTicker() *fakePoolTicker {
	return &fakePoolTicker{
		ch: make(chan time.Time, 16),
	}
}

func (t *fakePoolTicker) C() <-chan time.Time {
	return t.ch
}

func (t *fakePoolTicker) Stop() {
	t.stopped.Store(true)
}

func (t *fakePoolTicker) Tick() {
	t.ch <- time.Now()
}

type scriptedSnapshots struct {
	mu        sync.Mutex
	snapshots []poolStatSnapshot
	index     int
	calls     int
	onRead    chan struct{}
}

func newScriptedSnapshots(snapshots ...poolStatSnapshot) *scriptedSnapshots {
	return &scriptedSnapshots{
		snapshots: snapshots,
		onRead:    make(chan struct{}, 64),
	}
}

func (s *scriptedSnapshots) Next() poolStatSnapshot {
	s.mu.Lock()
	s.calls++
	idx := s.index
	if idx >= len(s.snapshots) {
		idx = len(s.snapshots) - 1
	} else {
		s.index++
	}
	snapshot := s.snapshots[idx]
	s.mu.Unlock()

	select {
	case s.onRead <- struct{}{}:
	default:
	}
	return snapshot
}

func (s *scriptedSnapshots) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func waitForRead(t *testing.T, source *scriptedSnapshots) {
	t.Helper()
	select {
	case <-source.onRead:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pool snapshot read")
	}
}

func metricMapByName(metrics []observetest.RecordedMetric) map[string][]observetest.RecordedMetric {
	grouped := make(map[string][]observetest.RecordedMetric)
	for _, metric := range metrics {
		grouped[metric.Name] = append(grouped[metric.Name], metric)
	}
	return grouped
}

func TestPoolCollectorValidationErrorsBeforeTimer(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	var tickerCreated atomic.Bool
	tickerFactory := func(time.Duration) poolTicker {
		tickerCreated.Store(true)
		return newFakePoolTicker()
	}

	t.Run("nil collector", func(t *testing.T) {
		var collector *PoolCollector
		err := collector.Run(context.Background())
		require.ErrorIs(t, err, ErrNilPool)
	})

	t.Run("nil pool", func(t *testing.T) {
		tickerCreated.Store(false)
		collector := newPoolCollectorWithSource(client, nil, nil, tickerFactory)
		err := collector.Run(context.Background())
		require.ErrorIs(t, err, ErrNilPool)
		assert.False(t, tickerCreated.Load(), "ticker must not be allocated on invalid config")
	})

	t.Run("negative interval", func(t *testing.T) {
		tickerCreated.Store(false)
		source := newScriptedSnapshots(poolStatSnapshot{})
		collector := newPoolCollectorWithSource(client, source.Next, &PoolOptions{
			Interval: -time.Second,
		}, tickerFactory)
		err := collector.Run(context.Background())
		require.ErrorIs(t, err, ErrInvalidInterval)
		assert.False(t, tickerCreated.Load(), "ticker must not be allocated on invalid interval")
		assert.Zero(t, source.Calls(), "stat source must not be polled on invalid interval")
	})

	t.Run("nil context", func(t *testing.T) {
		tickerCreated.Store(false)
		source := newScriptedSnapshots(poolStatSnapshot{})
		collector := newPoolCollectorWithSource(client, source.Next, nil, tickerFactory)
		var nilCtx context.Context
		err := collector.Run(nilCtx)
		require.Error(t, err)
		assert.False(t, tickerCreated.Load())
	})
}

func TestPoolCollectorInitialBaselineRepeatedResetAndDeltas(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	source := newScriptedSnapshots(
		// 1. Initial baseline: non-zero cumulative counters must NOT emit counter deltas.
		poolStatSnapshot{
			totalConns:           4,
			idleConns:            2,
			acquiredConns:        1,
			maxConns:             10,
			constructingConns:    1,
			acquireCount:         100,
			canceledAcquireCount: 5,
			emptyAcquireCount:    12,
		},
		// 2. Repeated snapshot: identical counters -> skip zero deltas.
		poolStatSnapshot{
			totalConns:           4,
			idleConns:            3,
			acquiredConns:        1,
			maxConns:             10,
			constructingConns:    0,
			acquireCount:         100,
			canceledAcquireCount: 5,
			emptyAcquireCount:    12,
		},
		// 3. Normal increments: emit exact positive deltas.
		poolStatSnapshot{
			totalConns:           6,
			idleConns:            1,
			acquiredConns:        5,
			maxConns:             10,
			constructingConns:    0,
			acquireCount:         107,
			canceledAcquireCount: 7,
			emptyAcquireCount:    15,
		},
		// 4. Counter reset on acquire & empty only; canceled increases by 1.
		poolStatSnapshot{
			totalConns:           2,
			idleConns:            2,
			acquiredConns:        0,
			maxConns:             10,
			constructingConns:    0,
			acquireCount:         3,
			canceledAcquireCount: 8,
			emptyAcquireCount:    1,
		},
		// 5. Post-reset increment: deltas computed from reset baseline (3 -> 8 = 5, 1 -> 4 = 3).
		poolStatSnapshot{
			totalConns:           3,
			idleConns:            1,
			acquiredConns:        2,
			maxConns:             10,
			constructingConns:    0,
			acquireCount:         8,
			canceledAcquireCount: 8,
			emptyAcquireCount:    4,
		},
	)

	ticker := newFakePoolTicker()
	tickerStarted := make(chan time.Duration, 1)
	collector := newPoolCollectorWithSource(client, source.Next, &PoolOptions{
		PoolName: "  primary  ",
	}, func(interval time.Duration) poolTicker {
		tickerStarted <- interval
		return ticker
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- collector.Run(ctx)
	}()

	// Wait for initial baseline read AND emitGauges to finish (startTicker runs right after emitGauges).
	waitForRead(t, source)
	observedInterval := <-tickerStarted
	require.NoError(t, client.Flush(context.Background()))
	assert.Equal(t, DefaultPoolInterval, observedInterval)

	grouped := metricMapByName(server.Metrics())
	assert.Len(t, grouped[MetricDBPoolConnectionsTotal], 1)
	assert.InDelta(t, 4.0, grouped[MetricDBPoolConnectionsTotal][0].Value, 0.001)
	assert.InDelta(t, 2.0, grouped[MetricDBPoolConnectionsIdle][0].Value, 0.001)
	assert.InDelta(t, 1.0, grouped[MetricDBPoolConnectionsAcquired][0].Value, 0.001)
	assert.InDelta(t, 10.0, grouped[MetricDBPoolConnectionsMax][0].Value, 0.001)
	assert.InDelta(t, 1.0, grouped[MetricDBPoolConnectionsConstructing][0].Value, 0.001)
	assert.Empty(t, grouped[MetricDBPoolAcquire], "initial baseline must not emit counter spike")
	assert.Empty(t, grouped[MetricDBPoolAcquireCanceled])
	assert.Empty(t, grouped[MetricDBPoolAcquireEmpty])
	assert.Empty(t, grouped[MetricDBPoolAcquireDuration], "collector must not synthesize duration samples")

	for _, metric := range server.Metrics() {
		assert.Equal(t, observe.Attributes{MetricLabelPool: "primary"}, metric.Attributes)
		assert.Empty(t, metric.Unit)
		assert.Equal(t, observe.MetricGauge, metric.Type)
	}

	flushAndWaitMetrics := func(minCount int) map[string][]observetest.RecordedMetric {
		t.Helper()
		var result map[string][]observetest.RecordedMetric
		require.Eventually(t, func() bool {
			if err := client.Flush(context.Background()); err != nil {
				return false
			}
			metrics := server.Metrics()
			if len(metrics) < minCount {
				return false
			}
			result = metricMapByName(metrics)
			return true
		}, 2*time.Second, 5*time.Millisecond)
		return result
	}

	// Tick 2: repeated snapshot -> 5 gauges emitted, zero deltas skipped.
	server.Reset()
	ticker.Tick()
	waitForRead(t, source)
	grouped = flushAndWaitMetrics(5)
	assert.Len(t, grouped[MetricDBPoolConnectionsIdle], 1)
	assert.InDelta(t, 3.0, grouped[MetricDBPoolConnectionsIdle][0].Value, 0.001)
	assert.Empty(t, grouped[MetricDBPoolAcquire])
	assert.Empty(t, grouped[MetricDBPoolAcquireCanceled])
	assert.Empty(t, grouped[MetricDBPoolAcquireEmpty])

	// Tick 3: positive deltas -> 5 gauges + 3 counters = 8 metrics.
	server.Reset()
	ticker.Tick()
	waitForRead(t, source)
	grouped = flushAndWaitMetrics(8)
	require.Len(t, grouped[MetricDBPoolAcquire], 1)
	assert.InDelta(t, 7.0, grouped[MetricDBPoolAcquire][0].Value, 0.001)
	assert.Equal(t, observe.MetricCounter, grouped[MetricDBPoolAcquire][0].Type)
	assert.Equal(t, observe.Attributes{MetricLabelPool: "primary"}, grouped[MetricDBPoolAcquire][0].Attributes)
	require.Len(t, grouped[MetricDBPoolAcquireCanceled], 1)
	assert.InDelta(t, 2.0, grouped[MetricDBPoolAcquireCanceled][0].Value, 0.001)
	require.Len(t, grouped[MetricDBPoolAcquireEmpty], 1)
	assert.InDelta(t, 3.0, grouped[MetricDBPoolAcquireEmpty][0].Value, 0.001)

	// Tick 4: reset on acquire & empty, increment on canceled -> 5 gauges + 1 counter = 6 metrics.
	server.Reset()
	ticker.Tick()
	waitForRead(t, source)
	grouped = flushAndWaitMetrics(6)
	assert.Empty(t, grouped[MetricDBPoolAcquire], "reset counter must re-baseline without spike")
	assert.Empty(t, grouped[MetricDBPoolAcquireEmpty], "reset counter must re-baseline without spike")
	require.Len(t, grouped[MetricDBPoolAcquireCanceled], 1)
	assert.InDelta(t, 1.0, grouped[MetricDBPoolAcquireCanceled][0].Value, 0.001)

	// Tick 5: post-reset increments -> 5 gauges + 2 counters = 7 metrics.
	server.Reset()
	ticker.Tick()
	waitForRead(t, source)
	grouped = flushAndWaitMetrics(7)
	require.Len(t, grouped[MetricDBPoolAcquire], 1)
	assert.InDelta(t, 5.0, grouped[MetricDBPoolAcquire][0].Value, 0.001)
	assert.Empty(t, grouped[MetricDBPoolAcquireCanceled])
	require.Len(t, grouped[MetricDBPoolAcquireEmpty], 1)
	assert.InDelta(t, 3.0, grouped[MetricDBPoolAcquireEmpty][0].Value, 0.001)

	cancel()
	err := <-done
	require.ErrorIs(t, err, context.Canceled)
	assert.True(t, ticker.stopped.Load(), "ticker must be stopped promptly on cancellation")
}

func TestPoolCollectorConcurrentAndRepeatedRun(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	source := newScriptedSnapshots(
		poolStatSnapshot{acquireCount: 10},
		poolStatSnapshot{acquireCount: 15},
		// Between Run 1 and Run 2, counter jumps to 50. Run 2 must re-baseline at 50 without spike.
		poolStatSnapshot{acquireCount: 50},
		poolStatSnapshot{acquireCount: 54},
	)

	var mu sync.Mutex
	var tickers []*fakePoolTicker
	tickerReady := make(chan *fakePoolTicker, 4)
	collector := newPoolCollectorWithSource(client, source.Next, &PoolOptions{
		Interval: time.Second,
	}, func(time.Duration) poolTicker {
		ticker := newFakePoolTicker()
		mu.Lock()
		tickers = append(tickers, ticker)
		mu.Unlock()
		tickerReady <- ticker
		return ticker
	})

	ctx1, cancel1 := context.WithCancel(context.Background())
	done1 := make(chan error, 1)
	go func() {
		done1 <- collector.Run(ctx1)
	}()

	waitForRead(t, source)
	ticker1 := <-tickerReady

	// Concurrent Run must fail with ErrCollectorRunning without allocating a second ticker.
	err := collector.Run(context.Background())
	require.ErrorIs(t, err, ErrCollectorRunning)
	mu.Lock()
	require.Len(t, tickers, 1)
	mu.Unlock()

	ticker1.Tick()
	waitForRead(t, source)
	require.Eventually(t, func() bool {
		_ = client.Flush(context.Background())
		return len(metricMapByName(server.Metrics())[MetricDBPoolAcquire]) == 1
	}, 2*time.Second, 5*time.Millisecond)
	cancel1()
	require.ErrorIs(t, <-done1, context.Canceled)
	assert.True(t, ticker1.stopped.Load())

	grouped := metricMapByName(server.Metrics())
	require.Len(t, grouped[MetricDBPoolAcquire], 1)
	assert.InDelta(t, 5.0, grouped[MetricDBPoolAcquire][0].Value, 0.001)
	assert.Equal(t, observe.Attributes{MetricLabelPool: DefaultPoolName}, grouped[MetricDBPoolAcquire][0].Attributes)

	// Second sequential Run must succeed and re-baseline at 50 (no +35 spike).
	server.Reset()
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() {
		done2 <- collector.Run(ctx2)
	}()

	waitForRead(t, source)
	ticker2 := <-tickerReady
	require.NoError(t, client.Flush(context.Background()))
	assert.Empty(t, metricMapByName(server.Metrics())[MetricDBPoolAcquire], "repeated Run must re-baseline without spike")

	mu.Lock()
	require.Len(t, tickers, 2)
	mu.Unlock()

	ticker2.Tick()
	waitForRead(t, source)
	require.Eventually(t, func() bool {
		_ = client.Flush(context.Background())
		return len(metricMapByName(server.Metrics())[MetricDBPoolAcquire]) == 1
	}, 2*time.Second, 5*time.Millisecond)
	cancel2()
	require.ErrorIs(t, <-done2, context.Canceled)
	assert.True(t, ticker2.stopped.Load())

	grouped = metricMapByName(server.Metrics())
	require.Len(t, grouped[MetricDBPoolAcquire], 1)
	assert.InDelta(t, 4.0, grouped[MetricDBPoolAcquire][0].Value, 0.001)
}

func TestPoolCollectorNilAndNoopClientInert(t *testing.T) {
	t.Run("nil client", func(t *testing.T) {
		var tickerCreated atomic.Bool
		source := newScriptedSnapshots(poolStatSnapshot{totalConns: 3})
		collector := newPoolCollectorWithSource(nil, source.Next, nil, func(time.Duration) poolTicker {
			tickerCreated.Store(true)
			return newFakePoolTicker()
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- collector.Run(ctx)
		}()

		// Give goroutine time to park on ctx.Done().
		time.Sleep(15 * time.Millisecond)
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
		assert.False(t, tickerCreated.Load(), "nil client must not allocate a ticker")
		assert.Zero(t, source.Calls(), "nil client must not poll pool stats")
	})

	t.Run("noop client", func(t *testing.T) {
		source := newScriptedSnapshots(poolStatSnapshot{totalConns: 3}, poolStatSnapshot{totalConns: 3, acquireCount: 2})
		ticker := newFakePoolTicker()
		var errCount atomic.Int32
		collector := newPoolCollectorWithSource(observe.NewNoop(), source.Next, &PoolOptions{
			OnError: func(error) { errCount.Add(1) },
		}, func(time.Duration) poolTicker {
			return ticker
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- collector.Run(ctx)
		}()

		waitForRead(t, source)
		ticker.Tick()
		waitForRead(t, source)
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
		assert.True(t, ticker.stopped.Load())
		assert.Zero(t, errCount.Load())
	})
}

func TestPoolCollectorQueuePressureReportsErrorAndAdvancesWithoutReplay(t *testing.T) {
	// Block ingest server so the client's tiny queue fills and returns ErrQueueFull.
	releaseServer := make(chan struct{})
	blockingServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		<-releaseServer
		writer.WriteHeader(http.StatusOK)
	}))
	defer func() {
		close(releaseServer)
		blockingServer.Close()
	}()

	client, err := observe.New(observe.Config{
		Endpoint:       blockingServer.URL,
		ProjectID:      "test-project",
		ProjectKey:     "test-key",
		HTTPClient:     blockingServer.Client(),
		QueueSize:      1,
		BatchSize:      1,
		FlushInterval:  time.Hour,
		RequestTimeout: 5 * time.Second,
		MaxAttempts:    1,
	})
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	}()

	// Saturate queue so worker picks up 1 item (blocked in HTTP) and queue holds 1 item.
	require.NoError(t, client.RecordCounter(context.Background(), "filler.1", 1, nil))
	require.Eventually(t, func() bool {
		return errors.Is(client.RecordCounter(context.Background(), "filler.2", 1, nil), observe.ErrQueueFull)
	}, time.Second, 5*time.Millisecond)

	var errMu sync.Mutex
	var reportedErrors []error
	source := newScriptedSnapshots(
		poolStatSnapshot{acquireCount: 10},
		// Tick 1: +5 acquires while queue is full -> ErrQueueFull reported, baseline advances to 15.
		poolStatSnapshot{acquireCount: 15},
	)
	ticker := newFakePoolTicker()
	collector := newPoolCollectorWithSource(client, source.Next, &PoolOptions{
		PoolName: "pressure",
		OnError: func(err error) {
			errMu.Lock()
			reportedErrors = append(reportedErrors, err)
			errMu.Unlock()
		},
	}, func(time.Duration) poolTicker {
		return ticker
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- collector.Run(ctx)
	}()

	waitForRead(t, source)
	ticker.Tick()
	waitForRead(t, source)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)

	errMu.Lock()
	defer errMu.Unlock()
	require.NotEmpty(t, reportedErrors)
	hasQueueFull := false
	for _, reported := range reportedErrors {
		if errors.Is(reported, observe.ErrQueueFull) {
			hasQueueFull = true
			break
		}
	}
	assert.True(t, hasQueueFull, "expected observe.ErrQueueFull to be reported via OnError")
}

func TestPoolCollectorEnqueueFailureDoesNotReplayDelta(t *testing.T) {
	// Verify directly via emitCounterDelta that an enqueue failure still advances baseline.
	server := observetest.NewServer(t)
	client := server.Client(t)
	require.NoError(t, client.Shutdown(context.Background()))

	var reported []error
	collector := newPoolCollectorWithSource(client, func() poolStatSnapshot { return poolStatSnapshot{} }, &PoolOptions{
		PoolName: "closed-client",
		OnError: func(err error) {
			reported = append(reported, err)
		},
	}, nil)

	baseline := int64(10)
	collector.emitCounterDelta(context.Background(), MetricDBPoolAcquire, &baseline, 15)
	assert.Equal(t, int64(15), baseline, "baseline must advance even when enqueue fails")
	require.Len(t, reported, 1)
	require.ErrorIs(t, reported[0], observe.ErrClosed)

	// Calling again with 15 must skip (no replay).
	collector.emitCounterDelta(context.Background(), MetricDBPoolAcquire, &baseline, 15)
	assert.Len(t, reported, 1, "failed delta must not be replayed")
}

func TestPoolCollectorTwoPoolsIsolated(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	primarySource := newScriptedSnapshots(
		poolStatSnapshot{acquiredConns: 2, maxConns: 10, acquireCount: 100},
		poolStatSnapshot{acquiredConns: 4, maxConns: 10, acquireCount: 105},
	)
	analyticsSource := newScriptedSnapshots(
		poolStatSnapshot{acquiredConns: 1, maxConns: 4, acquireCount: 20},
		poolStatSnapshot{acquiredConns: 3, maxConns: 4, acquireCount: 22},
	)

	primaryTicker := newFakePoolTicker()
	analyticsTicker := newFakePoolTicker()

	primaryCollector := newPoolCollectorWithSource(client, primarySource.Next, &PoolOptions{
		PoolName: "primary",
	}, func(time.Duration) poolTicker { return primaryTicker })
	analyticsCollector := newPoolCollectorWithSource(client, analyticsSource.Next, &PoolOptions{
		PoolName: "analytics",
	}, func(time.Duration) poolTicker { return analyticsTicker })

	ctx, cancel := context.WithCancel(context.Background())
	donePrimary := make(chan error, 1)
	doneAnalytics := make(chan error, 1)
	go func() { donePrimary <- primaryCollector.Run(ctx) }()
	go func() { doneAnalytics <- analyticsCollector.Run(ctx) }()

	waitForRead(t, primarySource)
	waitForRead(t, analyticsSource)

	primaryTicker.Tick()
	analyticsTicker.Tick()
	waitForRead(t, primarySource)
	waitForRead(t, analyticsSource)

	require.Eventually(t, func() bool {
		_ = client.Flush(context.Background())
		return len(metricMapByName(server.Metrics())[MetricDBPoolAcquire]) == 2
	}, 2*time.Second, 5*time.Millisecond)

	cancel()
	require.ErrorIs(t, <-donePrimary, context.Canceled)
	require.ErrorIs(t, <-doneAnalytics, context.Canceled)

	acquireDeltas := make(map[string]float64)
	for _, metric := range server.Metrics() {
		if metric.Name == MetricDBPoolAcquire {
			poolLabel, _ := metric.Attributes[MetricLabelPool].(string)
			acquireDeltas[poolLabel] += metric.Value
		}
	}
	assert.Equal(t, map[string]float64{
		"primary":   5,
		"analytics": 2,
	}, acquireDeltas)
}
