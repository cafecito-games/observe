// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func exhaustiveQueryLogs(t *testing.T, store *Store, query model.LogQuery) []model.LogRecord {
	t.Helper()
	ctx := context.Background()
	query.Limit = 500
	query.Cursor = ""

	var all []model.LogRecord
	for {
		page, err := store.QueryLogs(ctx, query)
		require.NoError(t, err)
		all = append(all, page.Logs...)
		if !page.HasMore {
			break
		}
		require.NotEmpty(t, page.NextCursor)
		require.NotEqual(t, query.Cursor, page.NextCursor)
		query.Cursor = page.NextCursor
	}
	return all
}

func bucketLogRecords(records []model.LogRecord, step time.Duration) ([]model.LogCountPoint, int64) {
	step = max(step, minLogCountStep)
	stepNanos := int64(step)
	counts := make(map[int64]int64)
	for _, record := range records {
		bucketNanos := alignLogBucketNanos(record.Timestamp.UTC().UnixNano(), stepNanos)
		counts[bucketNanos]++
	}
	if len(counts) == 0 {
		return []model.LogCountPoint{}, 0
	}
	timestamps := make([]int64, 0, len(counts))
	for bucketNanos := range counts {
		timestamps = append(timestamps, bucketNanos)
	}
	slices.Sort(timestamps)

	points := make([]model.LogCountPoint, 0, len(timestamps))
	var total int64
	for _, bucketNanos := range timestamps {
		count := counts[bucketNanos]
		points = append(points, model.LogCountPoint{
			Timestamp: time.Unix(0, bucketNanos).UTC(),
			Count:     count,
		})
		total += count
	}
	return points, total
}

func ingestLogsAndFlush(t *testing.T, store *Store, projectID string, logs []model.LogRecord) {
	t.Helper()
	ctx := context.Background()
	const chunkSize = 1000
	for start := 0; start < len(logs); start += chunkSize {
		end := min(start+chunkSize, len(logs))
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: projectID,
			Logs:      logs[start:end],
		}))
	}
	require.NoError(t, store.Flush(ctx))
}

type cancelAfterErrChecksContext struct {
	context.Context
	cancel         context.CancelFunc
	checksBeforeOp int64
	checks         atomic.Int64
}

func newCancelAfterErrChecksContext(parent context.Context, checksBeforeCancel int64) *cancelAfterErrChecksContext {
	child, cancel := context.WithCancel(parent)
	return &cancelAfterErrChecksContext{
		Context:        child,
		cancel:         cancel,
		checksBeforeOp: checksBeforeCancel,
	}
}

func (c *cancelAfterErrChecksContext) Err() error {
	if c.checks.Add(1) > c.checksBeforeOp {
		c.cancel()
	}
	return c.Context.Err()
}

func TestQueryLogCountsOverFiveThousandMatchesNoPaginationCap(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)

	const matchingCount = 5400
	logs := make([]model.LogRecord, 0, matchingCount+200)
	for index := range matchingCount {
		// Distinct nanosecond timestamps spread across 60 seconds (six 10s buckets of 900 logs each).
		bucketOffset := time.Duration(index%6) * 10 * time.Second
		subOffset := time.Duration(index/6)*time.Millisecond + time.Duration(index%6)*time.Nanosecond
		logs = append(logs, model.LogRecord{
			Timestamp:   base.Add(bucketOffset + subOffset),
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "prod",
			Release:     "v2.1.0",
			Body:        "packet decode failure",
			Attributes:  map[string]any{"zone": "oakhaven", "attempt": 2},
		})
	}
	// Non-matching logs that must not be counted.
	for index := range 200 {
		logs = append(logs, model.LogRecord{
			Timestamp:   base.Add(time.Duration(index%6)*10*time.Second + 5*time.Second + time.Duration(index)*time.Millisecond),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "prod",
			Release:     "v2.1.0",
			Body:        "packet decode ok",
			Attributes:  map[string]any{"zone": "other", "attempt": 1},
		})
	}
	ingestLogsAndFlush(t, store, "1", logs)

	from := base
	to := base.Add(time.Minute)

	// Column-only SQL aggregation path exceeds maxLogLimit (5000).
	columnResult, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "game-server",
		From:    from,
		To:      to,
		Step:    10 * time.Second,
		Levels:  []string{"error"},
		Where:   map[string]string{"service": "gameserver"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(matchingCount), columnResult.Total)
	require.Len(t, columnResult.Points, 6)
	for index, point := range columnResult.Points {
		assert.Equal(t, base.Add(time.Duration(index)*10*time.Second), point.Timestamp)
		assert.Equal(t, int64(900), point.Count)
	}

	// Custom attribute post-filter path must also never apply a record limit.
	attrResult, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "game-server",
		From:    from,
		To:      to,
		Step:    10 * time.Second,
		Levels:  []string{"error"},
		Where: map[string]string{
			"service": "gameserver",
			"zone":    "oakhaven",
			"attempt": "2",
		},
	})
	require.NoError(t, err)
	assert.Equal(t, columnResult.Points, attrResult.Points)
	assert.Equal(t, int64(matchingCount), attrResult.Total)

	// Parity check against exhaustive paginated QueryLogs walk.
	allRecords := exhaustiveQueryLogs(t, store, model.LogQuery{
		Project:    "game-server",
		From:       from,
		To:         to,
		Levels:     []string{"error"},
		Service:    "gameserver",
		Attributes: map[string]string{"zone": "oakhaven", "attempt": "2"},
	})
	require.Len(t, allRecords, matchingCount)
	expectedPoints, expectedTotal := bucketLogRecords(allRecords, 10*time.Second)
	assert.Equal(t, expectedTotal, attrResult.Total)
	assert.Equal(t, expectedPoints, attrResult.Points)
}

