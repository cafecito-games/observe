// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	observe "github.com/cafecito-games/observe/sdk/go"
)

var (
	// ErrNilPool is returned by [PoolCollector.Run] when constructed with a nil pool.
	ErrNilPool = errors.New("pgxobserve: pool must not be nil")

	// ErrInvalidInterval is returned by [PoolCollector.Run] when PoolOptions.Interval is negative.
	ErrInvalidInterval = errors.New("pgxobserve: pool collector interval must not be negative")

	// ErrCollectorRunning is returned by [PoolCollector.Run] when another Run call
	// is already active on the same collector.
	ErrCollectorRunning = errors.New("pgxobserve: pool collector is already running")
)

// PoolOptions configures a [PoolCollector].
type PoolOptions struct {
	// PoolName is the static value emitted for the "pool" dimension on every
	// pool metric series. Whitespace is trimmed; empty values default to
	// [DefaultPoolName] ("default").
	PoolName string

	// Interval is the polling cadence between pool snapshots. Zero defaults to
	// [DefaultPoolInterval] (15s). Negative values cause [PoolCollector.Run] to
	// return [ErrInvalidInterval] before allocating a timer.
	Interval time.Duration

	// OnError, when non-nil, receives Observe SDK enqueue errors without
	// stopping collection or replaying past deltas.
	OnError func(error)
}

type poolStatSnapshot struct {
	totalConns           int32
	idleConns            int32
	acquiredConns        int32
	maxConns             int32
	constructingConns    int32
	acquireCount         int64
	canceledAcquireCount int64
	emptyAcquireCount    int64
}

type poolCounterBaseline struct {
	acquireCount         int64
	canceledAcquireCount int64
	emptyAcquireCount    int64
}

type poolTicker interface {
	C() <-chan time.Time
	Stop()
}

type realPoolTicker struct {
	ticker *time.Ticker
}

func (t *realPoolTicker) C() <-chan time.Time {
	return t.ticker.C
}

func (t *realPoolTicker) Stop() {
	t.ticker.Stop()
}

// PoolCollector periodically samples [pgxpool.Pool.Stat] and emits connection
// gauges and acquire counter deltas to an Observe [observe.Client].
//
// The caller owns the goroutine calling [PoolCollector.Run], the lifecycle
// context, the pool, and the Observe client. PoolCollector never closes or
// reconfigures caller-owned resources.
type PoolCollector struct {
	client     *observe.Client
	poolName   string
	interval   time.Duration
	onError    func(error)
	statSource func() poolStatSnapshot
	newTicker  func(time.Duration) poolTicker

	running atomic.Bool
}

// NewPoolCollector constructs a [PoolCollector] for pool.
//
// Passing nil options uses [DefaultPoolName] ("default") and
// [DefaultPoolInterval] (15s). Passing a nil or no-op client ([observe.NewNoop])
// returns a collector whose [PoolCollector.Run] validates configuration and
// blocks until ctx is canceled without emitting telemetry, allocating a ticker,
// or polling the pool. Configuration is copied at construction time; invalid
// configuration (such as a nil pool or negative interval) is reported by
// [PoolCollector.Run] before allocating a timer.
func NewPoolCollector(client *observe.Client, pool *pgxpool.Pool, options *PoolOptions) *PoolCollector {
	var statSource func() poolStatSnapshot
	if pool != nil {
		statSource = func() poolStatSnapshot {
			return snapshotFromPoolStat(pool.Stat())
		}
	}
	return newPoolCollectorWithSource(client, statSource, options, nil)
}

func newPoolCollectorWithSource(
	client *observe.Client,
	statSource func() poolStatSnapshot,
	options *PoolOptions,
	newTicker func(time.Duration) poolTicker,
) *PoolCollector {
	collector := &PoolCollector{
		client:     client,
		poolName:   DefaultPoolName,
		interval:   DefaultPoolInterval,
		statSource: statSource,
		newTicker:  newTicker,
	}
	if options != nil {
		collector.poolName = normalizePoolName(options.PoolName)
		if options.Interval != 0 {
			collector.interval = options.Interval
		}
		collector.onError = options.OnError
	}
	return collector
}

