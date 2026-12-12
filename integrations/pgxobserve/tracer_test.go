// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/multitracer"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/integrations/pgxobserve"
	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

func TestTracerNilOptionsDefaultToQueriesAndAcquireOnly(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	tracer := pgxobserve.NewTracer(client, nil)

	ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "GET /flags",
		Operation: "http.server",
	})
	require.NoError(t, err)

	acqCtx := tracer.TraceAcquireStart(ctx, nil, pgxpool.TraceAcquireStartData{})
	tracer.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{})

	queryCtx := tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{
		SQL:  "-- name: ListFlags :many\nSELECT key FROM flags WHERE tenant = $1",
		Args: []any{"secret-tenant-arg"},
	})
	tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{
		CommandTag: pgconn.NewCommandTag("SELECT 4"),
	})

	// Disabled hooks must not record spans.
	connCtx := tracer.TraceConnectStart(ctx, pgx.TraceConnectStartData{})
	tracer.TraceConnectEnd(connCtx, pgx.TraceConnectEndData{})

	batch := &pgx.Batch{}
	batch.Queue("SELECT 1")
	batchCtx := tracer.TraceBatchStart(ctx, nil, pgx.TraceBatchStartData{Batch: batch})
	tracer.TraceBatchQuery(batchCtx, nil, pgx.TraceBatchQueryData{SQL: "SELECT 1"})
	tracer.TraceBatchEnd(batchCtx, nil, pgx.TraceBatchEndData{})

	copyCtx := tracer.TraceCopyFromStart(ctx, nil, pgx.TraceCopyFromStartData{
		TableName:   pgx.Identifier{"secret_table"},
		ColumnNames: []string{"secret_column"},
	})
	tracer.TraceCopyFromEnd(copyCtx, nil, pgx.TraceCopyFromEndData{
		CommandTag: pgconn.NewCommandTag("COPY 3"),
	})

	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	spans := transactions[0].Spans
	require.Len(t, spans, 2)

	assert.Equal(t, "db.pool.acquire", spans[0].Operation)
	assert.Equal(t, "db.pool.acquire", spans[0].Name)
	assert.Equal(t, root.SpanID(), spans[0].ParentSpanID)
	assert.Equal(t, observe.SpanStatusOK, spans[0].Status)
	assert.Equal(t, observe.Attributes{
		"db.system.name":    "postgresql",
		"db.operation.name": "ACQUIRE",
	}, spans[0].Attributes)

	assert.Equal(t, "db.query", spans[1].Operation)
	assert.Equal(t, "ListFlags", spans[1].Name)
	assert.Equal(t, root.SpanID(), spans[1].ParentSpanID)
	assert.Equal(t, observe.SpanStatusOK, spans[1].Status)
	assert.Equal(t, observe.Attributes{
		"db.system.name":            "postgresql",
		"db.operation.name":         "SELECT",
		"db.query.summary":          "ListFlags",
		"db.response.returned_rows": int64(4),
	}, spans[1].Attributes)
}