func TestQueryLogCountsAlignmentAndMinimumStep(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)

	timestamps := []time.Time{
		base.Add(-time.Nanosecond), // Out of window (before from)
		base,                       // Exact from -> 14:00:00 bucket
		base.Add(9*time.Second + 999_999_999*time.Nanosecond),  // End of 14:00:00 10s bucket
		base.Add(10 * time.Second),                             // Exact start of 14:00:10 10s bucket
		base.Add(10 * time.Second),                             // Duplicate ts_ns must still be counted
		base.Add(59*time.Second + 999_999_999*time.Nanosecond), // End of 14:00:50 10s / 14:00:00 1m bucket
		base.Add(time.Minute),                                  // Exact start of 14:01:00 bucket (also exact to)
		base.Add(time.Minute + time.Nanosecond),                // Out of window (after to)
	}

	logs := make([]model.LogRecord, 0, len(timestamps))
	samples := make([]model.MetricSample, 0, len(timestamps))
	for index, ts := range timestamps {
		logs = append(logs, model.LogRecord{
			Timestamp: ts,
			ProjectID: "1",
			Level:     "error",
			Severity:  17,
			Service:   "api",
			Body:      fmt.Sprintf("boundary log %d", index),
		})
		if !ts.Before(base) && !ts.After(base.Add(time.Minute)) {
			samples = append(samples, model.MetricSample{
				Timestamp: ts,
				ProjectID: "1",
				Name:      "api.errors",
				Type:      model.MetricTypeCounter,
				Value:     1,
				Service:   "api",
			})
		}
	}
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs:      logs,
		Metrics:   samples,
	}))
	require.NoError(t, store.Flush(ctx))

	// Non-UTC input timezone must normalize to UTC.
	est := time.FixedZone("EST", -5*3600)
	fromEST := base.In(est)
	toEST := base.Add(time.Minute).In(est)

	// Sub-10s step (3s) clamps to 10s minimum effective step and produces sparse UTC buckets.
	res10s, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    fromEST,
		To:      toEST,
		Step:    3 * time.Second,
	})
	require.NoError(t, err)
	assert.Equal(t, time.UTC, res10s.From.Location())
	assert.Equal(t, time.UTC, res10s.To.Location())
	assert.Equal(t, 10*time.Second, res10s.Step)
	assert.Equal(t, int64(6), res10s.Total)
	assert.Equal(t, []model.LogCountPoint{
		{Timestamp: base, Count: 2},
		{Timestamp: base.Add(10 * time.Second), Count: 2},
		{Timestamp: base.Add(50 * time.Second), Count: 1},
		{Timestamp: base.Add(time.Minute), Count: 1},
	}, res10s.Points)

	// Bucket timestamps match QueryMetrics exactly for 10s and 1m steps.
	metricRes10s, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "api.errors",
		From:         base,
		To:           base.Add(time.Minute),
		Step:         10 * time.Second,
		Aggregations: []string{"sum"},
	})
	require.NoError(t, err)
	require.Len(t, metricRes10s.Series, 1)
	require.Len(t, metricRes10s.Series[0].Points, len(res10s.Points))
	for index := range res10s.Points {
		assert.Equal(t, metricRes10s.Series[0].Points[index].Timestamp, res10s.Points[index].Timestamp)
		assert.Equal(t, metricRes10s.Series[0].Points[index].Count, res10s.Points[index].Count)
	}

	res1m, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    base,
		To:      base.Add(time.Minute),
		Step:    time.Minute,
	})
	require.NoError(t, err)
	assert.Equal(t, time.Minute, res1m.Step)
	assert.Equal(t, int64(6), res1m.Total)
	assert.Equal(t, []model.LogCountPoint{
		{Timestamp: base, Count: 5},
		{Timestamp: base.Add(time.Minute), Count: 1},
	}, res1m.Points)

	metricRes1m, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "api.errors",
		From:         base,
		To:           base.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
	})
	require.NoError(t, err)
	require.Len(t, metricRes1m.Series, 1)
	require.Len(t, metricRes1m.Series[0].Points, len(res1m.Points))
	for index := range res1m.Points {
		assert.Equal(t, metricRes1m.Series[0].Points[index].Timestamp, res1m.Points[index].Timestamp)
		assert.Equal(t, metricRes1m.Series[0].Points[index].Count, res1m.Points[index].Count)
	}

	// Zero-width instant window [t, t] matches exact timestamp only.
	instantRes, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    base.Add(10 * time.Second),
		To:      base.Add(10 * time.Second),
		Step:    10 * time.Second,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), instantRes.Total)
	assert.Equal(t, []model.LogCountPoint{
		{Timestamp: base.Add(10 * time.Second), Count: 2},
	}, instantRes.Points)
}

