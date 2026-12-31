// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
)

// referenceQueryLogs evaluates query directly over all partitions using a plain
// non-sliced FTS join in (ts_ns DESC, id DESC) order, matching the historical
// single-query semantics for parity verification against sliced execution.
func referenceQueryLogs(t *testing.T, store *Store, query model.LogQuery) []model.LogRecord {
	t.Helper()
	ctx := context.Background()
	filter, err := store.buildLogFilterFromLogQuery(query)
	require.NoError(t, err)

	effectiveTo := query.To
	if filter.hasCursor {
		cursorTime := time.Unix(0, filter.cursor.TimestampNS).UTC()
		if effectiveTo.IsZero() || cursorTime.Before(effectiveTo) {
			effectiveTo = cursorTime
		}
	}
	days, err := store.partitionDaysInRange(query.From, effectiveTo)
	require.NoError(t, err)

	all := []model.LogRecord{}
	strictAttrs := filter.requiresAttributes()
	for _, day := range days {
		err := store.withReadPartition(day, func(db *sql.DB) error {
			ftsSearch, resolveErr := resolvePartitionFTSSearch(ctx, db, filter.search)
			if resolveErr != nil {
				return resolveErr
			}
			b := sq.Select(logSelectColumns).From("logs l")
			if ftsSearch != "" {
				b = b.Join("logs_fts ON logs_fts.rowid = l.id").
					Where("logs_fts MATCH ?", ftsSearch)
			}
			b = applyLogFilterClauses(b, filter).OrderBy("l.ts_ns DESC, l.id DESC")
			rows, queryErr := queryRows(ctx, db, b)
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				rec, scanErr := scanLogRecordWithAttrsMode(rows, strictAttrs)
				if scanErr != nil {
					return scanErr
				}
				if !filter.predicates.MatchRecord(rec) {
					continue
				}
				all = append(all, rec)
			}
			return rows.Err()
		})
		require.NoError(t, err)
	}
	return all
}

type slicedLogFixture struct {
	store *Store
	from  time.Time
	to    time.Time
	day1  string
	day2  string
}

