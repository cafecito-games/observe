// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func findTraceFacetField(t *testing.T, resp *model.TraceFacetsResponse, key string) model.TraceFacetField {
	t.Helper()
	for _, field := range resp.Fields {
		if field.Key == key {
			return field
		}
	}
	t.Fatalf("expected trace facet field %q in %+v", key, resp.Fields)
	return model.TraceFacetField{}
}

func assertTraceFacetInvariants(
	t *testing.T,
	resp *model.TraceFacetsResponse,
	expectedMatching int64,
) {
	t.Helper()
	require.NotNil(t, resp)
	assert.Equal(t, expectedMatching, resp.MatchingTraces)
	assert.NotNil(t, resp.Fields)

	promotedOrder := map[string]int{
		"service":     0,
		"environment": 1,
		"operation":   2,
		"release":     3,
		"server_id":   4,
		"outcome":     5,
	}

	seenTag := false
	lastPromotedIdx := -1
	var prevTag *model.TraceFacetField

	for index := range resp.Fields {
		field := resp.Fields[index]
		assert.NotEqual(t, "trace_id", field.Key)
		assert.NotEmpty(t, field.Key)
		assert.NotNil(t, field.Values)
		assert.LessOrEqual(t, field.MatchingTraces, resp.MatchingTraces)

		switch field.Kind {
		case model.TraceFacetFieldPromoted:
			assert.False(t, seenTag, "promoted field %q must precede tag fields", field.Key)
			orderIdx, ok := promotedOrder[field.Key]
			require.True(t, ok, "unexpected promoted field %q", field.Key)
			assert.Greater(t, orderIdx, lastPromotedIdx, "promoted field %q out of order", field.Key)
			lastPromotedIdx = orderIdx
		case model.TraceFacetFieldTag:
			seenTag = true
			if prevTag != nil {
				if prevTag.MatchingTraces == field.MatchingTraces {
					assert.Less(t, prevTag.Key, field.Key, "tag fields with equal coverage must sort lexicographically")
				} else {
					assert.Greater(t, prevTag.MatchingTraces, field.MatchingTraces, "tag fields must sort by descending coverage")
				}
			}
			prevTag = &resp.Fields[index]
		default:
			t.Fatalf("unexpected facet field kind %q", field.Kind)
		}

		for valIndex, value := range field.Values {
			assert.NotEmpty(t, value.Value)
			assert.Positive(t, value.Count)
			assert.LessOrEqual(t, value.Count, field.MatchingTraces)
			assert.LessOrEqual(t, value.Count, resp.MatchingTraces)
			if valIndex > 0 {
				prev := field.Values[valIndex-1]
				if prev.Count == value.Count {
					assert.Less(t, prev.Value, value.Value, "values with equal count must sort in Unicode scalar order")
				} else {
					assert.Greater(t, prev.Count, value.Count, "values must sort by descending count")
				}
			}
		}
	}
}