func TestQueryLogCountsFractionalSecondStepPreservesExactAlignment(t *testing.T) {
	t.Parallel()

	// 1800000090s is an exact multiple of 10.5s (171428580 * 10.5s).
	base := time.Unix(1800000090, 0).UTC()
	store := openTestStore(t, nil, fixedClock(base.Add(time.Hour)))
	ctx := context.Background()
	step := 10*time.Second + 500*time.Millisecond

	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp:  base.Add(10*time.Second + 250*time.Millisecond), // < 10.5s -> base bucket
			ProjectID:  "1",
			Level:      "error",
			Severity:   17,
			Service:    "api",
			Body:       "first fractional bucket",
			Attributes: map[string]any{"zone": "town"},
		},
		{
			Timestamp:  base.Add(10*time.Second + 500*time.Millisecond), // == 10.5s -> base+10.5s bucket
			ProjectID:  "1",
			Level:      "error",
			Severity:   17,
			Service:    "api",
			Body:       "second fractional bucket",
			Attributes: map[string]any{"zone": "town"},
		},
	})

	expectedPoints := []model.LogCountPoint{
		{Timestamp: base, Count: 1},
		{Timestamp: base.Add(step), Count: 1},
	}

	for _, where := range []map[string]string{
		{"service": "api"},
		{"service": "api", "zone": "town"},
	} {
		res, err := store.QueryLogCounts(ctx, model.LogCountQuery{
			Project: "1",
			From:    base,
			To:      base.Add(20 * time.Second),
			Step:    step,
			Where:   where,
		})
		require.NoError(t, err)
		assert.Equal(t, step, res.Step)
		assert.Equal(t, int64(2), res.Total)
		assert.Equal(t, expectedPoints, res.Points)
	}
}

func TestQueryLogCountsCrossDayPartitions(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	// Dec 5 and Dec 7 have logs; Dec 6 has no partition on disk (missing day in the middle).
	day1 := time.Date(2026, 12, 5, 23, 59, 55, 0, time.UTC)
	day3Early := time.Date(2026, 12, 7, 0, 0, 5, 0, time.UTC)
	day3Later := time.Date(2026, 12, 7, 0, 1, 15, 0, time.UTC)

	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp:  day1,
			ProjectID:  "1",
			Level:      "error",
			Severity:   17,
			Service:    "gameserver",
			Body:       "day1 error",
			Attributes: map[string]any{"shard": "a"},
		},
		{
			Timestamp:  day3Early,
			ProjectID:  "1",
			Level:      "error",
			Severity:   17,
			Service:    "gameserver",
			Body:       "day3 early error",
			Attributes: map[string]any{"shard": "a"},
		},
		{
			Timestamp:  day3Later,
			ProjectID:  "1",
			Level:      "error",
			Severity:   17,
			Service:    "gameserver",
			Body:       "day3 later error",
			Attributes: map[string]any{"shard": "a"},
		},
	})

	// 1m step across missing middle day produces ascending UTC buckets.
	res, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    day1.Add(-time.Minute),
		To:      day3Later.Add(time.Minute),
		Step:    time.Minute,
		Levels:  []string{"error"},
		Where:   map[string]string{"shard": "a"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3), res.Total)
	assert.Equal(t, []model.LogCountPoint{
		{Timestamp: time.Date(2026, 12, 5, 23, 59, 0, 0, time.UTC), Count: 1},
		{Timestamp: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), Count: 1},
		{Timestamp: time.Date(2026, 12, 7, 0, 1, 0, 0, time.UTC), Count: 1},
	}, res.Points)

	// Step wider than 24h merges counts from multiple partitions into the same aligned bucket.
	day2 := time.Date(2026, 12, 6, 0, 0, 10, 0, time.UTC)
	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp: day2,
			ProjectID: "1",
			Level:     "error",
			Severity:  17,
			Service:   "gameserver",
			Body:      "day2 error",
		},
	})
	wideStep := 48 * time.Hour
	wideStepNanos := int64(wideStep)
	day1Bucket := alignLogBucketNanos(day1.UnixNano(), wideStepNanos)
	day2Bucket := alignLogBucketNanos(day2.UnixNano(), wideStepNanos)
	day3Bucket := alignLogBucketNanos(day3Early.UnixNano(), wideStepNanos)
	require.True(t, day1Bucket == day2Bucket || day2Bucket == day3Bucket, "adjacent days must share one 48h UTC bucket")

	mergedRes, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    day1.Add(-time.Minute),
		To:      day3Later.Add(time.Minute),
		Step:    wideStep,
		Levels:  []string{"error"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(4), mergedRes.Total)
	var sumPoints int64
	for _, point := range mergedRes.Points {
		sumPoints += point.Count
	}
	assert.Equal(t, int64(4), sumPoints)
	assert.Less(t, len(mergedRes.Points), 3, "two adjacent days must merge into one aligned 48h bucket")
}

