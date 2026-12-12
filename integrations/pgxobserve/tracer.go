// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package pgxobserve adapts [github.com/jackc/pgx/v5] to an Observe
// [observe.Client], recording PostgreSQL queries, pool acquisition, connection
// dialing, batches, and copy operations as child spans under the caller's
// active span without collecting raw SQL payloads or query arguments.
//
// # Installation
//
// Attach the tracer before constructing a [pgxpool.Pool] or connecting with
// [pgx.ConnectConfig]:
//
//	cfg, err := pgxpool.ParseConfig(databaseURL)
//	if err != nil {
//		return err
//	}
//	cfg.ConnConfig.Tracer = pgxobserve.NewTracer(client, nil)
//	pool, err := pgxpool.NewWithConfig(ctx, cfg)
//
// To combine pgxobserve with an existing tracer (such as a query logger),
// compose them with [github.com/jackc/pgx/v5/multitracer.New]:
//
//	cfg.ConnConfig.Tracer = multitracer.New(
//		existingTracer,
//		pgxobserve.NewTracer(client, &pgxobserve.Options{
//			PoolName:     "primary",
//			TraceAcquire: true,
//		}),
//	)
//
// # Span Lifecycle and Row Ownership
//
// Every span created by [Tracer] is a child of the active local span carried in
// the caller's [context.Context] per [observe.SpanFromContext]. Calls without
// an active local span — including background pool maintenance — are skipped
// and never create orphan root spans.
//
// Because pgx signals query completion when rows are exhausted or closed,
// client-side span duration includes row consumption:
//
//   - Always close [pgx.Rows] (via rows.Close) before ending the parent span.
//   - Always call Scan on the [pgx.Row] returned by QueryRow before ending the
//     parent span; pgx does not invoke TraceQueryEnd until Scan runs.
//   - Always close [pgx.BatchResults] (via results.Close) before ending the
//     parent span.
//
// Finishing a pgx operation after calling End on the Observe parent root span
// reports [observe.ErrSpanEnded] via Options.OnError instead of recording the
// child span on that transaction, and never calling Close or Scan leaves the
// operation unrecorded.
//
// # SQL Template Trust Model
//
// Query names are derived solely from a complete first line matching
// "-- name: Identifier :command" with an ASCII identifier of at most 80
// characters and a known sqlc command, or from an allowlisted leading SQL
// operation keyword (falling back to "QUERY"). SQL templates passed to pgx must
// be application-owned; never interpolate untrusted user input into SQL
// comments or statement text.
package pgxobserve

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	observe "github.com/cafecito-games/observe/sdk/go"
)

const (
	dbSystemPostgreSQL = "postgresql"

	attrDBSystemName        = "db.system.name"
	attrDBOperationName     = "db.operation.name"
	attrDBQuerySummary      = "db.query.summary"
	attrDBPoolName          = "db.client.connection.pool.name"
	attrDBReturnedRows      = "db.response.returned_rows"
	attrDBResponseStatus    = "db.response.status_code"
	attrDBBatchSize         = "db.batch.size"
	operationNameQuery      = "db.query"
	operationNameAcquire    = "db.pool.acquire"
	operationNameConnect    = "db.connect"
	operationNameBatch      = "db.batch"
	operationNameCopy       = "db.copy"
	dbOperationLabelAcquire = "ACQUIRE"
	dbOperationLabelConnect = "CONNECT"
	dbOperationLabelBatch   = "BATCH"
	dbOperationLabelCopy    = "COPY"
)

