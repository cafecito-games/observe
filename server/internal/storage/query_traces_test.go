// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func makeTraceTransaction(
	eventID string,
	traceID string,
	projectID string,
	name string,
	op string,
	status string,
	start time.Time,
	end time.Time,
	service string,
	serverID string,
	environment string,
	release string,
	tags map[string]string,
	spans []map[string]any,
) model.TransactionRecord {
	payload := map[string]any{
		"event_id":        eventID,
		"transaction":     name,
		"start_timestamp": start.UTC().Format(time.RFC3339Nano),
		"timestamp":       end.UTC().Format(time.RFC3339Nano),
		"contexts": map[string]any{
			"trace": map[string]any{
				"trace_id": traceID,
				"op":       op,
				"status":   status,
			},
		},
		"spans": spans,
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	durationMs := float64(end.UTC().Sub(start.UTC()).Nanoseconds()) / 1_000_000
	if durationMs < 0 {
		durationMs = 0
	}
	return model.TransactionRecord{
		EventID:     eventID,
		TraceID:     traceID,
		SpanID:      "span-" + eventID,
		Timestamp:   end.UTC(),
		ProjectID:   projectID,
		Name:        name,
		Op:          op,
		Status:      status,
		DurationMs:  durationMs,
		Service:     service,
		ServerID:    serverID,
		Environment: environment,
		Release:     release,
		SpanCount:   len(spans),
		Tags:        tags,
		RawPayload:  rawPayload,
	}
}

func ingestTransactions(t *testing.T, store *Store, records ...model.TransactionRecord) {
	t.Helper()
	ctx := context.Background()
	byProject := make(map[string][]model.TransactionRecord)
	for _, record := range records {
		byProject[record.ProjectID] = append(byProject[record.ProjectID], record)
	}
	for projectID, batch := range byProject {
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID:    projectID,
			SentAt:       batch[0].Timestamp,
			Transactions: batch,
		}))
	}
	require.NoError(t, store.Flush(ctx))
}

func TestQueryTraceSummariesAggregationAndCrossDayMerge(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil)

	// Trace spanning midnight between 2026-12-08 and 2026-12-09.
	day1Start := time.Date(2026, 12, 8, 23, 59, 50, 0, time.UTC)
	day1End := time.Date(2026, 12, 8, 23, 59, 55, 0, time.UTC)
	day2Start := time.Date(2026, 12, 8, 23, 59, 58, 0, time.UTC)
	day2End := time.Date(2026, 12, 9, 0, 0, 5, 0, time.UTC)

	// Earlier start on day 1 with two transactions tying on exact start_ns to verify event_id tie-breaker.
	txTieB := makeTraceTransaction(
		"evt-b", "trace-cross", "1", "POST /checkout-late-id", "http.server", "ok",
		day1Start, day1End, "checkout-api", "srv-1", "staging", "2026.12.08-b",
		map[string]string{"region": "us-east"},
		[]map[string]any{
			{"span_id": "s1", "status": "ok", "data": map[string]any{"service": "redis"}},
		},
	)
	txTieA := makeTraceTransaction(
		"evt-a", "trace-cross", "1", "POST /checkout", "http.server", "ok",
		day1Start, day1End.Add(-time.Second), "checkout-api", "srv-1", "production", "2026.12.08-a",
		map[string]string{"tier": "gold"},
		[]map[string]any{
			{"span_id": "s2", "status": "unset", "attributes": map[string]any{"service.name": "postgres"}},
		},
	)
	txDay2 := makeTraceTransaction(
		"evt-c", "trace-cross", "1", "worker.charge", "queue.process", "ok",
		day2Start, day2End, "billing-worker", "srv-2", "canary", "2026.12.09",
		map[string]string{"provider": "stripe"},
		[]map[string]any{
			{"span_id": "s3", "status": "internal_error", "tags": map[string]any{"service": "stripe"}},
			{"span_id": "s4", "status": "deadline_exceeded"},
		},
	)

	ingestTransactions(t, store, txTieB, txTieA, txDay2)

	// Querying ONLY day 1 still discovers trace-cross via day1 transactions and
	// aggregates ALL retained rows (including day 2).
	day1Page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
		Project: "1",
		From:    time.Date(2026, 12, 8, 23, 59, 0, 0, time.UTC),
		To:      time.Date(2026, 12, 8, 23, 59, 59, 0, time.UTC),
	})
	require.NoError(t, err)
	require.Len(t, day1Page.Traces, 1)
	assert.False(t, day1Page.HasMore)
	assert.Empty(t, day1Page.NextCursor)

	summary := day1Page.Traces[0]
	assert.Equal(t, "trace-cross", summary.TraceID)
	assert.Equal(t, "1", summary.ProjectID)
	assert.Equal(t, "POST /checkout", summary.Name, "tie on earliest start_ns must break by event_id ASC")
	assert.Equal(t, "production", summary.Environment, "response must emit representative transaction environment")
	assert.Equal(t, "2026.12.08-a", summary.Release, "response must emit representative transaction release")
	assert.Equal(t, day1Start, summary.StartedAt)
	assert.Equal(t, day2End, summary.LastActivityAt)
	assert.InDelta(t, 15000.0, summary.DurationMs, 0.001)
	assert.Equal(t, []string{"billing-worker", "checkout-api", "postgres", "redis", "stripe"}, summary.Services)
	assert.Equal(t, 4, summary.SpanCount)
	assert.Equal(t, 3, summary.TransactionCount)
	assert.Equal(t, 2, summary.ErrorCount)

	// Querying across BOTH days produces the exact same single summary (never duplicated).
	bothDaysPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
		Project: "1",
		From:    time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 12, 9, 23, 59, 59, 0, time.UTC),
	})
	require.NoError(t, err)
	require.Equal(t, day1Page.Traces, bothDaysPage.Traces)

	// Day-2-only attributes (service, env, release, server, op, errors_only, tag)
	// still match when the candidate window only covers day 1.
	crossFilterPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
		Project:     "1",
		From:        time.Date(2026, 12, 8, 23, 59, 0, 0, time.UTC),
		To:          time.Date(2026, 12, 8, 23, 59, 59, 0, time.UTC),
		Search:      "WORKER.CHARGE",
		Services:    []string{"stripe"},
		Environment: "canary",
		Release:     "2026.12.09",
		Ops:         []string{"queue.process"},
		ServerID:    "srv-2",
		ErrorsOnly:  true,
		Tags: []model.TraceTagFilter{
			{Key: "region", Value: "us-east"},
			{Key: "provider", Value: "stripe"},
		},
	})
	require.NoError(t, err)
	require.Len(t, crossFilterPage.Traces, 1)
	assert.Equal(t, "trace-cross", crossFilterPage.Traces[0].TraceID)
	assert.Equal(t, "production", crossFilterPage.Traces[0].Environment)

	// Existing QueryTransactions and GetTrace remain byte-compatible.
	rawTransactions, err := store.QueryTransactions(ctx, model.TransactionQuery{
		Project: "1",
		From:    time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 12, 9, 23, 59, 59, 0, time.UTC),
	})
	require.NoError(t, err)
	assert.Len(t, rawTransactions, 3)

	bundle, err := store.GetTrace(ctx, "trace-cross")
	require.NoError(t, err)
	assert.Equal(t, "trace-cross", bundle.TraceID)
	assert.Len(t, bundle.Transactions, 3)
}