func TestQueryLogCountsArchiveMode(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	archiveDay := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)

	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp:   archiveDay.Add(2 * time.Second),
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "gameserver",
			Environment: "prod",
			Body:        "disconnect timeout on db-shard:02",
			Attributes:  map[string]any{"region": "us-east"},
		},
		{
			Timestamp:   archiveDay.Add(15 * time.Second),
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "gameserver",
			Environment: "prod",
			Body:        "disconnect timeout on db-shard:02",
			Attributes:  map[string]any{"region": "us-east"},
		},
		{
			Timestamp:   archiveDay.Add(16 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "gameserver",
			Environment: "prod",
			Body:        "reconnected",
			Attributes:  map[string]any{"region": "eu-west"},
		},
	})

	// Seal the partition and compress it into an offline .db.zst archive.
	require.NoError(t, store.RunMaintenance(ctx, time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), nil))
	partPath := store.partitionPath("2026-11-15")
	zstPath := filepath.Join(t.TempDir(), "2026-11-15.db.zst")
	require.NoError(t, archive.CompressFile(partPath, zstPath))

	archiveStore, err := OpenArchive(zstPath)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, archiveStore.Close())
	}()

	// Column + FTS fallback query on offline archive.
	colRes, err := archiveStore.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    archiveDay,
		To:      archiveDay.Add(time.Minute),
		Step:    10 * time.Second,
		Search:  "db-shard:02",
		Levels:  []string{"error"},
		Where:   map[string]string{"env": "prod"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), colRes.Total)
	assert.Equal(t, []model.LogCountPoint{
		{Timestamp: archiveDay, Count: 1},
		{Timestamp: archiveDay.Add(10 * time.Second), Count: 1},
	}, colRes.Points)

	// Attribute-filtered query on offline archive.
	attrRes, err := archiveStore.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    archiveDay,
		To:      archiveDay.Add(time.Minute),
		Step:    time.Minute,
		Where:   map[string]string{"region": "us-east"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), attrRes.Total)
	assert.Equal(t, []model.LogCountPoint{
		{Timestamp: archiveDay, Count: 2},
	}, attrRes.Points)

	// Non-overlapping window on archive returns empty points and zero total.
	emptyRes, err := archiveStore.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    archiveDay.Add(24 * time.Hour),
		To:      archiveDay.Add(25 * time.Hour),
		Step:    time.Minute,
	})
	require.NoError(t, err)
	assert.NotNil(t, emptyRes.Points)
	assert.Empty(t, emptyRes.Points)
	assert.Equal(t, int64(0), emptyRes.Total)
}

