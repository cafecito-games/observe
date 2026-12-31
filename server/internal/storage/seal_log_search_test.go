// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

// logSearchIndexSegments reads the FTS5 structure record of a partition and
// returns how many levels and segments its index holds. The record is four
// bytes of configuration cookie followed by the level count and the segment
// count as varints.
func logSearchIndexSegments(tb testing.TB, store *Store, day string) (levels int, segments int) {
	tb.Helper()
	var block []byte
	err := store.withReadPartition(day, func(db *sql.DB) error {
		return db.QueryRowContext(context.Background(),
			`SELECT block FROM logs_fts_data WHERE id = 10`).Scan(&block)
	})
	require.NoError(tb, err)
	require.GreaterOrEqual(tb, len(block), 6)
	offset := 4
	levelCount, read := binary.Uvarint(block[offset:])
	offset += read
	segmentCount, _ := binary.Uvarint(block[offset:])
	return int(levelCount), int(segmentCount)
}

// ingestLogBatches writes logs in several separate flushes, because FTS5 adds
// one segment per transaction and a single batch would leave nothing to merge.
func ingestLogBatches(t *testing.T, store *Store, dayBase time.Time, batches, perBatch int) {
	t.Helper()
	ctx := context.Background()
	for batch := range batches {
		logs := make([]model.LogRecord, 0, perBatch)
		for index := range perBatch {
			logs = append(logs, model.LogRecord{
				ProjectID: "1",
				Timestamp: dayBase.Add(time.Duration(batch*perBatch+index) * time.Millisecond),
				Level:     "warn",
				Service:   "api",
				Body:      fmt.Sprintf("upstream dependency returned a degraded response for shard %d", index),
				Attributes: map[string]any{
					"shard": index,
					"batch": batch,
				},
			})
		}
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{ProjectID: "1", Logs: logs}))
		require.NoError(t, store.Flush(ctx))
	}
}

func searchLogBodies(t *testing.T, store *Store, dayBase time.Time, search string) []string {
	t.Helper()
	page, err := store.QueryLogs(context.Background(), model.LogQuery{
		Project: "1",
		From:    dayBase.Add(-time.Hour),
		To:      dayBase.Add(24 * time.Hour),
		Search:  search,
		Limit:   500,
	})
	require.NoError(t, err)
	bodies := make([]string, 0, len(page.Logs))
	for _, record := range page.Logs {
		bodies = append(bodies, record.Body)
	}
	return bodies
}

func TestSealMergesLogSearchIndexWithoutChangingSearchResults(t *testing.T) {
	dayBase := time.Date(2026, 11, 15, 6, 0, 0, 0, time.UTC)
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 400
	}, fixedClock(dayBase.Add(12*time.Hour)))
	day := dayBase.Format(dayLayout)

	ingestLogBatches(t, store, dayBase, 12, 40)

	_, segmentsBefore := logSearchIndexSegments(t, store, day)
	require.Greater(t, segmentsBefore, 1, "the fixture must leave several segments to merge")
	before := searchLogBodies(t, store, dayBase, "degraded")
	require.NotEmpty(t, before)

	require.NoError(t, store.RunMaintenance(context.Background(), dayBase.Add(26*time.Hour), nil))

	_, segmentsAfter := logSearchIndexSegments(t, store, day)
	// FTS5 keeps its level array and places the merged segment at a higher
	// level, so the segment count is what says the index was merged.
	require.Equal(t, 1, segmentsAfter, "sealing must leave one segment")

	require.Equal(t, before, searchLogBodies(t, store, dayBase, "degraded"),
		"merging segments must not change which logs a search matches, nor their order")
	require.Empty(t, searchLogBodies(t, store, dayBase, "nonexistentterm"))
}

func TestSealSucceedsWhenTheLogSearchIndexIsAbsent(t *testing.T) {
	dayBase := time.Date(2026, 11, 15, 6, 0, 0, 0, time.UTC)
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 400
	}, fixedClock(dayBase.Add(12*time.Hour)))
	day := dayBase.Format(dayLayout)

	ingestLogBatches(t, store, dayBase, 2, 10)

	writeDB, err := store.getOrOpenWritePartition(day)
	require.NoError(t, err)
	_, err = writeDB.Exec(`DROP TABLE logs_fts`)
	require.NoError(t, err)

	require.NoError(t, store.RunMaintenance(context.Background(), dayBase.Add(26*time.Hour), nil))
}