// Run samples pool statistics on the configured interval until ctx is canceled.
//
// Run validates configuration before allocating a timer and rejects concurrent
// invocations on the same collector with [ErrCollectorRunning]. Sequential
// calls after a prior Run returns are supported and re-baseline cumulative
// counters at the start of each Run so no spike is emitted.
//
// On the first sample, Run emits all connection gauges and baselines cumulative
// counters without emitting counter deltas. On subsequent ticks, unchanged
// counters are skipped, counter resets re-baseline only the affected counter
// without emitting a spike, and enqueue errors are reported via
// PoolOptions.OnError while advancing the snapshot without replay.
func (c *PoolCollector) Run(ctx context.Context) error {
	if c == nil || c.statSource == nil {
		return ErrNilPool
	}
	if c.interval < 0 {
		return ErrInvalidInterval
	}
	if ctx == nil {
		return errors.New("pgxobserve: context must not be nil")
	}
	if !c.running.CompareAndSwap(false, true) {
		return ErrCollectorRunning
	}
	defer c.running.Store(false)

	if err := ctx.Err(); err != nil {
		return err
	}
	if isNoopClient(c.client) {
		<-ctx.Done()
		return ctx.Err()
	}

	// Baseline cumulative counters and emit initial gauges on Run start.
	initial := c.statSource()
	baseline := poolCounterBaseline{
		acquireCount:         initial.acquireCount,
		canceledAcquireCount: initial.canceledAcquireCount,
		emptyAcquireCount:    initial.emptyAcquireCount,
	}
	c.emitGauges(ctx, initial)

	ticker := c.startTicker(c.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C():
			if err := ctx.Err(); err != nil {
				return err
			}
			c.collectTick(ctx, &baseline)
		}
	}
}

func (c *PoolCollector) startTicker(interval time.Duration) poolTicker {
	if c.newTicker != nil {
		return c.newTicker(interval)
	}
	return &realPoolTicker{ticker: time.NewTicker(interval)}
}

func (c *PoolCollector) collectTick(ctx context.Context, baseline *poolCounterBaseline) {
	snapshot := c.statSource()
	c.emitGauges(ctx, snapshot)
	c.emitCounterDelta(ctx, MetricDBPoolAcquire, &baseline.acquireCount, snapshot.acquireCount)
	c.emitCounterDelta(ctx, MetricDBPoolAcquireCanceled, &baseline.canceledAcquireCount, snapshot.canceledAcquireCount)
	c.emitCounterDelta(ctx, MetricDBPoolAcquireEmpty, &baseline.emptyAcquireCount, snapshot.emptyAcquireCount)
}

func (c *PoolCollector) emitGauges(ctx context.Context, snapshot poolStatSnapshot) {
	c.recordGauge(ctx, MetricDBPoolConnectionsTotal, float64(snapshot.totalConns))
	c.recordGauge(ctx, MetricDBPoolConnectionsIdle, float64(snapshot.idleConns))
	c.recordGauge(ctx, MetricDBPoolConnectionsAcquired, float64(snapshot.acquiredConns))
	c.recordGauge(ctx, MetricDBPoolConnectionsMax, float64(snapshot.maxConns))
	c.recordGauge(ctx, MetricDBPoolConnectionsConstructing, float64(snapshot.constructingConns))
}

func (c *PoolCollector) recordGauge(ctx context.Context, name string, value float64) {
	if err := c.client.RecordGauge(ctx, name, value, "", c.metricAttributes()); err != nil {
		c.reportError(err)
	}
}

func (c *PoolCollector) emitCounterDelta(ctx context.Context, name string, previous *int64, current int64) {
	prior := *previous
	*previous = current
	if current <= prior {
		return
	}
	delta := current - prior
	if err := c.client.RecordCounter(ctx, name, delta, c.metricAttributes()); err != nil {
		c.reportError(err)
	}
}

func (c *PoolCollector) metricAttributes() observe.Attributes {
	return observe.Attributes{
		MetricLabelPool: c.poolName,
	}
}

func (c *PoolCollector) reportError(err error) {
	if err == nil || c.onError == nil {
		return
	}
	c.onError(err)
}

func snapshotFromPoolStat(stat *pgxpool.Stat) poolStatSnapshot {
	if stat == nil {
		return poolStatSnapshot{}
	}
	return poolStatSnapshot{
		totalConns:           stat.TotalConns(),
		idleConns:            stat.IdleConns(),
		acquiredConns:        stat.AcquiredConns(),
		maxConns:             stat.MaxConns(),
		constructingConns:    stat.ConstructingConns(),
		acquireCount:         stat.AcquireCount(),
		canceledAcquireCount: stat.CanceledAcquireCount(),
		emptyAcquireCount:    stat.EmptyAcquireCount(),
	}
}

// isNoopClient reports whether client is nil or an SDK no-op client
// ([observe.NewNoop]). A real client rejects an empty metric name before
// touching its queue or stats, whereas nil and no-op clients return nil
// immediately.
func isNoopClient(client *observe.Client) bool {
	if client == nil {
		return true
	}
	return client.RecordMetric(context.Background(), observe.Metric{}) == nil
}
