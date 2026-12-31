// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/logpredicate"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestQueryLogFacetsContextualNarrowingAndOrdering(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	dataset := []model.LogRecord{
		{
			Timestamp:   day1.Add(1 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "uzir-api",
			Environment: "prod",
			ServerID:    "node-01",
			Release:     "v1.2.3",
			TraceID:     "trace-111",
			Body:        "handled login on shard-a",
			Attributes: map[string]any{
				"region":     "eu-west",
				"tier":       "edge",
				"retries":    2,
				"ok":         true,
				"empty_str":  "",
				"null_value": nil,
			},
		},
		{
			Timestamp:   day1.Add(2 * time.Second),
			ProjectID:   "1",
			Level:       "warn",
			Severity:    13,
			Service:     "uzir-world",
			Environment: "prod",
			ServerID:    "node-02",
			Release:     "v1.2.3",
			TraceID:     "trace-222",
			Body:        "slow tick on shard-a",
			Attributes: map[string]any{
				"region": "eu-west",
				"tier":   "core",
				"zone":   "z-b",
			},
		},
		{
			Timestamp:   day2.Add(1 * time.Second),
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "uzir-api",
			Environment: "staging",
			ServerID:    "node-03",
			Release:     "v2.0.0",
			TraceID:     "trace-333",
			Body:        "failed login on shard-b",
			Attributes: map[string]any{
				"region": "us-east",
				"zone":   "z-a",
			},
		},
		{
			Timestamp:   day2.Add(2 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "billing-api",
			Environment: "prod",
			ServerID:    "",
			Release:     "",
			TraceID:     "trace-444",
			Body:        "invoice generated",
			Attributes: map[string]any{
				"region":   "ap-south",
				"currency": "USD",
			},
		},
		{
			Timestamp:   day2.Add(3 * time.Second),
			ProjectID:   "2",
			Level:       "info",
			Severity:    9,
			Service:     "other-project-svc",
			Environment: "dev",
			ServerID:    "node-99",
			Release:     "v9.9.9",
			TraceID:     "trace-999",
			Body:        "other project log",
			Attributes: map[string]any{
				"region": "other-region",
			},
		},
	}

	ingestLogsAndFlush(t, store, "1", dataset[:4])
	ingestLogsAndFlush(t, store, "2", dataset[4:])

	from := day1.Add(-time.Minute)
	to := day2.Add(time.Minute)

	t.Run("unfiltered project facets have deterministic promoted and attribute ordering", func(t *testing.T) {
		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project: "game-server",
			From:    from,
			To:      to,
		})
		require.NoError(t, err)
		assert.Equal(t, from, resp.From)
		assert.Equal(t, to, resp.To)
		assert.Equal(t, int64(4), resp.MatchingLogs)
		assert.False(t, resp.FieldsTruncated)

		keys := make([]string, 0, len(resp.Fields))
		kinds := make([]model.LogFacetFieldKind, 0, len(resp.Fields))
		for _, field := range resp.Fields {
			keys = append(keys, field.Key)
			kinds = append(kinds, field.Kind)
			assert.NotEqual(t, "trace_id", field.Key, "trace_id must be excluded from discoverable facets")
			assert.NotEqual(t, "empty_str", field.Key, "empty attribute values must be omitted")
			assert.NotEqual(t, "null_value", field.Key, "null attribute values must be omitted")
			assert.LessOrEqual(t, field.MatchingLogs, resp.MatchingLogs)
			for _, value := range field.Values {
				assert.NotEmpty(t, value.Value)
				assert.LessOrEqual(t, value.Count, field.MatchingLogs)
			}
		}

		// Fixed promoted order first, then attributes by descending MatchingLogs then Unicode scalar key.
		assert.Equal(t, []string{
			"service", "environment", "server_id", "release",
			"region", "tier", "zone", "currency", "ok", "retries",
		}, keys)
		assert.Equal(t, []model.LogFacetFieldKind{
			model.LogFacetFieldPromoted,
			model.LogFacetFieldPromoted,
			model.LogFacetFieldPromoted,
			model.LogFacetFieldPromoted,
			model.LogFacetFieldAttribute,
			model.LogFacetFieldAttribute,
			model.LogFacetFieldAttribute,
			model.LogFacetFieldAttribute,
			model.LogFacetFieldAttribute,
			model.LogFacetFieldAttribute,
		}, kinds)

		// Verify counts and tie-breaking by descending count then Unicode scalar order.
		assert.Equal(t, model.LogFacetField{
			Key:          "service",
			Kind:         model.LogFacetFieldPromoted,
			MatchingLogs: 4,
			Values: []model.LogFacetValue{
				{Value: "uzir-api", Count: 2},
				{Value: "billing-api", Count: 1},
				{Value: "uzir-world", Count: 1},
			},
			ValuesTruncated: false,
		}, resp.Fields[0])

		assert.Equal(t, model.LogFacetField{
			Key:          "region",
			Kind:         model.LogFacetFieldAttribute,
			MatchingLogs: 4,
			Values: []model.LogFacetValue{
				{Value: "eu-west", Count: 2},
				{Value: "ap-south", Count: 1},
				{Value: "us-east", Count: 1},
			},
			ValuesTruncated: false,
		}, resp.Fields[4])

		// Non-string attributes stringified consistently with logpredicate.
		assert.Equal(t, []model.LogFacetValue{{Value: "true", Count: 1}}, resp.Fields[8].Values)
		assert.Equal(t, []model.LogFacetValue{{Value: "2", Count: 1}}, resp.Fields[9].Values)
	})

	t.Run("predicates narrow facet evidence and keep already-constrained fields present", func(t *testing.T) {
		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project: "1",
			From:    from,
			To:      to,
			Predicates: []model.LogPredicate{
				{Field: "service", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "uzir-*"},
				{Field: "attr.region", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorNotMatch, Value: "us-*"},
			},
		})
		require.NoError(t, err)
		assert.Equal(t, int64(2), resp.MatchingLogs)

		fieldsByKey := make(map[string]model.LogFacetField, len(resp.Fields))
		for _, field := range resp.Fields {
			fieldsByKey[field.Key] = field
		}

		// Already-constrained 'service' and 'region' remain present with narrowed values only.
		assert.Equal(t, []model.LogFacetValue{
			{Value: "uzir-api", Count: 1},
			{Value: "uzir-world", Count: 1},
		}, fieldsByKey["service"].Values)
		assert.Equal(t, []model.LogFacetValue{
			{Value: "eu-west", Count: 2},
		}, fieldsByKey["region"].Values)
		// 'currency' only appeared on billing-api and must not leak.
		_, hasCurrency := fieldsByKey["currency"]
		assert.False(t, hasCurrency)
	})

	t.Run("negated predicates keep constrained promoted and attribute fields present even when matching logs omit them", func(t *testing.T) {
		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project: "1",
			From:    from,
			To:      to,
			Predicates: []model.LogPredicate{
				{Field: "service", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "billing-api"},
				{Field: "release", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorNotMatch, Value: "v1.*"},
				{Field: "trace_id", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorNotMatch, Value: "trace-999"},
				{Field: "attr.tier", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorNotMatch, Value: "edge"},
			},
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), resp.MatchingLogs)

		fieldsByKey := make(map[string]model.LogFacetField, len(resp.Fields))
		for _, field := range resp.Fields {
			fieldsByKey[field.Key] = field
		}

		// billing-api log has empty release and no tier attribute, yet both constrained fields stay present.
		releaseField, hasRelease := fieldsByKey["release"]
		require.True(t, hasRelease, "constrained promoted field release must remain present")
		assert.Equal(t, model.LogFacetFieldPromoted, releaseField.Kind)
		assert.Equal(t, int64(0), releaseField.MatchingLogs)
		assert.NotNil(t, releaseField.Values)
		assert.Empty(t, releaseField.Values)
		assert.False(t, releaseField.ValuesTruncated)

		tierField, hasTier := fieldsByKey["tier"]
		require.True(t, hasTier, "constrained attribute field tier must remain present")
		assert.Equal(t, model.LogFacetFieldAttribute, tierField.Kind)
		assert.Equal(t, int64(0), tierField.MatchingLogs)
		assert.NotNil(t, tierField.Values)
		assert.Empty(t, tierField.Values)
		assert.False(t, tierField.ValuesTruncated)

		// trace_id remains excluded even when constrained.
		_, hasTraceID := fieldsByKey["trace_id"]
		assert.False(t, hasTraceID, "trace_id must remain excluded from discoverable facets")
	})

	t.Run("trace_id is filterable via predicate while excluded from discoverable facets", func(t *testing.T) {
		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project: "1",
			From:    from,
			To:      to,
			TraceID: "trace-333",
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), resp.MatchingLogs)
		for _, field := range resp.Fields {
			assert.NotEqual(t, "trace_id", field.Key)
		}
		assert.Equal(t, "uzir-api", resp.Fields[0].Values[0].Value)
	})

	t.Run("search and level filters narrow facet evidence", func(t *testing.T) {
		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project: "1",
			From:    from,
			To:      to,
			Search:  "shard-a",
			Levels:  []string{"WARN"},
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), resp.MatchingLogs)
		assert.Equal(t, "uzir-world", resp.Fields[0].Values[0].Value)
	})

	t.Run("empty match returns zero matching logs and empty non-nil fields", func(t *testing.T) {
		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project: "1",
			From:    from,
			To:      to,
			Service: "does-not-exist",
		})
		require.NoError(t, err)
		assert.Equal(t, int64(0), resp.MatchingLogs)
		assert.NotNil(t, resp.Fields)
		assert.Empty(t, resp.Fields)
		assert.False(t, resp.FieldsTruncated)
	})

	t.Run("window outside any partition returns empty non-nil fields", func(t *testing.T) {
		emptyFrom := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		emptyTo := emptyFrom.Add(time.Hour)
		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project: "1",
			From:    emptyFrom,
			To:      emptyTo,
		})
		require.NoError(t, err)
		assert.Equal(t, int64(0), resp.MatchingLogs)
		assert.NotNil(t, resp.Fields)
		assert.Empty(t, resp.Fields)
		assert.False(t, resp.FieldsTruncated)
	})
}