func TestQueryTraceSummariesFilterMatrix(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil)

	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	// Trace 1: 100ms, ok, api + postgres child span, prod, rel-1, srv-a, tags {region:us, tier:free}
	t1 := makeTraceTransaction(
		"e1", "trace-1", "1", "GET /items", "http.server", "ok",
		base, base.Add(100*time.Millisecond), "api", "srv-a", "prod", "1.0.0",
		map[string]string{"region": "us", "tier": "free"},
		[]map[string]any{{"span_id": "s1", "status": "ok", "data": map[string]any{"service": "postgres"}}},
	)
	// Trace 2: 500ms, child-span error only (root is unknown), worker, staging, rel-2, srv-b, tags {region:eu, tier:pro}
	t2 := makeTraceTransaction(
		"e2", "trace-2", "1", "POST /checkout", "queue.consumer", "unknown",
		base.Add(time.Second), base.Add(1500*time.Millisecond), "worker", "srv-b", "staging", "2.0.0",
		map[string]string{"region": "eu", "tier": "pro"},
		[]map[string]any{{"span_id": "s2", "status": "aborted"}},
	)
	// Trace 3: 0ms, root error, gateway, prod, rel-2, srv-a, tags {region:us, tier:pro}
	t3 := makeTraceTransaction(
		"e3", "trace-3", "1", "DELETE /session", "rpc.call", "permission_denied",
		base.Add(2*time.Second), base.Add(2*time.Second), "gateway", "srv-a", "prod", "2.0.0",
		map[string]string{"region": "us", "tier": "pro"},
		nil,
	)
	// Trace 4: different project "2"
	t4 := makeTraceTransaction(
		"e4", "trace-4", "2", "GET /items", "http.server", "internal_error",
		base.Add(3*time.Second), base.Add(3200*time.Millisecond), "api", "srv-a", "prod", "1.0.0",
		map[string]string{"region": "us", "tier": "free"},
		nil,
	)

	ingestTransactions(t, store, t1, t2, t3, t4)

	windowFrom := base.Add(-time.Minute)
	windowTo := base.Add(time.Minute)

	cases := []struct {
		name    string
		query   model.TraceSummaryQuery
		wantIDs []string
	}{
		{
			name:    "project scoped by ID excludes other projects",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo},
			wantIDs: []string{"trace-3", "trace-2", "trace-1"},
		},
		{
			name:    "project scoped by slug resolves to project ID",
			query:   model.TraceSummaryQuery{Project: "game-server", From: windowFrom, To: windowTo},
			wantIDs: []string{"trace-3", "trace-2", "trace-1"},
		},
		{
			name:    "case-insensitive name search does not match trace_id",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo, Search: "CHECKOUT"},
			wantIDs: []string{"trace-2"},
		},
		{
			name:    "search does not overload trace_id lookup",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo, Search: "trace-1"},
			wantIDs: []string{},
		},
		{
			name:    "repeated services ORed including child span service",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo, Services: []string{"postgres", "gateway"}},
			wantIDs: []string{"trace-3", "trace-1"},
		},
		{
			name:    "repeated ops ORed",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo, Ops: []string{"http.server", "rpc.call"}},
			wantIDs: []string{"trace-3", "trace-1"},
		},
		{
			name:    "exact environment and release",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo, Environment: "prod", Release: "2.0.0"},
			wantIDs: []string{"trace-3"},
		},
		{
			name:    "exact server_id",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo, ServerID: "srv-b"},
			wantIDs: []string{"trace-2"},
		},
		{
			name:    "errors_only matches root and child-span errors",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo, ErrorsOnly: true},
			wantIDs: []string{"trace-3", "trace-2"},
		},
		{
			name:    "inclusive min_ms and max_ms",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo, MinDurationMs: new(float64(100)), MaxDurationMs: new(float64(500))},
			wantIDs: []string{"trace-2", "trace-1"},
		},
		{
			name:    "explicit max_ms=0 matches zero-duration traces only",
			query:   model.TraceSummaryQuery{Project: "1", From: windowFrom, To: windowTo, MaxDurationMs: new(float64(0))},
			wantIDs: []string{"trace-3"},
		},
		{
			name: "repeated tags ANDed with duplicate identical tag deduplicated",
			query: model.TraceSummaryQuery{
				Project: "1", From: windowFrom, To: windowTo,
				Tags: []model.TraceTagFilter{
					{Key: "region", Value: "us"},
					{Key: "region", Value: "us"},
					{Key: "tier", Value: "pro"},
				},
			},
			wantIDs: []string{"trace-3"},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			page, err := store.QueryTraceSummaries(ctx, testCase.query)
			require.NoError(t, err)
			gotIDs := make([]string, len(page.Traces))
			for index, trace := range page.Traces {
				gotIDs[index] = trace.TraceID
			}
			assert.Equal(t, testCase.wantIDs, gotIDs)
		})
	}
}

func TestQueryTraceSummariesPaginationAndCursorEdges(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil)

	base := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)

	// Empty store returns empty page.
	emptyPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
		Project: "1",
		From:    base.Add(-time.Hour),
		To:      base.Add(time.Hour),
	})
	require.NoError(t, err)
	assert.Empty(t, emptyPage.Traces)
	assert.False(t, emptyPage.HasMore)
	assert.Empty(t, emptyPage.NextCursor)

	// Create 7 traces where 3 share the exact same last_activity_ns, plus 2 non-matching traces
	// interleaved to test post-filter page filling.
	ingestTransactions(t, store,
		makeTraceTransaction("e-1", "trace-newest", "1", "GET /ok", "http", "ok", base.Add(4*time.Second), base.Add(5*time.Second), "api", "", "prod", "", nil, nil),
		makeTraceTransaction("e-skip-1", "trace-skip-1", "1", "GET /skip", "http", "ok", base.Add(3*time.Second), base.Add(4500*time.Millisecond), "other", "", "prod", "", nil, nil),
		makeTraceTransaction("e-2c", "trace-tie-c", "1", "GET /ok", "http", "ok", base.Add(2*time.Second), base.Add(4*time.Second), "api", "", "prod", "", nil, nil),
		makeTraceTransaction("e-2a", "trace-tie-a", "1", "GET /ok", "http", "ok", base.Add(2*time.Second), base.Add(4*time.Second), "api", "", "prod", "", nil, nil),
		makeTraceTransaction("e-2b", "trace-tie-b", "1", "GET /ok", "http", "ok", base.Add(2*time.Second), base.Add(4*time.Second), "api", "", "prod", "", nil, nil),
		makeTraceTransaction("e-skip-2", "trace-skip-2", "1", "GET /skip", "http", "ok", base.Add(1*time.Second), base.Add(3*time.Second), "other", "", "prod", "", nil, nil),
		makeTraceTransaction("e-3", "trace-oldest", "1", "GET /ok", "http", "ok", base, base.Add(2*time.Second), "api", "", "prod", "", nil, nil),
	)

	baseQuery := model.TraceSummaryQuery{
		Project:  "1",
		From:     base.Add(-time.Minute),
		To:       base.Add(time.Minute),
		Services: []string{"api"},
		Limit:    2,
	}

	// Page 1: [trace-newest, trace-tie-a] (fills to limit=2 despite skipped traces).
	page1, err := store.QueryTraceSummaries(ctx, baseQuery)
	require.NoError(t, err)
	require.Len(t, page1.Traces, 2)
	assert.Equal(t, "trace-newest", page1.Traces[0].TraceID)
	assert.Equal(t, "trace-tie-a", page1.Traces[1].TraceID)
	assert.True(t, page1.HasMore)
	require.NotEmpty(t, page1.NextCursor)

	// Late ingest: a brand-new trace arrives newer than the cursor, AND an extra
	// transaction arrives for trace-newest pushing it even newer. Neither may
	// perturb page 2 continuation.
	ingestTransactions(t, store,
		makeTraceTransaction("e-late", "trace-late-ingest", "1", "GET /ok", "http", "ok", base.Add(9*time.Second), base.Add(10*time.Second), "api", "", "prod", "", nil, nil),
		makeTraceTransaction("e-1-late", "trace-newest", "1", "GET /ok-2", "http", "ok", base.Add(8*time.Second), base.Add(9*time.Second), "api", "", "prod", "", nil, nil),
	)

	// Page 2: [trace-tie-b, trace-tie-c] (splits equal-timestamp tie cleanly).
	page2Query := baseQuery
	page2Query.Cursor = page1.NextCursor
	page2, err := store.QueryTraceSummaries(ctx, page2Query)
	require.NoError(t, err)
	require.Len(t, page2.Traces, 2)
	assert.Equal(t, "trace-tie-b", page2.Traces[0].TraceID)
	assert.Equal(t, "trace-tie-c", page2.Traces[1].TraceID)
	assert.True(t, page2.HasMore)
	require.NotEmpty(t, page2.NextCursor)

	// Retrying page 2 with the same cursor returns the exact same page.
	page2Retry, err := store.QueryTraceSummaries(ctx, page2Query)
	require.NoError(t, err)
	assert.Equal(t, page2, page2Retry)

	// Page 3 (final): [trace-oldest], HasMore=false, NextCursor="".
	page3Query := baseQuery
	page3Query.Cursor = page2.NextCursor
	page3, err := store.QueryTraceSummaries(ctx, page3Query)
	require.NoError(t, err)
	require.Len(t, page3.Traces, 1)
	assert.Equal(t, "trace-oldest", page3.Traces[0].TraceID)
	assert.False(t, page3.HasMore)
	assert.Empty(t, page3.NextCursor)

	// Cursor positioned at the very last trace returns an empty page (never repeats).
	finalCursor, err := model.EncodeTraceCursor(model.TraceCursor{
		Version:        model.TraceCursorVersionCurrent,
		LastActivityNS: page3.Traces[0].LastActivityAt.UnixNano(),
		TraceID:        page3.Traces[0].TraceID,
	})
	require.NoError(t, err)
	afterFinalQuery := baseQuery
	afterFinalQuery.Cursor = finalCursor
	afterFinalPage, err := store.QueryTraceSummaries(ctx, afterFinalQuery)
	require.NoError(t, err)
	assert.Empty(t, afterFinalPage.Traces)
	assert.False(t, afterFinalPage.HasMore)
	assert.Empty(t, afterFinalPage.NextCursor)
}