func TestQueryTraceFacetsPerTraceDeduplicationOrderingAndExclusions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	// Trace A has 2 transactions repeating service/op/env/release/server/tags
	// and also introduces a second service via child span and a second tag value.
	// It also includes trace_id and empty/whitespace tag values that must never appear.
	txA1 := makeTraceTransaction(
		"ev-a1", "trace-a", "proj-1",
		"POST /checkout", "http.server", "ok",
		base, base.Add(100*time.Millisecond),
		"checkout-api", "srv-1", "production", "2026.12.10",
		map[string]string{
			"region":   "us-east",
			"tier":     "pro",
			"trace_id": "should-never-appear",
			"empty":    "",
			"spaces":   "   ",
			"":         "ignored",
			"  ":       "ignored-too",
		},
		[]map[string]any{
			{"span_id": "s1", "status": "ok", "data": map[string]any{"service": "postgres"}},
		},
	)
	txA2 := makeTraceTransaction(
		"ev-a2", "trace-a", "proj-1",
		"charge card", "rpc.client", "ok",
		base.Add(20*time.Millisecond), base.Add(200*time.Millisecond),
		"checkout-api", "srv-1", "production", "2026.12.10",
		map[string]string{
			"region": "us-east",
			"tier":   "enterprise",
			"alpha":  "one",
		},
		[]map[string]any{
			{"span_id": "s2", "status": "internal_error", "attributes": map[string]any{"service": "stripe"}},
		},
	)

	// Trace B is healthy (ok) with 1 transaction.
	txB := makeTraceTransaction(
		"ev-b1", "trace-b", "proj-1",
		"GET /health", "http.server", "ok",
		base.Add(time.Second), base.Add(1050*time.Millisecond),
		"checkout-api", "srv-2", "staging", "2026.12.09",
		map[string]string{
			"region": "eu-west",
			"beta":   "two",
		},
		nil,
	)

	// Trace C belongs to another project and must never leak into proj-1 facets.
	txOtherProject := makeTraceTransaction(
		"ev-c1", "trace-c", "proj-2",
		"POST /other", "http.server", "internal_error",
		base.Add(2*time.Second), base.Add(2100*time.Millisecond),
		"other-svc", "srv-9", "production", "9.9.9",
		map[string]string{"secret": "leaked"},
		nil,
	)

	ingestTransactions(t, store, txA1, txA2, txB, txOtherProject)

	query := model.TraceFacetQuery{
		Project: "proj-1",
		From:    base.Add(-time.Minute),
		To:      base.Add(time.Minute),
	}
	resp, err := store.QueryTraceFacets(ctx, query)
	require.NoError(t, err)
	assertTraceFacetInvariants(t, resp, 2)
	assert.Equal(t, query.From.UTC(), resp.From)
	assert.Equal(t, query.To.UTC(), resp.To)
	assert.False(t, resp.FieldsTruncated)

	// Verify exact field order: 6 promoted fields, then tags by descending coverage then key.
	gotKeys := make([]string, 0, len(resp.Fields))
	for _, field := range resp.Fields {
		gotKeys = append(gotKeys, field.Key)
	}
	assert.Equal(t, []string{
		"service",
		"environment",
		"operation",
		"release",
		"server_id",
		"outcome",
		"region",
		"alpha",
		"beta",
		"tier",
	}, gotKeys)

	// Verify per-trace deduplication: checkout-api appeared in 3 transactions across 2 traces -> count=2.
	serviceField := findTraceFacetField(t, resp, "service")
	assert.Equal(t, model.TraceFacetFieldPromoted, serviceField.Kind)
	assert.Equal(t, int64(2), serviceField.MatchingTraces)
	assert.Equal(t, []model.TraceFacetValue{
		{Value: "checkout-api", Count: 2},
		{Value: "postgres", Count: 1},
		{Value: "stripe", Count: 1},
	}, serviceField.Values)

	opField := findTraceFacetField(t, resp, "operation")
	assert.Equal(t, int64(2), opField.MatchingTraces)
	assert.Equal(t, []model.TraceFacetValue{
		{Value: "http.server", Count: 2},
		{Value: "rpc.client", Count: 1},
	}, opField.Values)

	// Trace A errored only in a child span; outcome must still report error=1, ok=1.
	outcomeField := findTraceFacetField(t, resp, "outcome")
	assert.Equal(t, int64(2), outcomeField.MatchingTraces)
	assert.Equal(t, []model.TraceFacetValue{
		{Value: model.TraceFacetOutcomeError, Count: 1},
		{Value: model.TraceFacetOutcomeOK, Count: 1},
	}, outcomeField.Values)

	// Trace A had two distinct values for tag "tier" (pro, enterprise), so tier coverage is 1 trace.
	tierField := findTraceFacetField(t, resp, "tier")
	assert.Equal(t, model.TraceFacetFieldTag, tierField.Kind)
	assert.Equal(t, int64(1), tierField.MatchingTraces)
	assert.Equal(t, []model.TraceFacetValue{
		{Value: "enterprise", Count: 1},
		{Value: "pro", Count: 1},
	}, tierField.Values)

	// Retrying against the same snapshot produces byte-equivalent JSON.
	respRetry, err := store.QueryTraceFacets(ctx, query)
	require.NoError(t, err)
	raw1, err := json.Marshal(resp)
	require.NoError(t, err)
	raw2, err := json.Marshal(respRetry)
	require.NoError(t, err)
	assert.Equal(t, string(raw1), string(raw2))
}

