// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(delta time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(delta)
	c.mu.Unlock()
}

func TestTracerMetricsDisabledLeavesTracingUnchanged(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	tracer := NewTracer(client, &Options{
		PoolName:      "primary",
		TraceAcquire:  true,
		RecordMetrics: false,
	})

	// Without parent span: no spans, no metrics.
	acqCtx := tracer.TraceAcquireStart(context.Background(), nil, pgxpool.TraceAcquireStartData{})
	tracer.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{})
	queryCtx := tracer.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{Err: errors.New("boom")})

	// With parent span: spans recorded, zero metrics.
	parentCtx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "handler",
		Operation: "http.server",
	})
	require.NoError(t, err)
	acqCtx = tracer.TraceAcquireStart(parentCtx, nil, pgxpool.TraceAcquireStartData{})
	tracer.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{})
	queryCtx = tracer.TraceQueryStart(parentCtx, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{})
	require.NoError(t, root.End(observe.SpanStatusOK))

	require.NoError(t, client.Flush(context.Background()))
	assert.Empty(t, server.Metrics(), "disabled RecordMetrics must emit zero metrics")
	require.Len(t, server.Transactions(), 1)
	assert.Len(t, server.Transactions()[0].Spans, 2)
}

func TestTracerQueryMetricsWithoutParentSpanAndNoOrphanRoots(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)
	clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

	tracer := NewTracer(client, &Options{
		PoolName:      "primary",
		RecordMetrics: true,
	})
	tracer.now = clock.Now

	sqlText := "-- name: GetSecretUser :one\nSELECT id, ssn FROM users WHERE email = 'secret@example.com'"
	ctx := tracer.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: sqlText})
	clock.Advance(42 * time.Millisecond)
	tracer.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{
		CommandTag: pgconn.NewCommandTag("SELECT 1"),
	})

	require.NoError(t, client.Flush(context.Background()))
	assert.Empty(t, server.Transactions(), "query metrics without parent span must not create root transactions")

	grouped := metricMapByName(server.Metrics())
	require.Len(t, grouped[MetricDBQueryDuration], 1)
	durationMetric := grouped[MetricDBQueryDuration][0]
	assert.Equal(t, observe.MetricDistribution, durationMetric.Type)
	assert.Equal(t, observe.UnitMillisecond, durationMetric.Unit)
	assert.InDelta(t, 42.0, durationMetric.Value, 0.001)
	assert.Equal(t, observe.Attributes{
		MetricLabelPool:      "primary",
		MetricLabelOperation: "SELECT",
	}, durationMetric.Attributes)

	assert.Empty(t, grouped[MetricDBQueryErrors])
	assert.Empty(t, grouped[MetricDBQuerySlow])
}

func TestTracerAcquireDurationIndependentOfTraceAcquire(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)
	clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

	tracer := NewTracer(client, &Options{
		PoolName:      "checkout",
		TraceAcquire:  false,
		RecordMetrics: true,
	})
	tracer.now = clock.Now

	parentCtx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "checkout.submit",
		Operation: "http.server",
	})
	require.NoError(t, err)

	// Acquire with TraceAcquire=false still emits db.pool.acquire.duration, including on failure.
	acqCtx := tracer.TraceAcquireStart(parentCtx, nil, pgxpool.TraceAcquireStartData{})
	clock.Advance(15 * time.Millisecond)
	tracer.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{Err: context.DeadlineExceeded})

	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	require.Len(t, server.Transactions(), 1)
	assert.Empty(t, server.Transactions()[0].Spans, "TraceAcquire=false must not emit db.pool.acquire span")

	grouped := metricMapByName(server.Metrics())
	require.Len(t, grouped[MetricDBPoolAcquireDuration], 1)
	acquireMetric := grouped[MetricDBPoolAcquireDuration][0]
	assert.Equal(t, observe.MetricDistribution, acquireMetric.Type)
	assert.Equal(t, observe.UnitMillisecond, acquireMetric.Unit)
	assert.InDelta(t, 15.0, acquireMetric.Value, 0.001)
	assert.Equal(t, observe.Attributes{
		MetricLabelPool: "checkout",
	}, acquireMetric.Attributes)
}