func TestQueryTraceSummariesValidationAndBudgetsFailClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	t.Run("invalid query parameters fail before opening partitions", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryWindow = 2 * time.Hour
		})
		// Plant an unreadable partition file so any storage scan would fail with a SQLite error.
		require.NoError(t, os.WriteFile(store.partitionPath("2026-12-10"), []byte("not-a-sqlite-db"), 0o600))

		invalidQueries := []model.TraceSummaryQuery{
			{From: base, To: base.Add(time.Hour), Limit: -1},
			{From: base, To: base.Add(time.Hour), Limit: MaxTraceSummaryLimit + 1},
			{From: base.Add(time.Hour), To: base},
			{From: base, To: base.Add(time.Hour), Project: "   "},
			{From: base, To: base.Add(time.Hour), Services: []string{"api", ""}},
			{From: base, To: base.Add(time.Hour), Ops: []string{"  "}},
			{From: base, To: base.Add(time.Hour), Environment: "   "},
			{From: base, To: base.Add(time.Hour), Release: "\t"},
			{From: base, To: base.Add(time.Hour), ServerID: " "},
			{From: base, To: base.Add(time.Hour), MinDurationMs: new(float64(-1))},
			{From: base, To: base.Add(time.Hour), MaxDurationMs: new(-0.1)},
			{From: base, To: base.Add(time.Hour), MinDurationMs: new(math.NaN())},
			{From: base, To: base.Add(time.Hour), MaxDurationMs: new(math.Inf(1))},
			{From: base, To: base.Add(time.Hour), MinDurationMs: new(float64(10)), MaxDurationMs: new(float64(0))},
			{From: base, To: base.Add(time.Hour), Tags: []model.TraceTagFilter{{Key: "", Value: "v"}}},
			{From: base, To: base.Add(time.Hour), Tags: []model.TraceTagFilter{{Key: "k", Value: ""}}},
			{From: base, To: base.Add(time.Hour), Tags: []model.TraceTagFilter{{Key: "env", Value: "a"}, {Key: "env", Value: "b"}}},
			{From: base, To: base.Add(time.Hour), Cursor: "1733832241123456789"},
			{From: base, To: base.Add(time.Hour), Cursor: "not-a-cursor"},
		}
		for index, query := range invalidQueries {
			page, err := store.QueryTraceSummaries(ctx, query)
			require.ErrorIs(t, err, ErrInvalidQuery, "case %d", index)
			assert.Nil(t, page)
		}

		// Window exceeding MaxQueryWindow fails closed before opening partition.
		page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			From: base,
			To:   base.Add(3 * time.Hour),
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, page)
	})

	t.Run("materialized trace budget and scan row budget fail closed", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
			cfg.MaxTraceScanRows = 4
		})

		ingestTransactions(t, store,
			makeTraceTransaction("b1", "trace-1", "1", "op", "http", "ok", base, base.Add(time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("b2", "trace-2", "1", "op", "http", "ok", base, base.Add(2*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("b3", "trace-3", "1", "op", "http", "ok", base, base.Add(3*time.Second), "api", "", "", "", nil, nil),
		)

		page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, page)
		assert.Contains(t, err.Error(), "materialized traces")

		// Now raise materialized traces so Phase 1 passes, but lower scan rows below total rows.
		store.cfg.MaxTraceMaterializedTraces = 10
		store.cfg.MaxTraceScanRows = 2
		page, err = store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, page)
		assert.Contains(t, err.Error(), "scanned transaction rows")

		// A single trace ID with many rows in the window must also respect MaxTraceScanRows
		// during candidate discovery (Phase 1) without scanning unbounded duplicate trace IDs.
		singleTraceStore := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 10
			cfg.MaxTraceScanRows = 3
		})
		ingestTransactions(t, singleTraceStore,
			makeTraceTransaction("s1", "trace-many", "1", "op", "http", "ok", base, base.Add(1*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("s2", "trace-many", "1", "op", "http", "ok", base, base.Add(2*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("s3", "trace-many", "1", "op", "http", "ok", base, base.Add(3*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("s4", "trace-many", "1", "op", "http", "ok", base, base.Add(4*time.Second), "api", "", "", "", nil, nil),
		)
		page, err = singleTraceStore.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, page)
		assert.Contains(t, err.Error(), "scanned transaction rows")
	})

	t.Run("context cancellation returns promptly", func(t *testing.T) {
		store := openTestStore(t, nil)
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		page, err := store.QueryTraceSummaries(canceledCtx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, page)
	})
}

func TestQueryTraceSummariesLegacyFallbackAndCorruptEvidence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 10, 18, 0, 0, 0, time.UTC)

	t.Run("legacy summary_version=0 derives truthful child errors and services within budget", func(t *testing.T) {
		store := openTestStore(t, nil)
		txRec := makeTraceTransaction(
			"legacy-evt-1", "trace-legacy", "1", "POST /pay", "http.server", "ok",
			base, base.Add(250*time.Millisecond), "checkout", "srv-1", "prod", "1.0.0",
			map[string]string{"kind": "legacy"},
			[]map[string]any{
				{"span_id": "s1", "status": "internal_error", "data": map[string]any{"service": "stripe"}},
			},
		)
		ingestTransactions(t, store, txRec)

		// Downgrade row to legacy summary_version=0 with zeroed derived columns.
		writeDB, err := store.getOrOpenWritePartition("2026-12-10")
		require.NoError(t, err)
		_, err = writeDB.Exec(
			`UPDATE transactions SET summary_version = 0, start_ns = 0, error_count = 0, services_json = '[]' WHERE event_id = ?`,
			txRec.EventID,
		)
		require.NoError(t, err)

		// Must derive child-span error and service from payload_zstd (never silently downgrade).
		page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:    "1",
			From:       base.Add(-time.Minute),
			To:         base.Add(time.Minute),
			Services:   []string{"stripe"},
			ErrorsOnly: true,
		})
		require.NoError(t, err)
		require.Len(t, page.Traces, 1)
		assert.Equal(t, 1, page.Traces[0].ErrorCount)
		assert.Equal(t, []string{"checkout", "stripe"}, page.Traces[0].Services)
		assert.InDelta(t, 250.0, page.Traces[0].DurationMs, 0.001)

		// Exceeding legacy row budget fails closed with ErrQueryBudgetExceeded.
		_, err = store.queryTraceSummariesWithOptions(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		}, traceQueryOptions{
			maxScanRows:           100,
			maxMaterializedTraces: 100,
			maxLegacyRows:         0,
			maxLegacyPayloadBytes: 1024 * 1024,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
	})

	t.Run("pre-migration partition without summary columns derives legacy rows read-only", func(t *testing.T) {
		store := openTestStore(t, nil)
		legacyDay := "2026-12-07"
		legacyStart := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
		legacyEnd := legacyStart.Add(400 * time.Millisecond)

		rawPayload := json.RawMessage(`{
			"start_timestamp": "` + legacyStart.Format(time.RFC3339Nano) + `",
			"spans": [
				{"span_id": "sp-1", "status": "deadline_exceeded", "data": {"service": "inventory"}}
			]
		}`)
		compressed, err := compressPayload(rawPayload)
		require.NoError(t, err)

		legacyDB, err := openWriterDB(store.partitionPath(legacyDay))
		require.NoError(t, err)
		_, err = legacyDB.Exec(`
			CREATE TABLE transactions (
				event_id    TEXT PRIMARY KEY,
				trace_id    TEXT NOT NULL,
				span_id     TEXT NOT NULL,
				ts_ns       INTEGER NOT NULL,
				project_id  TEXT NOT NULL,
				name        TEXT NOT NULL,
				op          TEXT NOT NULL DEFAULT '',
				status      TEXT NOT NULL DEFAULT '',
				duration_ms REAL NOT NULL,
				service     TEXT NOT NULL DEFAULT '',
				server_id   TEXT NOT NULL DEFAULT '',
				environment TEXT NOT NULL DEFAULT '',
				release     TEXT NOT NULL DEFAULT '',
				span_count  INTEGER NOT NULL DEFAULT 0,
				tags_json   TEXT NOT NULL DEFAULT '{}',
				payload_zstd BLOB NOT NULL
			);
			CREATE INDEX idx_tx_proj ON transactions(project_id, ts_ns DESC);
			CREATE INDEX idx_tx_trace ON transactions(trace_id);
		`)
		require.NoError(t, err)
		_, err = legacyDB.Exec(`
			INSERT INTO transactions (
				event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
				service, server_id, environment, release, span_count, tags_json, payload_zstd
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			"pre-mig-evt-1", "trace-premig", "sp-root", legacyEnd.UnixNano(), "1",
			"GET /legacy", "http.server", "ok", 400.0,
			"edge", "srv-old", "prod", "0.9.0", 1, `{"legacy":"yes"}`, compressed,
		)
		require.NoError(t, err)
		require.NoError(t, legacyDB.Close())

		page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:    "1",
			From:       legacyStart.Add(-time.Minute),
			To:         legacyEnd.Add(time.Minute),
			Services:   []string{"inventory"},
			ErrorsOnly: true,
			Tags:       []model.TraceTagFilter{{Key: "legacy", Value: "yes"}},
		})
		require.NoError(t, err)
		require.Len(t, page.Traces, 1)
		assert.Equal(t, "trace-premig", page.Traces[0].TraceID)
		assert.Equal(t, 1, page.Traces[0].ErrorCount)
		assert.Equal(t, []string{"edge", "inventory"}, page.Traces[0].Services)
		assert.InDelta(t, 400.0, page.Traces[0].DurationMs, 0.001)
	})

	t.Run("corrupt derived metadata unsupported version and corrupt tags fail closed", func(t *testing.T) {
		store := openTestStore(t, nil)
		txRec := makeTraceTransaction(
			"corrupt-evt-1", "trace-corrupt", "1", "GET /x", "http.server", "ok",
			base, base.Add(100*time.Millisecond), "api", "srv-1", "prod", "1.0.0",
			map[string]string{"k": "v"},
			nil,
		)
		ingestTransactions(t, store, txRec)

		writeDB, err := store.getOrOpenWritePartition("2026-12-10")
		require.NoError(t, err)

		// Corrupt tags_json fails closed when tag filter is active.
		_, err = writeDB.Exec(`UPDATE transactions SET tags_json = '{broken' WHERE event_id = ?`, txRec.EventID)
		require.NoError(t, err)

		_, err = store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
			Tags:    []model.TraceTagFilter{{Key: "k", Value: "v"}},
		})
		require.ErrorIs(t, err, ErrCorruptTransactionData)
		assert.Contains(t, err.Error(), "2026-12-10")
		assert.Contains(t, err.Error(), txRec.EventID)

		// Restore tags_json, then corrupt services_json on version-1 row.
		_, err = writeDB.Exec(`UPDATE transactions SET tags_json = '{}', services_json = 'not-json' WHERE event_id = ?`, txRec.EventID)
		require.NoError(t, err)

		_, err = store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrCorruptTransactionData)
		assert.Contains(t, err.Error(), fmt.Sprintf("%q", txRec.EventID))

		// Unsupported summary_version fails closed.
		_, err = writeDB.Exec(`UPDATE transactions SET summary_version = 99, services_json = '[]' WHERE event_id = ?`, txRec.EventID)
		require.NoError(t, err)

		_, err = store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrUnsupportedTransactionSummaryVersion)

		// Corrupt payload_zstd on legacy version-0 row fails closed.
		_, err = writeDB.Exec(`UPDATE transactions SET summary_version = 0, payload_zstd = X'deadbeef' WHERE event_id = ?`, txRec.EventID)
		require.NoError(t, err)

		_, err = store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrCorruptTransactionData)

		// Negative stored ts_ns on a version-1 row fails closed instead of being aggregated.
		negStore := openTestStore(t, nil)
		goodRow := makeTraceTransaction(
			"neg-good-1", "trace-neg-end", "1", "GET /good", "http.server", "ok",
			base, base.Add(100*time.Millisecond), "api", "srv-1", "prod", "1.0.0", nil, nil,
		)
		badRow := makeTraceTransaction(
			"neg-bad-2", "trace-neg-end", "1", "GET /bad", "http.server", "ok",
			base, base.Add(200*time.Millisecond), "api", "srv-1", "prod", "1.0.0", nil, nil,
		)
		ingestTransactions(t, negStore, goodRow, badRow)
		negWriteDB, err := negStore.getOrOpenWritePartition("2026-12-10")
		require.NoError(t, err)
		_, err = negWriteDB.Exec(`UPDATE transactions SET ts_ns = -1 WHERE event_id = ?`, badRow.EventID)
		require.NoError(t, err)

		_, err = negStore.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrCorruptTransactionData)
		assert.Contains(t, err.Error(), "negative end timestamp")
	})
}

func explainQueryPlanLines(t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	var lines []string
	for rows.Next() {
		var (
			id     int
			parent int
			notUse int
			detail string
		)
		require.NoError(t, rows.Scan(&id, &parent, &notUse, &detail))
		lines = append(lines, detail)
	}
	require.NoError(t, rows.Err())
	return lines
}

func TestQueryTraceSummariesPartialCoverage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	t.Run("cap 2 with three distinct timestamps returns newest two opt-in and fails strict with actionable advice", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
		})

		t1 := base.Add(1 * time.Second)
		t2 := base.Add(2 * time.Second)
		t3 := base.Add(3 * time.Second)
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)

		ingestTransactions(t, store,
			makeTraceTransaction("p1", "trace-1", "1", "GET /1", "http.server", "ok", t1.Add(-10*time.Millisecond), t1, "api", "s1", "prod", "1.0", nil, nil),
			makeTraceTransaction("p2", "trace-2", "1", "GET /2", "http.server", "ok", t2.Add(-10*time.Millisecond), t2, "api", "s1", "prod", "1.0", nil, nil),
			makeTraceTransaction("p3", "trace-3", "1", "GET /3", "http.server", "ok", t3.Add(-10*time.Millisecond), t3, "api", "s1", "prod", "1.0", nil, nil),
		)

		// Strict mode fails closed with actionable advice mentioning narrow time or project.
		strictPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			From: winFrom,
			To:   winTo,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, strictPage)
		assert.Contains(t, err.Error(), "narrow the time window")
		assert.Contains(t, err.Error(), "select a project")

		// Opt-in returns newest two candidates with exact effective_from = t1 + 1ns.
		optInPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			From:         winFrom,
			To:           winTo,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, optInPage.Coverage)
		assert.True(t, optInPage.Coverage.Partial)
		assert.Equal(t, model.TraceCoverageReasonMaterializedTraceLimit, optInPage.Coverage.Reason)
		assert.Equal(t, winFrom, optInPage.Coverage.RequestedFrom)
		assert.Equal(t, winTo, optInPage.Coverage.RequestedTo)
		assert.Equal(t, t1.Add(time.Nanosecond), optInPage.Coverage.EffectiveFrom)
		assert.Equal(t, winTo, optInPage.Coverage.EffectiveTo)
		assert.Equal(t, 2, optInPage.Coverage.CandidatesExamined)
		assert.Equal(t, 2, optInPage.Coverage.CandidateLimit)
		assert.False(t, optInPage.HasMore)
		assert.Empty(t, optInPage.NextCursor)
		require.Len(t, optInPage.Traces, 2)
		assert.Equal(t, []string{"trace-3", "trace-2"}, []string{optInPage.Traces[0].TraceID, optInPage.Traces[1].TraceID})

		// Must equal strict reference query over effective bounds.
		refPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			From: optInPage.Coverage.EffectiveFrom,
			To:   optInPage.Coverage.EffectiveTo,
		})
		require.NoError(t, err)
		assert.Nil(t, refPage.Coverage)
		assert.Equal(t, refPage.Traces, optInPage.Traces)
	})

	t.Run("insertion order and UTC midnight boundary produce identical coverage and results", func(t *testing.T) {
		midnight := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
		tOld := midnight.Add(-time.Second)     // 2026-12-09 23:59:59.000000000Z
		tMid := midnight.Add(-time.Nanosecond) // 2026-12-09 23:59:59.999999999Z
		tNew := midnight                       // 2026-12-10 00:00:00.000000000Z
		winFrom := midnight.Add(-time.Minute)
		winTo := midnight.Add(time.Minute)

		txOld := makeTraceTransaction("m1", "trace-old", "1", "op", "http", "ok", tOld.Add(-5*time.Millisecond), tOld, "api", "", "", "", nil, nil)
		txMid := makeTraceTransaction("m2", "trace-mid", "2", "op", "http", "ok", tMid.Add(-5*time.Millisecond), tMid, "api", "", "", "", nil, nil)
		txNew := makeTraceTransaction("m3", "trace-new", "1", "op", "http", "ok", tNew.Add(-5*time.Millisecond), tNew, "api", "", "", "", nil, nil)

		orders := [][]model.TransactionRecord{
			{txOld, txMid, txNew},
			{txNew, txMid, txOld},
			{txMid, txOld, txNew},
		}

		var baseline *model.TracePage
		for orderIndex, batch := range orders {
			store := openTestStore(t, func(cfg *config.StorageConfig) {
				cfg.MaxTraceMaterializedTraces = 2
			})
			for _, rec := range batch {
				ingestTransactions(t, store, rec)
			}
			page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
				From:         winFrom,
				To:           winTo,
				AllowPartial: true,
			})
			require.NoError(t, err, "order=%d", orderIndex)
			require.NotNil(t, page.Coverage)
			assert.True(t, page.Coverage.Partial)
			assert.Equal(t, tOld.Add(time.Nanosecond), page.Coverage.EffectiveFrom)
			assert.Equal(t, winTo, page.Coverage.EffectiveTo)
			require.Len(t, page.Traces, 2)
			assert.Equal(t, []string{"trace-new", "trace-mid"}, []string{page.Traces[0].TraceID, page.Traces[1].TraceID})

			if baseline == nil {
				baseline = page
			} else {
				assert.Equal(t, baseline, page, "order=%d differed from baseline", orderIndex)
			}
		}
	})

	t.Run("exact cap repeated IDs and empty data are complete with no reason", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
		})
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)

		// Empty data is complete.
		emptyPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			From:         winFrom,
			To:           winTo,
			AllowPartial: true,
		})
		require.NoError(t, err)
		assert.Empty(t, emptyPage.Traces)
		assert.False(t, emptyPage.HasMore)
		assert.Empty(t, emptyPage.NextCursor)
		require.NotNil(t, emptyPage.Coverage)
		assert.False(t, emptyPage.Coverage.Partial)
		assert.Empty(t, emptyPage.Coverage.Reason)
		assert.Equal(t, winFrom, emptyPage.Coverage.EffectiveFrom)
		assert.Equal(t, winTo, emptyPage.Coverage.EffectiveTo)
		assert.Equal(t, 0, emptyPage.Coverage.CandidatesExamined)
		assert.Equal(t, 2, emptyPage.Coverage.CandidateLimit)

		// Exactly 2 distinct trace IDs with repeated transactions across timestamps is complete.
		ingestTransactions(t, store,
			makeTraceTransaction("r1", "trace-a", "1", "op", "http", "ok", base, base.Add(1*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("r2", "trace-b", "1", "op", "http", "ok", base, base.Add(2*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("r3", "trace-a", "1", "op", "http", "ok", base, base.Add(3*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("r4", "trace-b", "1", "op", "http", "ok", base, base.Add(4*time.Second), "api", "", "", "", nil, nil),
		)

		completePage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, completePage.Coverage)
		assert.False(t, completePage.Coverage.Partial)
		assert.Empty(t, completePage.Coverage.Reason)
		assert.Equal(t, winFrom, completePage.Coverage.RequestedFrom)
		assert.Equal(t, winFrom, completePage.Coverage.EffectiveFrom)
		assert.Equal(t, winTo, completePage.Coverage.RequestedTo)
		assert.Equal(t, winTo, completePage.Coverage.EffectiveTo)
		assert.Equal(t, 2, completePage.Coverage.CandidatesExamined)
		assert.Equal(t, 2, completePage.Coverage.CandidateLimit)
		require.Len(t, completePage.Traces, 2)
	})

	t.Run("overflow inside a tie excludes the entire tie and keeps earlier-introduced recurring trace", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
		})
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)
		tieTS := base.Add(10 * time.Second)
		newerTS := base.Add(20 * time.Second)

		ingestTransactions(t, store,
			makeTraceTransaction("t1", "trace-top", "1", "op", "http", "ok", newerTS.Add(-10*time.Millisecond), newerTS, "api", "", "", "", nil, nil),
			makeTraceTransaction("t2", "trace-top", "1", "op", "http", "ok", tieTS.Add(-10*time.Millisecond), tieTS, "worker", "", "", "", nil, nil),
			makeTraceTransaction("t3", "trace-tie-a", "1", "op", "http", "ok", tieTS.Add(-10*time.Millisecond), tieTS, "api", "", "", "", nil, nil),
			makeTraceTransaction("t4", "trace-tie-b", "1", "op", "http", "ok", tieTS.Add(-10*time.Millisecond), tieTS, "api", "", "", "", nil, nil),
		)

		page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, page.Coverage)
		assert.True(t, page.Coverage.Partial)
		assert.Equal(t, model.TraceCoverageReasonMaterializedTraceLimit, page.Coverage.Reason)
		assert.Equal(t, tieTS.Add(time.Nanosecond), page.Coverage.EffectiveFrom)
		assert.Equal(t, 1, page.Coverage.CandidatesExamined)
		require.Len(t, page.Traces, 1)
		assert.Equal(t, "trace-top", page.Traces[0].TraceID)
		// trace-top still hydrates its older transaction at tieTS.
		assert.Equal(t, 2, page.Traces[0].TransactionCount)
		assert.Equal(t, []string{"api", "worker"}, page.Traces[0].Services)

		// Strict reference over effective bounds matches exactly.
		refPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    page.Coverage.EffectiveFrom,
			To:      page.Coverage.EffectiveTo,
		})
		require.NoError(t, err)
		assert.Equal(t, refPage.Traces, page.Traces)
	})

	t.Run("newest timestamp group exceeding cap fails closed with budget error", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
		})
		tieTS := base.Add(30 * time.Second)
		ingestTransactions(t, store,
			makeTraceTransaction("n1", "trace-1", "1", "op", "http", "ok", tieTS.Add(-10*time.Millisecond), tieTS, "api", "", "", "", nil, nil),
			makeTraceTransaction("n2", "trace-2", "1", "op", "http", "ok", tieTS.Add(-10*time.Millisecond), tieTS, "api", "", "", "", nil, nil),
			makeTraceTransaction("n3", "trace-3", "1", "op", "http", "ok", tieTS.Add(-10*time.Millisecond), tieTS, "api", "", "", "", nil, nil),
		)

		page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         base.Add(-time.Minute),
			To:           base.Add(time.Minute),
			AllowPartial: true,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, page)
		assert.Contains(t, err.Error(), "narrow the time window")
		assert.Contains(t, err.Error(), "select a project")
	})

	t.Run("cross-day trace retains full duration errors services and project scope under partial coverage", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
		})

		day1Start := time.Date(2026, 12, 9, 23, 55, 0, 0, time.UTC)
		day1End := day1Start.Add(200 * time.Millisecond)
		day2Mid := time.Date(2026, 12, 10, 0, 5, 0, 0, time.UTC)
		day3End := time.Date(2026, 12, 11, 0, 0, 5, 0, time.UTC)

		winFrom := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
		winTo := time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)

		ingestTransactions(t, store,
			// Activity BEFORE requested_from on day 1 with error and service-early.
			makeTraceTransaction("cd1", "trace-cross", "1", "POST /checkout", "http.server", "ok", day1Start, day1End, "service-early", "s1", "prod", "1.0", nil, []map[string]any{
				{"span_id": "sp-err", "status": "internal_error", "data": map[string]any{"service": "db-early"}},
			}),
			// Activity INSIDE covered window on day 2.
			makeTraceTransaction("cd2", "trace-cross", "1", "worker.step", "queue", "ok", day2Mid.Add(-50*time.Millisecond), day2Mid, "service-mid", "s2", "prod", "1.0", nil, nil),
			// Activity AFTER requested_to on day 3.
			makeTraceTransaction("cd3", "trace-cross", "1", "notify.step", "async", "ok", day3End.Add(-50*time.Millisecond), day3End, "service-late", "s3", "prod", "1.0", nil, nil),
			// Same trace_id in another project must NOT bleed into project-1 query.
			makeTraceTransaction("cd-other-proj", "trace-cross", "2", "other.proj", "rpc", "internal_error", day2Mid.Add(-10*time.Millisecond), day2Mid, "other-project-svc", "s9", "prod", "1.0", nil, nil),
			// Two additional traces on day 2 so cap=2 overflows at day2Mid-2s.
			makeTraceTransaction("cd4", "trace-second", "1", "GET /second", "http.server", "ok", day2Mid.Add(-2*time.Second), day2Mid.Add(-time.Second), "api", "s1", "prod", "1.0", nil, nil),
			makeTraceTransaction("cd5", "trace-dropped", "1", "GET /old", "http.server", "ok", day2Mid.Add(-3*time.Second), day2Mid.Add(-2*time.Second), "api", "s1", "prod", "1.0", nil, nil),
		)

		page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, page.Coverage)
		assert.True(t, page.Coverage.Partial)
		assert.Equal(t, day2Mid.Add(-2*time.Second).Add(time.Nanosecond), page.Coverage.EffectiveFrom)
		require.Len(t, page.Traces, 2)

		cross := page.Traces[0]
		assert.Equal(t, "trace-cross", cross.TraceID)
		assert.Equal(t, 3, cross.TransactionCount)
		assert.Equal(t, 1, cross.ErrorCount)
		assert.Equal(t, day1Start, cross.StartedAt)
		assert.Equal(t, day3End, cross.LastActivityAt)
		assert.InDelta(t, float64(day3End.Sub(day1Start))/float64(time.Millisecond), cross.DurationMs, 0.001)
		assert.Equal(t, []string{"db-early", "service-early", "service-late", "service-mid"}, cross.Services)

		// Verify strict reference parity over effective bounds.
		refPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    page.Coverage.EffectiveFrom,
			To:      page.Coverage.EffectiveTo,
		})
		require.NoError(t, err)
		assert.Equal(t, refPage.Traces, page.Traces)
	})

	t.Run("all four partial and has_more combinations pagination stability and omitted default time reuse", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 3
		})
		fixedNow := base.Add(5 * time.Minute)
		store.nowFunc = func() time.Time { return fixedNow }

		t1 := base.Add(1 * time.Second)
		t2 := base.Add(2 * time.Second)
		t3 := base.Add(3 * time.Second)
		t4 := base.Add(4 * time.Second)
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)

		ingestTransactions(t, store,
			makeTraceTransaction("c1", "trace-1", "1", "GET /1", "http.server", "ok", t1.Add(-10*time.Millisecond), t1, "api", "s1", "prod", "1.0", nil, nil),
			makeTraceTransaction("c2", "trace-2", "1", "GET /2", "http.server", "ok", t2.Add(-10*time.Millisecond), t2, "api", "s1", "prod", "1.0", nil, nil),
			makeTraceTransaction("c3", "trace-3", "1", "GET /3", "http.server", "ok", t3.Add(-10*time.Millisecond), t3, "api", "s1", "prod", "1.0", nil, nil),
			makeTraceTransaction("c4", "trace-4", "1", "GET /4", "http.server", "ok", t4.Add(-10*time.Millisecond), t4, "api", "s1", "prod", "1.0", nil, nil),
		)

		// 1. partial=true, has_more=false with zero matches in covered time.
		zeroMatchPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			ErrorsOnly:   true,
			AllowPartial: true,
		})
		require.NoError(t, err)
		assert.Empty(t, zeroMatchPage.Traces)
		assert.False(t, zeroMatchPage.HasMore)
		assert.Empty(t, zeroMatchPage.NextCursor)
		require.NotNil(t, zeroMatchPage.Coverage)
		assert.True(t, zeroMatchPage.Coverage.Partial)
		assert.Equal(t, model.TraceCoverageReasonMaterializedTraceLimit, zeroMatchPage.Coverage.Reason)
		assert.Equal(t, 3, zeroMatchPage.Coverage.CandidatesExamined)
		assert.Equal(t, t1.Add(time.Nanosecond), zeroMatchPage.Coverage.EffectiveFrom)

		// 2. partial=true, has_more=true -> paginate limit=1 across all 3 covered traces.
		var collected []model.TraceSummary
		var firstCoverage *model.TraceQueryCoverage
		cursor := ""
		for pageNum := range 4 {
			page, pageErr := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
				Project:      "1",
				From:         winFrom,
				To:           winTo,
				Limit:        1,
				Cursor:       cursor,
				AllowPartial: true,
			})
			require.NoError(t, pageErr, "page=%d", pageNum)
			require.NotNil(t, page.Coverage)
			assert.True(t, page.Coverage.Partial)
			assert.Equal(t, model.TraceCoverageReasonMaterializedTraceLimit, page.Coverage.Reason)
			if firstCoverage == nil {
				firstCoverage = page.Coverage
			} else {
				assert.Equal(t, firstCoverage.RequestedFrom, page.Coverage.RequestedFrom)
				assert.Equal(t, firstCoverage.RequestedTo, page.Coverage.RequestedTo)
				assert.Equal(t, firstCoverage.EffectiveFrom, page.Coverage.EffectiveFrom)
				assert.Equal(t, firstCoverage.EffectiveTo, page.Coverage.EffectiveTo)
			}
			collected = append(collected, page.Traces...)
			if pageNum < 2 {
				assert.True(t, page.HasMore)
				assert.NotEmpty(t, page.NextCursor)
				cursor = page.NextCursor
			} else {
				assert.False(t, page.HasMore)
				assert.Empty(t, page.NextCursor)
				break
			}
		}
		require.Len(t, collected, 3)
		assert.Equal(t, []string{"trace-4", "trace-3", "trace-2"}, []string{collected[0].TraceID, collected[1].TraceID, collected[2].TraceID})

		refPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    firstCoverage.EffectiveFrom,
			To:      firstCoverage.EffectiveTo,
		})
		require.NoError(t, err)
		assert.Equal(t, refPage.Traces, collected)

		// 3. Omitted from/to on page 1 reuses resolved bounds on page 2 even after clock advances.
		defaultPage1, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			Limit:        1,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.True(t, defaultPage1.HasMore)
		require.NotEmpty(t, defaultPage1.NextCursor)
		require.NotNil(t, defaultPage1.Coverage)
		assert.Equal(t, fixedNow, defaultPage1.Coverage.RequestedTo)
		assert.Equal(t, fixedNow.Add(-time.Hour), defaultPage1.Coverage.RequestedFrom)

		store.nowFunc = func() time.Time { return fixedNow.Add(15 * time.Minute) }
		defaultPage2, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			Limit:        2,
			Cursor:       defaultPage1.NextCursor,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, defaultPage2.Coverage)
		assert.Equal(t, defaultPage1.Coverage.RequestedFrom, defaultPage2.Coverage.RequestedFrom)
		assert.Equal(t, defaultPage1.Coverage.RequestedTo, defaultPage2.Coverage.RequestedTo)
		assert.Equal(t, defaultPage1.Coverage.EffectiveFrom, defaultPage2.Coverage.EffectiveFrom)
		assert.Equal(t, defaultPage1.Coverage.EffectiveTo, defaultPage2.Coverage.EffectiveTo)
		assert.False(t, defaultPage2.HasMore)
		assert.Empty(t, defaultPage2.NextCursor)
		require.Len(t, defaultPage2.Traces, 2)
		assert.Equal(t, []string{"trace-3", "trace-2"}, []string{defaultPage2.Traces[0].TraceID, defaultPage2.Traces[1].TraceID})

		// 4. partial=false, has_more=true AND partial=false, has_more=false when cap >= total traces.
		store.cfg.MaxTraceMaterializedTraces = 10
		completePage1, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			Limit:        2,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, completePage1.Coverage)
		assert.False(t, completePage1.Coverage.Partial)
		assert.Empty(t, completePage1.Coverage.Reason)
		assert.True(t, completePage1.HasMore)
		assert.NotEmpty(t, completePage1.NextCursor)

		completePage2, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			Limit:        2,
			Cursor:       completePage1.NextCursor,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, completePage2.Coverage)
		assert.False(t, completePage2.Coverage.Partial)
		assert.Empty(t, completePage2.Coverage.Reason)
		assert.False(t, completePage2.HasMore)
		assert.Empty(t, completePage2.NextCursor)
		require.Len(t, completePage2.Traces, 2)
	})

	t.Run("cursor incompatibility changed explicit query and pinned range growth fail closed", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
		})
		t1 := base.Add(1 * time.Second)
		t2 := base.Add(2 * time.Second)
		t3 := base.Add(3 * time.Second)
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)

		ingestTransactions(t, store,
			makeTraceTransaction("g1", "trace-1", "1", "GET /1", "http.server", "ok", t1.Add(-10*time.Millisecond), t1, "api", "s1", "prod", "1.0", map[string]string{"env": "a"}, nil),
			makeTraceTransaction("g2", "trace-2", "1", "GET /2", "http.server", "ok", t2.Add(-10*time.Millisecond), t2, "api", "s1", "prod", "1.0", map[string]string{"env": "a"}, nil),
			makeTraceTransaction("g3", "trace-3", "1", "GET /3", "http.server", "ok", t3.Add(-10*time.Millisecond), t3, "api", "s1", "prod", "1.0", map[string]string{"env": "a"}, nil),
		)

		page1, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			Services:     []string{"api"},
			Limit:        1,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.True(t, page1.HasMore)
		v2Cursor := page1.NextCursor

		// v2 cursor in strict mode fails with ErrInvalidQuery.
		_, err = store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			Services:     []string{"api"},
			Limit:        1,
			Cursor:       v2Cursor,
			AllowPartial: false,
		})
		require.ErrorIs(t, err, ErrInvalidQuery)

		// v1 cursor with allow_partial=true fails with ErrInvalidQuery.
		v1Token, err := model.EncodeTraceCursor(model.TraceCursor{
			Version:        model.TraceCursorVersionCurrent,
			LastActivityNS: t3.UnixNano(),
			TraceID:        "trace-3",
		})
		require.NoError(t, err)
		_, err = store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			Cursor:       v1Token,
			AllowPartial: true,
		})
		require.ErrorIs(t, err, ErrInvalidQuery)

		// Changed explicit bounds, project, or predicates fail with ErrInvalidQuery.
		minFive := 5.0
		changedQueries := []model.TraceSummaryQuery{
			{Project: "1", From: winFrom.Add(time.Second), To: winTo, Services: []string{"api"}, Cursor: v2Cursor, AllowPartial: true},
			{Project: "1", From: winFrom, To: winTo.Add(-time.Second), Services: []string{"api"}, Cursor: v2Cursor, AllowPartial: true},
			{Project: "2", From: winFrom, To: winTo, Services: []string{"api"}, Cursor: v2Cursor, AllowPartial: true},
			{Project: "", From: winFrom, To: winTo, Services: []string{"api"}, Cursor: v2Cursor, AllowPartial: true},
			{Project: "1", From: winFrom, To: winTo, Services: []string{"worker"}, Cursor: v2Cursor, AllowPartial: true},
			{Project: "1", From: winFrom, To: winTo, Services: []string{"api"}, ErrorsOnly: true, Cursor: v2Cursor, AllowPartial: true},
			{Project: "1", From: winFrom, To: winTo, Services: []string{"api"}, Search: "GET", Cursor: v2Cursor, AllowPartial: true},
			{Project: "1", From: winFrom, To: winTo, Services: []string{"api"}, MinDurationMs: &minFive, Cursor: v2Cursor, AllowPartial: true},
			{Project: "1", From: winFrom, To: winTo, Services: []string{"api"}, Tags: []model.TraceTagFilter{{Key: "env", Value: "a"}}, Cursor: v2Cursor, AllowPartial: true},
		}
		for index, changed := range changedQueries {
			_, changedErr := store.QueryTraceSummaries(ctx, changed)
			require.ErrorIs(t, changedErr, ErrInvalidQuery, "changed case %d", index)
		}

		// New write inside the pinned [effective_from, requested_to] range pushes candidates above cap -> hard budget error, never shifts floor.
		t4 := base.Add(4 * time.Second)
		ingestTransactions(t, store,
			makeTraceTransaction("g4", "trace-4", "1", "GET /4", "http.server", "ok", t4.Add(-10*time.Millisecond), t4, "api", "s1", "prod", "1.0", nil, nil),
		)
		page2, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			Services:     []string{"api"},
			Limit:        1,
			Cursor:       v2Cursor,
			AllowPartial: true,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, page2)
		assert.Contains(t, err.Error(), "pinned trace cursor window")
	})

	t.Run("independent window scan legacy and corrupt budgets remain hard errors under allow_partial", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryWindow = time.Hour
			cfg.MaxTraceMaterializedTraces = 10
			cfg.MaxTraceScanRows = 3
		})

		ingestTransactions(t, store,
			makeTraceTransaction("h1", "trace-1", "1", "op", "http", "ok", base, base.Add(1*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("h2", "trace-2", "1", "op", "http", "ok", base, base.Add(2*time.Second), "api", "", "", "", nil, nil),
		)

		// Window budget exceeded.
		_, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			From:         base,
			To:           base.Add(2 * time.Hour),
			AllowPartial: true,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)

		// Combined discovery (2 rows) + hydration (2 rows) = 4 > MaxTraceScanRows (3).
		_, err = store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         base.Add(-time.Minute),
			To:           base.Add(time.Minute),
			AllowPartial: true,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Contains(t, err.Error(), "scanned transaction rows")
	})

	t.Run("query plan uses ordered covering index migration is idempotent and read-only legacy partitions work", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
		})
		t1 := base.Add(1 * time.Second)
		t2 := base.Add(2 * time.Second)
		t3 := base.Add(3 * time.Second)
		ingestTransactions(t, store,
			makeTraceTransaction("q1", "trace-1", "1", "op", "http", "ok", t1.Add(-10*time.Millisecond), t1, "api", "", "", "", nil, nil),
			makeTraceTransaction("q2", "trace-2", "2", "op", "http", "ok", t2.Add(-10*time.Millisecond), t2, "api", "", "", "", nil, nil),
			makeTraceTransaction("q3", "trace-3", "1", "op", "http", "ok", t3.Add(-10*time.Millisecond), t3, "api", "", "", "", nil, nil),
		)

		day := base.Format(dayLayout)
		err := store.withReadPartition(day, func(db *sql.DB) error {
			allProjectPlan := strings.Join(explainQueryPlanLines(
				t,
				db,
				`SELECT trace_id, ts_ns FROM transactions WHERE trace_id != '' AND ts_ns >= ? AND ts_ns <= ? ORDER BY ts_ns DESC, trace_id ASC`,
				base.Add(-time.Minute).UnixNano(),
				base.Add(time.Minute).UnixNano(),
			), " | ")
			assert.Contains(t, allProjectPlan, "COVERING INDEX idx_tx_ts", "plan=%s", allProjectPlan)
			assert.NotContains(t, allProjectPlan, "TEMP B-TREE", "plan=%s", allProjectPlan)

			projectPlan := strings.Join(explainQueryPlanLines(
				t,
				db,
				`SELECT trace_id, ts_ns FROM transactions WHERE trace_id != '' AND project_id = ? AND ts_ns >= ? AND ts_ns <= ? ORDER BY ts_ns DESC, trace_id ASC`,
				"1",
				base.Add(-time.Minute).UnixNano(),
				base.Add(time.Minute).UnixNano(),
			), " | ")
			assert.Contains(t, projectPlan, "idx_tx_proj", "plan=%s", projectPlan)
			return nil
		})
		require.NoError(t, err)

		// Pre-upgrade partition without idx_tx_ts works read-only and migrates idempotently.
		legacyStore := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
		})
		legacyDay := "2026-12-06"
		legacyBase := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
		legacyDB, err := openWriterDB(legacyStore.partitionPath(legacyDay))
		require.NoError(t, err)
		_, err = legacyDB.Exec(partitionSchemaSQL)
		require.NoError(t, err)

		for index := range 3 {
			ts := legacyBase.Add(time.Duration(index+1) * time.Second)
			_, execErr := legacyDB.Exec(`
				INSERT INTO transactions (
					event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
					service, server_id, environment, release, span_count, tags_json, payload_zstd,
					summary_version, start_ns, error_count, services_json
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`,
				fmt.Sprintf("leg-%d", index), fmt.Sprintf("trace-leg-%d", index), "sp", ts.UnixNano(), "1",
				"GET /leg", "http.server", "ok", 10.0, "api", "s1", "prod", "1.0", 1, "{}", []byte{},
				1, ts.Add(-10*time.Millisecond).UnixNano(), 0, `["api"]`,
			)
			require.NoError(t, execErr)
		}
		require.NoError(t, legacyDB.Close())

		// Read-only partial query works without idx_tx_ts and does not mutate the partition.
		legacyPage, err := legacyStore.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			From:         legacyBase.Add(-time.Minute),
			To:           legacyBase.Add(time.Minute),
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, legacyPage.Coverage)
		assert.True(t, legacyPage.Coverage.Partial)
		require.Len(t, legacyPage.Traces, 2)
		assert.Equal(t, []string{"trace-leg-2", "trace-leg-1"}, []string{legacyPage.Traces[0].TraceID, legacyPage.Traces[1].TraceID})

		// Idempotent index migration installs idx_tx_ts cleanly.
		migrateDB, err := openWriterDB(legacyStore.partitionPath(legacyDay))
		require.NoError(t, err)
		defer func() { _ = migrateDB.Close() }()
		require.NoError(t, ensureTransactionTimeIndex(ctx, migrateDB))
		require.NoError(t, ensureTransactionTimeIndex(ctx, migrateDB))
		planAfter := strings.Join(explainQueryPlanLines(
			t,
			migrateDB,
			`SELECT trace_id, ts_ns FROM transactions WHERE trace_id != '' AND ts_ns >= ? AND ts_ns <= ? ORDER BY ts_ns DESC, trace_id ASC`,
			legacyBase.Add(-time.Minute).UnixNano(),
			legacyBase.Add(time.Minute).UnixNano(),
		), " | ")
		assert.Contains(t, planAfter, "COVERING INDEX idx_tx_ts")
	})
}