func TestQueryTraceFacetsContextualNarrowingMatchesSummaries(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)

	tx1 := makeTraceTransaction(
		"ev-1", "trace-1", "proj-1",
		"POST /orders", "http.server", "ok",
		base, base.Add(100*time.Millisecond),
		"orders-api", "srv-a", "production", "1.0.0",
		map[string]string{"region": "us", "tier": "free", "url": "https://api.example.com?a=1"},
		[]map[string]any{
			{"span_id": "s1", "status": "ok", "data": map[string]any{"service": "postgres"}},
		},
	)
	tx2 := makeTraceTransaction(
		"ev-2", "trace-2", "proj-1",
		"Sync inventory", "queue.process", "unknown",
		base.Add(time.Second), base.Add(1500*time.Millisecond),
		"worker", "srv-b", "staging", "2.0.0",
		map[string]string{"region": "eu", "tier": "pro"},
		[]map[string]any{
			{"span_id": "s2", "status": "deadline_exceeded"},
		},
	)
	tx3 := makeTraceTransaction(
		"ev-3", "trace-3", "proj-1",
		"GET /orders/list", "http.server", "internal_error",
		base.Add(2*time.Second), base.Add(2250*time.Millisecond),
		"gateway", "srv-a", "production", "2.0.0",
		map[string]string{"region": "us", "tier": "pro"},
		nil,
	)

	ingestTransactions(t, store, tx1, tx2, tx3)

	min200 := 200.0
	max300 := 300.0

	cases := []struct {
		name           string
		summaryQuery   model.TraceSummaryQuery
		facetQuery     model.TraceFacetQuery
		mustHaveFields []string
	}{
		{
			name: "search narrows facets",
			summaryQuery: model.TraceSummaryQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				Search: "ORDERS",
			},
			facetQuery: model.TraceFacetQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				Search: "ORDERS",
			},
			mustHaveFields: []string{"service", "outcome", "region"},
		},
		{
			name: "repeated services ORed and service field stays editable",
			summaryQuery: model.TraceSummaryQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				Services: []string{"postgres", "worker"},
			},
			facetQuery: model.TraceFacetQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				Services: []string{"postgres", "worker"},
			},
			mustHaveFields: []string{"service", "environment", "operation"},
		},
		{
			name: "errors_only narrows outcome to error only",
			summaryQuery: model.TraceSummaryQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				ErrorsOnly: true,
			},
			facetQuery: model.TraceFacetQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				ErrorsOnly: true,
			},
			mustHaveFields: []string{"outcome"},
		},
		{
			name: "duration range narrows facets",
			summaryQuery: model.TraceSummaryQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				MinDurationMs: &min200,
				MaxDurationMs: &max300,
			},
			facetQuery: model.TraceFacetQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				MinDurationMs: &min200,
				MaxDurationMs: &max300,
			},
			mustHaveFields: []string{"service", "release"},
		},
		{
			name: "repeated exact tag predicates with dedup and equals in value",
			summaryQuery: model.TraceSummaryQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				Tags: []model.TraceTagFilter{
					{Key: "region", Value: "us"},
					{Key: "region", Value: "us"},
					{Key: "url", Value: "https://api.example.com?a=1"},
				},
			},
			facetQuery: model.TraceFacetQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				Tags: []model.TraceTagFilter{
					{Key: "region", Value: "us"},
					{Key: "region", Value: "us"},
					{Key: "url", Value: "https://api.example.com?a=1"},
				},
			},
			mustHaveFields: []string{"region", "url"},
		},
		{
			name: "combined promoted and tag filters",
			summaryQuery: model.TraceSummaryQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				Environment: "production",
				Release:     "2.0.0",
				ServerID:    "srv-a",
				Ops:         []string{"http.server"},
				Tags:        []model.TraceTagFilter{{Key: "tier", Value: "pro"}},
			},
			facetQuery: model.TraceFacetQuery{
				Project: "proj-1", From: base.Add(-time.Minute), To: base.Add(time.Minute),
				Environment: "production",
				Release:     "2.0.0",
				ServerID:    "srv-a",
				Ops:         []string{"http.server"},
				Tags:        []model.TraceTagFilter{{Key: "tier", Value: "pro"}},
			},
			mustHaveFields: []string{"environment", "operation", "release", "server_id", "tier"},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			page, err := store.QueryTraceSummaries(ctx, testCase.summaryQuery)
			require.NoError(t, err)

			facets, err := store.QueryTraceFacets(ctx, testCase.facetQuery)
			require.NoError(t, err)
			assertTraceFacetInvariants(t, facets, int64(len(page.Traces)))

			for _, fieldKey := range testCase.mustHaveFields {
				_ = findTraceFacetField(t, facets, fieldKey)
			}
		})
	}

	// Verify errors_only=true leaves only outcome=error.
	errorFacets, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
		Project:    "proj-1",
		From:       base.Add(-time.Minute),
		To:         base.Add(time.Minute),
		ErrorsOnly: true,
	})
	require.NoError(t, err)
	outcomeField := findTraceFacetField(t, errorFacets, "outcome")
	assert.Equal(t, []model.TraceFacetValue{
		{Value: model.TraceFacetOutcomeError, Count: 2},
	}, outcomeField.Values)
}

