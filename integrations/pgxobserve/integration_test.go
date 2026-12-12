// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build integration

package pgxobserve_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/multitracer"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/integrations/pgxobserve"
	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

func requireTestDSN(t *testing.T) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("PGXOBSERVE_TEST_DSN"))
	require.NotEmpty(t, dsn, "PGXOBSERVE_TEST_DSN must be set for integration tests")
	return dsn
}

type spyQueryTracer struct {
	starts atomic.Int64
	ends   atomic.Int64
}

func (s *spyQueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	s.starts.Add(1)
	return ctx
}

func (s *spyQueryTracer) TraceQueryEnd(_ context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	s.ends.Add(1)
}

func TestIntegrationPostgreSQLFullLifecycle(t *testing.T) {
	dsn := requireTestDSN(t)
	server := observetest.NewServer(t)
	client := server.Client(t)

	var tracerErrors []error
	var errMu sync.Mutex
	tracer := pgxobserve.NewTracer(client, &pgxobserve.Options{
		PoolName:      "integration-primary",
		TraceAcquire:  true,
		TraceConnect:  true,
		TraceBatch:    true,
		TraceCopyFrom: true,
		OnError: func(err error) {
			errMu.Lock()
			tracerErrors = append(tracerErrors, err)
			errMu.Unlock()
		},
	})

	poolCfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	poolCfg.MaxConns = 4
	poolCfg.ConnConfig.Tracer = tracer

	// Pool creation without an active span must not emit orphan roots.
	pool, err := pgxpool.NewWithConfig(context.Background(), poolCfg)
	require.NoError(t, err)
	defer pool.Close()

	// Unparented ping / maintenance query must also emit no orphan roots.
	require.NoError(t, pool.Ping(context.Background()))
	require.NoError(t, client.Flush(context.Background()))
	assert.Empty(t, server.Transactions(), "pool creation and unparented ping must not create orphan roots")

	// 1. Sibling acquisition + named sqlc + anonymous + repeated queries + transaction controls.
	t.Run("siblings named sqlc anonymous repeated and tx controls", func(t *testing.T) {
		server.Reset()
		ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{
			Name:      "admin.flags.sync",
			Operation: "http.server",
		})
		require.NoError(t, err)

		tx, err := pool.Begin(ctx)
		require.NoError(t, err)

		_, err = tx.Exec(ctx, "CREATE TEMP TABLE flags (id int PRIMARY KEY, key text NOT NULL) ON COMMIT DROP")
		require.NoError(t, err)

		// Repeated named sqlc inserts.
		for index := 1; index <= 3; index++ {
			_, err = tx.Exec(ctx, "-- name: InsertFlag :exec\nINSERT INTO flags (id, key) VALUES ($1, $2)", index, "SENTINEL_FLAG_SECRET")
			require.NoError(t, err)
		}

		// Savepoint and rollback to savepoint, then release.
		_, err = tx.Exec(ctx, "SAVEPOINT sp_flag")
		require.NoError(t, err)
		_, err = tx.Exec(ctx, "INSERT INTO flags (id, key) VALUES (99, 'SENTINEL_ROLLBACK_SECRET')")
		require.NoError(t, err)
		_, err = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT sp_flag")
		require.NoError(t, err)
		_, err = tx.Exec(ctx, "RELEASE SAVEPOINT sp_flag")
		require.NoError(t, err)

		// Full row consumption on named sqlc SELECT.
		rows, err := tx.Query(ctx, "-- name: ListFlags :many\nSELECT id, key FROM flags ORDER BY id")
		require.NoError(t, err)
		var count int
		for rows.Next() {
			var id int
			var key string
			require.NoError(t, rows.Scan(&id, &key))
			count++
		}
		require.NoError(t, rows.Err())
		rows.Close()
		assert.Equal(t, 3, count)

		// Early row close.
		earlyRows, err := tx.Query(ctx, "-- name: ListFlagsEarlyClose :many\nSELECT id FROM flags ORDER BY id")
		require.NoError(t, err)
		require.True(t, earlyRows.Next())
		earlyRows.Close()

		// QueryRow.Scan (found and not found).
		var foundID int
		require.NoError(t, tx.QueryRow(ctx, "-- name: GetFlag :one\nSELECT id FROM flags WHERE id = $1", 1).Scan(&foundID))
		assert.Equal(t, 1, foundID)

		var missingID int
		err = tx.QueryRow(ctx, "-- name: GetFlag :one\nSELECT id FROM flags WHERE id = $1", 999).Scan(&missingID)
		require.ErrorIs(t, err, pgx.ErrNoRows)

		// Anonymous SELECT.
		var one int
		require.NoError(t, tx.QueryRow(ctx, "SELECT 1").Scan(&one))
		assert.Equal(t, 1, one)

		require.NoError(t, tx.Commit(ctx))
		require.NoError(t, root.End(observe.SpanStatusOK))
		require.NoError(t, client.Flush(context.Background()))

		txns := server.Transactions()
		require.Len(t, txns, 1)
		spans := txns[0].Spans

		var acquireCount, insertFlagCount, listFlagsCount, beginCount, savepointCount, rollbackCount, releaseCount, commitCount, anonSelectCount int
		var listFlagsRows any
		for _, span := range spans {
			if span.Operation == "db.pool.acquire" {
				assert.Equal(t, root.SpanID(), span.ParentSpanID)
				acquireCount++
				continue
			}
			if span.Operation != "db.query" {
				continue
			}
			assert.Equal(t, root.SpanID(), span.ParentSpanID, "query %q must be sibling under root", span.Name)
			assert.Equal(t, "postgresql", span.Attributes["db.system.name"])
			assert.Equal(t, "integration-primary", span.Attributes["db.client.connection.pool.name"])

			switch span.Name {
			case "InsertFlag":
				insertFlagCount++
				assert.Equal(t, "INSERT", span.Attributes["db.operation.name"])
				assert.Equal(t, "InsertFlag", span.Attributes["db.query.summary"])
				_, hasRows := span.Attributes["db.response.returned_rows"]
				assert.False(t, hasRows)
			case "ListFlags":
				listFlagsCount++
				listFlagsRows = span.Attributes["db.response.returned_rows"]
			case "BEGIN":
				beginCount++
			case "SAVEPOINT":
				savepointCount++
			case "ROLLBACK":
				rollbackCount++
			case "RELEASE":
				releaseCount++
			case "COMMIT":
				commitCount++
			case "SELECT":
				anonSelectCount++
			}
		}

		assert.GreaterOrEqual(t, acquireCount, 1)
		assert.Equal(t, 3, insertFlagCount)
		assert.Equal(t, 1, listFlagsCount)
		assert.Equal(t, int64(3), listFlagsRows)
		assert.Equal(t, 1, beginCount)
		assert.Equal(t, 1, savepointCount)
		assert.Equal(t, 1, rollbackCount)
		assert.Equal(t, 1, releaseCount)
		assert.Equal(t, 1, commitCount)
		assert.GreaterOrEqual(t, anonSelectCount, 1)

		assertNoSecretsInTransactions(t, txns, "SENTINEL_FLAG_SECRET", "SENTINEL_ROLLBACK_SECRET", dsn)
	})

	// 2. Failed Exec (PostgreSQL unique violation -> SQLSTATE 23505, no secrets).
	t.Run("failed exec", func(t *testing.T) {
		server.Reset()
		ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "failed-exec"})
		require.NoError(t, err)

		tx, err := pool.Begin(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback(ctx) }()

		_, err = tx.Exec(ctx, "CREATE TEMP TABLE uniq_items (id int PRIMARY KEY, secret text) ON COMMIT DROP")
		require.NoError(t, err)
		_, err = tx.Exec(ctx, "INSERT INTO uniq_items (id, secret) VALUES (1, 'SENTINEL_DUP_SECRET')")
		require.NoError(t, err)
		_, err = tx.Exec(ctx, "-- name: InsertDuplicate :exec\nINSERT INTO uniq_items (id, secret) VALUES (1, 'SENTINEL_DUP_SECRET')")
		require.Error(t, err)
		require.NoError(t, tx.Rollback(ctx))

		require.NoError(t, root.End(observe.SpanStatusInternalError))
		require.NoError(t, client.Flush(context.Background()))

		txns := server.Transactions()
		require.Len(t, txns, 1)
		var dupSpan *observetest.RecordedSpan
		for index := range txns[0].Spans {
			if txns[0].Spans[index].Name == "InsertDuplicate" {
				dupSpan = &txns[0].Spans[index]
				break
			}
		}
		require.NotNil(t, dupSpan)
		assert.Equal(t, observe.SpanStatusInternalError, dupSpan.Status)
		assert.Equal(t, "23505", dupSpan.Attributes["db.response.status_code"])
		assertNoSecretsInTransactions(t, txns, "SENTINEL_DUP_SECRET", "uniq_items", dsn)
	})

	// 3. Deadline exceeded and context cancellation.
	t.Run("deadline and cancellation", func(t *testing.T) {
		server.Reset()
		ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "cancel-and-deadline"})
		require.NoError(t, err)

		deadlineCtx, deadlineCancel := context.WithTimeout(ctx, 50*time.Millisecond)
		_, err = pool.Exec(deadlineCtx, "-- name: SlowSleep :exec\nSELECT pg_sleep(5)")
		deadlineCancel()
		require.Error(t, err)

		cancelCtx, cancel := context.WithCancel(ctx)
		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()
		_, err = pool.Exec(cancelCtx, "-- name: CanceledSleep :exec\nSELECT pg_sleep(5)")
		require.Error(t, err)

		require.NoError(t, root.End(observe.SpanStatusOK))
		require.NoError(t, client.Flush(context.Background()))

		txns := server.Transactions()
		require.Len(t, txns, 1)
		statuses := make(map[string]observe.SpanStatus)
		for _, span := range txns[0].Spans {
			if span.Operation == "db.query" {
				statuses[span.Name] = span.Status
			}
		}
		assert.Equal(t, observe.SpanStatusDeadlineExceeded, statuses["SlowSleep"])
		assert.Equal(t, observe.SpanStatusCanceled, statuses["CanceledSleep"])
	})

	// 4. Pool exhaustion.
	t.Run("pool exhaustion", func(t *testing.T) {
		server.Reset()
		singleCfg, err := pgxpool.ParseConfig(dsn)
		require.NoError(t, err)
		singleCfg.MaxConns = 1
		singleCfg.ConnConfig.Tracer = pgxobserve.NewTracer(client, &pgxobserve.Options{
			PoolName:     "single-conn",
			TraceAcquire: true,
		})
		singlePool, err := pgxpool.NewWithConfig(context.Background(), singleCfg)
		require.NoError(t, err)
		defer singlePool.Close()

		// Hold the only connection outside any trace.
		held, err := singlePool.Acquire(context.Background())
		require.NoError(t, err)
		defer held.Release()

		ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "pool-exhausted"})
		require.NoError(t, err)

		shortCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		_, err = singlePool.Acquire(shortCtx)
		cancel()
		require.Error(t, err)

		require.NoError(t, root.End(observe.SpanStatusDeadlineExceeded))
		require.NoError(t, client.Flush(context.Background()))

		txns := server.Transactions()
		require.Len(t, txns, 1)
		require.Len(t, txns[0].Spans, 1)
		assert.Equal(t, "db.pool.acquire", txns[0].Spans[0].Operation)
		assert.Equal(t, observe.SpanStatusDeadlineExceeded, txns[0].Spans[0].Status)
		assert.Equal(t, "single-conn", txns[0].Spans[0].Attributes["db.client.connection.pool.name"])
	})

	// 5. Batch and CopyFrom.
	t.Run("batch and copyfrom", func(t *testing.T) {
		server.Reset()
		ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "batch-and-copy"})
		require.NoError(t, err)

		tx, err := pool.Begin(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback(ctx) }()

		_, err = tx.Exec(ctx, "CREATE TEMP TABLE bulk_items (id int, secret_label text) ON COMMIT DROP")
		require.NoError(t, err)

		copied, err := tx.CopyFrom(
			ctx,
			pgx.Identifier{"bulk_items"},
			[]string{"id", "secret_label"},
			pgx.CopyFromRows([][]any{
				{1, "SENTINEL_COPY_1"},
				{2, "SENTINEL_COPY_2"},
			}),
		)
		require.NoError(t, err)
		assert.Equal(t, int64(2), copied)

		batch := &pgx.Batch{}
		batch.Queue("-- name: BatchSelectOne :one\nSELECT count(*) FROM bulk_items")
		batch.Queue("-- name: BatchInsertOne :exec\nINSERT INTO bulk_items (id, secret_label) VALUES ($1, $2)", 3, "SENTINEL_BATCH_3")
		results := tx.SendBatch(ctx, batch)
		var count int
		require.NoError(t, results.QueryRow().Scan(&count))
		assert.Equal(t, 2, count)
		_, err = results.Exec()
		require.NoError(t, err)
		require.NoError(t, results.Close())

		require.NoError(t, tx.Commit(ctx))
		require.NoError(t, root.End(observe.SpanStatusOK))
		require.NoError(t, client.Flush(context.Background()))

		txns := server.Transactions()
		require.Len(t, txns, 1)

		var copySpan, batchSpan *observetest.RecordedSpan
		for index := range txns[0].Spans {
			span := &txns[0].Spans[index]
			switch span.Operation {
			case "db.copy":
				copySpan = span
			case "db.batch":
				batchSpan = span
			}
			// No fabricated per-item batch spans.
			assert.NotEqual(t, "BatchSelectOne", span.Name)
			assert.NotEqual(t, "BatchInsertOne", span.Name)
		}
		require.NotNil(t, copySpan)
		assert.Equal(t, observe.SpanStatusOK, copySpan.Status)
		_, hasCopyRows := copySpan.Attributes["db.response.returned_rows"]
		assert.False(t, hasCopyRows)

		require.NotNil(t, batchSpan)
		assert.Equal(t, observe.SpanStatusOK, batchSpan.Status)
		assert.Equal(t, int64(2), batchSpan.Attributes["db.batch.size"])

		assertNoSecretsInTransactions(t, txns, "SENTINEL_COPY_1", "SENTINEL_COPY_2", "SENTINEL_BATCH_3", "bulk_items", "secret_label", dsn)
	})

	// 6. Direct connect + composed tracers + concurrent queries + nil client.
	t.Run("direct connect composed tracers concurrency and nil client", func(t *testing.T) {
		server.Reset()
		spy := &spyQueryTracer{}

		directCfg, err := pgx.ParseConfig(dsn)
		require.NoError(t, err)
		directCfg.Tracer = multitracer.New(
			spy,
			pgxobserve.NewTracer(client, &pgxobserve.Options{
				PoolName:     "direct",
				TraceConnect: true,
			}),
			pgxobserve.NewTracer(nil, nil),
		)

		ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "direct-connect"})
		require.NoError(t, err)

		conn, err := pgx.ConnectConfig(ctx, directCfg)
		require.NoError(t, err)
		var value int
		require.NoError(t, conn.QueryRow(ctx, "-- name: PingDirect :one\nSELECT 42").Scan(&value))
		assert.Equal(t, 42, value)
		require.NoError(t, conn.Close(ctx))

		// Concurrent pool queries under the same root span.
		var wg sync.WaitGroup
		wg.Add(8)
		for range 8 {
			go func() {
				defer wg.Done()
				var result int
				assert.NoError(t, pool.QueryRow(ctx, "-- name: ConcurrentSelect :one\nSELECT 1").Scan(&result))
			}()
		}
		wg.Wait()

		require.NoError(t, root.End(observe.SpanStatusOK))
		require.NoError(t, client.Flush(context.Background()))

		assert.GreaterOrEqual(t, spy.starts.Load(), int64(1))
		assert.Equal(t, spy.starts.Load(), spy.ends.Load())

		txns := server.Transactions()
		require.Len(t, txns, 1)
		var sawConnect, sawPingDirect bool
		var concurrentCount int
		for _, span := range txns[0].Spans {
			if span.Operation == "db.connect" && span.Attributes["db.client.connection.pool.name"] == "direct" {
				sawConnect = true
				assert.Equal(t, root.SpanID(), span.ParentSpanID)
			}
			if span.Name == "PingDirect" {
				sawPingDirect = true
			}
			if span.Name == "ConcurrentSelect" {
				concurrentCount++
			}
		}
		assert.True(t, sawConnect)
		assert.True(t, sawPingDirect)
		assert.Equal(t, 8, concurrentCount)
	})

	// 7. pgx early-return paths (CopyFrom description failure and Exec cached-statement
	// invalidation followed by canceled Exec) must not strand open child spans.
	t.Run("pgx early returns do not strand root span", func(t *testing.T) {
		server.Reset()

		directCfg, err := pgx.ParseConfig(dsn)
		require.NoError(t, err)
		directCfg.Tracer = tracer

		conn, err := pgx.ConnectConfig(context.Background(), directCfg)
		require.NoError(t, err)
		defer func() { _ = conn.Close(context.Background()) }()

		_, err = conn.Exec(context.Background(), "CREATE TEMP TABLE early_ret_items (id int PRIMARY KEY)")
		require.NoError(t, err)
		_, err = conn.Exec(context.Background(), "INSERT INTO early_ret_items (id) VALUES ($1)", 1)
		require.NoError(t, err)
		// Trigger unique violation outside a transaction to invalidate the cached statement.
		_, err = conn.Exec(context.Background(), "INSERT INTO early_ret_items (id) VALUES ($1)", 1)
		require.Error(t, err)

		ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "early-return-live"})
		require.NoError(t, err)

		// CopyFrom against nonexistent table fails during statement description before TraceCopyFromEnd.
		_, err = conn.CopyFrom(
			ctx,
			pgx.Identifier{"nonexistent_pgxobserve_table"},
			[]string{"id"},
			pgx.CopyFromRows([][]any{{1}}),
		)
		require.Error(t, err)

		// Exec with an already-canceled context hits deallocateInvalidatedCachedStatements before TraceQueryEnd.
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		_, err = conn.Exec(canceledCtx, "SELECT 1")
		require.Error(t, err)

		// Root must end cleanly without ErrOpenSpans.
		require.NoError(t, root.End(observe.SpanStatusOK))
		require.NoError(t, client.Flush(context.Background()))
		assert.Len(t, server.Transactions(), 1)
	})

	errMu.Lock()
	assert.Empty(t, tracerErrors)
	errMu.Unlock()
}