// Options configures an Observe pgx v5 [Tracer].
//
// Query tracing is always enabled. Passing nil Options to [NewTracer] enables
// pool acquisition tracing in addition to queries, and leaves connection,
// batch, and copy tracing disabled. Passing a non-nil Options struct uses its
// explicit boolean values.
type Options struct {
	// PoolName is an optional static label attached as
	// db.client.connection.pool.name on recorded spans (whitespace is trimmed
	// and empty values are omitted on spans). When RecordMetrics is true,
	// PoolName is also emitted as the "pool" metric dimension, defaulting to
	// [DefaultPoolName] ("default") when empty.
	PoolName string

	// TraceAcquire records db.pool.acquire spans for pgxpool.Acquire calls.
	TraceAcquire bool

	// TraceConnect records db.connect spans for pgx.Connect and
	// pgx.ConnectConfig calls.
	TraceConnect bool

	// TraceBatch records one aggregate db.batch span with db.batch.size for
	// pgx.SendBatch calls.
	TraceBatch bool

	// TraceCopyFrom records db.copy spans for pgx.CopyFrom calls.
	TraceCopyFrom bool

	// RecordMetrics enables metric recording for pool acquisition and query
	// hooks (db.pool.acquire.duration, db.query.duration, db.query.errors,
	// db.query.slow), independent of active parent spans and TraceAcquire.
	RecordMetrics bool

	// SlowQueryThreshold is the minimum query duration at or above which
	// db.query.slow is incremented when RecordMetrics is true. Positive values
	// override [DefaultSlowQueryThreshold] (250ms); zero and negative values
	// use the default.
	SlowQueryThreshold time.Duration

	// OnError, when non-nil, receives instrumentation errors returned by the
	// Observe SDK without altering pgx driver behavior or errors. It may be
	// called concurrently from any goroutine executing database operations.
	OnError func(error)
}

// Tracer implements [pgx.QueryTracer], [pgxpool.AcquireTracer],
// [pgx.ConnectTracer], [pgx.BatchTracer], and [pgx.CopyFromTracer] to emit
// child spans to an Observe [observe.Client].
//
// A Tracer is safe for concurrent use across pools and connections.
type Tracer struct {
	client             *observe.Client
	poolName           string
	metricPoolName     string
	traceAcquire       bool
	traceConnect       bool
	traceBatch         bool
	traceCopyFrom      bool
	recordMetrics      bool
	slowQueryThreshold time.Duration
	onError            func(error)
	now                func() time.Time
}

var (
	_ pgx.QueryTracer       = (*Tracer)(nil)
	_ pgxpool.AcquireTracer = (*Tracer)(nil)
	_ pgx.ConnectTracer     = (*Tracer)(nil)
	_ pgx.BatchTracer       = (*Tracer)(nil)
	_ pgx.CopyFromTracer    = (*Tracer)(nil)
)

type operationKind uint8

const (
	operationQuery operationKind = iota + 1
	operationAcquire
	operationConnect
	operationBatch
	operationCopyFrom
)

type operationKey struct {
	tracer *Tracer
	kind   operationKind
}

type operationState struct {
	// span is populated eagerly for pool acquisition (where pgxpool guarantees
	// defer TraceAcquireEnd and may dial a nested connection) and left nil for
	// leaf operations (Query, Connect, Batch, CopyFrom) that materialize and
	// end their SDK span in finishOperation so pgx early returns before
	// Trace*End never strand open child spans on the caller's root.
	span *observe.Span

	parentCtx      context.Context
	name           string
	operation      string
	queryOperation string
	startTime      time.Time
	attributes     observe.Attributes
	recordMetrics  bool

	finished atomic.Bool

	mu       sync.Mutex
	batchErr error
}

func (s *operationState) recordBatchError(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	if s.batchErr == nil {
		s.batchErr = err
	}
	s.mu.Unlock()
}

func (s *operationState) firstBatchError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.batchErr
}

// NewTracer returns a pgx v5 tracer that records spans to client.
//
// Passing a nil client returns a valid no-op tracer that leaves all pgx
// operations unchanged. Passing nil options enables query and pool acquisition
// tracing only. Configuration is copied at construction time.
func NewTracer(client *observe.Client, options *Options) *Tracer {
	tracer := &Tracer{
		client:             client,
		metricPoolName:     DefaultPoolName,
		traceAcquire:       true,
		slowQueryThreshold: DefaultSlowQueryThreshold,
	}
	if options != nil {
		tracer.poolName = strings.TrimSpace(options.PoolName)
		tracer.metricPoolName = normalizePoolName(options.PoolName)
		tracer.traceAcquire = options.TraceAcquire
		tracer.traceConnect = options.TraceConnect
		tracer.traceBatch = options.TraceBatch
		tracer.traceCopyFrom = options.TraceCopyFrom
		tracer.recordMetrics = options.RecordMetrics
		if options.SlowQueryThreshold > 0 {
			tracer.slowQueryThreshold = options.SlowQueryThreshold
		}
		tracer.onError = options.OnError
	}
	return tracer
}