func TestQueryLogFacetsTruncationAndLimits(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	records := []model.LogRecord{
		{
			Timestamp:   base.Add(1 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Service:     "svc-a",
			Environment: "prod",
			Body:        "log 1",
			Attributes:  map[string]any{"k1": "v1", "k2": "v1", "k3": "v1"},
		},
		{
			Timestamp:   base.Add(2 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Service:     "svc-b",
			Environment: "prod",
			Body:        "log 2",
			Attributes:  map[string]any{"k1": "v2", "k2": "v2"},
		},
		{
			Timestamp:   base.Add(3 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Service:     "svc-c",
			Environment: "staging",
			Body:        "log 3",
			Attributes:  map[string]any{"k1": "v3"},
		},
	}
	ingestLogsAndFlush(t, store, "1", records)

	from := base.Add(-time.Minute)
	to := base.Add(time.Minute)

	// Total fields: service, environment, k1, k2, k3 (5 fields).
	exactResp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
		Project:    "1",
		From:       from,
		To:         to,
		FieldLimit: 5,
		ValueLimit: 3,
	})
	require.NoError(t, err)
	assert.Len(t, exactResp.Fields, 5)
	assert.False(t, exactResp.FieldsTruncated)
	assert.False(t, exactResp.Fields[0].ValuesTruncated)

	truncResp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
		Project:    "1",
		From:       from,
		To:         to,
		FieldLimit: 3,
		ValueLimit: 2,
	})
	require.NoError(t, err)
	assert.Len(t, truncResp.Fields, 3)
	assert.True(t, truncResp.FieldsTruncated)
	// service has 3 distinct values -> truncated to 2.
	assert.Equal(t, "service", truncResp.Fields[0].Key)
	assert.Len(t, truncResp.Fields[0].Values, 2)
	assert.True(t, truncResp.Fields[0].ValuesTruncated)
	// environment has 2 distinct values -> exact fit, not truncated.
	assert.Equal(t, "environment", truncResp.Fields[1].Key)
	assert.Len(t, truncResp.Fields[1].Values, 2)
	assert.False(t, truncResp.Fields[1].ValuesTruncated)
	// k1 has 3 distinct values -> truncated to 2.
	assert.Equal(t, "k1", truncResp.Fields[2].Key)
	assert.Len(t, truncResp.Fields[2].Values, 2)
	assert.True(t, truncResp.Fields[2].ValuesTruncated)
}

func TestQueryLogFacetsBudgetsFailClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	t.Run("window exceeding MaxQueryWindow fails before opening partition", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryWindow = 2 * time.Hour
		}, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
		partPath := store.partitionPath("2026-12-08")
		require.NoError(t, os.WriteFile(partPath, []byte("not-a-sqlite-db"), 0o600))

		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project: "1",
			From:    base,
			To:      base.Add(3 * time.Hour),
		})
		require.Error(t, err)
		assert.Nil(t, resp)
		assert.ErrorIs(t, err, ErrQueryBudgetExceeded)
	})

	t.Run("invalid limits and predicates fail before opening partition", func(t *testing.T) {
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
		partPath := store.partitionPath("2026-12-08")
		require.NoError(t, os.WriteFile(partPath, []byte("not-a-sqlite-db"), 0o600))

		_, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			From:       base,
			To:         base.Add(time.Hour),
			FieldLimit: -1,
		})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = store.QueryLogFacets(ctx, model.LogFacetQuery{
			From:       base,
			To:         base.Add(time.Hour),
			FieldLimit: MaxLogFacetFieldLimit + 1,
		})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = store.QueryLogFacets(ctx, model.LogFacetQuery{
			From:       base,
			To:         base.Add(time.Hour),
			ValueLimit: -1,
		})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = store.QueryLogFacets(ctx, model.LogFacetQuery{
			From:       base,
			To:         base.Add(time.Hour),
			ValueLimit: MaxLogFacetValueLimit + 1,
		})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = store.QueryLogFacets(ctx, model.LogFacetQuery{
			From: base.Add(time.Hour),
			To:   base,
		})
		require.ErrorIs(t, err, ErrInvalidQuery)

		_, err = store.QueryLogFacets(ctx, model.LogFacetQuery{
			From:    base,
			To:      base.Add(time.Hour),
			Service: `trailing\`,
		})
		require.ErrorIs(t, err, logpredicate.ErrInvalidPredicate)
	})

	t.Run("row-scan budget charges every scanned row including post-filtered rows", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxLogFacetScanRows = 5
		}, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
		records := make([]model.LogRecord, 0, 8)
		for index := range 8 {
			records = append(records, model.LogRecord{
				Timestamp: base.Add(time.Duration(index) * time.Second),
				ProjectID: "1",
				Level:     "info",
				Service:   fmt.Sprintf("svc-%d", index),
				Body:      "row scan test",
				Attributes: map[string]any{
					"keep": "no",
				},
			})
		}
		ingestLogsAndFlush(t, store, "1", records)

		// Even with an attribute filter matching 0 rows and tiny presentation limits,
		// scanning 8 rows must exceed MaxLogFacetScanRows=5 and fail closed.
		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project:    "1",
			From:       base.Add(-time.Minute),
			To:         base.Add(time.Minute),
			Attributes: map[string]string{"keep": "yes"},
			FieldLimit: 1,
			ValueLimit: 1,
		})
		require.Error(t, err)
		assert.Nil(t, resp)
		assert.ErrorIs(t, err, ErrQueryBudgetExceeded)
	})

	t.Run("distinct-materialization budget fails closed with no partial body", func(t *testing.T) {
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxLogFacetDistinctValues = 4
		}, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
		records := make([]model.LogRecord, 0, 6)
		for index := range 6 {
			records = append(records, model.LogRecord{
				Timestamp: base.Add(time.Duration(index) * time.Second),
				ProjectID: "1",
				Level:     "info",
				Service:   "shared-svc",
				Body:      "high cardinality test",
				Attributes: map[string]any{
					"request_id": fmt.Sprintf("req-%d", index),
				},
			})
		}
		ingestLogsAndFlush(t, store, "1", records)

		// Even with FieldLimit=1, ValueLimit=1, materializing >4 distinct values must fail closed.
		resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project:    "1",
			From:       base.Add(-time.Minute),
			To:         base.Add(time.Minute),
			FieldLimit: 1,
			ValueLimit: 1,
		})
		require.Error(t, err)
		assert.Nil(t, resp)
		assert.ErrorIs(t, err, ErrQueryBudgetExceeded)
	})
}

func TestQueryLogFacetsMalformedAttrsJSONFailClosed(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp: base.Add(1 * time.Second),
			ProjectID: "1",
			Level:     "info",
			Service:   "uzir-api",
			Body:      "valid row",
			Attributes: map[string]any{
				"region": "eu-west",
			},
		},
		{
			Timestamp: base.Add(2 * time.Second),
			ProjectID: "1",
			Level:     "info",
			Service:   "uzir-api",
			Body:      "corrupt row",
		},
	})

	day := base.Format(dayLayout)
	db, err := store.getOrOpenWritePartition(day)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE logs SET attrs_json = '{broken' WHERE body = 'corrupt row'`)
	require.NoError(t, err)

	// Without attribute predicate.
	resp, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
		Project: "1",
		From:    base.Add(-time.Minute),
		To:      base.Add(time.Minute),
	})
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "malformed log attrs_json")

	// With attribute predicate.
	resp, err = store.QueryLogFacets(ctx, model.LogFacetQuery{
		Project:    "1",
		From:       base.Add(-time.Minute),
		To:         base.Add(time.Minute),
		Attributes: map[string]string{"region": "eu-west"},
	})
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "malformed log attrs_json")
}

