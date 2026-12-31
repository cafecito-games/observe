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

	"github.com/cafecito-games/observe/server/internal/logpredicate"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestQueryLogsCanonicalPredicatesSQLAndGoParity(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	dataset := []model.LogRecord{
		{
			Timestamp:   base.Add(1 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "uzir-api",
			Environment: "prod",
			ServerID:    "node-01",
			Release:     "v1.2.3",
			TraceID:     "trace-1",
			Body:        "handled login on db-shard:02",
			Attributes:  map[string]any{"region": "eu-west", "tier": "edge", "retries": 2},
		},
		{
			Timestamp:   base.Add(2 * time.Second),
			ProjectID:   "1",
			Level:       "warn",
			Severity:    13,
			Service:     "uzir-world",
			Environment: "prod",
			ServerID:    "node-02",
			Release:     "v1.2.4",
			TraceID:     "",
			Body:        "slow tick on db-shard:02",
			Attributes:  map[string]any{"region": "eu-central", "tier": "core"},
		},
		{
			Timestamp:   base.Add(3 * time.Second),
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "UZIR-api",
			Environment: "staging",
			ServerID:    "node-03",
			Release:     "v2.0.0",
			TraceID:     "trace-3",
			Body:        "uppercase service should not match lowercase glob",
			Attributes:  map[string]any{"region": "us-east", "empty_attr": ""},
		},
		{
			Timestamp:   base.Add(4 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "prefix-uzir-api",
			Environment: "prod",
			ServerID:    "node-04",
			Release:     "v1.2.3",
			Body:        "prefixed service must not match full-value uzir-*",
			Attributes:  map[string]any{"region": "us-west"},
		},
		{
			Timestamp:   base.Add(5 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     `uzir-*?\lit`,
			Environment: "prod",
			ServerID:    "node-05",
			Release:     "v1.2.5",
			Body:        "literal wildcard chars",
			Attributes:  map[string]any{"pattern": `a*b?c\d`},
		},
		{
			Timestamp:   base.Add(6 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "café-api",
			Environment: "prod",
			ServerID:    "node-06",
			Body:        "unicode prefix test",
			Attributes:  map[string]any{"locale": "fr-FR"},
		},
		{
			Timestamp:   base.Add(7 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "",
			Environment: "",
			Body:        "empty promoted fields and no attributes",
		},
	}

	ingestLogsAndFlush(t, store, "1", dataset)

	testCases := []struct {
		name       string
		predicates []model.LogPredicate
		search     string
	}{
		{
			name: "prefix glob on promoted service is case-sensitive and full-value",
			predicates: []model.LogPredicate{
				{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "uzir-*"},
			},
		},
		{
			name: "suffix glob on promoted service",
			predicates: []model.LogPredicate{
				{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "*-api"},
			},
		},
		{
			name: "single rune wildcard with unicode",
			predicates: []model.LogPredicate{
				{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "caf?-api"},
			},
		},
		{
			name: "escaped literal wildcards and backslash",
			predicates: []model.LogPredicate{
				{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: `uzir-\*\?\\lit`},
				{Field: "attr.pattern", Operator: model.LogPredicateOperatorMatch, Value: `a\*b\?c\\d`},
			},
		},
		{
			name: "negated exact promoted field",
			predicates: []model.LogPredicate{
				{Field: "service", Operator: model.LogPredicateOperatorNotMatch, Value: "uzir-api"},
			},
		},
		{
			name: "negated wildcard promoted field",
			predicates: []model.LogPredicate{
				{Field: "service", Operator: model.LogPredicateOperatorNotMatch, Value: "uzir-*"},
			},
		},
		{
			name: "exists on promoted trace_id",
			predicates: []model.LogPredicate{
				{Field: "trace_id", Operator: model.LogPredicateOperatorExists},
			},
		},
		{
			name: "exists on attribute rejects missing and empty values",
			predicates: []model.LogPredicate{
				{Field: "attr.region", Operator: model.LogPredicateOperatorExists},
			},
		},
		{
			name: "exists on empty-string attribute matches nothing",
			predicates: []model.LogPredicate{
				{Field: "attr.empty_attr", Operator: model.LogPredicateOperatorExists},
			},
		},
		{
			name: "negated attribute matches missing attributes too",
			predicates: []model.LogPredicate{
				{Field: "attr.region", Operator: model.LogPredicateOperatorNotMatch, Value: "eu-*"},
			},
		},
		{
			name: "combined wildcard promoted + attribute + FTS punctuation fallback",
			predicates: []model.LogPredicate{
				{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "uzir-*"},
				{Field: "attr.region", Operator: model.LogPredicateOperatorMatch, Value: "eu-*"},
			},
			search: "db-shard:02",
		},
	}

	from := base
	to := base.Add(time.Minute)

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			compiled, err := logpredicate.Compile(testCase.predicates)
			require.NoError(t, err)

			query := model.LogQuery{
				Project:    "1",
				From:       from,
				To:         to,
				Search:     testCase.search,
				Predicates: testCase.predicates,
				Limit:      100,
			}
			got := exhaustiveQueryLogs(t, store, query)

			expectedBodies := []string{}
			for index := len(dataset) - 1; index >= 0; index-- {
				rec := dataset[index]
				if testCase.search != "" && rec.Body != "handled login on db-shard:02" && rec.Body != "slow tick on db-shard:02" {
					continue
				}
				if compiled.MatchRecord(rec) {
					expectedBodies = append(expectedBodies, rec.Body)
				}
			}

			gotBodies := make([]string, 0, len(got))
			for _, rec := range got {
				gotBodies = append(gotBodies, rec.Body)
			}
			assert.Equal(t, expectedBodies, gotBodies)

			// Verify QueryLogCounts parity for the exact same predicate set.
			countRes, err := store.QueryLogCounts(ctx, model.LogCountQuery{
				Project:    "1",
				From:       from,
				To:         to,
				Step:       10 * time.Second,
				Search:     testCase.search,
				Predicates: testCase.predicates,
			})
			require.NoError(t, err)
			expectedPoints, expectedTotal := bucketLogRecords(got, 10*time.Second)
			assert.Equal(t, expectedTotal, countRes.Total)
			assert.Equal(t, expectedPoints, countRes.Points)
		})
	}
}

func TestQueryLogsCrossPartitionPaginationUnderPostFiltering(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	days := []time.Time{
		time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
	}

	var allRecords []model.LogRecord
	for dayIdx, dayBase := range days {
		var dayBatch []model.LogRecord
		for offset := range 12 {
			ts := dayBase.Add(time.Duration(offset) * time.Second)
			isTarget := offset%4 == 1 // 3 matching rows per day = 9 total across 3 partitions
			service := fmt.Sprintf("noise-%d-%d", dayIdx, offset)
			attrs := map[string]any{"zone": "us-east"}
			if isTarget {
				service = fmt.Sprintf("uzir-worker-%d-%d", dayIdx, offset)
				attrs = map[string]any{"zone": fmt.Sprintf("eu-zone-%d", dayIdx), "present": "yes"}
			}
			rec := model.LogRecord{
				Timestamp:  ts,
				ProjectID:  "1",
				Level:      "info",
				Severity:   9,
				Service:    service,
				Body:       fmt.Sprintf("day-%d-offset-%d", dayIdx, offset),
				Attributes: attrs,
			}
			dayBatch = append(dayBatch, rec)
			allRecords = append(allRecords, rec)
		}
		ingestLogsAndFlush(t, store, "1", dayBatch)
	}

	from := days[0].Add(-time.Minute)
	to := days[len(days)-1].Add(time.Minute)

	cases := []struct {
		name       string
		predicates []model.LogPredicate
	}{
		{
			name: "wildcard promoted service",
			predicates: []model.LogPredicate{
				{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "uzir-*"},
			},
		},
		{
			name: "wildcard negated promoted service",
			predicates: []model.LogPredicate{
				{Field: "service", Operator: model.LogPredicateOperatorNotMatch, Value: "noise-*"},
			},
		},
		{
			name: "exists attribute",
			predicates: []model.LogPredicate{
				{Field: "attr.present", Operator: model.LogPredicateOperatorExists},
			},
		},
		{
			name: "wildcard attribute",
			predicates: []model.LogPredicate{
				{Field: "attr.zone", Operator: model.LogPredicateOperatorMatch, Value: "eu-*"},
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			compiled, err := logpredicate.Compile(testCase.predicates)
			require.NoError(t, err)

			var expectedBodies []string
			for index := len(allRecords) - 1; index >= 0; index-- {
				if compiled.MatchRecord(allRecords[index]) {
					expectedBodies = append(expectedBodies, allRecords[index].Body)
				}
			}
			require.Len(t, expectedBodies, 9)

			// Request pages of size 4: expect 4, 4, 1 (crossing partition boundaries).
			const pageLimit = 4
			var (
				cursor    string
				collected []string
				pageSizes []int
			)
			for range 10 {
				page, queryErr := store.QueryLogs(ctx, model.LogQuery{
					Project:    "1",
					From:       from,
					To:         to,
					Predicates: testCase.predicates,
					Limit:      pageLimit,
					Cursor:     cursor,
				})
				require.NoError(t, queryErr)
				pageSizes = append(pageSizes, len(page.Logs))
				for _, rec := range page.Logs {
					collected = append(collected, rec.Body)
				}
				if !page.HasMore {
					assert.Empty(t, page.NextCursor)
					break
				}
				require.Len(t, page.Logs, pageLimit, "non-final page must fill to limit under post-filtering")
				lastRec := page.Logs[len(page.Logs)-1]
				expectedCursor, encodeErr := model.EncodeLogCursor(model.LogCursor{
					Version:     model.LogCursorVersionCurrent,
					TimestampNS: lastRec.Timestamp.UTC().UnixNano(),
					ID:          lastRec.ID,
				})
				require.NoError(t, encodeErr)
				assert.Equal(t, expectedCursor, page.NextCursor)
				cursor = page.NextCursor
			}

			assert.Equal(t, []int{4, 4, 1}, pageSizes)
			assert.Equal(t, expectedBodies, collected)
		})
	}
}

func TestQueryLogsAndCountsMalformedAttrsJSONFailClosed(t *testing.T) {
	t.Parallel()

	corruptValues := []struct {
		name string
		raw  string
	}{
		{name: "invalid syntax", raw: "{not-valid-json"},
		{name: "array", raw: `["a","b"]`},
		{name: "null", raw: `null`},
		{name: "empty", raw: ``},
	}

	for _, corruptCase := range corruptValues {
		t.Run(corruptCase.name, func(t *testing.T) {
			t.Parallel()

			store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
			ctx := context.Background()
			base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

			ingestLogsAndFlush(t, store, "1", []model.LogRecord{
				{
					Timestamp:  base.Add(time.Second),
					ProjectID:  "1",
					Level:      "info",
					Severity:   9,
					Service:    "uzir-api",
					Body:       "corrupt attrs row",
					Attributes: map[string]any{"region": "eu"},
				},
			})

			db, err := store.getOrOpenWritePartition("2026-12-08")
			require.NoError(t, err)
			_, err = db.Exec(`UPDATE logs SET attrs_json = ? WHERE body = 'corrupt attrs row'`, corruptCase.raw)
			require.NoError(t, err)

			attrPredicates := [][]model.LogPredicate{
				{{Field: "attr.region", Operator: model.LogPredicateOperatorMatch, Value: "eu"}},
				{{Field: "attr.region", Operator: model.LogPredicateOperatorNotMatch, Value: "us"}},
				{{Field: "attr.region", Operator: model.LogPredicateOperatorExists}},
			}

			for _, preds := range attrPredicates {
				page, queryErr := store.QueryLogs(ctx, model.LogQuery{
					Project:    "1",
					From:       base,
					To:         base.Add(time.Minute),
					Predicates: preds,
				})
				require.Error(t, queryErr)
				assert.Nil(t, page)
				assert.Contains(t, queryErr.Error(), "malformed log attrs_json")
				assert.Contains(t, queryErr.Error(), "log id")

				counts, countErr := store.QueryLogCounts(ctx, model.LogCountQuery{
					Project:    "1",
					From:       base,
					To:         base.Add(time.Minute),
					Step:       time.Minute,
					Predicates: preds,
				})
				require.Error(t, countErr)
				assert.Nil(t, counts)
				assert.Contains(t, countErr.Error(), "malformed log attrs_json")
				assert.Contains(t, countErr.Error(), "log id")
			}

			// Promoted-only wildcard query does not inspect attrs_json and succeeds.
			page, err := store.QueryLogs(ctx, model.LogQuery{
				Project: "1",
				From:    base,
				To:      base.Add(time.Minute),
				Predicates: []model.LogPredicate{
					{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "uzir-*"},
				},
			})
			require.NoError(t, err)
			require.Len(t, page.Logs, 1)
		})
	}
}

func TestQueryLogsAndCountsInvalidPredicatesFailBeforeOpeningPartition(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	// Place a corrupt SQLite partition on disk to verify validation fails before touching storage.
	corruptPath := store.partitionPath("2026-12-08")
	require.NoError(t, os.MkdirAll(filepath.Dir(corruptPath), 0o700))
	require.NoError(t, os.WriteFile(corruptPath, []byte("not a sqlite file"), 0o600))

	_, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    base,
		To:      base.Add(time.Minute),
		Predicates: []model.LogPredicate{
			{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: `uzir-\x`},
		},
	})
	require.ErrorIs(t, err, logpredicate.ErrInvalidPredicate)

	_, err = store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    base,
		To:      base.Add(time.Minute),
		Step:    time.Minute,
		Where:   map[string]string{"service": "uzir-*"},
		Predicates: []model.LogPredicate{
			{Field: "service", Operator: model.LogPredicateOperatorNotMatch, Value: "uzir-bad"},
		},
	})
	require.ErrorIs(t, err, logpredicate.ErrInvalidPredicate)
}

func TestQueryLogsContextCanceled(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp: base.Add(time.Second),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Service:   "uzir-api",
			Body:      "hello",
		},
	})

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()

	page, err := store.QueryLogs(cancelCtx, model.LogQuery{
		Project: "1",
		From:    base,
		To:      base.Add(time.Minute),
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, page)
}