// TraceQueryStart starts a db.query child span when ctx carries an active
// Observe span, and starts query timing when Options.RecordMetrics is enabled.
func (t *Tracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if t == nil || ctx == nil {
		return ctx
	}
	if t.client == nil {
		return t.shadowIfPresent(ctx, operationQuery)
	}
	_, hasParent := observe.SpanFromContext(ctx)
	if !hasParent && !t.recordMetrics {
		return t.shadowIfPresent(ctx, operationQuery)
	}

	classified := classifySQL(data.SQL)
	state := &operationState{
		startTime:      t.nowTime(),
		queryOperation: classified.operation,
		recordMetrics:  t.recordMetrics,
	}
	if hasParent {
		attributes := t.baseAttributes(classified.operation)
		attributes[attrDBQuerySummary] = classified.summary
		state.parentCtx = ctx
		state.name = classified.summary
		state.operation = operationNameQuery
		state.attributes = attributes
	}
	return context.WithValue(ctx, operationKey{tracer: t, kind: operationQuery}, state)
}

// TraceQueryEnd finishes the db.query child span started by TraceQueryStart and
// emits query metrics when Options.RecordMetrics is enabled.
func (t *Tracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if t == nil {
		return
	}
	var returnedRows *int64
	if data.CommandTag.Select() {
		rows := data.CommandTag.RowsAffected()
		returnedRows = &rows
	}
	t.finishOperation(ctx, operationQuery, data.Err, returnedRows)
}

// TraceAcquireStart starts a db.pool.acquire child span when acquisition
// tracing is enabled and ctx carries an active Observe span, and starts
// acquisition timing when Options.RecordMetrics is enabled.
func (t *Tracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	if t == nil || ctx == nil {
		return ctx
	}
	if t.client == nil {
		return t.shadowIfPresent(ctx, operationAcquire)
	}
	if !t.traceAcquire && !t.recordMetrics {
		return t.shadowIfPresent(ctx, operationAcquire)
	}

	startTime := t.nowTime()
	if t.traceAcquire {
		if _, hasParent := observe.SpanFromContext(ctx); hasParent {
			attributes := t.baseAttributes(dbOperationLabelAcquire)
			spanCtx, span, err := t.client.StartSpan(ctx, observe.SpanOptions{
				Name:       operationNameAcquire,
				Operation:  operationNameAcquire,
				Attributes: attributes,
			})
			if err != nil {
				t.reportError(err)
			} else if span != nil {
				return context.WithValue(spanCtx, operationKey{tracer: t, kind: operationAcquire}, &operationState{
					span:          span,
					startTime:     startTime,
					recordMetrics: t.recordMetrics,
				})
			}
		}
	}

	if t.recordMetrics {
		return context.WithValue(ctx, operationKey{tracer: t, kind: operationAcquire}, &operationState{
			startTime:     startTime,
			recordMetrics: true,
		})
	}
	return t.shadowIfPresent(ctx, operationAcquire)
}

// TraceAcquireEnd finishes the db.pool.acquire child span started by
// TraceAcquireStart.
func (t *Tracer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	if t == nil {
		return
	}
	t.finishOperation(ctx, operationAcquire, data.Err, nil)
}

// TraceConnectStart starts a db.connect child span when connect tracing is
// enabled and ctx carries an active Observe span.
func (t *Tracer) TraceConnectStart(ctx context.Context, _ pgx.TraceConnectStartData) context.Context {
	if t == nil {
		return ctx
	}
	if !t.traceConnect {
		return t.shadowIfPresent(ctx, operationConnect)
	}
	attributes := t.baseAttributes(dbOperationLabelConnect)
	return t.startDeferredOperation(ctx, operationConnect, operationNameConnect, operationNameConnect, attributes)
}