func TestQueryTraceFacetsCrossPartitionMerge(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))

	day1Start := time.Date(2026, 12, 8, 23, 59, 59, 0, time.UTC)
	day1End := time.Date(2026, 12, 8, 23, 59, 59, 400_000_000, time.UTC)
	day2Start := time.Date(2026, 12, 9, 0, 0, 0, 100_000_000, time.UTC)
	day2End := time.Date(2026, 12, 9, 0, 0, 1, 0, time.UTC)

	txDay1 := makeTraceTransaction(
		"ev-day1", "trace-cross", "proj-1",
		"POST /checkout", "http.server", "ok",
		day1Start, day1End,
		"checkout-api", "srv-1", "production", "1.0.0",
		map[string]string{"phase": "ingress"},
		nil,
	)
	txDay2 := makeTraceTransaction(
		"ev-day2", "trace-cross", "proj-1",
		"POST /payment", "http.client", "ok",
		day2Start, day2End,
		"payment-api", "srv-2", "production", "1.0.0",
		map[string]string{"phase": "egress", "provider": "stripe"},
		[]map[string]any{
			{"span_id": "s-err", "status": "internal_error"},
		},
	)

	ingestTransactions(t, store, txDay1, txDay2)

	// Query only day 1's window: trace-cross enters via txDay1 and must merge day-2 evidence.
	resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
		Project: "proj-1",
		From:    time.Date(2026, 12, 8, 23, 59, 0, 0, time.UTC),
		To:      time.Date(2026, 12, 8, 23, 59, 59, 999_000_000, time.UTC),
	})
	require.NoError(t, err)
	assertTraceFacetInvariants(t, resp, 1)

	serviceField := findTraceFacetField(t, resp, "service")
	assert.Equal(t, int64(1), serviceField.MatchingTraces)
	assert.Equal(t, []model.TraceFacetValue{
		{Value: "checkout-api", Count: 1},
		{Value: "payment-api", Count: 1},
	}, serviceField.Values)

	outcomeField := findTraceFacetField(t, resp, "outcome")
	assert.Equal(t, []model.TraceFacetValue{
		{Value: model.TraceFacetOutcomeError, Count: 1},
	}, outcomeField.Values)

	phaseField := findTraceFacetField(t, resp, "phase")
	assert.Equal(t, int64(1), phaseField.MatchingTraces)
	assert.Equal(t, []model.TraceFacetValue{
		{Value: "egress", Count: 1},
		{Value: "ingress", Count: 1},
	}, phaseField.Values)

	providerField := findTraceFacetField(t, resp, "provider")
	assert.Equal(t, []model.TraceFacetValue{
		{Value: "stripe", Count: 1},
	}, providerField.Values)
}

func TestQueryTraceFacetsTruncationAndUnicodeOrdering(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC)

	// Unicode scalar order: "Beta" (U+0042) < "alpha" (U+0061) < "élan" (U+00E9).
	records := []model.TransactionRecord{
		makeTraceTransaction("ev-1", "t-1", "proj-1", "n", "op", "ok", base, base.Add(10*time.Millisecond), "svc-top", "s1", "prod", "r1", map[string]string{"tag_a": "élan", "tag_b": "v1", "tag_c": "v1"}, nil),
		makeTraceTransaction("ev-2", "t-2", "proj-1", "n", "op", "ok", base.Add(time.Second), base.Add(1010*time.Millisecond), "svc-top", "s1", "prod", "r1", map[string]string{"tag_a": "alpha", "tag_b": "v2"}, nil),
		makeTraceTransaction("ev-3", "t-3", "proj-1", "n", "op", "ok", base.Add(2*time.Second), base.Add(2010*time.Millisecond), "svc-mid", "s1", "prod", "r1", map[string]string{"tag_a": "Beta"}, nil),
	}
	ingestTransactions(t, store, records...)

	// Truncate both fields and values.
	truncated, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
		Project:    "proj-1",
		From:       base.Add(-time.Minute),
		To:         base.Add(time.Minute),
		FieldLimit: 7, // 6 promoted + 1 tag (tag_a)
		ValueLimit: 2,
	})
	require.NoError(t, err)
	assertTraceFacetInvariants(t, truncated, 3)
	assert.True(t, truncated.FieldsTruncated)
	require.Len(t, truncated.Fields, 7)

	// Truncation must preserve exact counts for returned values.
	tagAField := findTraceFacetField(t, truncated, "tag_a")
	assert.Equal(t, int64(3), tagAField.MatchingTraces)
	assert.True(t, tagAField.ValuesTruncated)
	assert.Equal(t, []model.TraceFacetValue{
		{Value: "Beta", Count: 1},
		{Value: "alpha", Count: 1},
	}, tagAField.Values)

	// Exact boundary: no truncation flags set.
	exact, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
		Project:    "proj-1",
		From:       base.Add(-time.Minute),
		To:         base.Add(time.Minute),
		FieldLimit: 9,
		ValueLimit: 3,
	})
	require.NoError(t, err)
	assert.False(t, exact.FieldsTruncated)
	require.Len(t, exact.Fields, 9)
	tagAFull := findTraceFacetField(t, exact, "tag_a")
	assert.False(t, tagAFull.ValuesTruncated)
	assert.Equal(t, []model.TraceFacetValue{
		{Value: "Beta", Count: 1},
		{Value: "alpha", Count: 1},
		{Value: "élan", Count: 1},
	}, tagAFull.Values)
}