func TestTracerExplicitOptionsAreCopiedAndControlHooks(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	options := &pgxobserve.Options{
		PoolName:      "  primary  ",
		TraceAcquire:  false,
		TraceConnect:  true,
		TraceBatch:    true,
		TraceCopyFrom: true,
	}
	tracer := pgxobserve.NewTracer(client, options)

	// Mutating caller's options after construction must have no effect.
	options.PoolName = "mutated"
	options.TraceAcquire = true
	options.TraceConnect = false
	options.TraceBatch = false
	options.TraceCopyFrom = false

	ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "job.sync",
		Operation: "job",
	})
	require.NoError(t, err)

	// Acquire disabled when non-nil Options has TraceAcquire: false.
	acqCtx := tracer.TraceAcquireStart(ctx, nil, pgxpool.TraceAcquireStartData{})
	tracer.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{})

	connCtx := tracer.TraceConnectStart(ctx, pgx.TraceConnectStartData{})
	tracer.TraceConnectEnd(connCtx, pgx.TraceConnectEndData{})

	batch := &pgx.Batch{}
	batch.Queue("SELECT 1")
	batch.Queue("INSERT INTO items VALUES ($1)", "secret-val")
	batchCtx := tracer.TraceBatchStart(ctx, nil, pgx.TraceBatchStartData{Batch: batch})
	tracer.TraceBatchQuery(batchCtx, nil, pgx.TraceBatchQueryData{
		SQL:        "SELECT 1",
		CommandTag: pgconn.NewCommandTag("SELECT 1"),
	})
	tracer.TraceBatchQuery(batchCtx, nil, pgx.TraceBatchQueryData{
		SQL:        "INSERT INTO items VALUES ($1)",
		CommandTag: pgconn.NewCommandTag("INSERT 0 1"),
	})
	tracer.TraceBatchEnd(batchCtx, nil, pgx.TraceBatchEndData{})

	copyCtx := tracer.TraceCopyFromStart(ctx, nil, pgx.TraceCopyFromStartData{
		TableName:   pgx.Identifier{"private_schema", "secret_table"},
		ColumnNames: []string{"secret_col"},
	})
	tracer.TraceCopyFromEnd(copyCtx, nil, pgx.TraceCopyFromEndData{
		CommandTag: pgconn.NewCommandTag("COPY 12"),
	})

	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	spans := transactions[0].Spans
	require.Len(t, spans, 3)

	assert.Equal(t, "db.connect", spans[0].Operation)
	assert.Equal(t, "db.connect", spans[0].Name)
	assert.Equal(t, observe.Attributes{
		"db.system.name":                 "postgresql",
		"db.operation.name":              "CONNECT",
		"db.client.connection.pool.name": "primary",
	}, spans[0].Attributes)

	assert.Equal(t, "db.batch", spans[1].Operation)
	assert.Equal(t, "db.batch", spans[1].Name)
	assert.Equal(t, observe.Attributes{
		"db.system.name":                 "postgresql",
		"db.operation.name":              "BATCH",
		"db.batch.size":                  int64(2),
		"db.client.connection.pool.name": "primary",
	}, spans[1].Attributes)

	assert.Equal(t, "db.copy", spans[2].Operation)
	assert.Equal(t, "db.copy", spans[2].Name)
	assert.Equal(t, observe.Attributes{
		"db.system.name":                 "postgresql",
		"db.operation.name":              "COPY",
		"db.client.connection.pool.name": "primary",
	}, spans[2].Attributes)
	_, hasReturnedRows := spans[2].Attributes["db.response.returned_rows"]
	assert.False(t, hasReturnedRows)
}

func TestTracerReturnedRowsOnlyForSelectCommandTags(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	tracer := pgxobserve.NewTracer(client, &pgxobserve.Options{})

	ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "op"})
	require.NoError(t, err)

	tags := []struct {
		sql      string
		tag      string
		wantRows bool
		rows     int64
	}{
		{sql: "SELECT 1", tag: "SELECT 7", wantRows: true, rows: 7},
		{sql: "SELECT 1", tag: "SELECT 0", wantRows: true, rows: 0},
		{sql: "INSERT INTO t VALUES (1)", tag: "INSERT 0 1", wantRows: false},
		{sql: "UPDATE t SET a = 1", tag: "UPDATE 3", wantRows: false},
		{sql: "DELETE FROM t", tag: "DELETE 2", wantRows: false},
		{sql: "SELECT 1", tag: "", wantRows: false},
	}

	for _, item := range tags {
		queryCtx := tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: item.sql})
		tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{
			CommandTag: pgconn.NewCommandTag(item.tag),
		})
	}

	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	require.Len(t, transactions[0].Spans, len(tags))

	for index, item := range tags {
		got, exists := transactions[0].Spans[index].Attributes["db.response.returned_rows"]
		if item.wantRows {
			require.True(t, exists, "case %d (%s)", index, item.tag)
			assert.Equal(t, item.rows, got)
		} else {
			assert.False(t, exists, "case %d (%s) must not include returned_rows", index, item.tag)
		}
	}
}