// buildSlicedLogFixture creates two UTC days across two projects with multiple
// flushes (multiple FTS segments), late-arriving timestamps (id order != ts_ns
// order), tied nanosecond timestamps, promoted dimensions, and attributes.
func buildSlicedLogFixture(t *testing.T) slicedLogFixture {
	t.Helper()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	store.logSearchInitialSliceSize = 3
	store.logSearchMaxSliceSize = 6

	day2Base := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	day1Base := time.Date(2026, 12, 7, 23, 50, 0, 0, time.UTC)

	batches := [][]model.LogRecord{
		// Flush 1: day 1 baseline + ties across both projects.
		{
			{Timestamp: day1Base.Add(1 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v1.0", Body: "walrus handshake started svc-alpha:err", Attributes: map[string]any{"region": "us-east", "attempt": "1"}},
			{Timestamp: day1Base.Add(2 * time.Second), ProjectID: "2", Level: "warn", Severity: 13, Service: "worker-west", ServerID: "node-2", Environment: "staging", Release: "v1.1", Body: "walrus queue stalled", Attributes: map[string]any{"region": "us-west"}},
			{Timestamp: day1Base.Add(3 * time.Second), ProjectID: "1", Level: "error", Severity: 17, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v1.0", Body: "purple walrus dance timeout", Attributes: map[string]any{"region": "us-east", "retry": "true"}},
			{Timestamp: day1Base.Add(3 * time.Second), ProjectID: "1", Level: "error", Severity: 17, Service: "api-west", ServerID: "node-3", Environment: "prod", Release: "v1.0", Body: "purple walrus dance tied-a", Attributes: map[string]any{"region": "us-west", "retry": "false"}},
			{Timestamp: day1Base.Add(3 * time.Second), ProjectID: "2", Level: "info", Severity: 9, Service: "api-east", ServerID: "node-2", Environment: "prod", Release: "v1.2", Body: "purple walrus dance tied-proj2", Attributes: map[string]any{"region": "eu-west"}},
			{Timestamp: day1Base.Add(4 * time.Second), ProjectID: "1", Level: "debug", Severity: 5, Service: "matchmaker", ServerID: "node-4", Environment: "dev", Release: "v1.0", Body: "ordinary heartbeat", Attributes: map[string]any{"region": "us-east"}},
		},
		// Flush 2: day 1 later timestamps + late arrivals with older timestamps (out-of-order id vs ts_ns).
		{
			{Timestamp: day1Base.Add(8 * time.Second), ProjectID: "1", Level: "warn", Severity: 13, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v1.0", Body: "walrus cache miss svc-alpha:err", Attributes: map[string]any{"region": "us-east"}},
			{Timestamp: day1Base.Add(1500 * time.Millisecond), ProjectID: "1", Level: "error", Severity: 17, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v1.0", Body: "late purple walrus dance arrival", Attributes: map[string]any{"region": "us-east", "late": "yes"}},
			{Timestamp: day1Base.Add(9 * time.Second), ProjectID: "2", Level: "error", Severity: 17, Service: "worker-west", ServerID: "node-2", Environment: "prod", Release: "v1.2", Body: "ordinary worker tick", Attributes: map[string]any{"region": "us-west"}},
			{Timestamp: day2Base.Add(-time.Nanosecond), ProjectID: "1", Level: "error", Severity: 17, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v1.0", Body: "midnight-1 purple walrus dance", Attributes: map[string]any{"region": "us-east"}},
			{Timestamp: day2Base.Add(-time.Nanosecond), ProjectID: "1", Level: "info", Severity: 9, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v1.0", Body: "midnight-1 nonmatch", Attributes: map[string]any{"region": "us-east"}},
		},
		// Flush 3: day 2 around UTC midnight with ties + multi-project.
		{
			{Timestamp: day2Base, ProjectID: "1", Level: "error", Severity: 17, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v2.0", Body: "midnight-2 purple walrus dance a", Attributes: map[string]any{"region": "us-east"}},
			{Timestamp: day2Base, ProjectID: "1", Level: "warn", Severity: 13, Service: "api-west", ServerID: "node-3", Environment: "prod", Release: "v2.0", Body: "midnight-2 purple walrus dance b", Attributes: map[string]any{"region": "us-west"}},
			{Timestamp: day2Base, ProjectID: "2", Level: "error", Severity: 17, Service: "worker-west", ServerID: "node-2", Environment: "staging", Release: "v2.0", Body: "midnight-2 walrus svc-alpha:err", Attributes: map[string]any{"region": "eu-west"}},
			{Timestamp: day2Base.Add(2 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v2.0", Body: "ordinary day2 row 1", Attributes: map[string]any{"region": "us-east"}},
			{Timestamp: day2Base.Add(3 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v2.0", Body: "ordinary day2 row 2", Attributes: map[string]any{"region": "us-east"}},
			{Timestamp: day2Base.Add(4 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v2.0", Body: "ordinary day2 row 3", Attributes: map[string]any{"region": "us-east"}},
		},
		// Flush 4: day 2 more rows + late arrival into day 2 earlier than flush 3 rows.
		{
			{Timestamp: day2Base.Add(5 * time.Second), ProjectID: "1", Level: "error", Severity: 17, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v2.0", Body: "day2 newest walrus", Attributes: map[string]any{"region": "us-east"}},
			{Timestamp: day2Base.Add(500 * time.Millisecond), ProjectID: "1", Level: "error", Severity: 17, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v2.0", Body: "day2 late purple walrus dance", Attributes: map[string]any{"region": "us-east", "late": "yes"}},
			{Timestamp: day2Base.Add(6 * time.Second), ProjectID: "2", Level: "warn", Severity: 13, Service: "api-east", ServerID: "node-2", Environment: "prod", Release: "v2.1", Body: "day2 proj2 walrus", Attributes: map[string]any{"region": "us-west"}},
			{Timestamp: day2Base.Add(7 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v2.0", Body: "ordinary day2 row 4"},
			{Timestamp: day2Base.Add(8 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api-east", ServerID: "node-1", Environment: "prod", Release: "v2.0", Body: "ordinary day2 row 5"},
		},
	}

	ctx := context.Background()
	for _, batch := range batches {
		byProject := make(map[string][]model.LogRecord)
		for _, rec := range batch {
			byProject[rec.ProjectID] = append(byProject[rec.ProjectID], rec)
		}
		for projectID, records := range byProject {
			require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{ProjectID: projectID, Logs: records}))
		}
		require.NoError(t, store.Flush(ctx))
	}

	day1 := day1Base.Format(dayLayout)
	day2 := day2Base.Format(dayLayout)
	_, day1Segments := logSearchIndexSegments(t, store, day1)
	_, day2Segments := logSearchIndexSegments(t, store, day2)
	require.Greater(t, day1Segments, 1, "day 1 fixture should span multiple FTS segments")
	require.Greater(t, day2Segments, 1, "day 2 fixture should span multiple FTS segments")

	return slicedLogFixture{
		store: store,
		from:  day1Base,
		to:    day2Base.Add(10 * time.Second),
		day1:  day1,
		day2:  day2,
	}
}

func TestQueryLogsSlicedParityWithReference(t *testing.T) {
	t.Parallel()

	fix := buildSlicedLogFixture(t)

	cases := []struct {
		name  string
		query model.LogQuery
	}{
		{
			name: "raw FTS phrase single project",
			query: model.LogQuery{
				Project: "1",
				From:    fix.from,
				To:      fix.to,
				Search:  `"purple walrus dance"`,
				Limit:   50,
			},
		},
		{
			name: "raw FTS OR syntax no project filter",
			query: model.LogQuery{
				From:   fix.from,
				To:     fix.to,
				Search: "walrus OR heartbeat",
				Limit:  50,
			},
		},
		{
			name: "quoted fallback punctuation syntax",
			query: model.LogQuery{
				From:   fix.from,
				To:     fix.to,
				Search: "svc-alpha:err",
				Limit:  50,
			},
		},
		{
			name: "absent phrase returns empty",
			query: model.LogQuery{
				Project: "1",
				From:    fix.from,
				To:      fix.to,
				Search:  `"zebra absent phrase"`,
				Limit:   50,
			},
		},
		{
			name: "levels and exact promoted filter",
			query: model.LogQuery{
				Project: "1",
				From:    fix.from,
				To:      fix.to,
				Search:  "walrus",
				Levels:  []string{"error", "warn"},
				Service: "api-east",
				Limit:   50,
			},
		},
		{
			name: "glob promoted filter",
			query: model.LogQuery{
				From:    fix.from,
				To:      fix.to,
				Search:  "walrus",
				Service: "api-*",
				Limit:   50,
			},
		},
		{
			name: "negated and existence predicates",
			query: model.LogQuery{
				From:   fix.from,
				To:     fix.to,
				Search: "walrus",
				Predicates: []model.LogPredicate{
					{Field: "service", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorNotMatch, Value: "worker-*"},
					{Field: "attr.late", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorExists},
				},
				Limit: 50,
			},
		},
		{
			name: "attribute predicate across slices",
			query: model.LogQuery{
				From:       fix.from,
				To:         fix.to,
				Search:     "walrus",
				Attributes: map[string]string{"region": "us-east"},
				Limit:      50,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := referenceQueryLogs(t, fix.store, tc.query)

			// Full single-page query.
			page, err := fix.store.QueryLogs(context.Background(), tc.query)
			require.NoError(t, err)
			assert.False(t, page.HasMore)
			assert.Empty(t, page.NextCursor)
			assert.Equal(t, want, page.Logs)

			// Paginated with small limit across slices and day boundaries.
			pagedQuery := tc.query
			pagedQuery.Limit = 2
			gotBodies := collectAllPagedLogs(t, fix.store, pagedQuery)
			var wantBodies []string
			for _, rec := range want {
				wantBodies = append(wantBodies, rec.Body)
			}
			assert.Equal(t, wantBodies, gotBodies)
		})
	}
}

func TestQueryLogsSlicedBudgetExpiresAfterEverySlice(t *testing.T) {
	t.Parallel()

	fix := buildSlicedLogFixture(t)
	ctx := context.Background()

	// Inject a clock that advances by 1 second on every read, with a 1ms budget,
	// so every non-empty slice finishes with an expired budget deterministically.
	var tick atomic.Int64
	baseClock := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	fix.store.nowFunc = func() time.Time {
		step := tick.Add(1)
		return baseClock.Add(time.Duration(step) * time.Second)
	}

	for _, tc := range []struct {
		name    string
		project string
		search  string
		limit   int
	}{
		{name: "single project rare phrase", project: "1", search: `"purple walrus dance"`, limit: 10},
		{name: "single project absent phrase", project: "1", search: `"zebra absent phrase"`, limit: 10},
		{name: "all projects rare phrase", project: "", search: `"purple walrus dance"`, limit: 10},
		{name: "all projects small limit=2", project: "", search: "walrus", limit: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baseQuery := model.LogQuery{
				Project:      tc.project,
				From:         fix.from,
				To:           fix.to,
				Search:       tc.search,
				Limit:        tc.limit,
				SearchBudget: time.Millisecond,
			}
			wantRecords := referenceQueryLogs(t, fix.store, model.LogQuery{
				Project: tc.project,
				From:    fix.from,
				To:      fix.to,
				Search:  tc.search,
				Limit:   100,
			})

			var (
				gotRecords      = []model.LogRecord{}
				emptyHasMoreCnt int
				prevCursor      *model.LogCursor
				query           = baseQuery
			)
			for pageNum := range 64 {
				page, err := fix.store.QueryLogs(ctx, query)
				require.NoError(t, err, "page=%d", pageNum)

				gotRecords = append(gotRecords, page.Logs...)
				if len(page.Logs) == 0 && page.HasMore {
					emptyHasMoreCnt++
				}

				if !page.HasMore {
					assert.Empty(t, page.NextCursor, "final page must omit next_cursor")
					break
				}
				require.NotEmpty(t, page.NextCursor, "has_more=true requires next_cursor")

				decoded, decodeErr := model.DecodeLogCursor(page.NextCursor)
				require.NoError(t, decodeErr)
				assert.False(t, decoded.Legacy)
				if prevCursor != nil {
					strictlyOlder := decoded.TimestampNS < prevCursor.TimestampNS ||
						(decoded.TimestampNS == prevCursor.TimestampNS && decoded.ID < prevCursor.ID)
					require.True(t, strictlyOlder,
						"page %d cursor (%d,%d) must be strictly older than previous (%d,%d)",
						pageNum, decoded.TimestampNS, decoded.ID, prevCursor.TimestampNS, prevCursor.ID)
				}
				prevCursor = &decoded
				query.Cursor = page.NextCursor
			}

			assert.Equal(t, wantRecords, gotRecords)
			if tc.search == `"zebra absent phrase"` {
				assert.Positive(t, emptyHasMoreCnt, "absent search under per-slice budget must emit empty partial pages")
			}
		})
	}
}

func TestQueryLogsBudgetSpentOnFullWindowReturnsNoMore(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	store.logSearchInitialSliceSize = 100
	store.logSearchMaxSliceSize = 100
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{Timestamp: base, ProjectID: "1", Level: "info", Severity: 9, Service: "api", Body: "alpha"},
		{Timestamp: base.Add(time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api", Body: "beta"},
	})

	var tick atomic.Int64
	store.nowFunc = func() time.Time {
		return base.Add(time.Duration(tick.Add(1)) * time.Minute)
	}

	// Single day fits in one slice: even though budget expires during slice 1, the
	// entire window was scanned so has_more must be false and next_cursor empty.
	page, err := store.QueryLogs(context.Background(), model.LogQuery{
		Project:      "1",
		From:         base,
		To:           base.Add(2 * time.Second),
		Search:       "absent",
		Limit:        10,
		SearchBudget: time.Millisecond,
	})
	require.NoError(t, err)
	assert.Empty(t, page.Logs)
	assert.False(t, page.HasMore)
	assert.Empty(t, page.NextCursor)
}

func TestQueryLogsBudgetLimitPlusOneCursorUsesLastReturnedRow(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	store.logSearchInitialSliceSize = 10
	store.logSearchMaxSliceSize = 10
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

	records := make([]model.LogRecord, 0, 12)
	for index := range 12 {
		records = append(records, model.LogRecord{
			Timestamp: base.Add(time.Duration(index) * time.Second),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Service:   "api",
			Body:      fmt.Sprintf("walrus row %d", index),
		})
	}
	ingestLogsAndFlush(t, store, "1", records)

	var tick atomic.Int64
	store.nowFunc = func() time.Time {
		return base.Add(time.Duration(tick.Add(1)) * time.Minute)
	}

	// Limit=2, slice=10: slice 1 finds 3 matches (> limit) AND budget expires.
	// Cursor must encode the 2nd returned row (row 10), not the 10th scanned row (row 2).
	page, err := store.QueryLogs(context.Background(), model.LogQuery{
		Project:      "1",
		From:         base,
		To:           base.Add(20 * time.Second),
		Search:       "walrus",
		Limit:        2,
		SearchBudget: time.Millisecond,
	})
	require.NoError(t, err)
	require.Len(t, page.Logs, 2)
	assert.True(t, page.HasMore)
	decoded, err := model.DecodeLogCursor(page.NextCursor)
	require.NoError(t, err)
	lastReturned := page.Logs[len(page.Logs)-1]
	assert.Equal(t, lastReturned.Timestamp.UTC().UnixNano(), decoded.TimestampNS)
	assert.Equal(t, lastReturned.ID, decoded.ID)
}

func TestQueryLogsSlicedEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("cancelled context returns error never partial page", func(t *testing.T) {
		t.Parallel()

		fix := buildSlicedLogFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		page, err := fix.store.QueryLogs(ctx, model.LogQuery{
			Project:      "1",
			From:         fix.from,
			To:           fix.to,
			Search:       "walrus",
			Limit:        10,
			SearchBudget: 5 * time.Second,
		})
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, page)

		expiredCtx, expiredCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer expiredCancel()
		page, err = fix.store.QueryLogs(expiredCtx, model.LogQuery{
			Project:      "1",
			From:         fix.from,
			To:           fix.to,
			Search:       "walrus",
			Limit:        10,
			SearchBudget: 5 * time.Second,
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Nil(t, page)
	})

	t.Run("missing logs_fts errors for search counts and facets", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
		base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
		ingestLogsAndFlush(t, store, "1", []model.LogRecord{
			{Timestamp: base, ProjectID: "1", Level: "info", Severity: 9, Service: "api", Body: "walrus"},
		})
		day := base.Format(dayLayout)
		writeDB, err := store.getOrOpenWritePartition(day)
		require.NoError(t, err)
		_, err = writeDB.Exec(`DROP TABLE logs_fts`)
		require.NoError(t, err)

		ctx := context.Background()
		_, err = store.QueryLogs(ctx, model.LogQuery{
			Project: "1",
			From:    base,
			To:      base.Add(time.Minute),
			Search:  "walrus",
			Limit:   10,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "logs_fts")

		_, err = store.QueryLogCounts(ctx, model.LogCountQuery{
			Project: "1",
			From:    base,
			To:      base.Add(time.Minute),
			Step:    time.Minute,
			Search:  "walrus",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "logs_fts")

		_, err = store.QueryLogFacets(ctx, model.LogFacetQuery{
			Project: "1",
			From:    base,
			To:      base.Add(time.Minute),
			Search:  "walrus",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "logs_fts")
	})

	t.Run("malformed attributes in later slice fails request", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
		store.logSearchInitialSliceSize = 2
		store.logSearchMaxSliceSize = 2
		base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
		ingestLogsAndFlush(t, store, "1", []model.LogRecord{
			{Timestamp: base.Add(1 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api", Body: "walrus corrupt target"},
			{Timestamp: base.Add(2 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api", Body: "ordinary 1"},
			{Timestamp: base.Add(3 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api", Body: "ordinary 2"},
			{Timestamp: base.Add(4 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api", Body: "ordinary 3"},
		})

		day := base.Format(dayLayout)
		writeDB, err := store.getOrOpenWritePartition(day)
		require.NoError(t, err)
		_, err = writeDB.Exec(`UPDATE logs SET attrs_json = '{bad-json' WHERE body = 'walrus corrupt target'`)
		require.NoError(t, err)

		_, err = store.QueryLogs(context.Background(), model.LogQuery{
			Project:    "1",
			From:       base,
			To:         base.Add(10 * time.Second),
			Search:     "walrus",
			Attributes: map[string]string{"env": "prod"},
			Limit:      10,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "malformed log attrs_json")
	})

	t.Run("legacy numeric cursors work with sliced FTS search", func(t *testing.T) {
		t.Parallel()

		fix := buildSlicedLogFixture(t)
		ctx := context.Background()

		zeroPage, err := fix.store.QueryLogs(ctx, model.LogQuery{
			Project: "1",
			From:    fix.from,
			To:      fix.to,
			Search:  `"purple walrus dance"`,
			Limit:   50,
			Cursor:  "0",
		})
		require.NoError(t, err)
		wantAll := referenceQueryLogs(t, fix.store, model.LogQuery{
			Project: "1",
			From:    fix.from,
			To:      fix.to,
			Search:  `"purple walrus dance"`,
			Limit:   50,
		})
		assert.Equal(t, wantAll, zeroPage.Logs)

		cutoff := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
		legacyCursor := strconv.FormatInt(cutoff.UnixNano(), 10)
		legacyPage, err := fix.store.QueryLogs(ctx, model.LogQuery{
			Project: "1",
			From:    fix.from,
			To:      fix.to,
			Search:  `"purple walrus dance"`,
			Limit:   50,
			Cursor:  legacyCursor,
		})
		require.NoError(t, err)
		wantLegacy := referenceQueryLogs(t, fix.store, model.LogQuery{
			Project: "1",
			From:    fix.from,
			To:      fix.to,
			Search:  `"purple walrus dance"`,
			Limit:   50,
			Cursor:  legacyCursor,
		})
		assert.Equal(t, wantLegacy, legacyPage.Logs)
		assert.NotEmpty(t, legacyPage.Logs)
	})
}

func TestLogSearchCountsAndFacetsExplainQueryPlans(t *testing.T) {
	t.Parallel()

	fix := buildSlicedLogFixture(t)
	ctx := context.Background()

	filter := logFilterSpec{
		projectID: "1",
		from:      fix.from,
		to:        fix.to,
		search:    `"purple walrus dance"`,
	}

	explainPlan := func(db *sql.DB, builder sq.SelectBuilder) string {
		t.Helper()
		statement, args, err := builder.ToSql()
		require.NoError(t, err)
		rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+statement, args...)
		require.NoError(t, err, "sql=%s", statement)
		defer func() { _ = rows.Close() }()

		var details []string
		for rows.Next() {
			var (
				id     int
				parent int
				notUse int
				detail string
			)
			require.NoError(t, rows.Scan(&id, &parent, &notUse, &detail))
			details = append(details, detail)
		}
		require.NoError(t, rows.Err())
		return strings.Join(details, "\n")
	}

	err := fix.store.withReadPartition(fix.day1, func(db *sql.DB) error {
		posPlan := explainPlan(db, buildLogPositionSliceQuery(filter, "1", 1025))
		assert.Contains(t, posPlan, "USING COVERING INDEX idx_logs_ts", "position slice plan:\n%s", posPlan)
		assert.NotContains(t, posPlan, "logs_fts", "position slice must not touch logs_fts")

		rangePlan := explainPlan(db, logRowIDRangeQuery(filter, "1"))
		assert.Contains(t, rangePlan, "USING COVERING INDEX idx_logs_ts", "rowid range plan:\n%s", rangePlan)

		slicePlan := explainPlan(db, buildLogSliceFTSQuery(
			filter,
			`"purple walrus dance"`,
			1,
			100,
			logPosition{id: 1, timestampNS: fix.from.UnixNano()},
			21,
		))
		assert.Contains(t, slicePlan, "SCAN logs_fts VIRTUAL TABLE INDEX 0:M2><", "sliced search plan:\n%s", slicePlan)
		assert.Contains(t, slicePlan, "SEARCH l USING INTEGER PRIMARY KEY (rowid=?)", "sliced search plan:\n%s", slicePlan)

		countSQLPlan := explainPlan(db, buildLogCountSQLQuery(filter, `"purple walrus dance"`, 1, 100, int64(time.Minute)))
		assert.Contains(t, countSQLPlan, "SCAN logs_fts VIRTUAL TABLE INDEX 0:M2><", "count SQL plan:\n%s", countSQLPlan)
		assert.Contains(t, countSQLPlan, "SEARCH l USING INTEGER PRIMARY KEY (rowid=?)", "count SQL plan:\n%s", countSQLPlan)

		countScanPlan := explainPlan(db, buildLogCountScanQuery(filter, `"purple walrus dance"`, 1, 100))
		assert.Contains(t, countScanPlan, "SCAN logs_fts VIRTUAL TABLE INDEX 0:M2><", "count scan plan:\n%s", countScanPlan)
		assert.Contains(t, countScanPlan, "SEARCH l USING INTEGER PRIMARY KEY (rowid=?)", "count scan plan:\n%s", countScanPlan)

		facetPlan := explainPlan(db, buildLogFacetScanQuery(filter, `"purple walrus dance"`, 1, 100))
		assert.Contains(t, facetPlan, "SCAN logs_fts VIRTUAL TABLE INDEX 0:M2><", "facet plan:\n%s", facetPlan)
		assert.Contains(t, facetPlan, "SEARCH l USING INTEGER PRIMARY KEY (rowid=?)", "facet plan:\n%s", facetPlan)

		// Queries without q must keep using plain logs SQL without logs_fts.
		plainFilter := filter
		plainFilter.search = ""
		plainSQL, _, sqlErr := buildLogQuery(plainFilter, 100).ToSql()
		require.NoError(t, sqlErr)
		assert.NotContains(t, plainSQL, "logs_fts")
		assert.Contains(t, plainSQL, "FROM logs l")
		return nil
	})
	require.NoError(t, err)
}

func TestLogCountsAndFacetsWithSearchMultiProjectParity(t *testing.T) {
	t.Parallel()

	fix := buildSlicedLogFixture(t)
	ctx := context.Background()

	for _, tc := range []struct {
		name    string
		project string
		search  string
	}{
		{name: "single project rare phrase", project: "1", search: `"purple walrus dance"`},
		{name: "all projects rare phrase", project: "", search: `"purple walrus dance"`},
		{name: "all projects quoted fallback", project: "", search: "svc-alpha:err"},
		{name: "all projects absent phrase", project: "", search: `"zebra absent phrase"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := referenceQueryLogs(t, fix.store, model.LogQuery{
				Project: tc.project,
				From:    fix.from,
				To:      fix.to,
				Search:  tc.search,
			})

			counts, err := fix.store.QueryLogCounts(ctx, model.LogCountQuery{
				Project: tc.project,
				From:    fix.from,
				To:      fix.to,
				Step:    time.Minute,
				Search:  tc.search,
			})
			require.NoError(t, err)
			assert.Equal(t, int64(len(want)), counts.Total)

			facets, err := fix.store.QueryLogFacets(ctx, model.LogFacetQuery{
				Project: tc.project,
				From:    fix.from,
				To:      fix.to,
				Search:  tc.search,
			})
			require.NoError(t, err)
			assert.Equal(t, int64(len(want)), facets.MatchingLogs)
		})
	}
}