func TestQueryTraceFacetsEmptyAndDefaultWindow(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
	now := time.Date(2026, 12, 10, 18, 0, 0, 0, time.UTC)
	store.nowFunc = func() time.Time { return now }

	t.Run("window outside any partition returns non-nil empty fields", func(t *testing.T) {
		from := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		to := from.Add(time.Hour)
		resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project: "proj-1",
			From:    from,
			To:      to,
		})
		require.NoError(t, err)
		assertTraceFacetInvariants(t, resp, 0)
		assert.Empty(t, resp.Fields)
		assert.False(t, resp.FieldsTruncated)
		assert.Equal(t, from, resp.From)
		assert.Equal(t, to, resp.To)
	})

	t.Run("default window resolves to last hour and empty filter match returns zero", func(t *testing.T) {
		ingestTransactions(t, store, makeTraceTransaction(
			"ev-now", "trace-now", "proj-1",
			"GET /ping", "http.server", "ok",
			now.Add(-5*time.Minute), now.Add(-5*time.Minute+50*time.Millisecond),
			"api", "srv-1", "prod", "1.0",
			map[string]string{"region": "us"},
			nil,
		))

		resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project: "proj-1",
		})
		require.NoError(t, err)
		assertTraceFacetInvariants(t, resp, 1)
		assert.Equal(t, now.Add(-time.Hour), resp.From)
		assert.Equal(t, now, resp.To)

		emptyResp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:  "proj-1",
			Services: []string{"nonexistent"},
		})
		require.NoError(t, err)
		assertTraceFacetInvariants(t, emptyResp, 0)
		assert.Empty(t, emptyResp.Fields)
		assert.False(t, emptyResp.FieldsTruncated)
	})
}