func TestTracerErrorClassificationAndSecretScrubbing(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	tracer := pgxobserve.NewTracer(client, &pgxobserve.Options{
		TraceBatch: true,
	})

	const (
		secretDSN        = "postgres://secretuser:topsecretpass@db.internal:5432/prod"
		secretSQLValue   = "SENTINEL_ROW_VALUE_98765"
		secretDetail     = "Key (email)=(alice@secret.invalid) already exists."
		secretConstraint = "secret_users_email_key"
		secretTable      = "secret_users_table"
	)

	ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "errors"})
	require.NoError(t, err)

	errorCases := []struct {
		name       string
		err        error
		wantStatus observe.SpanStatus
		wantCode   string
	}{
		{
			name: "valid pg error code",
			err: &pgconn.PgError{
				Code:           "23505",
				Message:        "duplicate key " + secretDSN,
				Detail:         secretDetail,
				TableName:      secretTable,
				ConstraintName: secretConstraint,
			},
			wantStatus: observe.SpanStatusInternalError,
			wantCode:   "23505",
		},
		{
			name: "valid alphanumeric pg error code",
			err: &pgconn.PgError{
				Code:    "42P01",
				Message: "relation " + secretTable + " does not exist",
			},
			wantStatus: observe.SpanStatusInternalError,
			wantCode:   "42P01",
		},
		{
			name: "malformed lowercase code omitted",
			err: &pgconn.PgError{
				Code:    "42p01",
				Message: secretDSN,
			},
			wantStatus: observe.SpanStatusInternalError,
			wantCode:   "",
		},
		{
			name: "malformed short code omitted",
			err: &pgconn.PgError{
				Code:    "2350",
				Message: secretDSN,
			},
			wantStatus: observe.SpanStatusInternalError,
			wantCode:   "",
		},
		{
			name: "malformed long code omitted",
			err: &pgconn.PgError{
				Code:    "235055",
				Message: secretDSN,
			},
			wantStatus: observe.SpanStatusInternalError,
			wantCode:   "",
		},
		{
			name: "malformed punctuation code omitted",
			err: &pgconn.PgError{
				Code:    "23-05",
				Message: secretDSN,
			},
			wantStatus: observe.SpanStatusInternalError,
			wantCode:   "",
		},
		{
			name:       "context deadline exceeded",
			err:        context.DeadlineExceeded,
			wantStatus: observe.SpanStatusDeadlineExceeded,
			wantCode:   "",
		},
		{
			name:       "context canceled",
			err:        context.Canceled,
			wantStatus: observe.SpanStatusCanceled,
			wantCode:   "",
		},
		{
			name:       "plain error with dsn",
			err:        errors.New("dial failed: " + secretDSN),
			wantStatus: observe.SpanStatusInternalError,
			wantCode:   "",
		},
	}

	for _, testCase := range errorCases {
		queryCtx := tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{
			SQL:  "SELECT * FROM " + secretTable + " WHERE secret = '" + secretSQLValue + "'",
			Args: []any{secretSQLValue, secretDSN},
		})
		tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{Err: testCase.err})
	}

	// Context cancellation paired with SQLSTATE 57014 maps to cancelled.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	qCtx := tracer.TraceQueryStart(canceledCtx, nil, pgx.TraceQueryStartData{SQL: "SELECT pg_sleep(10)"})
	tracer.TraceQueryEnd(qCtx, nil, pgx.TraceQueryEndData{
		Err: &pgconn.PgError{Code: "57014", Message: "canceling statement due to user request"},
	})

	// Batch query error surfaced even when TraceBatchEndData.Err is nil.
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO "+secretTable+" VALUES ($1)", secretSQLValue)
	batchCtx := tracer.TraceBatchStart(ctx, nil, pgx.TraceBatchStartData{Batch: batch})
	tracer.TraceBatchQuery(batchCtx, nil, pgx.TraceBatchQueryData{
		SQL: "INSERT INTO " + secretTable + " VALUES ($1)",
		Err: &pgconn.PgError{Code: "23505", Detail: secretDetail},
	})
	tracer.TraceBatchEnd(batchCtx, nil, pgx.TraceBatchEndData{})

	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	spans := transactions[0].Spans
	require.Len(t, spans, len(errorCases)+2)

	for index, testCase := range errorCases {
		span := spans[index]
		assert.Equal(t, testCase.wantStatus, span.Status, testCase.name)
		if testCase.wantCode != "" {
			assert.Equal(t, testCase.wantCode, span.Attributes["db.response.status_code"], testCase.name)
		} else {
			_, exists := span.Attributes["db.response.status_code"]
			assert.False(t, exists, testCase.name)
		}
	}

	cancelSpan := spans[len(errorCases)]
	assert.Equal(t, observe.SpanStatusCanceled, cancelSpan.Status)
	assert.Equal(t, "57014", cancelSpan.Attributes["db.response.status_code"])

	batchSpan := spans[len(errorCases)+1]
	assert.Equal(t, "db.batch", batchSpan.Operation)
	assert.Equal(t, observe.SpanStatusInternalError, batchSpan.Status)
	assert.Equal(t, "23505", batchSpan.Attributes["db.response.status_code"])

	payload, err := json.Marshal(transactions)
	require.NoError(t, err)
	serialized := string(payload)
	for _, secret := range []string{secretDSN, secretSQLValue, secretDetail, secretConstraint, secretTable, "topsecretpass"} {
		assert.NotContains(t, serialized, secret)
	}
}