func TestQueryLogCountsFilterParityWithQueryLogs(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)

	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp:   base.Add(1 * time.Second),
			ProjectID:   "1",
			Level:       "warn",
			Severity:    13,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "prod",
			Release:     "v1.0.0",
			TraceID:     "trace-111",
			Body:        "slow tick detected on db-shard:02 pathfinding",
			Attributes: map[string]any{
				"tick_ms": 62.5,
				"retries": 3,
				"dry_run": false,
				"zone":    "town_square",
				"service": "attr-shadow-should-not-match-column",
			},
		},
		{
			Timestamp:   base.Add(12 * time.Second),
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "prod",
			Release:     "v1.0.0",
			TraceID:     "trace-111",
			Body:        "slow tick timeout waiting for db-shard:02",
			Attributes: map[string]any{
				"tick_ms": 115.0,
				"retries": 3,
				"dry_run": true,
				"zone":    "town_square",
			},
		},
		{
			Timestamp:   base.Add(25 * time.Second),
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "auth",
			ServerID:    "node-2",
			Environment: "staging",
			Release:     "v1.1.0",
			TraceID:     "trace-222",
			Body:        "err/code-500 token validation failed",
			Attributes: map[string]any{
				"zone": "lobby",
			},
		},
		{
			Timestamp:   base.Add(35 * time.Second),
			ProjectID:   "2",
			Level:       "fatal",
			Severity:    21,
			Service:     "client",
			ServerID:    "client-1",
			Environment: "prod",
			Release:     "v1.0.0",
			TraceID:     "trace-333",
			Body:        "fatal crash on db-shard:02",
			Attributes: map[string]any{
				"zone": "town_square",
			},
		},
		{
			Timestamp:   base.Add(45 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "", // Empty indexed column to verify where={"service":""} does not broaden.
			ServerID:    "node-3",
			Environment: "prod",
			Release:     "v1.0.0",
			Body:        "unscoped bootstrap log",
		},
	})

	from := base
	to := base.Add(time.Minute)

	cases := []struct {
		name       string
		countQuery model.LogCountQuery
		logQuery   model.LogQuery
		wantTotal  int64
	}{
		{
			name: "project slug and indexed columns via env alias",
			countQuery: model.LogCountQuery{
				Project: "game-server",
				From:    from,
				To:      to,
				Step:    10 * time.Second,
				Where: map[string]string{
					"service":   "gameserver",
					"server_id": "node-1",
					"env":       "prod",
					"release":   "v1.0.0",
					"trace_id":  "trace-111",
				},
			},
			logQuery: model.LogQuery{
				Project:     "game-server",
				From:        from,
				To:          to,
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "prod",
				Release:     "v1.0.0",
				TraceID:     "trace-111",
			},
			wantTotal: 2,
		},
		{
			name: "environment alias and agreeing env plus environment",
			countQuery: model.LogCountQuery{
				Project: "1",
				From:    from,
				To:      to,
				Step:    10 * time.Second,
				Where: map[string]string{
					"env":         "staging",
					"environment": "staging",
				},
			},
			logQuery: model.LogQuery{
				Project:     "1",
				From:        from,
				To:          to,
				Environment: "staging",
			},
			wantTotal: 1,
		},
		{
			name: "levels case-insensitive with duplicates and whitespace",
			countQuery: model.LogCountQuery{
				Project: "game-server",
				From:    from,
				To:      to,
				Step:    10 * time.Second,
				Levels:  []string{" WARN ", "ERROR", "error"},
			},
			logQuery: model.LogQuery{
				Project: "game-server",
				From:    from,
				To:      to,
				Levels:  []string{"warn", "error"},
			},
			wantTotal: 3,
		},
		{
			name: "custom attributes string float int bool parity",
			countQuery: model.LogCountQuery{
				Project: "game-server",
				From:    from,
				To:      to,
				Step:    10 * time.Second,
				Where: map[string]string{
					"service": "gameserver",
					"zone":    "town_square",
					"tick_ms": "62.5",
					"retries": "3",
					"dry_run": "false",
				},
			},
			logQuery: model.LogQuery{
				Project: "game-server",
				From:    from,
				To:      to,
				Service: "gameserver",
				Attributes: map[string]string{
					"zone":    "town_square",
					"tick_ms": "62.5",
					"retries": "3",
					"dry_run": "false",
				},
			},
			wantTotal: 1,
		},
		{
			name: "float whole number attribute stringification",
			countQuery: model.LogCountQuery{
				Project: "1",
				From:    from,
				To:      to,
				Step:    10 * time.Second,
				Where: map[string]string{
					"tick_ms": "115",
					"dry_run": "true",
				},
			},
			logQuery: model.LogQuery{
				Project: "1",
				From:    from,
				To:      to,
				Attributes: map[string]string{
					"tick_ms": "115",
					"dry_run": "true",
				},
			},
			wantTotal: 1,
		},
		{
			name: "FTS phrase query with levels and attributes",
			countQuery: model.LogCountQuery{
				Project: "game-server",
				From:    from,
				To:      to,
				Step:    10 * time.Second,
				Search:  `"slow tick"`,
				Levels:  []string{"warn", "error"},
				Where:   map[string]string{"zone": "town_square"},
			},
			logQuery: model.LogQuery{
				Project:    "game-server",
				From:       from,
				To:         to,
				Search:     `"slow tick"`,
				Levels:     []string{"warn", "error"},
				Attributes: map[string]string{"zone": "town_square"},
			},
			wantTotal: 2,
		},
		{
			name: "FTS punctuation fallback colon and hyphen across all projects",
			countQuery: model.LogCountQuery{
				From:   from,
				To:     to,
				Step:   10 * time.Second,
				Search: "db-shard:02",
			},
			logQuery: model.LogQuery{
				From:   from,
				To:     to,
				Search: "db-shard:02",
			},
			wantTotal: 3,
		},
		{
			name: "FTS punctuation fallback slash and hyphen with attribute filter",
			countQuery: model.LogCountQuery{
				Project: "1",
				From:    from,
				To:      to,
				Step:    10 * time.Second,
				Search:  "err/code-500",
				Where:   map[string]string{"zone": "lobby"},
			},
			logQuery: model.LogQuery{
				Project:    "1",
				From:       from,
				To:         to,
				Search:     "err/code-500",
				Attributes: map[string]string{"zone": "lobby"},
			},
			wantTotal: 1,
		},
		{
			name: "service column filter does not match shadowed attrs_json key",
			countQuery: model.LogCountQuery{
				Project: "1",
				From:    from,
				To:      to,
				Step:    10 * time.Second,
				Where:   map[string]string{"service": "attr-shadow-should-not-match-column"},
			},
			logQuery: model.LogQuery{
				Project: "1",
				From:    from,
				To:      to,
				Service: "attr-shadow-should-not-match-column",
			},
			wantTotal: 0,
		},
		{
			name: "unknown project returns empty and never broadens",
			countQuery: model.LogCountQuery{
				Project: "unknown-project",
				From:    from,
				To:      to,
				Step:    10 * time.Second,
			},
			logQuery: model.LogQuery{
				Project: "unknown-project",
				From:    from,
				To:      to,
			},
			wantTotal: 0,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			countRes, err := store.QueryLogCounts(ctx, testCase.countQuery)
			require.NoError(t, err)
			records := exhaustiveQueryLogs(t, store, testCase.logQuery)
			expectedPoints, expectedTotal := bucketLogRecords(records, testCase.countQuery.Step)
			assert.Equal(t, testCase.wantTotal, countRes.Total)
			assert.Equal(t, expectedTotal, countRes.Total)
			assert.Equal(t, expectedPoints, countRes.Points)
		})
	}

	// Explicit empty value on an indexed column in where fails closed and never broadens.
	emptyServiceRes, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    from,
		To:      to,
		Step:    10 * time.Second,
		Where:   map[string]string{"service": ""},
	})
	require.Error(t, err)
	assert.Nil(t, emptyServiceRes)
	assert.Contains(t, err.Error(), "requires a non-empty value")
}

func TestQueryLogCountsFTSFailureReturnsError(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC)

	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp: base.Add(time.Second),
			ProjectID: "1",
			Level:     "error",
			Severity:  17,
			Body:      "boom on db-shard:02",
		},
	})

	// Drop the FTS virtual table so both raw and quoted FTS queries fail.
	db, err := store.getOrOpenWritePartition("2026-12-07")
	require.NoError(t, err)
	_, err = db.Exec(`DROP TABLE logs_fts`)
	require.NoError(t, err)

	res, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    base,
		To:      base.Add(time.Minute),
		Step:    10 * time.Second,
		Search:  "db-shard:02",
	})
	require.Error(t, err)
	assert.Nil(t, res)
}

