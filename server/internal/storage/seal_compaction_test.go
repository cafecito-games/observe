// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestOpenCompactionDBUsesFileBackedTemporaryStorage(t *testing.T) {
	t.Parallel()

	path := t.TempDir() + "/part.db"
	db, err := openCompactionDB(path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// 1 is SQLITE_TEMP_STORE file; 2 is memory, which is what openWriterDB
	// sets and what makes VACUUM hold the whole rebuilt database in RAM.
	var tempStore int
	require.NoError(t, db.QueryRow(`PRAGMA temp_store`).Scan(&tempStore))
	require.Equal(t, 1, tempStore, "compaction must not build its temporary database in memory")

	writer, err := openWriterDB(path)
	require.NoError(t, err)
	defer func() { _ = writer.Close() }()
	var writerTempStore int
	require.NoError(t, writer.QueryRow(`PRAGMA temp_store`).Scan(&writerTempStore))
	require.Equal(t, 2, writerTempStore, "the ingest path keeps its in-memory temporary storage")
}

// ingestCompactionFixture writes logs and metrics across many flushes so the
// partition's b-trees are built by inserts in random key order, which is what
// leaves pages half used and gives a repack something to reclaim.
func ingestCompactionFixture(t *testing.T, store *Store, dayBase time.Time, batches int) {
	t.Helper()
	ctx := context.Background()
	for batch := range batches {
		logs := make([]model.LogRecord, 0, 60)
		metrics := make([]model.MetricSample, 0, 60)
		for index := range 60 {
			offset := time.Duration(batch*60+index) * time.Millisecond
			logs = append(logs, model.LogRecord{
				ProjectID: "1",
				Timestamp: dayBase.Add(offset),
				Level:     "info",
				Service:   "api",
				TraceID:   fmt.Sprintf("%032x", batch*60+index),
				Body:      fmt.Sprintf("request completed for shard %d of batch %d", index, batch),
			})
			metrics = append(metrics, model.MetricSample{
				ProjectID:  "1",
				Name:       "http.server.request.duration",
				Type:       model.MetricTypeDistribution,
				Timestamp:  dayBase.Add(offset),
				Value:      float64(index),
				Attributes: map[string]any{"server_id": fmt.Sprintf("srv-%d", index)},
			})
		}
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{ProjectID: "1", Logs: logs, Metrics: metrics}))
		require.NoError(t, store.Flush(ctx))
	}
}

func TestSealCompactsThePartitionAndKeepsEveryRow(t *testing.T) {
	dayBase := time.Date(2026, 11, 14, 6, 0, 0, 0, time.UTC)
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 400
		cfg.CompactOnSeal = true
	}, fixedClock(dayBase.Add(12*time.Hour)))
	ctx := context.Background()
	day := dayBase.Format(dayLayout)

	ingestCompactionFixture(t, store, dayBase, 30)

	logsBefore, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1", From: dayBase.Add(-time.Hour), To: dayBase.Add(time.Hour), Limit: 5000,
	})
	require.NoError(t, err)
	require.NotEmpty(t, logsBefore.Logs)

	require.NoError(t, store.closeReadPartition(day))
	require.NoError(t, store.closeWritePartition(day))
	info, err := os.Stat(store.partitionPath(day))
	require.NoError(t, err)
	sizeBefore := info.Size()

	require.NoError(t, store.RunMaintenance(ctx, dayBase.Add(26*time.Hour), nil))

	require.Equal(t, int64(1), store.sealCompactions.Load())
	require.Zero(t, store.sealCompactionsFailed.Load())

	info, err = os.Stat(store.partitionPath(day))
	require.NoError(t, err)
	require.Less(t, info.Size(), sizeBefore, "a repacked partition must be smaller than the one ingest left")

	logsAfter, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1", From: dayBase.Add(-time.Hour), To: dayBase.Add(time.Hour), Limit: 5000,
	})
	require.NoError(t, err)
	require.Equal(t, logsBefore.Logs, logsAfter.Logs, "compaction must not change which logs are returned, nor their order")

	searched, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1", From: dayBase.Add(-time.Hour), To: dayBase.Add(time.Hour), Search: "completed", Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, searched.Logs, 10, "the search index must still resolve after the repack")

	metrics, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "http.server.request.duration",
		From:         dayBase.Add(-time.Hour),
		To:           dayBase.Add(time.Hour),
		Step:         10 * time.Second,
		Aggregations: []string{"count", "p95"},
	})
	require.NoError(t, err)
	require.NotEmpty(t, metrics.Series)
}

func TestSealLeavesThePartitionUnrepackedByDefault(t *testing.T) {
	dayBase := time.Date(2026, 11, 13, 6, 0, 0, 0, time.UTC)
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 400
	}, fixedClock(dayBase.Add(12*time.Hour)))
	ctx := context.Background()
	day := dayBase.Format(dayLayout)

	require.False(t, store.cfg.CompactOnSeal, "repacking must stay opt-in")
	ingestCompactionFixture(t, store, dayBase, 5)
	require.NoError(t, store.closeReadPartition(day))
	require.NoError(t, store.closeWritePartition(day))
	info, err := os.Stat(store.partitionPath(day))
	require.NoError(t, err)
	sizeBefore := info.Size()

	require.NoError(t, store.RunMaintenance(ctx, dayBase.Add(26*time.Hour), nil))

	require.Zero(t, store.sealCompactions.Load(), "no repack may run unless it is configured")
	require.Zero(t, store.sealCompactionsFailed.Load())

	info, err = os.Stat(store.partitionPath(day))
	require.NoError(t, err)
	require.GreaterOrEqual(t, info.Size(), sizeBefore, "the partition must not be rewritten")

	logs, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1", From: dayBase.Add(-time.Hour), To: dayBase.Add(time.Hour), Limit: 100,
	})
	require.NoError(t, err)
	require.NotEmpty(t, logs.Logs)
}