func TestQueryLogFacetsContextCanceled(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp: base,
			ProjectID: "1",
			Level:     "info",
			Service:   "uzir-api",
			Body:      "cancel test",
		},
	})

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()

	resp, err := store.QueryLogFacets(cancelCtx, model.LogFacetQuery{
		Project: "1",
		From:    base.Add(-time.Minute),
		To:      base.Add(time.Minute),
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, resp)
}

func TestQueryLogFacetsArchiveMode(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp:   base,
			ProjectID:   "1",
			Level:       "info",
			Service:     "archive-svc",
			Environment: "prod",
			Body:        "archived entry",
			Attributes:  map[string]any{"region": "eu-west"},
		},
	})

	partPath := filepath.Join(store.cfg.DataDir, "partitions", base.Format(dayLayout)+".db")
	require.NoError(t, store.Close())
	archiveStore, err := OpenArchive(partPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = archiveStore.Close() })

	resp, err := archiveStore.QueryLogFacets(ctx, model.LogFacetQuery{
		From: base.Add(-time.Minute),
		To:   base.Add(time.Minute),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), resp.MatchingLogs)
	require.Len(t, resp.Fields, 3)
	assert.Equal(t, "service", resp.Fields[0].Key)
	assert.Equal(t, "environment", resp.Fields[1].Key)
	assert.Equal(t, "region", resp.Fields[2].Key)
}