func TestQueryLogCountsValidationFailClosed(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	// Place a corrupt partition on disk to prove validation fails before opening any partition.
	corruptPath := store.partitionPath("2026-12-07")
	require.NoError(t, os.MkdirAll(filepath.Dir(corruptPath), 0o700))
	require.NoError(t, os.WriteFile(corruptPath, []byte("not a sqlite file"), 0o600))

	invalidQueries := []struct {
		name    string
		query   model.LogCountQuery
		wantErr string
	}{
		{
			name: "missing from",
			query: model.LogCountQuery{
				To:   base,
				Step: 10 * time.Second,
			},
			wantErr: "non-zero",
		},
		{
			name: "missing to",
			query: model.LogCountQuery{
				From: base,
				Step: 10 * time.Second,
			},
			wantErr: "non-zero",
		},
		{
			name: "to before from",
			query: model.LogCountQuery{
				From: base.Add(time.Minute),
				To:   base,
				Step: 10 * time.Second,
			},
			wantErr: "must not be before",
		},
		{
			name: "zero step",
			query: model.LogCountQuery{
				From: base,
				To:   base.Add(time.Minute),
				Step: 0,
			},
			wantErr: "positive",
		},
		{
			name: "negative step",
			query: model.LogCountQuery{
				From: base,
				To:   base.Add(time.Minute),
				Step: -10 * time.Second,
			},
			wantErr: "positive",
		},
		{
			name: "invalid level",
			query: model.LogCountQuery{
				From:   base,
				To:     base.Add(time.Minute),
				Step:   10 * time.Second,
				Levels: []string{"error", "critical"},
			},
			wantErr: "invalid log level",
		},
		{
			name: "empty level",
			query: model.LogCountQuery{
				From:   base,
				To:     base.Add(time.Minute),
				Step:   10 * time.Second,
				Levels: []string{"   "},
			},
			wantErr: "invalid log level",
		},
		{
			name: "empty where key",
			query: model.LogCountQuery{
				From:  base,
				To:    base.Add(time.Minute),
				Step:  10 * time.Second,
				Where: map[string]string{"": "v"},
			},
			wantErr: "must not be empty",
		},
		{
			name: "whitespace where key",
			query: model.LogCountQuery{
				From:  base,
				To:    base.Add(time.Minute),
				Step:  10 * time.Second,
				Where: map[string]string{"   ": "v"},
			},
			wantErr: "must not be empty",
		},
		{
			name: "where key with surrounding spaces",
			query: model.LogCountQuery{
				From:  base,
				To:    base.Add(time.Minute),
				Step:  10 * time.Second,
				Where: map[string]string{" service": "api"},
			},
			wantErr: "whitespace",
		},
		{
			name: "where key with control char",
			query: model.LogCountQuery{
				From:  base,
				To:    base.Add(time.Minute),
				Step:  10 * time.Second,
				Where: map[string]string{"bad\x00key": "v"},
			},
			wantErr: "control characters",
		},
		{
			name: "conflicting env and environment",
			query: model.LogCountQuery{
				From:  base,
				To:    base.Add(time.Minute),
				Step:  10 * time.Second,
				Where: map[string]string{"env": "prod", "environment": "staging"},
			},
			wantErr: "conflicting",
		},
	}

	for _, testCase := range invalidQueries {
		t.Run(testCase.name, func(t *testing.T) {
			res, err := store.QueryLogCounts(ctx, testCase.query)
			require.Error(t, err)
			assert.Nil(t, res)
			assert.Contains(t, err.Error(), testCase.wantErr)
		})
	}
}

func TestQueryLogCountsMalformedAttrsJSONFailClosed(t *testing.T) {
	t.Parallel()

	corruptValues := []struct {
		name string
		raw  string
	}{
		{name: "invalid syntax", raw: "{not-valid-json"},
		{name: "array instead of object", raw: `["a","b"]`},
		{name: "null instead of object", raw: `null`},
		{name: "empty string", raw: ``},
	}

	for _, corruptCase := range corruptValues {
		t.Run(corruptCase.name, func(t *testing.T) {
			t.Parallel()

			store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
			ctx := context.Background()
			day1 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
			day2 := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

			// Valid matching log on day 1 and another log on day 2 whose attrs_json will be corrupted.
			ingestLogsAndFlush(t, store, "1", []model.LogRecord{
				{
					Timestamp:  day1.Add(time.Second),
					ProjectID:  "1",
					Level:      "error",
					Severity:   17,
					Service:    "gameserver",
					Body:       "valid log on day 1",
					Attributes: map[string]any{"zone": "town"},
				},
				{
					Timestamp:  day2.Add(time.Second),
					ProjectID:  "1",
					Level:      "error",
					Severity:   17,
					Service:    "gameserver",
					Body:       "corrupted attrs log on day 2",
					Attributes: map[string]any{"zone": "town"},
				},
			})

			db, err := store.getOrOpenWritePartition("2026-12-07")
			require.NoError(t, err)
			_, err = db.Exec(`UPDATE logs SET attrs_json = ? WHERE body = 'corrupted attrs log on day 2'`, corruptCase.raw)
			require.NoError(t, err)

			// Attribute-filtered query must fail closed and discard day 1's partial counts.
			res, err := store.QueryLogCounts(ctx, model.LogCountQuery{
				Project: "1",
				From:    day1,
				To:      day2.Add(time.Minute),
				Step:    time.Minute,
				Where:   map[string]string{"service": "gameserver", "zone": "town"},
			})
			require.Error(t, err)
			assert.Nil(t, res)
			assert.Contains(t, err.Error(), "malformed log attrs_json")

			// Column-only query does not inspect attrs_json and succeeds.
			colRes, err := store.QueryLogCounts(ctx, model.LogCountQuery{
				Project: "1",
				From:    day1,
				To:      day2.Add(time.Minute),
				Step:    time.Minute,
				Where:   map[string]string{"service": "gameserver"},
			})
			require.NoError(t, err)
			assert.Equal(t, int64(2), colRes.Total)

			// Attribute-filtered query scoped only to day 1 (excluding the corrupt row) succeeds.
			day1Res, err := store.QueryLogCounts(ctx, model.LogCountQuery{
				Project: "1",
				From:    day1,
				To:      day1.Add(time.Minute),
				Step:    time.Minute,
				Where:   map[string]string{"service": "gameserver", "zone": "town"},
			})
			require.NoError(t, err)
			assert.Equal(t, int64(1), day1Res.Total)
		})
	}
}

