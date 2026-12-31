// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func openTraceTestStore(t *testing.T, overrides func(*config.StorageConfig)) *Store {
	t.Helper()
	return openTestStore(t, overrides, fixedClock(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)))
}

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
	store := openTraceTestStore(t, nil)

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
	store := openTraceTestStore(t, nil)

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
	store := openTraceTestStore(t, nil)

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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		singleTraceStore := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		store := openTraceTestStore(t, nil)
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
		store := openTraceTestStore(t, nil)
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
		store := openTraceTestStore(t, nil)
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
		store := openTraceTestStore(t, nil)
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
		negStore := openTraceTestStore(t, nil)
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
			store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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

		// 2. partial=true, has_more=true -> paginate limit=1 across all 3 covered traces (filtered query uses baseline partial coverage).
		var collected []model.TraceSummary
		var firstCoverage *model.TraceQueryCoverage
		cursor := ""
		for pageNum := range 4 {
			page, pageErr := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
				Project:      "1",
				From:         winFrom,
				To:           winTo,
				Services:     []string{"api"},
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
			Project:  "1",
			From:     firstCoverage.EffectiveFrom,
			To:       firstCoverage.EffectiveTo,
			Services: []string{"api"},
		})
		require.NoError(t, err)
		assert.Equal(t, refPage.Traces, collected)

		// 3. Omitted from/to on page 1 reuses resolved bounds on page 2 even after clock advances.
		defaultPage1, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project:      "1",
			Services:     []string{"api"},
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
			Services:     []string{"api"},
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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
		legacyStore := openTraceTestStore(t, func(cfg *config.StorageConfig) {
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

func seedBulkUniqueTraces(
	tb testing.TB,
	store *Store,
	count int,
	windowStart time.Time,
	windowDuration time.Duration,
	projectIDs []string,
) {
	tb.Helper()
	require.Positive(tb, count)
	require.NotEmpty(tb, projectIDs)

	stepNS := max(windowDuration.Nanoseconds()/int64(max(count, 1)), 1)

	type bulkRow struct {
		eventID   string
		traceID   string
		tsNS      int64
		startNS   int64
		projectID string
		name      string
	}
	byDay := make(map[string][]bulkRow)
	startNSBase := windowStart.UTC().UnixNano()
	for index := range count {
		endNS := startNSBase + int64(index)*stepNS
		startNS := endNS - int64(10*time.Millisecond)
		day := time.Unix(0, endNS).UTC().Format(dayLayout)
		projectID := projectIDs[index%len(projectIDs)]
		byDay[day] = append(byDay[day], bulkRow{
			eventID:   fmt.Sprintf("bulk-evt-%06d", index),
			traceID:   fmt.Sprintf("bulk-trace-%06d", index),
			tsNS:      endNS,
			startNS:   startNS,
			projectID: projectID,
			name:      fmt.Sprintf("GET /items/%06d", index),
		})
	}

	const insertSQL = `
		INSERT INTO transactions (
			event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
			service, server_id, environment, release, span_count, tags_json, payload_zstd,
			summary_version, start_ns, error_count, services_json
		) VALUES (?, ?, ?, ?, ?, ?, 'http.server', 'ok', 10.0, 'api', 'srv-1', 'prod', '1.0', 1, '{}', X'', 1, ?, 0, '["api"]')
	`

	for day, rows := range byDay {
		db, err := store.getOrOpenWritePartition(day)
		require.NoError(tb, err)
		tx, err := db.Begin()
		require.NoError(tb, err)
		stmt, err := tx.Prepare(insertSQL)
		require.NoError(tb, err)
		for _, row := range rows {
			_, execErr := stmt.Exec(
				row.eventID,
				row.traceID,
				"sp-"+row.eventID,
				row.tsNS,
				row.projectID,
				row.name,
				row.startNS,
			)
			require.NoError(tb, execErr)
		}
		require.NoError(tb, stmt.Close())
		require.NoError(tb, tx.Commit())
		require.NoError(tb, store.closeWritePartition(day))
		require.NoError(tb, store.closeReadPartition(day))
	}
}

func assertOrderedCoveringPlan(t *testing.T, db *sql.DB, expectedIndex string, querySQL string, args ...any) {
	t.Helper()
	plan := strings.Join(explainQueryPlanLines(t, db, querySQL, args...), " | ")
	assert.Contains(t, plan, "COVERING INDEX "+expectedIndex, "sql=%s plan=%s", querySQL, plan)
	assert.NotContains(t, plan, "SCAN ", "sql=%s plan=%s", querySQL, plan)
	assert.NotContains(t, plan, "TEMP B-TREE", "sql=%s plan=%s", querySQL, plan)
}

func collectAllTracePagesWithOptions(
	t *testing.T,
	ctx context.Context,
	store *Store,
	baseQuery model.TraceSummaryQuery,
	options traceQueryOptions,
) ([]model.TraceSummary, []traceQueryWorkStats) {
	t.Helper()

	var (
		collected []model.TraceSummary
		allStats  []traceQueryWorkStats
		seenIDs   = make(map[string]struct{})
		cursor    string
		firstCov  *model.TraceQueryCoverage
	)

	for pageNum := range 10000 {
		query := baseQuery
		query.Cursor = cursor
		page, stats, err := store.queryTraceSummariesWithStats(ctx, query, options)
		require.NoError(t, err, "page=%d", pageNum)
		allStats = append(allStats, stats)

		if baseQuery.AllowPartial {
			require.NotNil(t, page.Coverage, "page=%d", pageNum)
			if firstCov == nil {
				firstCov = page.Coverage
			} else {
				assert.Equal(t, firstCov.RequestedFrom, page.Coverage.RequestedFrom, "page=%d", pageNum)
				assert.Equal(t, firstCov.RequestedTo, page.Coverage.RequestedTo, "page=%d", pageNum)
				assert.Equal(t, firstCov.EffectiveFrom, page.Coverage.EffectiveFrom, "page=%d", pageNum)
				assert.Equal(t, firstCov.EffectiveTo, page.Coverage.EffectiveTo, "page=%d", pageNum)
				assert.Equal(t, firstCov.Partial, page.Coverage.Partial, "page=%d", pageNum)
			}
		} else {
			assert.Nil(t, page.Coverage, "page=%d", pageNum)
		}

		for _, trace := range page.Traces {
			_, dup := seenIDs[trace.TraceID]
			require.False(t, dup, "duplicate trace_id %q on page %d", trace.TraceID, pageNum)
			seenIDs[trace.TraceID] = struct{}{}
			collected = append(collected, trace)
		}

		if !page.HasMore {
			assert.Empty(t, page.NextCursor, "page=%d", pageNum)
			return collected, allStats
		}
		require.NotEmpty(t, page.NextCursor, "page=%d", pageNum)
		require.NotEqual(t, cursor, page.NextCursor, "cursor stalled on page %d", pageNum)
		cursor = page.NextCursor
	}
	t.Fatalf("pagination exceeded 10000 pages")
	return nil, nil
}

func TestQueryTraceSummariesRecent100kAndQueryPlans(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTraceTestStore(t, nil) // Default budgets: 10,000 materialized traces, 100,000 scan rows.

	const totalTraces = 100_000
	winStart := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	winEnd := winStart.Add(24 * time.Hour)
	seedBulkUniqueTraces(t, store, totalTraces, winStart, 24*time.Hour-time.Millisecond, []string{"1", "2"})

	// Verify EXPLAIN QUERY PLAN for all-project and scoped ordered seeks and probes on the 100k partition.
	newestDay := winEnd.Format(dayLayout)
	err := store.withReadPartition(newestDay, func(db *sql.DB) error {
		fromNS := winStart.UnixNano()
		toNS := winEnd.UnixNano()
		cursorTS := winEnd.Add(-time.Minute).UnixNano()

		for _, tc := range []struct {
			name          string
			expectedIndex string
			builder       func() (string, []any, error)
		}{
			{
				name:          "all-project probe",
				expectedIndex: "idx_tx_ts",
				builder:       func() (string, []any, error) { return recentTraceAfterToProbeSelect("", toNS).ToSql() },
			},
			{
				name:          "all-project first page range",
				expectedIndex: "idx_tx_ts",
				builder:       func() (string, []any, error) { return recentTraceRangeSeekSelect("", fromNS, toNS, false).ToSql() },
			},
			{
				name:          "all-project tie seek",
				expectedIndex: "idx_tx_ts",
				builder: func() (string, []any, error) {
					return recentTraceTieSeekSelect("", cursorTS, "bulk-trace-099950").ToSql()
				},
			},
			{
				name:          "all-project older range",
				expectedIndex: "idx_tx_ts",
				builder:       func() (string, []any, error) { return recentTraceRangeSeekSelect("", fromNS, cursorTS, true).ToSql() },
			},
			{
				name:          "scoped probe",
				expectedIndex: "idx_tx_proj_ts",
				builder:       func() (string, []any, error) { return recentTraceAfterToProbeSelect("1", toNS).ToSql() },
			},
			{
				name:          "scoped first page range",
				expectedIndex: "idx_tx_proj_ts",
				builder:       func() (string, []any, error) { return recentTraceRangeSeekSelect("1", fromNS, toNS, false).ToSql() },
			},
			{
				name:          "scoped tie seek",
				expectedIndex: "idx_tx_proj_ts",
				builder: func() (string, []any, error) {
					return recentTraceTieSeekSelect("1", cursorTS, "bulk-trace-099950").ToSql()
				},
			},
			{
				name:          "scoped older range",
				expectedIndex: "idx_tx_proj_ts",
				builder:       func() (string, []any, error) { return recentTraceRangeSeekSelect("1", fromNS, cursorTS, true).ToSql() },
			},
		} {
			querySQL, args, sqlErr := tc.builder()
			require.NoError(t, sqlErr, tc.name)
			assertOrderedCoveringPlan(t, db, tc.expectedIndex, querySQL, args...)
		}

		// Also verify hydration batch load for a scoped project seeks idx_tx_trace
		// rather than scanning all rows of the project via idx_tx_proj.
		sampleIDs := make([]string, 51)
		for i := range sampleIDs {
			sampleIDs[i] = fmt.Sprintf("bulk-trace-%06d", i)
		}
		batchSQL, batchArgs, batchErr := traceBatchSelect(true, "1", sampleIDs).ToSql()
		require.NoError(t, batchErr)
		batchPlan := strings.Join(explainQueryPlanLines(t, db, batchSQL, batchArgs...), " | ")
		assert.Contains(t, batchPlan, "INDEX idx_tx_trace", "plan=%s", batchPlan)
		assert.NotContains(t, batchPlan, "idx_tx_proj", "plan=%s", batchPlan)
		return nil
	})
	require.NoError(t, err)

	defaultOpts := store.defaultTraceQueryOptions()

	for _, project := range []string{"", "1"} {
		for _, allowPartial := range []bool{false, true} {
			name := fmt.Sprintf("project=%q/allow_partial=%t", project, allowPartial)
			t.Run(name, func(t *testing.T) {
				page1, stats1, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
					Project:      project,
					From:         winStart,
					To:           winEnd,
					Limit:        50,
					AllowPartial: allowPartial,
				}, defaultOpts)
				require.NoError(t, err)
				assert.True(t, stats1.usedRecentFastPath)
				assert.LessOrEqual(t, stats1.candidatesExamined, 100)
				assert.Equal(t, 51, stats1.candidatesExamined)
				assert.Equal(t, 1, stats1.hydrationBatches)
				assert.LessOrEqual(t, stats1.totalScannedRows, 200)
				require.Len(t, page1.Traces, 50)
				assert.True(t, page1.HasMore)
				assert.NotEmpty(t, page1.NextCursor)

				page2, stats2, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
					Project:      project,
					From:         winStart,
					To:           winEnd,
					Limit:        50,
					Cursor:       page1.NextCursor,
					AllowPartial: allowPartial,
				}, defaultOpts)
				require.NoError(t, err)
				assert.True(t, stats2.usedRecentFastPath)
				assert.LessOrEqual(t, stats2.candidatesExamined, 100)
				assert.Equal(t, 51, stats2.candidatesExamined)
				assert.Equal(t, 1, stats2.hydrationBatches)
				assert.LessOrEqual(t, stats2.totalScannedRows, 200)
				require.Len(t, page2.Traces, 50)
				assert.True(t, page2.HasMore)
				assert.NotEmpty(t, page2.NextCursor)

				if allowPartial {
					for pageIdx, cov := range []*model.TraceQueryCoverage{page1.Coverage, page2.Coverage} {
						require.NotNil(t, cov, "page=%d", pageIdx+1)
						assert.False(t, cov.Partial)
						assert.Empty(t, cov.Reason)
						assert.Equal(t, winStart, cov.RequestedFrom)
						assert.Equal(t, winEnd, cov.RequestedTo)
						assert.Equal(t, winStart, cov.EffectiveFrom)
						assert.Equal(t, winEnd, cov.EffectiveTo)
						assert.Equal(t, 51, cov.CandidatesExamined)
						assert.Equal(t, config.DefaultMaxTraceMaterializedTraces, cov.CandidateLimit)
					}
				} else {
					assert.Nil(t, page1.Coverage)
					assert.Nil(t, page2.Coverage)
				}

				// Verify exact trace IDs of the top 100 traces in descending timestamp order.
				step := 1
				startIdx := totalTraces - 1
				if project == "1" {
					step = 2
					startIdx = totalTraces - 2 // even indices are project "1"
				}
				combined := append(slices.Clone(page1.Traces), page2.Traces...)
				for pos, summary := range combined {
					expectedIdx := startIdx - pos*step
					assert.Equal(t, fmt.Sprintf("bulk-trace-%06d", expectedIdx), summary.TraceID, "pos=%d", pos)
					assert.Equal(t, 1, summary.TransactionCount)
					assert.Equal(t, 1, summary.SpanCount)
					assert.Equal(t, []string{"api"}, summary.Services)
				}
			})
		}
	}
}