// TraceConnectEnd finishes the db.connect child span started by
// TraceConnectStart.
func (t *Tracer) TraceConnectEnd(ctx context.Context, data pgx.TraceConnectEndData) {
	if t == nil {
		return
	}
	t.finishOperation(ctx, operationConnect, data.Err, nil)
}

// TraceBatchStart starts one aggregate db.batch child span when batch tracing
// is enabled and ctx carries an active Observe span.
func (t *Tracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchStartData) context.Context {
	if t == nil {
		return ctx
	}
	if !t.traceBatch {
		return t.shadowIfPresent(ctx, operationBatch)
	}
	batchSize := 0
	if data.Batch != nil {
		batchSize = data.Batch.Len()
	}
	attributes := t.baseAttributes(dbOperationLabelBatch)
	attributes[attrDBBatchSize] = batchSize
	return t.startDeferredOperation(ctx, operationBatch, operationNameBatch, operationNameBatch, attributes)
}

// TraceBatchQuery records any per-item batch error on the active aggregate
// batch span without fabricating per-item child spans.
func (t *Tracer) TraceBatchQuery(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchQueryData) {
	if t == nil || ctx == nil || data.Err == nil {
		return
	}
	state, ok := ctx.Value(operationKey{tracer: t, kind: operationBatch}).(*operationState)
	if !ok || state == nil {
		return
	}
	state.recordBatchError(data.Err)
}

// TraceBatchEnd finishes the aggregate db.batch child span started by
// TraceBatchStart.
func (t *Tracer) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchEndData) {
	if t == nil || ctx == nil {
		return
	}
	err := data.Err
	if err == nil {
		if state, ok := ctx.Value(operationKey{tracer: t, kind: operationBatch}).(*operationState); ok && state != nil {
			err = state.firstBatchError()
		}
	}
	t.finishOperation(ctx, operationBatch, err, nil)
}

// TraceCopyFromStart starts a db.copy child span when copy tracing is enabled
// and ctx carries an active Observe span.
func (t *Tracer) TraceCopyFromStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceCopyFromStartData) context.Context {
	if t == nil {
		return ctx
	}
	if !t.traceCopyFrom {
		return t.shadowIfPresent(ctx, operationCopyFrom)
	}
	attributes := t.baseAttributes(dbOperationLabelCopy)
	return t.startDeferredOperation(ctx, operationCopyFrom, operationNameCopy, operationNameCopy, attributes)
}

// TraceCopyFromEnd finishes the db.copy child span started by
// TraceCopyFromStart.
func (t *Tracer) TraceCopyFromEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceCopyFromEndData) {
	if t == nil {
		return
	}
	t.finishOperation(ctx, operationCopyFrom, data.Err, nil)
}

func (t *Tracer) baseAttributes(operation string) observe.Attributes {
	capacity := 3
	if t.poolName != "" {
		capacity = 4
	}
	attributes := make(observe.Attributes, capacity)
	attributes[attrDBSystemName] = dbSystemPostgreSQL
	attributes[attrDBOperationName] = operation
	if t.poolName != "" {
		attributes[attrDBPoolName] = t.poolName
	}
	return attributes
}

func (t *Tracer) startDeferredOperation(
	ctx context.Context,
	kind operationKind,
	name string,
	operation string,
	attributes observe.Attributes,
) context.Context {
	if t.client == nil {
		return t.shadowIfPresent(ctx, kind)
	}
	if _, hasParent := observe.SpanFromContext(ctx); !hasParent {
		return t.shadowIfPresent(ctx, kind)
	}

	return context.WithValue(ctx, operationKey{tracer: t, kind: kind}, &operationState{
		parentCtx:  ctx,
		name:       name,
		operation:  operation,
		startTime:  t.nowTime(),
		attributes: attributes,
	})
}