func TestQueryLogCountsEmptyResults(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	// No partitions on disk at all.
	noPartRes, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    base,
		To:      base.Add(time.Hour),
		Step:    time.Minute,
	})
	require.NoError(t, err)
	require.NotNil(t, noPartRes.Points)
	assert.Empty(t, noPartRes.Points)
	assert.Equal(t, int64(0), noPartRes.Total)
	encoded, err := json.Marshal(noPartRes)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"points":[]`)

	// Partition exists but filters match nothing (both column-only and attribute paths).
	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{
			Timestamp:  base.Add(5 * time.Second),
			ProjectID:  "1",
			Level:      "info",
			Severity:   9,
			Service:    "api",
			Body:       "healthy",
			Attributes: map[string]any{"zone": "town"},
		},
	})

	for _, where := range []map[string]string{
		{"service": "missing"},
		{"zone": "missing"},
	} {
		res, queryErr := store.QueryLogCounts(ctx, model.LogCountQuery{
			Project: "1",
			From:    base,
			To:      base.Add(time.Hour),
			Step:    time.Minute,
			Where:   where,
		})
		require.NoError(t, queryErr)
		require.NotNil(t, res.Points)
		assert.Empty(t, res.Points)
		assert.Equal(t, int64(0), res.Total)
	}
}

func TestQueryLogCountsBudgets(t *testing.T) {
	t.Parallel()

	t.Run("rejects window exceeding MaxQueryWindow before opening partition", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryWindow = 2 * time.Hour
		}, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
		base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
		corruptPath := store.partitionPath("2026-12-07")
		require.NoError(t, os.MkdirAll(filepath.Dir(corruptPath), 0o700))
		require.NoError(t, os.WriteFile(corruptPath, []byte("not sqlite"), 0o600))

		res, err := store.QueryLogCounts(context.Background(), model.LogCountQuery{
			From: base,
			To:   base.Add(3 * time.Hour),
			Step: time.Minute,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, res)
		assert.Contains(t, err.Error(), "maximum query window")
	})

	t.Run("rejects bucket grid exceeding MaxQueryPoints before opening partition", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryPoints = 5
		}, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
		base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
		corruptPath := store.partitionPath("2026-12-07")
		require.NoError(t, os.MkdirAll(filepath.Dir(corruptPath), 0o700))
		require.NoError(t, os.WriteFile(corruptPath, []byte("not sqlite"), 0o600))

		// Straddling boundary: 12:00:09..12:00:51 spans 6 aligned 10s buckets (12:00:00..12:00:50),
		// even though to.Sub(from) is only 42s.
		res, err := store.QueryLogCounts(context.Background(), model.LogCountQuery{
			From: base.Add(9 * time.Second),
			To:   base.Add(51 * time.Second),
			Step: 10 * time.Second,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, res)
		assert.Contains(t, err.Error(), "time buckets")
	})

	t.Run("corrupt partition error discards partial counts from earlier partition", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
		day1 := time.Date(2026, 12, 6, 23, 59, 0, 0, time.UTC)
		day2 := time.Date(2026, 12, 7, 0, 1, 0, 0, time.UTC)

		ingestLogsAndFlush(t, store, "1", []model.LogRecord{
			{
				Timestamp: day1,
				ProjectID: "1",
				Level:     "error",
				Severity:  17,
				Body:      "day 1 valid log",
			},
		})

		corruptDay2 := store.partitionPath("2026-12-07")
		require.NoError(t, os.WriteFile(corruptDay2, []byte("corrupt partition"), 0o600))

		res, err := store.QueryLogCounts(context.Background(), model.LogCountQuery{
			Project: "1",
			From:    day1.Add(-time.Minute),
			To:      day2.Add(time.Minute),
			Step:    time.Minute,
		})
		require.Error(t, err)
		assert.Nil(t, res)
		assert.Contains(t, err.Error(), "2026-12-07")
	})
}

func TestQueryLogCountsCancellation(t *testing.T) {
	t.Parallel()

	t.Run("pre-cancelled context stops before opening partition", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
		base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
		corruptPath := store.partitionPath("2026-12-07")
		require.NoError(t, os.MkdirAll(filepath.Dir(corruptPath), 0o700))
		require.NoError(t, os.WriteFile(corruptPath, []byte("not sqlite"), 0o600))

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		res, err := store.QueryLogCounts(ctx, model.LogCountQuery{
			From: base,
			To:   base.Add(time.Minute),
			Step: 10 * time.Second,
		})
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, res)
	})

	t.Run("expired deadline returns DeadlineExceeded", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
		base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()

		res, err := store.QueryLogCounts(ctx, model.LogCountQuery{
			From: base,
			To:   base.Add(time.Minute),
			Step: 10 * time.Second,
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Nil(t, res)
	})

	t.Run("mid-scan cancellation stops column-only and attribute scans before next partition", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
		day1 := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
		day2 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

		// Ingest enough distinct 10s buckets (> queryCancellationCheckRows = 512) on day 1 so
		// BOTH the SQL GROUP BY path and the attribute row-scan path hit the mid-scan ctx.Err() check.
		const bucketCount = queryCancellationCheckRows + 64
		logs := make([]model.LogRecord, 0, bucketCount)
		for index := range bucketCount {
			logs = append(logs, model.LogRecord{
				Timestamp:  day1.Add(time.Duration(index) * 10 * time.Second),
				ProjectID:  "1",
				Level:      "error",
				Severity:   17,
				Service:    "gameserver",
				Body:       "mid-scan cancel log",
				Attributes: map[string]any{"zone": "town"},
			})
		}
		ingestLogsAndFlush(t, store, "1", logs)

		// Put a corrupt day 2 partition on disk: if the query doesn't abort mid-scan on day 1,
		// reaching day 2 would surface an open/SQLite error instead of context.Canceled.
		corruptDay2 := store.partitionPath("2026-12-07")
		require.NoError(t, os.WriteFile(corruptDay2, []byte("not sqlite"), 0o600))

		// QueryLogCounts checks ctx.Err() once before listing partitions, once before day 1,
		// and then inside rows.Next() at scanned == queryCancellationCheckRows (check #3).
		for _, where := range []map[string]string{
			{"service": "gameserver"},
			{"service": "gameserver", "zone": "town"},
		} {
			cancelCtx := newCancelAfterErrChecksContext(context.Background(), 2)
			res, err := store.QueryLogCounts(cancelCtx, model.LogCountQuery{
				Project: "1",
				From:    day1,
				To:      day2.Add(time.Minute),
				Step:    10 * time.Second,
				Where:   where,
			})
			require.ErrorIs(t, err, context.Canceled)
			assert.Nil(t, res)
			assert.GreaterOrEqual(t, cancelCtx.checks.Load(), int64(3))
		}
	})
}

func TestQueryLogsOrderingAndPaginationRegression(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)

	// Interleave matching and non-matching attributes to verify QueryLogs never truncates early
	// and preserves descending timestamp ordering across cursor pages.
	var logs []model.LogRecord
	for index := range 10 {
		zone := "other"
		if index%2 == 0 {
			zone = "target"
		}
		logs = append(logs, model.LogRecord{
			Timestamp:  base.Add(time.Duration(index) * time.Second),
			ProjectID:  "1",
			Level:      "error",
			Severity:   17,
			Service:    "api",
			Body:       fmt.Sprintf("msg-%d db-shard:02", index),
			Attributes: map[string]any{"zone": zone},
		})
	}
	ingestLogsAndFlush(t, store, "1", logs)

	page1, err := store.QueryLogs(ctx, model.LogQuery{
		Project:    "game-server",
		From:       base,
		To:         base.Add(time.Minute),
		Search:     "db-shard:02",
		Levels:     []string{"ERROR"},
		Service:    "api",
		Attributes: map[string]string{"zone": "target"},
		Limit:      2,
	})
	require.NoError(t, err)
	require.Len(t, page1.Logs, 2)
	assert.True(t, page1.HasMore)
	assert.Equal(t, "msg-8 db-shard:02", page1.Logs[0].Body)
	assert.Equal(t, "msg-6 db-shard:02", page1.Logs[1].Body)
	decodedCursor, err := model.DecodeLogCursor(page1.NextCursor)
	require.NoError(t, err)
	assert.False(t, decodedCursor.Legacy)
	assert.Equal(t, model.LogCursorVersionCurrent, decodedCursor.Version)
	assert.Equal(t, base.Add(6*time.Second).UnixNano(), decodedCursor.TimestampNS)
	assert.Equal(t, page1.Logs[1].ID, decodedCursor.ID)

	page2, err := store.QueryLogs(ctx, model.LogQuery{
		Project:    "game-server",
		From:       base,
		To:         base.Add(time.Minute),
		Search:     "db-shard:02",
		Levels:     []string{"ERROR"},
		Service:    "api",
		Attributes: map[string]string{"zone": "target"},
		Limit:      10,
		Cursor:     page1.NextCursor,
	})
	require.NoError(t, err)
	require.Len(t, page2.Logs, 3)
	assert.False(t, page2.HasMore)
	assert.Equal(t, "msg-4 db-shard:02", page2.Logs[0].Body)
	assert.Equal(t, "msg-2 db-shard:02", page2.Logs[1].Body)
	assert.Equal(t, "msg-0 db-shard:02", page2.Logs[2].Body)
}