func assertNoSecretsInTransactions(t *testing.T, txns []observetest.RecordedTransaction, secrets ...string) {
	t.Helper()
	payload, err := json.Marshal(txns)
	require.NoError(t, err)
	serialized := string(payload)
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		assert.NotContains(t, serialized, secret)
	}
}

func TestIntegrationPoolCollectorAndHookMetrics(t *testing.T) {
	dsn := requireTestDSN(t)
	server := observetest.NewServer(t)
	client := server.Client(t)

	var errMu sync.Mutex
	var collectorErrors []error
	recordErr := func(err error) {
		errMu.Lock()
		collectorErrors = append(collectorErrors, err)
		errMu.Unlock()
	}

	poolCfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	poolCfg.MaxConns = 1
	poolCfg.MinConns = 0
	poolCfg.ConnConfig.Tracer = pgxobserve.NewTracer(client, &pgxobserve.Options{
		PoolName:           "contention",
		TraceAcquire:       false,
		RecordMetrics:      true,
		SlowQueryThreshold: 40 * time.Millisecond,
		OnError:            recordErr,
	})

	pool, err := pgxpool.NewWithConfig(context.Background(), poolCfg)
	require.NoError(t, err)
	defer pool.Close()

	// Warm up one connection so the pool is reachable before starting the collector.
	require.NoError(t, pool.Ping(context.Background()))
	require.NoError(t, client.Flush(context.Background()))
	server.Reset()

	collector := pgxobserve.NewPoolCollector(client, pool, &pgxobserve.PoolOptions{
		PoolName: "contention",
		Interval: 25 * time.Millisecond,
		OnError:  recordErr,
	})

	collectorCtx, stopCollector := context.WithCancel(context.Background())
	collectorDone := make(chan error, 1)
	go func() {
		collectorDone <- collector.Run(collectorCtx)
	}()

	// Hold the single connection to force both empty-pool contention and canceled acquire.
	heldConn, err := pool.Acquire(context.Background())
	require.NoError(t, err)

	// 1. Force a canceled acquire while the only connection is held.
	cancelCtx, cancelWait := context.WithTimeout(context.Background(), 50*time.Millisecond)
	_, err = pool.Acquire(cancelCtx)
	cancelWait()
	require.Error(t, err)

	// 2. Force an empty-pool wait that succeeds once heldConn is released.
	waiterDone := make(chan error, 1)
	go func() {
		conn, acquireErr := pool.Acquire(context.Background())
		if acquireErr != nil {
			waiterDone <- acquireErr
			return
		}
		var one int
		queryErr := conn.QueryRow(context.Background(), "-- name: FastPing :one\nSELECT 1").Scan(&one)
		conn.Release()
		waiterDone <- queryErr
	}()

	time.Sleep(40 * time.Millisecond)
	heldConn.Release()
	require.NoError(t, <-waiterDone)

	// 3. Run a slow query (>= 40ms) without any parent span.
	_, err = pool.Exec(context.Background(), "-- name: SlowSleep :exec\nSELECT pg_sleep(0.06)")
	require.NoError(t, err)

	// 4. Run a failing query without any parent span.
	_, err = pool.Exec(context.Background(), "SELECT 1 / 0")
	require.Error(t, err)

	// Allow at least one collector tick after all operations complete.
	time.Sleep(80 * time.Millisecond)
	stopCollector()
	require.ErrorIs(t, <-collectorDone, context.Canceled)
	require.NoError(t, client.Flush(context.Background()))

	assert.Empty(t, server.Transactions(), "unparented queries and pool collector must not create root transactions")

	seenNames := make(map[string]int)
	var acquireSum, canceledSum, emptySum, errorSum, slowSum float64
	for _, metric := range server.Metrics() {
		seenNames[metric.Name]++
		assert.Equal(t, "contention", metric.Attributes[pgxobserve.MetricLabelPool], "metric %s pool label", metric.Name)
		assert.NotContains(t, metric.Attributes, "db.query.summary")

		switch metric.Name {
		case pgxobserve.MetricDBPoolAcquire:
			acquireSum += metric.Value
		case pgxobserve.MetricDBPoolAcquireCanceled:
			canceledSum += metric.Value
		case pgxobserve.MetricDBPoolAcquireEmpty:
			emptySum += metric.Value
		case pgxobserve.MetricDBPoolAcquireDuration:
			assert.Equal(t, observe.UnitMillisecond, metric.Unit)
			assert.Equal(t, observe.Attributes{pgxobserve.MetricLabelPool: "contention"}, metric.Attributes)
		case pgxobserve.MetricDBQueryDuration:
			assert.Equal(t, observe.UnitMillisecond, metric.Unit)
			assert.Equal(t, "SELECT", metric.Attributes[pgxobserve.MetricLabelOperation])
			assert.Len(t, metric.Attributes, 2)
		case pgxobserve.MetricDBQueryErrors:
			errorSum += metric.Value
			assert.Equal(t, "SELECT", metric.Attributes[pgxobserve.MetricLabelOperation])
		case pgxobserve.MetricDBQuerySlow:
			slowSum += metric.Value
			assert.Equal(t, "SELECT", metric.Attributes[pgxobserve.MetricLabelOperation])
		}
	}

	for _, descriptor := range pgxobserve.MetricInventory() {
		assert.Greater(t, seenNames[descriptor.Name], 0, "expected metric %s to be emitted", descriptor.Name)
	}
	assert.GreaterOrEqual(t, acquireSum, 1.0)
	assert.GreaterOrEqual(t, canceledSum, 1.0)
	assert.GreaterOrEqual(t, emptySum, 1.0)
	assert.GreaterOrEqual(t, errorSum, 1.0)
	assert.GreaterOrEqual(t, slowSum, 1.0)

	errMu.Lock()
	assert.Empty(t, collectorErrors)
	errMu.Unlock()
}