func (t *Tracer) finishOperation(
	ctx context.Context,
	kind operationKind,
	driverErr error,
	returnedRows *int64,
) {
	if ctx == nil {
		return
	}
	state, ok := ctx.Value(operationKey{tracer: t, kind: kind}).(*operationState)
	if !ok || state == nil {
		return
	}
	if !state.finished.CompareAndSwap(false, true) {
		return
	}

	var elapsed time.Duration
	if state.recordMetrics {
		elapsed = t.since(state.startTime)
	}

	if state.span != nil {
		status, sqlState := classifyError(ctx, driverErr)
		if returnedRows != nil {
			t.setAttribute(state.span, attrDBReturnedRows, *returnedRows)
		}
		if sqlState != "" {
			t.setAttribute(state.span, attrDBResponseStatus, sqlState)
		}
		if err := state.span.End(status); err != nil {
			t.reportError(err)
		}
	} else if t.client != nil && state.parentCtx != nil {
		status, sqlState := classifyError(ctx, driverErr)
		if returnedRows != nil {
			state.attributes[attrDBReturnedRows] = *returnedRows
		}
		if sqlState != "" {
			state.attributes[attrDBResponseStatus] = sqlState
		}

		_, span, err := t.client.StartSpan(state.parentCtx, observe.SpanOptions{
			Name:       state.name,
			Operation:  state.operation,
			StartTime:  state.startTime.UTC(),
			Attributes: state.attributes,
		})
		if err != nil {
			t.reportError(err)
		} else if span != nil {
			if endErr := span.End(status); endErr != nil {
				t.reportError(endErr)
			}
		}
	}

	if state.recordMetrics && t.client != nil {
		t.recordOperationMetrics(ctx, kind, state.queryOperation, elapsed, driverErr)
	}
}

func (t *Tracer) recordOperationMetrics(
	ctx context.Context,
	kind operationKind,
	queryOperation string,
	elapsed time.Duration,
	driverErr error,
) {
	switch kind {
	case operationAcquire:
		if err := t.client.RecordDuration(ctx, MetricDBPoolAcquireDuration, elapsed, t.poolMetricAttributes()); err != nil {
			t.reportError(err)
		}
	case operationQuery:
		attributes := t.queryMetricAttributes(queryOperation)
		if err := t.client.RecordDuration(ctx, MetricDBQueryDuration, elapsed, attributes); err != nil {
			t.reportError(err)
		}
		if driverErr != nil {
			if err := t.client.RecordCounter(ctx, MetricDBQueryErrors, 1, attributes); err != nil {
				t.reportError(err)
			}
		}
		if elapsed >= t.slowQueryThreshold {
			if err := t.client.RecordCounter(ctx, MetricDBQuerySlow, 1, attributes); err != nil {
				t.reportError(err)
			}
		}
	}
}

func (t *Tracer) poolMetricAttributes() observe.Attributes {
	return observe.Attributes{
		MetricLabelPool: t.metricPoolName,
	}
}

func (t *Tracer) queryMetricAttributes(operation string) observe.Attributes {
	return observe.Attributes{
		MetricLabelPool:      t.metricPoolName,
		MetricLabelOperation: operation,
	}
}

func (t *Tracer) nowTime() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

func (t *Tracer) since(start time.Time) time.Duration {
	var elapsed time.Duration
	if t.now != nil {
		elapsed = t.now().Sub(start)
	} else {
		elapsed = time.Since(start)
	}
	if elapsed < 0 {
		return 0
	}
	return elapsed
}

func (t *Tracer) shadowIfPresent(ctx context.Context, kind operationKind) context.Context {
	if ctx == nil {
		return nil
	}
	key := operationKey{tracer: t, kind: kind}
	if ctx.Value(key) != nil {
		return context.WithValue(ctx, key, (*operationState)(nil))
	}
	return ctx
}

func (t *Tracer) setAttribute(span *observe.Span, key string, value any) {
	if err := span.SetAttribute(key, value); err != nil {
		t.reportError(err)
	}
}

func (t *Tracer) reportError(err error) {
	if err == nil || t.onError == nil {
		return
	}
	t.onError(err)
}