func TestQueryTraceFacetsValidationBudgetsCorruptEvidenceAndCancellation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 10, 19, 0, 0, 0, time.UTC)

	t.Run("invalid query parameters fail closed before scanning", func(t *testing.T) {
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
		neg := -1.0
		nanVal := math.NaN()
		infVal := math.Inf(1)
		low := 10.0
		high := 20.0

		invalidQueries := []model.TraceFacetQuery{
			{From: base, To: base.Add(time.Hour), FieldLimit: -1},
			{From: base, To: base.Add(time.Hour), FieldLimit: MaxTraceFacetFieldLimit + 1},
			{From: base, To: base.Add(time.Hour), ValueLimit: -1},
			{From: base, To: base.Add(time.Hour), ValueLimit: MaxTraceFacetValueLimit + 1},
			{From: base, To: base.Add(time.Hour), Project: "   "},
			{From: base, To: base.Add(time.Hour), Services: []string{""}},
			{From: base, To: base.Add(time.Hour), Ops: []string{"  "}},
			{From: base, To: base.Add(time.Hour), Environment: "   "},
			{From: base, To: base.Add(time.Hour), Release: "   "},
			{From: base, To: base.Add(time.Hour), ServerID: "   "},
			{From: base, To: base.Add(time.Hour), MinDurationMs: &neg},
			{From: base, To: base.Add(time.Hour), MaxDurationMs: &neg},
			{From: base, To: base.Add(time.Hour), MinDurationMs: &nanVal},
			{From: base, To: base.Add(time.Hour), MaxDurationMs: &infVal},
			{From: base, To: base.Add(time.Hour), MinDurationMs: &high, MaxDurationMs: &low},
			{From: base, To: base.Add(time.Hour), Tags: []model.TraceTagFilter{{Key: "", Value: "v"}}},
			{From: base, To: base.Add(time.Hour), Tags: []model.TraceTagFilter{{Key: "k", Value: ""}}},
			{From: base, To: base.Add(time.Hour), Tags: []model.TraceTagFilter{{Key: "region", Value: "us"}, {Key: "region", Value: "eu"}}},
			{From: base.Add(time.Hour), To: base},
		}

		for _, query := range invalidQueries {
			resp, err := store.QueryTraceFacets(ctx, query)
			require.ErrorIs(t, err, ErrInvalidQuery, "query=%+v", query)
			assert.Nil(t, resp)
		}

		// Window budget exceeded fails closed.
		resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			From: base,
			To:   base.Add(store.cfg.EffectiveMaxQueryWindow() + time.Hour),
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, resp)
	})

	t.Run("scan materialized and distinct budgets fail closed even with small output limits", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceScanRows = 4
			cfg.MaxTraceMaterializedTraces = 2
			cfg.MaxTraceFacetDistinctValues = 100
		}, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))

		for index := range 3 {
			ingestTransactions(t, store, makeTraceTransaction(
				fmt.Sprintf("ev-b-%d", index), fmt.Sprintf("trace-b-%d", index), "proj-1",
				"GET /item", "http.server", "ok",
				base.Add(time.Duration(index)*time.Second), base.Add(time.Duration(index)*time.Second+50*time.Millisecond),
				"api", "srv-1", "prod", "1.0",
				map[string]string{"item": fmt.Sprintf("val-%d", index)},
				nil,
			))
		}

		// Exceeds MaxTraceMaterializedTraces=2 even with FieldLimit=1, ValueLimit=1.
		resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:    "proj-1",
			From:       base.Add(-time.Minute),
			To:         base.Add(time.Minute),
			FieldLimit: 1,
			ValueLimit: 1,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, resp)

		// Exceeds MaxTraceScanRows=2 even with small output limits.
		store.cfg.MaxTraceMaterializedTraces = 100
		store.cfg.MaxTraceScanRows = 2
		resp, err = store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:    "proj-1",
			From:       base.Add(-time.Minute),
			To:         base.Add(time.Minute),
			FieldLimit: 1,
			ValueLimit: 1,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, resp)

		// Exceeds MaxTraceFacetDistinctValues=4 under high cardinality even with FieldLimit=1, ValueLimit=1.
		store.cfg.MaxTraceScanRows = 100
		store.cfg.MaxTraceFacetDistinctValues = 4
		resp, err = store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:    "proj-1",
			From:       base.Add(-time.Minute),
			To:         base.Add(time.Minute),
			FieldLimit: 1,
			ValueLimit: 1,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, resp)
	})

	t.Run("corrupt tags_json fails closed when needed for match or count", func(t *testing.T) {
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
		txGood := makeTraceTransaction(
			"ev-good", "trace-good", "proj-1",
			"GET /good", "http.server", "ok",
			base, base.Add(20*time.Millisecond),
			"good-svc", "srv-1", "prod", "1.0",
			map[string]string{"region": "us"},
			nil,
		)
		txCorrupt := makeTraceTransaction(
			"ev-bad", "trace-bad", "proj-1",
			"GET /bad", "http.server", "ok",
			base.Add(time.Second), base.Add(1020*time.Millisecond),
			"bad-svc", "srv-1", "prod", "1.0",
			map[string]string{"region": "eu"},
			nil,
		)
		ingestTransactions(t, store, txGood, txCorrupt)

		day := base.Format("2006-01-02")
		writeDB, err := store.getOrOpenWritePartition(day)
		require.NoError(t, err)
		_, err = writeDB.Exec(`UPDATE transactions SET tags_json = '{broken' WHERE event_id = ?`, txCorrupt.EventID)
		require.NoError(t, err)

		// Unfiltered facet query needs txCorrupt's tags for counting -> fails closed.
		resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project: "proj-1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrCorruptTransactionData)
		assert.Contains(t, err.Error(), txCorrupt.EventID)
		assert.Nil(t, resp)

		// Filtering to good-svc without a tag predicate excludes trace-bad before tag decoding.
		goodOnly, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:  "proj-1",
			From:     base.Add(-time.Minute),
			To:       base.Add(time.Minute),
			Services: []string{"good-svc"},
		})
		require.NoError(t, err)
		assertTraceFacetInvariants(t, goodOnly, 1)

		// Active tag predicate requires evaluating candidate tags_json -> fails closed.
		resp, err = store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project: "proj-1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
			Tags:    []model.TraceTagFilter{{Key: "region", Value: "us"}},
		})
		require.ErrorIs(t, err, ErrCorruptTransactionData)
		assert.Nil(t, resp)
	})

	t.Run("context cancellation returns no success body", func(t *testing.T) {
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		resp, err := store.QueryTraceFacets(canceledCtx, model.TraceFacetQuery{
			Project: "proj-1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, resp)
	})

	t.Run("trace_id remains non-discoverable even when constrained as a tag filter", func(t *testing.T) {
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
		ingestTransactions(t, store, makeTraceTransaction(
			"ev-tid", "trace-tid", "proj-1",
			"GET /tid", "http.server", "ok",
			base, base.Add(15*time.Millisecond),
			"api", "srv-1", "prod", "1.0",
			map[string]string{"trace_id": "custom-val", "region": "us"},
			nil,
		))

		resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project: "proj-1",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
			Tags:    []model.TraceTagFilter{{Key: "trace_id", Value: "custom-val"}},
		})
		require.NoError(t, err)
		assertTraceFacetInvariants(t, resp, 1)
		_ = findTraceFacetField(t, resp, "region")
	})

	t.Run("legacy summary_version=0 rows derive child-span errors and services for facets", func(t *testing.T) {
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
		txRec := makeTraceTransaction(
			"ev-legacy-facet", "trace-legacy-facet", "proj-1",
			"POST /legacy", "http.server", "ok",
			base, base.Add(80*time.Millisecond),
			"legacy-api", "srv-legacy", "prod", "0.9",
			map[string]string{"legacy_tag": "yes"},
			[]map[string]any{
				{"span_id": "s-legacy", "status": "internal_error", "data": map[string]any{"service": "legacy-db"}},
			},
		)
		ingestTransactions(t, store, txRec)

		day := base.Format("2006-01-02")
		writeDB, err := store.getOrOpenWritePartition(day)
		require.NoError(t, err)
		_, err = writeDB.Exec(
			`UPDATE transactions SET summary_version = 0, start_ns = 0, error_count = 0, services_json = '[]' WHERE event_id = ?`,
			txRec.EventID,
		)
		require.NoError(t, err)

		resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:    "proj-1",
			From:       base.Add(-time.Minute),
			To:         base.Add(time.Minute),
			ErrorsOnly: true,
		})
		require.NoError(t, err)
		assertTraceFacetInvariants(t, resp, 1)

		serviceField := findTraceFacetField(t, resp, "service")
		assert.Equal(t, []model.TraceFacetValue{
			{Value: "legacy-api", Count: 1},
			{Value: "legacy-db", Count: 1},
		}, serviceField.Values)

		outcomeField := findTraceFacetField(t, resp, "outcome")
		assert.Equal(t, []model.TraceFacetValue{
			{Value: model.TraceFacetOutcomeError, Count: 1},
		}, outcomeField.Values)

		tagField := findTraceFacetField(t, resp, "legacy_tag")
		assert.Equal(t, []model.TraceFacetValue{
			{Value: "yes", Count: 1},
		}, tagField.Values)
	})
}