func TestQueryTraceSummariesRecentEdgeCases(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	t.Run("match counts 0 49 50 and 51", func(t *testing.T) {
		for _, count := range []int{0, 49, 50, 51} {
			for _, allowPartial := range []bool{false, true} {
				store := openTraceTestStore(t, nil)
				winFrom := base.Add(-time.Hour)
				winTo := base
				if count > 0 {
					seedBulkUniqueTraces(t, store, count, winFrom, 30*time.Minute, []string{"1"})
				}

				defaultOpts := store.defaultTraceQueryOptions()
				page1, stats1, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
					Project:      "1",
					From:         winFrom,
					To:           winTo,
					Limit:        50,
					AllowPartial: allowPartial,
				}, defaultOpts)
				require.NoError(t, err, "count=%d allowPartial=%t", count, allowPartial)
				assert.True(t, stats1.usedRecentFastPath)

				if allowPartial {
					require.NotNil(t, page1.Coverage)
					assert.False(t, page1.Coverage.Partial)
					assert.Equal(t, winFrom, page1.Coverage.EffectiveFrom)
					assert.Equal(t, winTo, page1.Coverage.EffectiveTo)
				}

				switch count {
				case 0:
					assert.Empty(t, page1.Traces)
					assert.False(t, page1.HasMore)
					assert.Empty(t, page1.NextCursor)
				case 49:
					assert.Len(t, page1.Traces, 49)
					assert.False(t, page1.HasMore)
					assert.Empty(t, page1.NextCursor)
				case 50:
					assert.Len(t, page1.Traces, 50)
					assert.False(t, page1.HasMore)
					assert.Empty(t, page1.NextCursor)
				case 51:
					assert.Len(t, page1.Traces, 50)
					assert.True(t, page1.HasMore)
					assert.NotEmpty(t, page1.NextCursor)

					page2, stats2, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
						Project:      "1",
						From:         winFrom,
						To:           winTo,
						Limit:        50,
						Cursor:       page1.NextCursor,
						AllowPartial: allowPartial,
					}, defaultOpts)
					require.NoError(t, err)
					assert.True(t, stats2.usedRecentFastPath)
					assert.Len(t, page2.Traces, 1)
					assert.Equal(t, "bulk-trace-000000", page2.Traces[0].TraceID)
					assert.False(t, page2.HasMore)
					assert.Empty(t, page2.NextCursor)
				}
			}
		}
	})

	t.Run("equal timestamps across pages tie-break by trace_id ASC without skips or duplicates", func(t *testing.T) {
		store := openTraceTestStore(t, nil)
		tieTS := base
		records := make([]model.TransactionRecord, 0, 120)
		for index := range 120 {
			projectID := "1"
			if index%3 == 0 {
				projectID = "2"
			}
			records = append(records, makeTraceTransaction(
				fmt.Sprintf("tie-evt-%03d", index),
				fmt.Sprintf("tie-trace-%03d", index),
				projectID,
				fmt.Sprintf("GET /tie/%03d", index),
				"http.server",
				"ok",
				tieTS.Add(-5*time.Millisecond),
				tieTS,
				"api",
				"srv-1",
				"prod",
				"1.0",
				nil,
				nil,
			))
		}
		ingestTransactions(t, store, records...)

		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)
		refOpts := traceQueryOptions{
			maxScanRows:           1_000_000,
			maxMaterializedTraces: 1_000_000,
			maxLegacyRows:         defaultMaxLegacyTraceDerivationRows,
			maxLegacyPayloadBytes: defaultMaxLegacyTraceDerivationBytes,
			disableRecentFastPath: true,
		}
		defaultOpts := store.defaultTraceQueryOptions()

		for _, project := range []string{"", "1"} {
			for _, limit := range []int{17, 50} {
				for _, allowPartial := range []bool{false, true} {
					q := model.TraceSummaryQuery{
						Project:      project,
						From:         winFrom,
						To:           winTo,
						Limit:        limit,
						AllowPartial: allowPartial,
					}
					got, statsList := collectAllTracePagesWithOptions(t, ctx, store, q, defaultOpts)
					want, _ := collectAllTracePagesWithOptions(t, ctx, store, q, refOpts)
					require.Equal(t, want, got, "project=%q limit=%d allowPartial=%t", project, limit, allowPartial)
					for pageIdx, st := range statsList {
						assert.True(t, st.usedRecentFastPath, "page=%d", pageIdx)
						assert.LessOrEqual(t, st.candidatesExamined, limit+1, "page=%d", pageIdx)
					}
				}
			}
		}
	})

	t.Run("multi-transaction traces prior-page resurrection mixed projects and UTC rollover", func(t *testing.T) {
		store := openTraceTestStore(t, nil)

		midnight := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
		preFrom := midnight.Add(-2 * time.Hour)
		winFrom := midnight.Add(-30 * time.Minute)
		winTo := midnight.Add(30 * time.Minute)

		records := []model.TransactionRecord{
			// trace-a: spans pre-from (error + db-early) + day1 + day2 newest (will resurrect on page 2 & 3).
			makeTraceTransaction("e-a1", "trace-a", "1", "POST /checkout", "http.server", "ok", preFrom, preFrom.Add(50*time.Millisecond), "edge", "s1", "prod", "1.0", nil, []map[string]any{
				{"span_id": "sp1", "status": "internal_error", "data": map[string]any{"service": "db-early"}},
			}),
			makeTraceTransaction("e-a2", "trace-a", "1", "worker.step1", "queue", "ok", midnight.Add(-20*time.Minute), midnight.Add(-15*time.Minute), "worker", "s2", "prod", "1.0", nil, nil),
			makeTraceTransaction("e-a3", "trace-a", "1", "worker.step2", "queue", "ok", midnight.Add(-5*time.Minute), midnight.Add(-2*time.Minute), "worker", "s2", "prod", "1.0", nil, nil),
			makeTraceTransaction("e-a4", "trace-a", "1", "finish", "async", "ok", midnight.Add(5*time.Minute), midnight.Add(10*time.Minute), "notifier", "s3", "prod", "1.0", nil, nil),

			// trace-b: newest right after midnight, plus older row before midnight (resurrects across UTC rollover).
			makeTraceTransaction("e-b1", "trace-b", "1", "old-b", "http.server", "ok", midnight.Add(-10*time.Minute), midnight.Add(-9*time.Minute), "api", "s1", "prod", "1.0", nil, nil),
			makeTraceTransaction("e-b2", "trace-b", "1", "new-b", "http.server", "ok", midnight.Add(-1*time.Millisecond), midnight, "api", "s1", "prod", "1.0", nil, nil),

			// trace-c: exact nanosecond before UTC midnight.
			makeTraceTransaction("e-c1", "trace-c", "1", "utc-prev", "http.server", "ok", midnight.Add(-2*time.Millisecond), midnight.Add(-time.Nanosecond), "api", "s1", "prod", "1.0", nil, nil),

			// trace-shared: same trace_id in project "1" (inside window) and project "2" (AFTER winTo!).
			// Project "1" query must still use fast path (no project "1" activity after winTo);
			// all-project query must fall back to baseline because project "2" has activity after winTo!
			makeTraceTransaction("e-s1", "trace-shared", "1", "proj1-op", "http.server", "ok", midnight.Add(-25*time.Minute), midnight.Add(-24*time.Minute), "p1-svc", "s1", "prod", "1.0", nil, nil),
			makeTraceTransaction("e-s2", "trace-shared", "2", "proj2-late", "http.server", "ok", winTo.Add(time.Second), winTo.Add(2*time.Second), "p2-svc", "s9", "prod", "2.0", nil, nil),

			// Empty trace_id after winTo in project "1" must NOT disqualify project "1" fast path.
			makeTraceTransaction("e-empty-late", "", "1", "no-trace", "http.server", "ok", winTo.Add(time.Second), winTo.Add(3*time.Second), "api", "s1", "prod", "1.0", nil, nil),
		}
		ingestTransactions(t, store, records...)

		refOpts := traceQueryOptions{
			maxScanRows:           1_000_000,
			maxMaterializedTraces: 1_000_000,
			maxLegacyRows:         defaultMaxLegacyTraceDerivationRows,
			maxLegacyPayloadBytes: defaultMaxLegacyTraceDerivationBytes,
			disableRecentFastPath: true,
		}
		defaultOpts := store.defaultTraceQueryOptions()

		// Project "1" scoped query uses fast path and matches exhaustive reference across limit=1 pagination.
		for _, allowPartial := range []bool{false, true} {
			q := model.TraceSummaryQuery{
				Project:      "1",
				From:         winFrom,
				To:           winTo,
				Limit:        1,
				AllowPartial: allowPartial,
			}
			got, statsList := collectAllTracePagesWithOptions(t, ctx, store, q, defaultOpts)
			want, _ := collectAllTracePagesWithOptions(t, ctx, store, q, refOpts)
			require.Equal(t, want, got)
			require.Len(t, got, 4)
			assert.Equal(t, []string{"trace-a", "trace-b", "trace-c", "trace-shared"}, []string{
				got[0].TraceID, got[1].TraceID, got[2].TraceID, got[3].TraceID,
			})
			assert.Equal(t, 4, got[0].TransactionCount)
			assert.Equal(t, 1, got[0].ErrorCount)
			assert.Equal(t, preFrom, got[0].StartedAt)
			assert.Equal(t, midnight.Add(10*time.Minute), got[0].LastActivityAt)
			assert.Equal(t, []string{"db-early", "edge", "notifier", "worker"}, got[0].Services)
			for _, st := range statsList {
				assert.True(t, st.usedRecentFastPath)
			}
		}

		// All-project query sees project "2" activity after winTo -> falls back to baseline and matches reference.
		allProjQuery := model.TraceSummaryQuery{
			From:  winFrom,
			To:    winTo,
			Limit: 2,
		}
		gotAll, statsAll := collectAllTracePagesWithOptions(t, ctx, store, allProjQuery, defaultOpts)
		wantAll, _ := collectAllTracePagesWithOptions(t, ctx, store, allProjQuery, refOpts)
		require.Equal(t, wantAll, gotAll)
		for _, st := range statsAll {
			assert.False(t, st.usedRecentFastPath)
			assert.GreaterOrEqual(t, st.probeQueries, 1)
			assert.Equal(t, 1, st.probeRows)
		}
	})

	t.Run("prior-page resurrections right before candidate cap do not overshoot needed candidates", func(t *testing.T) {
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)

		// Newest-first stream: A(t9), B(t8), C(t7), A(t6), B(t5), C(t4), D(t3), E(t2), F(t1).
		// With cursor at C(t7), limit=1 (needs D and E), cap=5:
		// A, B, C, D, E are exactly 5 distinct candidates; must succeed without reading F.
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 5
		})
		ts := func(sec int) time.Time { return base.Add(time.Duration(sec) * time.Second) }
		ingestTransactions(t, store,
			makeTraceTransaction("rc-a-new", "trace-A", "1", "op", "http", "ok", ts(9).Add(-time.Millisecond), ts(9), "api", "", "", "", nil, nil),
			makeTraceTransaction("rc-b-new", "trace-B", "1", "op", "http", "ok", ts(8).Add(-time.Millisecond), ts(8), "api", "", "", "", nil, nil),
			makeTraceTransaction("rc-c-new", "trace-C", "1", "op", "http", "ok", ts(7).Add(-time.Millisecond), ts(7), "api", "", "", "", nil, nil),
			makeTraceTransaction("rc-a-old", "trace-A", "1", "op", "http", "ok", ts(6).Add(-time.Millisecond), ts(6), "api", "", "", "", nil, nil),
			makeTraceTransaction("rc-b-old", "trace-B", "1", "op", "http", "ok", ts(5).Add(-time.Millisecond), ts(5), "api", "", "", "", nil, nil),
			makeTraceTransaction("rc-c-old", "trace-C", "1", "op", "http", "ok", ts(4).Add(-time.Millisecond), ts(4), "api", "", "", "", nil, nil),
			makeTraceTransaction("rc-d", "trace-D", "1", "op", "http", "ok", ts(3).Add(-time.Millisecond), ts(3), "api", "", "", "", nil, nil),
			makeTraceTransaction("rc-e", "trace-E", "1", "op", "http", "ok", ts(2).Add(-time.Millisecond), ts(2), "api", "", "", "", nil, nil),
			makeTraceTransaction("rc-f", "trace-F", "1", "op", "http", "ok", ts(1).Add(-time.Millisecond), ts(1), "api", "", "", "", nil, nil),
		)

		defaultOpts := store.defaultTraceQueryOptions()
		for _, allowPartial := range []bool{false, true} {
			// Advance pages 1..3 (A, B, C) to obtain a real cursor at C(t7).
			cursor := ""
			for expectedIdx, expectedID := range []string{"trace-A", "trace-B", "trace-C"} {
				p, st, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
					Project:      "1",
					From:         winFrom,
					To:           winTo,
					Limit:        1,
					Cursor:       cursor,
					AllowPartial: allowPartial,
				}, defaultOpts)
				require.NoError(t, err, "allowPartial=%t step=%d", allowPartial, expectedIdx)
				assert.True(t, st.usedRecentFastPath)
				require.Len(t, p.Traces, 1)
				assert.Equal(t, expectedID, p.Traces[0].TraceID)
				require.True(t, p.HasMore)
				cursor = p.NextCursor
			}

			// Page 4 from C(t7): A, B, C resurrect, then D and E fit exactly in cap=5.
			page4, stats4, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
				Project:      "1",
				From:         winFrom,
				To:           winTo,
				Limit:        1,
				Cursor:       cursor,
				AllowPartial: allowPartial,
			}, defaultOpts)
			require.NoError(t, err, "allowPartial=%t", allowPartial)
			assert.True(t, stats4.usedRecentFastPath)
			assert.Equal(t, 5, stats4.candidatesExamined)
			require.Len(t, page4.Traces, 1)
			assert.Equal(t, "trace-D", page4.Traces[0].TraceID)
			assert.True(t, page4.HasMore)
			assert.NotEmpty(t, page4.NextCursor)
			if allowPartial {
				require.NotNil(t, page4.Coverage)
				assert.False(t, page4.Coverage.Partial)
				assert.Equal(t, 5, page4.Coverage.CandidatesExamined)
				assert.Equal(t, winFrom, page4.Coverage.EffectiveFrom)
			}

			// With limit=2 from C(t7), proving has_more requires D, E, and F (6 > cap 5) -> must fail closed.
			overPage, _, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
				Project:      "1",
				From:         winFrom,
				To:           winTo,
				Limit:        2,
				Cursor:       cursor,
				AllowPartial: allowPartial,
			}, defaultOpts)
			require.ErrorIs(t, err, ErrQueryBudgetExceeded, "allowPartial=%t", allowPartial)
			assert.Nil(t, overPage)
		}

		// Without F (only D, E + extra older rows of already-seen A, B after E),
		// limit=2 from C(t7) reaches EOF cleanly with 5 candidates and has_more=false.
		eofStore := openTraceTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 5
		})
		ingestTransactions(t, eofStore,
			makeTraceTransaction("eof-a-new", "trace-A", "1", "op", "http", "ok", ts(10).Add(-time.Millisecond), ts(10), "api", "", "", "", nil, nil),
			makeTraceTransaction("eof-b-new", "trace-B", "1", "op", "http", "ok", ts(9).Add(-time.Millisecond), ts(9), "api", "", "", "", nil, nil),
			makeTraceTransaction("eof-c-new", "trace-C", "1", "op", "http", "ok", ts(8).Add(-time.Millisecond), ts(8), "api", "", "", "", nil, nil),
			makeTraceTransaction("eof-a-old1", "trace-A", "1", "op", "http", "ok", ts(7).Add(-time.Millisecond), ts(7), "api", "", "", "", nil, nil),
			makeTraceTransaction("eof-b-old1", "trace-B", "1", "op", "http", "ok", ts(6).Add(-time.Millisecond), ts(6), "api", "", "", "", nil, nil),
			makeTraceTransaction("eof-c-old1", "trace-C", "1", "op", "http", "ok", ts(5).Add(-time.Millisecond), ts(5), "api", "", "", "", nil, nil),
			makeTraceTransaction("eof-d", "trace-D", "1", "op", "http", "ok", ts(4).Add(-time.Millisecond), ts(4), "api", "", "", "", nil, nil),
			makeTraceTransaction("eof-e", "trace-E", "1", "op", "http", "ok", ts(3).Add(-time.Millisecond), ts(3), "api", "", "", "", nil, nil),
			makeTraceTransaction("eof-a-old2", "trace-A", "1", "op", "http", "ok", ts(2).Add(-time.Millisecond), ts(2), "api", "", "", "", nil, nil),
			makeTraceTransaction("eof-b-old2", "trace-B", "1", "op", "http", "ok", ts(1).Add(-time.Millisecond), ts(1), "api", "", "", "", nil, nil),
		)
		eofOpts := eofStore.defaultTraceQueryOptions()
		pC, err := eofStore.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    winFrom,
			To:      winTo,
			Limit:   3,
		})
		require.NoError(t, err)
		require.True(t, pC.HasMore)
		eofPage, eofStats, err := eofStore.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    winFrom,
			To:      winTo,
			Limit:   2,
			Cursor:  pC.NextCursor,
		}, eofOpts)
		require.NoError(t, err)
		assert.True(t, eofStats.usedRecentFastPath)
		assert.Equal(t, 5, eofStats.candidatesExamined)
		assert.False(t, eofPage.HasMore)
		assert.Empty(t, eofPage.NextCursor)
		require.Len(t, eofPage.Traces, 2)
		assert.Equal(t, []string{"trace-D", "trace-E"}, []string{eofPage.Traces[0].TraceID, eofPage.Traces[1].TraceID})
	})
}