func TestTracerSkipsWithoutLocalParentIncludingRemoteParentOnly(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	tracer := pgxobserve.NewTracer(client, &pgxobserve.Options{
		TraceAcquire:  true,
		TraceConnect:  true,
		TraceBatch:    true,
		TraceCopyFrom: true,
	})

	// Background context: no parent.
	qCtx := tracer.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	tracer.TraceQueryEnd(qCtx, nil, pgx.TraceQueryEndData{})

	// Nil context: must not panic.
	var nilCtx context.Context
	qNil := tracer.TraceQueryStart(nilCtx, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	tracer.TraceQueryEnd(qNil, nil, pgx.TraceQueryEndData{})

	// Remote parent only (no local span): must not start an orphan root.
	headers := http.Header{}
	headers.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	remoteCtx, err := observe.ExtractHTTP(context.Background(), headers)
	require.NoError(t, err)

	acqCtx := tracer.TraceAcquireStart(remoteCtx, nil, pgxpool.TraceAcquireStartData{})
	tracer.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{})
	qRemote := tracer.TraceQueryStart(remoteCtx, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	tracer.TraceQueryEnd(qRemote, nil, pgx.TraceQueryEndData{})

	require.NoError(t, client.Flush(context.Background()))
	assert.Empty(t, server.Transactions())
}

func TestTracerFailClosedOnDuplicateUnpairedFailedStartAndNilClient(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	var reportedErrors []error
	var mu sync.Mutex
	tracer := pgxobserve.NewTracer(client, &pgxobserve.Options{
		TraceAcquire: true,
		OnError: func(err error) {
			mu.Lock()
			reportedErrors = append(reportedErrors, err)
			mu.Unlock()
		},
	})

	// Unpaired ends must never finish the caller's span.
	ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "caller"})
	require.NoError(t, err)

	tracer.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{})
	tracer.TraceAcquireEnd(ctx, nil, pgxpool.TraceAcquireEndData{})
	tracer.TraceConnectEnd(ctx, pgx.TraceConnectEndData{})
	tracer.TraceBatchEnd(ctx, nil, pgx.TraceBatchEndData{})
	tracer.TraceCopyFromEnd(ctx, nil, pgx.TraceCopyFromEndData{})

	// Duplicate end must finish the child at most once and report no error.
	queryCtx := tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{})
	tracer.TraceQueryEnd(queryCtx, nil, pgx.TraceQueryEndData{Err: errors.New("duplicate")})

	// Caller's root span must still be open and end cleanly.
	require.NoError(t, root.End(observe.SpanStatusOK))

	// Starting a query under an already-ended parent fails StartSpan -> reported via OnError,
	// and subsequent TraceQueryEnd is safely ignored.
	failedCtx := tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	tracer.TraceQueryEnd(failedCtx, nil, pgx.TraceQueryEndData{})

	mu.Lock()
	require.Len(t, reportedErrors, 1)
	require.ErrorIs(t, reportedErrors[0], observe.ErrSpanEnded)
	mu.Unlock()

	// Nil client and nil tracer must never panic or finish caller spans.
	nilClientTracer := pgxobserve.NewTracer(nil, nil)
	ctx2, root2, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "caller2"})
	require.NoError(t, err)
	q2 := nilClientTracer.TraceQueryStart(ctx2, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	nilClientTracer.TraceQueryEnd(q2, nil, pgx.TraceQueryEndData{})
	var nilTracer *pgxobserve.Tracer
	q3 := nilTracer.TraceQueryStart(ctx2, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	nilTracer.TraceQueryEnd(q3, nil, pgx.TraceQueryEndData{})
	require.NoError(t, root2.End(observe.SpanStatusOK))

	require.NoError(t, client.Flush(context.Background()))
	transactions := server.Transactions()
	require.Len(t, transactions, 2)
	assert.Len(t, transactions[0].Spans, 1)
	assert.Empty(t, transactions[1].Spans)
}

func TestTracerNestedShadowingAndComposedTracers(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	tracerA := pgxobserve.NewTracer(client, &pgxobserve.Options{
		PoolName:     "pool-a",
		TraceAcquire: true,
		TraceConnect: true,
	})
	tracerB := pgxobserve.NewTracer(client, &pgxobserve.Options{
		PoolName:     "pool-b",
		TraceAcquire: false,
	})
	composed := multitracer.New(tracerA, tracerB)

	ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "composed"})
	require.NoError(t, err)

	// Nested acquire -> connect -> connectEnd -> acquireEnd.
	acqCtx := composed.TraceAcquireStart(ctx, nil, pgxpool.TraceAcquireStartData{})
	connCtx := composed.TraceConnectStart(acqCtx, pgx.TraceConnectStartData{})
	composed.TraceConnectEnd(connCtx, pgx.TraceConnectEndData{})
	composed.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{})

	// Query runs through both tracerA and tracerB without key collision.
	qCtx := composed.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	composed.TraceQueryEnd(qCtx, nil, pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 1")})

	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	spans := transactions[0].Spans
	// Expected: db.connect, db.pool.acquire (from tracerA), and 2 db.query (one from tracerA, one from tracerB).
	require.Len(t, spans, 4)

	var acquireSpan, connectSpan observetest.RecordedSpan
	var queryPools []any
	for _, span := range spans {
		switch span.Operation {
		case "db.pool.acquire":
			acquireSpan = span
		case "db.connect":
			connectSpan = span
		case "db.query":
			queryPools = append(queryPools, span.Attributes["db.client.connection.pool.name"])
		}
	}
	assert.Equal(t, root.SpanID(), acquireSpan.ParentSpanID)
	assert.Equal(t, acquireSpan.SpanID, connectSpan.ParentSpanID)
	assert.ElementsMatch(t, []any{"pool-a", "pool-b"}, queryPools)
}