func TestTracerAcquireSpanAndMetricTogether(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)
	clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

	tracer := NewTracer(client, &Options{
		PoolName:      "primary",
		TraceAcquire:  true,
		RecordMetrics: true,
	})
	tracer.now = clock.Now

	parentCtx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "orders.list",
		Operation: "http.server",
	})
	require.NoError(t, err)

	acqCtx := tracer.TraceAcquireStart(parentCtx, nil, pgxpool.TraceAcquireStartData{})
	clock.Advance(9 * time.Millisecond)
	tracer.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{})

	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	require.Len(t, server.Transactions(), 1)
	require.Len(t, server.Transactions()[0].Spans, 1)
	assert.Equal(t, "db.pool.acquire", server.Transactions()[0].Spans[0].Operation)

	grouped := metricMapByName(server.Metrics())
	require.Len(t, grouped[MetricDBPoolAcquireDuration], 1)
	assert.InDelta(t, 9.0, grouped[MetricDBPoolAcquireDuration][0].Value, 0.001)
}

func TestTracerSlowQueryThresholdEqualityAndErrors(t *testing.T) {
	cases := []struct {
		name       string
		configured time.Duration
		elapsed    time.Duration
		driverErr  error
		wantSlow   bool
		wantError  bool
	}{
		{
			name:       "default below threshold",
			configured: 0,
			elapsed:    249 * time.Millisecond,
			wantSlow:   false,
		},
		{
			name:       "default equal to threshold",
			configured: 0,
			elapsed:    250 * time.Millisecond,
			wantSlow:   true,
		},
		{
			name:       "negative threshold falls back to 250ms default",
			configured: -10 * time.Millisecond,
			elapsed:    250 * time.Millisecond,
			wantSlow:   true,
		},
		{
			name:       "custom positive threshold below",
			configured: 100 * time.Millisecond,
			elapsed:    99 * time.Millisecond,
			wantSlow:   false,
		},
		{
			name:       "custom positive threshold equal with driver error",
			configured: 100 * time.Millisecond,
			elapsed:    100 * time.Millisecond,
			driverErr:  &pgconn.PgError{Code: "42P01", Message: "relation secret_table does not exist"},
			wantSlow:   true,
			wantError:  true,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := observetest.NewServer(t)
			client := server.Client(t)
			clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

			tracer := NewTracer(client, &Options{
				RecordMetrics:      true,
				SlowQueryThreshold: testCase.configured,
			})
			tracer.now = clock.Now

			ctx := tracer.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{
				SQL: "UPDATE orders SET status = 'paid' WHERE id = $1",
			})
			clock.Advance(testCase.elapsed)
			tracer.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{Err: testCase.driverErr})

			require.NoError(t, client.Flush(context.Background()))
			grouped := metricMapByName(server.Metrics())

			expectedAttrs := observe.Attributes{
				MetricLabelPool:      DefaultPoolName,
				MetricLabelOperation: "UPDATE",
			}

			require.Len(t, grouped[MetricDBQueryDuration], 1)
			assert.InDelta(t, float64(testCase.elapsed)/float64(time.Millisecond), grouped[MetricDBQueryDuration][0].Value, 0.001)
			assert.Equal(t, observe.UnitMillisecond, grouped[MetricDBQueryDuration][0].Unit)
			assert.Equal(t, expectedAttrs, grouped[MetricDBQueryDuration][0].Attributes)

			if testCase.wantSlow {
				require.Len(t, grouped[MetricDBQuerySlow], 1)
				assert.InDelta(t, 1.0, grouped[MetricDBQuerySlow][0].Value, 0.001)
				assert.Equal(t, observe.MetricCounter, grouped[MetricDBQuerySlow][0].Type)
				assert.Empty(t, grouped[MetricDBQuerySlow][0].Unit)
				assert.Equal(t, expectedAttrs, grouped[MetricDBQuerySlow][0].Attributes)
			} else {
				assert.Empty(t, grouped[MetricDBQuerySlow])
			}

			if testCase.wantError {
				require.Len(t, grouped[MetricDBQueryErrors], 1)
				assert.InDelta(t, 1.0, grouped[MetricDBQueryErrors][0].Value, 0.001)
				assert.Equal(t, observe.MetricCounter, grouped[MetricDBQueryErrors][0].Type)
				assert.Empty(t, grouped[MetricDBQueryErrors][0].Unit)
				assert.Equal(t, expectedAttrs, grouped[MetricDBQueryErrors][0].Attributes)
			} else {
				assert.Empty(t, grouped[MetricDBQueryErrors])
			}
		})
	}
}