func TestQueryTraceFacetsPartialCoverage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)

	t.Run("cap 2 with three timestamps returns partial facets matching strict reference over effective bounds", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
			cfg.MaxTraceFacetDistinctValues = 100
		}, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
		t1 := base.Add(1 * time.Second)
		t2 := base.Add(2 * time.Second)
		t3 := base.Add(3 * time.Second)
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)

		ingestTransactions(t, store,
			makeTraceTransaction("f1", "trace-1", "proj-1", "GET /1", "http.server", "ok", t1.Add(-10*time.Millisecond), t1, "old-svc", "s1", "prod", "1.0", map[string]string{"tier": "old"}, nil),
			makeTraceTransaction("f2", "trace-2", "proj-1", "GET /2", "http.server", "ok", t2.Add(-10*time.Millisecond), t2, "mid-svc", "s1", "prod", "1.0", map[string]string{"tier": "new", "k1": "v1"}, nil),
			makeTraceTransaction("f3", "trace-3", "proj-1", "GET /3", "http.server", "internal_error", t3.Add(-10*time.Millisecond), t3, "new-svc", "s2", "staging", "2.0", map[string]string{"tier": "new", "k2": "v2"}, nil),
		)

		// Strict fails closed.
		strictResp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project: "proj-1",
			From:    winFrom,
			To:      winTo,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, strictResp)
		assert.Contains(t, err.Error(), "narrow the time window")
		assert.Contains(t, err.Error(), "select a project")

		// Opt-in returns partial coverage and honest counts over [t1+1ns, winTo].
		partialResp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:      "proj-1",
			From:         winFrom,
			To:           winTo,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, partialResp.Coverage)
		assert.True(t, partialResp.Coverage.Partial)
		assert.Equal(t, model.TraceCoverageReasonMaterializedTraceLimit, partialResp.Coverage.Reason)
		assert.Equal(t, winFrom, partialResp.Coverage.RequestedFrom)
		assert.Equal(t, winTo, partialResp.Coverage.RequestedTo)
		assert.Equal(t, t1.Add(time.Nanosecond), partialResp.Coverage.EffectiveFrom)
		assert.Equal(t, winTo, partialResp.Coverage.EffectiveTo)
		assert.Equal(t, 2, partialResp.Coverage.CandidatesExamined)
		assert.Equal(t, 2, partialResp.Coverage.CandidateLimit)
		assert.Equal(t, int64(2), partialResp.MatchingTraces)
		assert.False(t, partialResp.FieldsTruncated)

		// Strict reference over effective bounds produces identical counts and fields.
		refResp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project: "proj-1",
			From:    partialResp.Coverage.EffectiveFrom,
			To:      partialResp.Coverage.EffectiveTo,
		})
		require.NoError(t, err)
		assert.Nil(t, refResp.Coverage)
		assert.Equal(t, refResp.MatchingTraces, partialResp.MatchingTraces)
		assert.Equal(t, refResp.Fields, partialResp.Fields)
		assert.Equal(t, refResp.FieldsTruncated, partialResp.FieldsTruncated)

		// Independent field/value truncation with partial=true.
		truncatedPartial, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:      "proj-1",
			From:         winFrom,
			To:           winTo,
			FieldLimit:   2,
			ValueLimit:   1,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, truncatedPartial.Coverage)
		assert.True(t, truncatedPartial.Coverage.Partial)
		assert.True(t, truncatedPartial.FieldsTruncated)
		require.Len(t, truncatedPartial.Fields, 2)
		assert.True(t, truncatedPartial.Fields[0].ValuesTruncated)
		require.Len(t, truncatedPartial.Fields[0].Values, 1)

		// Zero matching traces inside partial covered interval.
		zeroMatched, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:      "proj-1",
			From:         winFrom,
			To:           winTo,
			Services:     []string{"old-svc"},
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, zeroMatched.Coverage)
		assert.True(t, zeroMatched.Coverage.Partial)
		assert.Equal(t, 2, zeroMatched.Coverage.CandidatesExamined)
		assert.Equal(t, int64(0), zeroMatched.MatchingTraces)
		assert.Empty(t, zeroMatched.Fields)
		assert.False(t, zeroMatched.FieldsTruncated)
	})

	t.Run("complete opt-in returns coverage with partial false and independent facet truncation", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 5
		}, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
		winFrom := base.Add(-time.Minute)
		winTo := base.Add(time.Minute)

		// Empty data returns complete coverage.
		emptyResp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:      "proj-1",
			From:         winFrom,
			To:           winTo,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, emptyResp.Coverage)
		assert.False(t, emptyResp.Coverage.Partial)
		assert.Empty(t, emptyResp.Coverage.Reason)
		assert.Equal(t, winFrom, emptyResp.Coverage.EffectiveFrom)
		assert.Equal(t, winTo, emptyResp.Coverage.EffectiveTo)
		assert.Equal(t, 0, emptyResp.Coverage.CandidatesExamined)
		assert.Equal(t, 5, emptyResp.Coverage.CandidateLimit)

		ingestTransactions(t, store,
			makeTraceTransaction("fc1", "trace-1", "proj-1", "GET /1", "http.server", "ok", base, base.Add(time.Second), "svc-a", "s1", "prod", "1.0", nil, nil),
			makeTraceTransaction("fc2", "trace-2", "proj-1", "GET /2", "http.server", "ok", base, base.Add(2*time.Second), "svc-b", "s2", "prod", "1.0", nil, nil),
		)

		resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:      "proj-1",
			From:         winFrom,
			To:           winTo,
			FieldLimit:   1,
			ValueLimit:   1,
			AllowPartial: true,
		})
		require.NoError(t, err)
		require.NotNil(t, resp.Coverage)
		assert.False(t, resp.Coverage.Partial)
		assert.Empty(t, resp.Coverage.Reason)
		assert.Equal(t, 2, resp.Coverage.CandidatesExamined)
		assert.True(t, resp.FieldsTruncated)
		require.Len(t, resp.Fields, 1)
		assert.True(t, resp.Fields[0].ValuesTruncated)
	})

	t.Run("facet distinct value scan and newest-tie budgets still fail closed under allow_partial", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxTraceMaterializedTraces = 2
			cfg.MaxTraceScanRows = 100
			cfg.MaxTraceFacetDistinctValues = 4
		}, fixedClock(time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)))
		tieTS := base.Add(5 * time.Second)
		ingestTransactions(t, store,
			makeTraceTransaction("ft1", "trace-1", "proj-1", "op", "http", "ok", tieTS.Add(-10*time.Millisecond), tieTS, "s1", "n1", "prod", "1.0", map[string]string{"a": "1"}, nil),
			makeTraceTransaction("ft2", "trace-2", "proj-1", "op", "http", "ok", tieTS.Add(-10*time.Millisecond), tieTS, "s2", "n2", "prod", "2.0", map[string]string{"b": "2"}, nil),
			makeTraceTransaction("ft3", "trace-3", "proj-1", "op", "http", "ok", tieTS.Add(-10*time.Millisecond), tieTS, "s3", "n3", "prod", "3.0", map[string]string{"c": "3"}, nil),
		)

		// Newest tie exceeds cap=2 -> budget error.
		resp, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:      "proj-1",
			From:         base.Add(-time.Minute),
			To:           base.Add(time.Minute),
			AllowPartial: true,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, resp)

		// Distinct facet value budget exceeded even when materialized cap allows all 3.
		store.cfg.MaxTraceMaterializedTraces = 10
		resp, err = store.QueryTraceFacets(ctx, model.TraceFacetQuery{
			Project:      "proj-1",
			From:         base.Add(-time.Minute),
			To:           base.Add(time.Minute),
			AllowPartial: true,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, resp)
	})
}