func TestTracerConcurrentUse(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	var errCount atomic.Int64
	tracer := pgxobserve.NewTracer(client, &pgxobserve.Options{
		PoolName:     "concurrent",
		TraceAcquire: true,
		OnError: func(_ error) {
			errCount.Add(1)
		},
	})

	ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "concurrent-root"})
	require.NoError(t, err)

	const workers = 16
	var waitGroup sync.WaitGroup
	waitGroup.Add(workers)
	for range workers {
		go func() {
			defer waitGroup.Done()
			acqCtx := tracer.TraceAcquireStart(ctx, nil, pgxpool.TraceAcquireStartData{})
			tracer.TraceAcquireEnd(acqCtx, nil, pgxpool.TraceAcquireEndData{})
			qCtx := tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{
				SQL: "-- name: LoadItem :one\nSELECT 1",
			})
			tracer.TraceQueryEnd(qCtx, nil, pgx.TraceQueryEndData{
				CommandTag: pgconn.NewCommandTag("SELECT 1"),
			})
			// Concurrent duplicate end on same context.
			tracer.TraceQueryEnd(qCtx, nil, pgx.TraceQueryEndData{})
		}()
	}
	waitGroup.Wait()

	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	assert.Zero(t, errCount.Load())
	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	assert.Len(t, transactions[0].Spans, workers*2)
}

func TestTracerOmittedEndOnEarlyReturnDoesNotStrandRoot(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	tracer := pgxobserve.NewTracer(client, &pgxobserve.Options{
		TraceConnect:  true,
		TraceBatch:    true,
		TraceCopyFrom: true,
	})

	ctx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "early-return"})
	require.NoError(t, err)

	// Simulate pgx returning early without calling Trace*End (e.g. CopyFrom
	// statement description failure or Exec deallocateInvalidatedCachedStatements).
	_ = tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "INSERT INTO items VALUES ($1)"})
	_ = tracer.TraceCopyFromStart(ctx, nil, pgx.TraceCopyFromStartData{
		TableName:   pgx.Identifier{"missing_table"},
		ColumnNames: []string{"id"},
	})
	_ = tracer.TraceConnectStart(ctx, pgx.TraceConnectStartData{})
	_ = tracer.TraceBatchStart(ctx, nil, pgx.TraceBatchStartData{Batch: &pgx.Batch{}})

	// Root must still finish cleanly without ErrOpenSpans.
	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	assert.Empty(t, transactions[0].Spans)
}