func TestQueryTraceSummariesRecentFallbackAndFailClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	t.Run("future-dated partition activity after to triggers baseline fallback", func(t *testing.T) {
		store := openTraceTestStore(t, nil)
		winFrom := base.Add(-time.Hour)
		winTo := base
		futureDayTS := base.Add(48 * time.Hour)

		ingestTransactions(t, store,
			makeTraceTransaction("f1", "trace-1", "1", "op", "http", "ok", base.Add(-5*time.Minute), base.Add(-4*time.Minute), "api", "", "", "", nil, nil),
			makeTraceTransaction("f2", "trace-2", "1", "op", "http", "ok", base.Add(-3*time.Minute), base.Add(-2*time.Minute), "api", "", "", "", nil, nil),
			makeTraceTransaction("f3", "trace-1", "1", "op-future", "http", "ok", futureDayTS.Add(-time.Second), futureDayTS, "api", "", "", "", nil, nil),
		)

		page, stats, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    winFrom,
			To:      winTo,
			Limit:   10,
		}, store.defaultTraceQueryOptions())
		require.NoError(t, err)
		assert.False(t, stats.usedRecentFastPath)
		assert.GreaterOrEqual(t, stats.probeQueries, 1)
		assert.Equal(t, 1, stats.probeRows)
		require.Len(t, page.Traces, 2)
		// trace-1 has future-day activity so it ranks first with futureDayTS.
		assert.Equal(t, "trace-1", page.Traces[0].TraceID)
		assert.Equal(t, futureDayTS, page.Traces[0].LastActivityAt)
	})

	t.Run("filtered queries stay on baseline path", func(t *testing.T) {
		store := openTraceTestStore(t, nil)
		ingestTransactions(t, store,
			makeTraceTransaction("fl1", "trace-1", "1", "GET /orders", "http.server", "internal_error", base.Add(-50*time.Millisecond), base, "api", "srv-1", "prod", "1.0", map[string]string{"k": "v"}, nil),
		)

		minZero := 0.0
		maxThousand := 1000.0
		filteredQueries := []model.TraceSummaryQuery{
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), Search: "orders"},
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), Services: []string{"api"}},
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), Environment: "prod"},
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), Release: "1.0"},
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), Ops: []string{"http.server"}},
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), ServerID: "srv-1"},
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), ErrorsOnly: true},
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), MinDurationMs: &minZero},
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), MaxDurationMs: &maxThousand},
			{From: base.Add(-time.Minute), To: base.Add(time.Minute), Tags: []model.TraceTagFilter{{Key: "k", Value: "v"}}},
		}
		for idx, q := range filteredQueries {
			page, stats, err := store.queryTraceSummariesWithStats(ctx, q, store.defaultTraceQueryOptions())
			require.NoError(t, err, "case=%d", idx)
			assert.False(t, stats.usedRecentFastPath, "case=%d", idx)
			assert.Equal(t, 0, stats.probeQueries, "case=%d", idx)
			require.Len(t, page.Traces, 1, "case=%d", idx)
		}
	})

	t.Run("legacy and pre-528 read-only partitions fall back safely without mutating and archives work", func(t *testing.T) {
		legacyStore := openTraceTestStore(t, nil)
		legacyDay := "2026-12-06"
		legacyBase := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
		legacyPath := legacyStore.partitionPath(legacyDay)

		// Create a pre-528 partition that has idx_tx_ts ONLY (no idx_tx_proj_ts).
		db, err := openWriterDB(legacyPath)
		require.NoError(t, err)
		_, err = db.Exec(partitionSchemaSQL)
		require.NoError(t, err)
		_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_tx_ts ON transactions(ts_ns DESC, trace_id ASC) WHERE trace_id != '';`)
		require.NoError(t, err)
		for idx := range 5 {
			ts := legacyBase.Add(time.Duration(idx+1) * time.Second)
			_, execErr := db.Exec(`
				INSERT INTO transactions (
					event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
					service, server_id, environment, release, span_count, tags_json, payload_zstd,
					summary_version, start_ns, error_count, services_json
				) VALUES (?, ?, 'sp', ?, '1', 'GET /leg', 'http.server', 'ok', 10.0, 'api', 's1', 'prod', '1.0', 1, '{}', X'', 1, ?, 0, '["api"]')
			`, fmt.Sprintf("pre-%d", idx), fmt.Sprintf("trace-pre-%d", idx), ts.UnixNano(), ts.Add(-10*time.Millisecond).UnixNano())
			require.NoError(t, execErr)
		}
		require.NoError(t, db.Close())

		// All-project query has idx_tx_ts -> uses fast path.
		allPage, allStats, err := legacyStore.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			From:  legacyBase.Add(-time.Minute),
			To:    legacyBase.Add(time.Minute),
			Limit: 2,
		}, legacyStore.defaultTraceQueryOptions())
		require.NoError(t, err)
		assert.True(t, allStats.usedRecentFastPath)
		require.Len(t, allPage.Traces, 2)

		// Scoped query lacks idx_tx_proj_ts -> falls back to baseline without writing partition.
		scopedPage, scopedStats, err := legacyStore.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    legacyBase.Add(-time.Minute),
			To:      legacyBase.Add(time.Minute),
			Limit:   2,
		}, legacyStore.defaultTraceQueryOptions())
		require.NoError(t, err)
		assert.False(t, scopedStats.usedRecentFastPath)
		assert.Equal(t, 0, scopedStats.probeQueries)
		assert.Equal(t, allPage.Traces, scopedPage.Traces)

		// Open read-only archive before migration: all-project uses fast path, scoped falls back cleanly.
		archBefore, err := OpenArchive(legacyPath)
		require.NoError(t, err)
		defer func() { _ = archBefore.Close() }()
		archAll, archAllStats, err := archBefore.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			From:  legacyBase.Add(-time.Minute),
			To:    legacyBase.Add(time.Minute),
			Limit: 2,
		}, archBefore.defaultTraceQueryOptions())
		require.NoError(t, err)
		assert.True(t, archAllStats.usedRecentFastPath)
		assert.Equal(t, allPage.Traces, archAll.Traces)

		archScoped, archScopedStats, err := archBefore.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    legacyBase.Add(-time.Minute),
			To:      legacyBase.Add(time.Minute),
			Limit:   2,
		}, archBefore.defaultTraceQueryOptions())
		require.NoError(t, err)
		assert.False(t, archScopedStats.usedRecentFastPath)
		assert.Equal(t, allPage.Traces, archScoped.Traces)
		require.NoError(t, archBefore.Close())

		// Idempotent migration adds idx_tx_proj_ts; after reader refresh, scoped query uses fast path and covering index.
		require.NoError(t, legacyStore.closeReadPartition(legacyDay))
		migDB, err := openWriterDB(legacyPath)
		require.NoError(t, err)
		require.NoError(t, ensureTransactionTimeIndex(ctx, migDB))
		require.NoError(t, ensureTransactionTimeIndex(ctx, migDB))
		querySQL, args, err := recentTraceRangeSeekSelect("1", legacyBase.Add(-time.Minute).UnixNano(), legacyBase.Add(time.Minute).UnixNano(), false).ToSql()
		require.NoError(t, err)
		assertOrderedCoveringPlan(t, migDB, "idx_tx_proj_ts", querySQL, args...)
		require.NoError(t, migDB.Close())

		scopedAfter, scopedAfterStats, err := legacyStore.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    legacyBase.Add(-time.Minute),
			To:      legacyBase.Add(time.Minute),
			Limit:   2,
		}, legacyStore.defaultTraceQueryOptions())
		require.NoError(t, err)
		assert.True(t, scopedAfterStats.usedRecentFastPath)
		assert.Equal(t, allPage.Traces, scopedAfter.Traces)
	})

	t.Run("previously full v2 cursor fails closed without narrowing when later activity arrives above cap", func(t *testing.T) {
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 3
		})
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)
		seedBulkUniqueTraces(t, store, 5, base, 10*time.Second, []string{"1"})

		// Page 1 succeeds with full coverage (partial=false, limit=1, 2 candidates <= cap 3).
		page1, stats1, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			Limit:        1,
			AllowPartial: true,
		}, store.defaultTraceQueryOptions())
		require.NoError(t, err)
		assert.True(t, stats1.usedRecentFastPath)
		require.NotNil(t, page1.Coverage)
		assert.False(t, page1.Coverage.Partial)
		assert.Equal(t, winFrom, page1.Coverage.EffectiveFrom)
		require.True(t, page1.HasMore)

		// Now activity arrives AFTER winTo, forcing baseline fallback on page 2.
		// Because page 1's cursor pinned effective_from == requested_from and there are 5 > 3 traces,
		// page 2 MUST fail closed with ErrQueryBudgetExceeded instead of silently narrowing effective_from.
		ingestTransactions(t, store,
			makeTraceTransaction("late-1", "trace-late", "1", "op", "http", "ok", winTo.Add(time.Second), winTo.Add(2*time.Second), "api", "", "", "", nil, nil),
		)

		page2, stats2, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			Limit:        1,
			Cursor:       page1.NextCursor,
			AllowPartial: true,
		}, store.defaultTraceQueryOptions())
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, page2)
		assert.False(t, stats2.usedRecentFastPath)
		assert.Contains(t, err.Error(), "pinned trace cursor window")
	})

	t.Run("very large trace and legacy derivation budgets fail closed without leaking partial summaries", func(t *testing.T) {
		// 1. Single trace with many cross-day rows exceeds MaxTraceScanRows during hydration.
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 10
			cfg.MaxTraceScanRows = 5
		})
		prevDay := base.Add(-24 * time.Hour)
		records := []model.TransactionRecord{
			makeTraceTransaction("big-in", "trace-big", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base, "api", "", "", "", nil, nil),
		}
		for idx := range 6 {
			ts := prevDay.Add(time.Duration(idx) * time.Second)
			records = append(records, makeTraceTransaction(
				fmt.Sprintf("big-old-%d", idx), "trace-big", "1", "op", "http", "ok", ts.Add(-10*time.Millisecond), ts, "api", "", "", "", nil, nil,
			))
		}
		ingestTransactions(t, store, records...)

		page, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
			Limit:   2,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, page)
		assert.Contains(t, err.Error(), "scanned transaction rows")

		// 2. Legacy derivation row limit is enforced across multiple hydration batches.
		legacyStore := openTraceTestStore(t, nil)
		day := base.Format(dayLayout)
		ingestTransactions(t, legacyStore,
			makeTraceTransaction("lr1", "trace-r1", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(1*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("lr2", "trace-r2", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(2*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("lr3", "trace-r1", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(3*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("lr4", "trace-r3", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(4*time.Second), "api", "", "", "", nil, nil),
		)
		// Mark all rows as legacy summary_version=0 so hydration must derive from payload_zstd.
		wdb, err := legacyStore.getOrOpenWritePartition(day)
		require.NoError(t, err)
		_, err = wdb.Exec(`UPDATE transactions SET summary_version = 0`)
		require.NoError(t, err)
		require.NoError(t, legacyStore.closeWritePartition(day))
		require.NoError(t, legacyStore.closeReadPartition(day))

		opts := legacyStore.defaultTraceQueryOptions()
		opts.maxLegacyRows = 2
		legacyPage, err := legacyStore.queryTraceSummariesWithOptions(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
			Limit:   2,
		}, opts)
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, legacyPage)
		assert.Contains(t, err.Error(), "legacy")
	})

	t.Run("conflicting hydrated rank falls back with remaining budget and never resets budget", func(t *testing.T) {
		store := openTraceTestStore(t, nil)
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)
		ingestTransactions(t, store,
			makeTraceTransaction("cf1", "trace-1", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(1*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("cf2", "trace-2", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(2*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("cf3", "trace-3", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(3*time.Second), "api", "", "", "", nil, nil),
		)

		// Inject a concurrent write after winTo for trace-2 right before hydration.
		injected := false
		opts := store.defaultTraceQueryOptions()
		opts.beforeHydrateBatch = func(batchIndex int) {
			if injected || batchIndex != 0 {
				return
			}
			injected = true
			ingestTransactions(t, store,
				makeTraceTransaction("cf-late", "trace-2", "1", "op-late", "http", "ok", winTo.Add(time.Second), winTo.Add(2*time.Second), "api", "", "", "", nil, nil),
			)
		}

		page, stats, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    winFrom,
			To:      winTo,
			Limit:   2,
		}, opts)
		require.NoError(t, err)
		assert.True(t, injected)
		assert.False(t, stats.usedRecentFastPath, "conflicting hydrated rank must fall back to baseline")
		require.Len(t, page.Traces, 2)
		// trace-2's late transaction makes trace-2 rank #1 in the consistent baseline fallback.
		assert.Equal(t, "trace-2", page.Traces[0].TraceID)
		assert.Equal(t, winTo.Add(2*time.Second), page.Traces[0].LastActivityAt)
		assert.Greater(t, stats.totalScannedRows, stats.probeQueries+stats.streamRows+stats.hydrationRows)

		// Verify tight remaining budget fails instead of resetting scannedRows.
		tightStore := openTraceTestStore(t, nil)
		ingestTransactions(t, tightStore,
			makeTraceTransaction("tf1", "trace-1", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(1*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("tf2", "trace-2", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(2*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("tf3", "trace-3", "1", "op", "http", "ok", base.Add(-10*time.Millisecond), base.Add(3*time.Second), "api", "", "", "", nil, nil),
		)
		tightOpts := tightStore.defaultTraceQueryOptions()
		tightOpts.maxScanRows = 8 // Enough for probe(1)+stream(3)+hydrate(4)=8, NOT enough to reset and run baseline(7 more).
		tightInjected := false
		tightOpts.beforeHydrateBatch = func(batchIndex int) {
			if tightInjected || batchIndex != 0 {
				return
			}
			tightInjected = true
			ingestTransactions(t, tightStore,
				makeTraceTransaction("tf-late", "trace-2", "1", "op-late", "http", "ok", winTo.Add(time.Second), winTo.Add(2*time.Second), "api", "", "", "", nil, nil),
			)
		}
		tightPage, _, err := tightStore.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    winFrom,
			To:      winTo,
			Limit:   2,
		}, tightOpts)
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, tightPage)
	})

	t.Run("unproven cross-day order falls back to baseline", func(t *testing.T) {
		store := openTraceTestStore(t, nil)
		day1 := time.Date(2026, 12, 9, 23, 0, 0, 0, time.UTC)
		day2 := time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)
		ingestTransactions(t, store,
			makeTraceTransaction("uo1", "trace-day1", "1", "op", "http", "ok", day1.Add(-10*time.Millisecond), day1, "api", "", "", "", nil, nil),
			makeTraceTransaction("uo2", "trace-day2", "1", "op", "http", "ok", day2.Add(-10*time.Millisecond), day2, "api", "", "", "", nil, nil),
		)
		// Deliberately inject an out-of-day row (with day2+1m timestamp) into day1's partition DB.
		day1Key := day1.Format(dayLayout)
		wdb, err := store.getOrOpenWritePartition(day1Key)
		require.NoError(t, err)
		anomalousTS := day2.Add(time.Minute)
		_, err = wdb.Exec(`
			INSERT INTO transactions (
				event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
				service, server_id, environment, release, span_count, tags_json, payload_zstd,
				summary_version, start_ns, error_count, services_json
			) VALUES ('uo-bad', 'trace-anomalous', 'sp', ?, '1', 'op', 'http', 'ok', 10.0, 'api', 's1', 'prod', '1.0', 1, '{}', X'', 1, ?, 0, '["api"]')
		`, anomalousTS.UnixNano(), anomalousTS.Add(-10*time.Millisecond).UnixNano())
		require.NoError(t, err)
		require.NoError(t, store.closeWritePartition(day1Key))
		require.NoError(t, store.closeReadPartition(day1Key))

		page, stats, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project: "1",
			From:    day1.Add(-time.Hour),
			To:      day2.Add(time.Hour),
			Limit:   5,
		}, store.defaultTraceQueryOptions())
		require.NoError(t, err)
		assert.False(t, stats.usedRecentFastPath, "out-of-day timestamp must be detected as unproven order and fall back")
		require.Len(t, page.Traces, 3)
		assert.Equal(t, []string{"trace-anomalous", "trace-day2", "trace-day1"}, []string{
			page.Traces[0].TraceID, page.Traces[1].TraceID, page.Traces[2].TraceID,
		})
	})

	t.Run("pinned partial continuation stays on baseline path", func(t *testing.T) {
		store := openTraceTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 3
		})
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)
		ingestTransactions(t, store,
			makeTraceTransaction("pp1", "trace-1", "1", "op", "http", "ok", base.Add(1*time.Second), base.Add(1*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("pp2", "trace-2", "1", "op", "http", "ok", base.Add(2*time.Second), base.Add(2*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("pp3", "trace-3", "1", "op", "http", "ok", base.Add(3*time.Second), base.Add(3*time.Second), "api", "", "", "", nil, nil),
			makeTraceTransaction("pp4", "trace-4", "1", "op", "http", "ok", base.Add(4*time.Second), base.Add(4*time.Second), "api", "", "", "", nil, nil),
		)

		// Obtain a pinned partial v2 cursor via a filtered query (or construct a valid pinned partial cursor for unfiltered).
		filter, err := normalizeTraceFilter(traceFilterInput{Project: "1", From: winFrom, To: winTo}, store.resolveProjectID, base, store.cfg.MaxQueryWindow)
		require.NoError(t, err)
		filterHash, err := computeTraceCursorFilterHash(filter)
		require.NoError(t, err)
		partialCursor, err := model.EncodeTraceCursor(model.TraceCursor{
			Version:         model.TraceCursorVersionCoverage,
			LastActivityNS:  base.Add(4 * time.Second).UnixNano(),
			TraceID:         "trace-4",
			RequestedFromNS: winFrom.UnixNano(),
			RequestedToNS:   winTo.UnixNano(),
			EffectiveFromNS: base.Add(1*time.Second).UnixNano() + 1,
			FilterHash:      filterHash,
		})
		require.NoError(t, err)

		page, stats, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
			Project:      "1",
			From:         winFrom,
			To:           winTo,
			Limit:        1,
			Cursor:       partialCursor,
			AllowPartial: true,
		}, store.defaultTraceQueryOptions())
		require.NoError(t, err)
		assert.False(t, stats.usedRecentFastPath)
		assert.Equal(t, 0, stats.probeQueries)
		require.NotNil(t, page.Coverage)
		assert.True(t, page.Coverage.Partial)
		assert.Equal(t, base.Add(1*time.Second).Add(time.Nanosecond), page.Coverage.EffectiveFrom)
		require.Len(t, page.Traces, 1)
		assert.Equal(t, "trace-3", page.Traces[0].TraceID)
	})
}

func TestQueryTraceSummariesRecentDifferentialAndRandomized(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	rng := rand.New(rand.NewPCG(20260528, 123456789))

	store := openTraceTestStore(t, nil)
	midnight := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	winFrom := midnight.Add(-6 * time.Hour)
	winTo := midnight.Add(6 * time.Hour)

	// Build a rich dataset with multi-day spans, ties, multi-tx traces, pre-from rows, empty trace IDs, and mixed projects.
	const numTraces = 180
	tieBucketTimestamps := []time.Time{
		midnight.Add(-time.Nanosecond),
		midnight,
		midnight.Add(5 * time.Minute),
		midnight.Add(-2 * time.Hour),
	}

	var records []model.TransactionRecord
	eventSeq := 0
	for traceIdx := range numTraces {
		traceID := fmt.Sprintf("rand-trace-%04d", traceIdx)
		projectID := "1"
		if traceIdx%3 == 0 {
			projectID = "2"
		}
		txCount := 1 + rng.IntN(5)
		for txNum := range txCount {
			eventSeq++
			var end time.Time
			switch {
			case txNum == 0 && traceIdx%11 == 0:
				// Activity before winFrom on the earlier day.
				end = winFrom.Add(-time.Duration(1+rng.IntN(3600)) * time.Second)
			case rng.IntN(4) == 0:
				// Shared tie timestamp.
				end = tieBucketTimestamps[rng.IntN(len(tieBucketTimestamps))]
			default:
				offset := time.Duration(rng.Int64N(int64(winTo.Sub(winFrom))))
				end = winFrom.Add(offset)
			}
			dur := time.Duration(1+rng.IntN(500)) * time.Millisecond
			status := "ok"
			if rng.IntN(7) == 0 {
				status = "internal_error"
			}
			svc := fmt.Sprintf("svc-%d", rng.IntN(4))
			records = append(records, makeTraceTransaction(
				fmt.Sprintf("re-%06d", eventSeq),
				traceID,
				projectID,
				fmt.Sprintf("OP %d/%d", traceIdx, txNum),
				"http.server",
				status,
				end.Add(-dur),
				end,
				svc,
				fmt.Sprintf("srv-%d", rng.IntN(3)),
				"prod",
				"1.0",
				nil,
				nil,
			))
		}
		// Occasionally reuse the same trace_id in the other project.
		if traceIdx%19 == 0 {
			eventSeq++
			otherProj := "2"
			if projectID == "2" {
				otherProj = "1"
			}
			end := winFrom.Add(time.Duration(rng.Int64N(int64(winTo.Sub(winFrom)))))
			records = append(records, makeTraceTransaction(
				fmt.Sprintf("re-%06d", eventSeq),
				traceID,
				otherProj,
				"OTHER-PROJ",
				"rpc",
				"ok",
				end.Add(-10*time.Millisecond),
				end,
				"other-svc",
				"srv-9",
				"prod",
				"1.0",
				nil,
				nil,
			))
		}
	}
	// Add empty trace_id noise inside and after the window.
	for i := range 5 {
		eventSeq++
		ts := winTo.Add(time.Duration(i+1) * time.Second)
		records = append(records, makeTraceTransaction(
			fmt.Sprintf("re-%06d", eventSeq), "", "1", "empty-trace", "http", "ok", ts.Add(-time.Millisecond), ts, "api", "", "", "", nil, nil,
		))
	}
	ingestTransactions(t, store, records...)

	refOpts := traceQueryOptions{
		maxScanRows:           1_000_000,
		maxMaterializedTraces: 1_000_000,
		maxLegacyRows:         defaultMaxLegacyTraceDerivationRows,
		maxLegacyPayloadBytes: defaultMaxLegacyTraceDerivationBytes,
		disableRecentFastPath: true,
	}
	defaultOpts := store.defaultTraceQueryOptions()

	pageSizes := []int{1, 2, 3, 7, 13, 50}
	for _, project := range []string{"", "1", "2"} {
		refAll, _ := collectAllTracePagesWithOptions(t, ctx, store, model.TraceSummaryQuery{
			Project: project,
			From:    winFrom,
			To:      winTo,
			Limit:   MaxTraceSummaryLimit,
		}, refOpts)
		require.NotEmpty(t, refAll, "project=%q", project)

		for _, limit := range pageSizes {
			for _, allowPartial := range []bool{false, true} {
				q := model.TraceSummaryQuery{
					Project:      project,
					From:         winFrom,
					To:           winTo,
					Limit:        limit,
					AllowPartial: allowPartial,
				}
				got, statsList := collectAllTracePagesWithOptions(t, ctx, store, q, defaultOpts)
				require.Equal(t, refAll, got, "project=%q limit=%d allowPartial=%t", project, limit, allowPartial)
				for pageIdx, st := range statsList {
					assert.True(t, st.usedRecentFastPath, "project=%q limit=%d allowPartial=%t page=%d", project, limit, allowPartial, pageIdx)
				}
			}
		}
	}
}

func BenchmarkTraceRecentPage(b *testing.B) {
	ctx := context.Background()
	winStart := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	winEnd := winStart.Add(24 * time.Hour)

	for _, size := range []struct {
		name  string
		count int
	}{
		{name: "1k", count: 1_000},
		{name: "10k", count: 10_000},
		{name: "100k", count: 100_000},
	} {
		b.Run(size.name, func(b *testing.B) {
			store, _ := openBenchStore(b, 7, false, time.Second)
			seedBulkUniqueTraces(b, store, size.count, winStart, 24*time.Hour-time.Millisecond, []string{"1", "2"})

			defaultOpts := store.defaultTraceQueryOptions()
			baselineOpts := traceQueryOptions{
				maxScanRows:           size.count*4 + 1000,
				maxMaterializedTraces: size.count + 1000,
				maxLegacyRows:         defaultMaxLegacyTraceDerivationRows,
				maxLegacyPayloadBytes: defaultMaxLegacyTraceDerivationBytes,
				disableRecentFastPath: true,
			}

			// Warm up page 1 to obtain a valid page-2 cursor for the page 2 benchmark.
			warmPage1, _, err := store.queryTraceSummariesWithStats(ctx, model.TraceSummaryQuery{
				From:  winStart,
				To:    winEnd,
				Limit: 50,
			}, defaultOpts)
			require.NoError(b, err)
			require.True(b, warmPage1.HasMore)
			page2Cursor := warmPage1.NextCursor

			runBench := func(b *testing.B, query model.TraceSummaryQuery, opts traceQueryOptions) {
				b.Helper()
				b.ReportAllocs()
				var (
					totalRows       int64
					totalCandidates int64
				)
				b.ResetTimer()
				for range b.N {
					page, stats, queryErr := store.queryTraceSummariesWithStats(ctx, query, opts)
					if queryErr != nil {
						b.Fatalf("query failed: %v", queryErr)
					}
					if len(page.Traces) != 50 {
						b.Fatalf("expected 50 traces, got %d", len(page.Traces))
					}
					totalRows += int64(stats.totalScannedRows)
					totalCandidates += int64(stats.candidatesExamined)
				}
				b.StopTimer()
				b.ReportMetric(float64(totalRows)/float64(b.N), "rows/op")
				b.ReportMetric(float64(totalCandidates)/float64(b.N), "candidates/op")
			}

			b.Run("recent_page1", func(b *testing.B) {
				runBench(b, model.TraceSummaryQuery{
					From:  winStart,
					To:    winEnd,
					Limit: 50,
				}, defaultOpts)
			})
			b.Run("recent_page2", func(b *testing.B) {
				runBench(b, model.TraceSummaryQuery{
					From:   winStart,
					To:     winEnd,
					Limit:  50,
					Cursor: page2Cursor,
				}, defaultOpts)
			})
			b.Run("recent_scoped_page1", func(b *testing.B) {
				runBench(b, model.TraceSummaryQuery{
					Project: "1",
					From:    winStart,
					To:      winEnd,
					Limit:   50,
				}, defaultOpts)
			})
			b.Run("exhaustive_baseline", func(b *testing.B) {
				runBench(b, model.TraceSummaryQuery{
					From:  winStart,
					To:    winEnd,
					Limit: 50,
				}, baselineOpts)
			})
		})
	}
}