func TestTracerMissingHookDataAndDuplicateEndIgnored(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	tracer := NewTracer(client, &Options{
		PoolName:      "primary",
		RecordMetrics: true,
	})

	// End without Start must not fabricate samples.
	tracer.TraceAcquireEnd(context.Background(), nil, pgxpool.TraceAcquireEndData{})
	tracer.TraceQueryEnd(context.Background(), nil, pgx.TraceQueryEndData{Err: errors.New("orphan error")})

	// Duplicate End must emit only once.
	queryCtx := tracer.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{Err: errors.New("driver failure")})
	tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{Err: errors.New("driver failure")})

	require.NoError(t, client.Flush(context.Background()))
	grouped := metricMapByName(server.Metrics())
	assert.Empty(t, grouped[MetricDBPoolAcquireDuration])
	assert.Len(t, grouped[MetricDBQueryDuration], 1)
	assert.Len(t, grouped[MetricDBQueryErrors], 1)
}

func TestTracerConcurrentHooksWithMetrics(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	tracerPrimary := NewTracer(client, &Options{
		PoolName:           "primary",
		TraceAcquire:       false,
		RecordMetrics:      true,
		SlowQueryThreshold: time.Hour,
	})
	tracerReplica := NewTracer(client, &Options{
		PoolName:           "replica",
		TraceAcquire:       true,
		RecordMetrics:      true,
		SlowQueryThreshold: time.Hour,
	})

	const workers = 16
	const iterations = 10
	var waitGroup sync.WaitGroup
	for worker := range workers {
		waitGroup.Add(1)
		go func(id int) {
			defer waitGroup.Done()
			tracer := tracerPrimary
			if id%2 == 1 {
				tracer = tracerReplica
			}
			for range iterations {
				acqCtx := tracer.TraceAcquireStart(context.Background(), nil, pgxpool.TraceAcquireStartData{})
				tracer.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{})

				queryCtx := tracer.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
				tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{})
			}
		}(worker)
	}
	waitGroup.Wait()

	require.NoError(t, client.Flush(context.Background()))
	assert.Empty(t, server.Transactions(), "concurrent unparented hooks must not create transactions")

	counts := make(map[string]map[string]int)
	for _, metric := range server.Metrics() {
		poolName, _ := metric.Attributes[MetricLabelPool].(string)
		if counts[metric.Name] == nil {
			counts[metric.Name] = make(map[string]int)
		}
		counts[metric.Name][poolName]++
	}

	expectedPerPool := (workers / 2) * iterations
	assert.Equal(t, expectedPerPool, counts[MetricDBPoolAcquireDuration]["primary"])
	assert.Equal(t, expectedPerPool, counts[MetricDBPoolAcquireDuration]["replica"])
	assert.Equal(t, expectedPerPool, counts[MetricDBQueryDuration]["primary"])
	assert.Equal(t, expectedPerPool, counts[MetricDBQueryDuration]["replica"])
}
