// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestGetTraceWithOptionsTimeWindowPartitionScoping(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	const traceID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	day1 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	day3 := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	for idx, dayTime := range []time.Time{day1, day2, day3} {
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Transactions: []model.TransactionRecord{
				{
					EventID:    fmt.Sprintf("tx-day-%d", idx+1),
					TraceID:    traceID,
					SpanID:     fmt.Sprintf("span-day-%d", idx+1),
					Timestamp:  dayTime,
					ProjectID:  "1",
					Name:       fmt.Sprintf("GET /day-%d", idx+1),
					Op:         "http.server",
					Status:     "ok",
					DurationMs: 12.5,
					Service:    "api",
					RawPayload: json.RawMessage(`{"type":"transaction"}`),
				},
			},
			Logs: []model.LogRecord{
				{
					Timestamp: dayTime.Add(time.Second),
					ProjectID: "1",
					Level:     "info",
					Severity:  9,
					Service:   "api",
					TraceID:   traceID,
					Body:      fmt.Sprintf("log-day-%d", idx+1),
				},
			},
		}))
	}
	require.NoError(t, store.Flush(ctx))

	// Clear cached read handles so we can verify which partitions get opened.
	for _, day := range []string{day1.Format(dayLayout), day2.Format(dayLayout), day3.Format(dayLayout)} {
		require.NoError(t, store.closeReadPartition(day))
	}

	// Scope strictly to day2: only day2 partition should be opened and scanned.
	day2Only, err := store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
		From:    day2.Add(-time.Hour),
		To:      day2.Add(time.Hour),
	})
	require.NoError(t, err)
	require.Len(t, day2Only.Transactions, 1)
	assert.Equal(t, "tx-day-2", day2Only.Transactions[0].EventID)
	require.Len(t, day2Only.Logs, 1)
	assert.Equal(t, "log-day-2", day2Only.Logs[0].Body)

	store.partReadMu.Lock()
	_, openedDay1 := store.readDBs[day1.Format(dayLayout)]
	_, openedDay2 := store.readDBs[day2.Format(dayLayout)]
	_, openedDay3 := store.readDBs[day3.Format(dayLayout)]
	store.partReadMu.Unlock()
	assert.False(t, openedDay1, "day1 partition must not be opened when out of [from, to]")
	assert.True(t, openedDay2, "day2 partition should be opened")
	assert.False(t, openedDay3, "day3 partition must not be opened when out of [from, to]")

	// One-sided From bound: day2 and day3.
	fromDay2, err := store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
		From:    day2,
	})
	require.NoError(t, err)
	require.Len(t, fromDay2.Transactions, 2)
	assert.Equal(t, "tx-day-2", fromDay2.Transactions[0].EventID)
	assert.Equal(t, "tx-day-3", fromDay2.Transactions[1].EventID)

	// One-sided To bound: day1 and day2.
	toDay2, err := store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
		To:      day2,
	})
	require.NoError(t, err)
	require.Len(t, toDay2.Transactions, 2)
	assert.Equal(t, "tx-day-1", toDay2.Transactions[0].EventID)
	assert.Equal(t, "tx-day-2", toDay2.Transactions[1].EventID)

	// Unscoped preserves full-retention scan across all 3 days.
	allDays, err := store.GetTrace(ctx, traceID)
	require.NoError(t, err)
	require.Len(t, allDays.Transactions, 3)
	require.Len(t, allDays.Logs, 3)

	// Inverted window fails closed with ErrInvalidQuery.
	_, err = store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
		From:    day3,
		To:      day1,
	})
	require.ErrorIs(t, err, ErrInvalidQuery)

	// Window outside any existing partition returns ErrNotFound.
	_, err = store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
		From:    day3.AddDate(0, 0, 5),
		To:      day3.AddDate(0, 0, 6),
	})
	require.ErrorIs(t, err, ErrNotFound)
}

func TestReadPartitionCacheScalesWithRetentionAndConcurrentOpen(t *testing.T) {
	t.Parallel()

	assert.Equal(t, defaultMaxOpenReadParts, effectiveMaxOpenReadPartsForRetention(14))
	assert.Equal(t, 32, effectiveMaxOpenReadPartsForRetention(30))
	assert.Equal(t, maxAutoOpenReadParts, effectiveMaxOpenReadPartsForRetention(180))

	disabled := false
	assert.Equal(t, 32, effectiveMaxOpenReadPartsForConfig(config.StorageConfig{
		RetentionDays: 30,
		MetricRollups: config.MetricRollupsConfig{Enabled: &disabled},
	}))
	assert.Equal(t, 51, effectiveMaxOpenReadPartsForConfig(config.StorageConfig{
		RetentionDays: 30,
	}))
	assert.Equal(t, maxAutoOpenReadParts, effectiveMaxOpenReadPartsForConfig(config.StorageConfig{
		RetentionDays: 180,
	}))

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
		cfg.FlushInterval = time.Hour
	}, fixedClock(time.Date(2026, 11, 25, 20, 0, 0, 0, time.UTC)))

	assert.Equal(t, effectiveMaxOpenReadPartsForConfig(store.cfg), store.effectiveMaxOpenReadParts())

	ctx := context.Background()
	const traceID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const numDays = 24
	baseDay := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

	for i := range numDays {
		dayTime := baseDay.AddDate(0, 0, i)
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{
				{
					Timestamp: dayTime,
					ProjectID: "1",
					Level:     "info",
					Severity:  9,
					Service:   "api",
					TraceID:   traceID,
					Body:      fmt.Sprintf("day-%02d", i),
				},
			},
		}))
	}
	require.NoError(t, store.Flush(ctx))

	// Cold scan across all 24 days should keep all 24 read handles cached without thrashing.
	bundle, err := store.GetTrace(ctx, traceID)
	require.NoError(t, err)
	require.Len(t, bundle.Logs, numDays)

	store.partReadMu.Lock()
	cachedCount := len(store.readDBs)
	store.partReadMu.Unlock()
	assert.Equal(t, numDays, cachedCount, "all 24 partitions should remain cached when retention is 30 days")

	// Stress concurrent cold opens + invalidations across all 24 days under -race.
	for i := range numDays {
		require.NoError(t, store.closeReadPartition(baseDay.AddDate(0, 0, i).Format(dayLayout)))
	}

	var waitGroup sync.WaitGroup
	errs := make(chan error, 16)
	for range 8 {
		waitGroup.Go(func() {
			got, getErr := store.GetTrace(ctx, traceID)
			if getErr != nil {
				errs <- getErr
				return
			}
			if len(got.Logs) != numDays {
				errs <- fmt.Errorf("expected %d logs, got %d", numDays, len(got.Logs))
			}
		})
	}
	waitGroup.Go(func() {
		for i := range 6 {
			day := baseDay.AddDate(0, 0, i*3).Format(dayLayout)
			if closeErr := store.closeReadPartition(day); closeErr != nil {
				errs <- closeErr
				return
			}
		}
	})
	waitGroup.Wait()
	close(errs)
	for runErr := range errs {
		require.NoError(t, runErr)
	}

	// Explicit small override on Store must still enforce LRU eviction.
	store.partReadMu.Lock()
	store.maxOpenReadParts = 4
	store.partReadMu.Unlock()

	for i := range numDays {
		require.NoError(t, store.closeReadPartition(baseDay.AddDate(0, 0, i).Format(dayLayout)))
	}
	bundle, err = store.GetTrace(ctx, traceID)
	require.NoError(t, err)
	require.Len(t, bundle.Logs, numDays)

	store.partReadMu.Lock()
	evictedCacheCount := len(store.readDBs)
	store.partReadMu.Unlock()
	assert.LessOrEqual(t, evictedCacheCount, 4)
}

func TestGetTraceBatchedEventAttachments(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	const traceID = "cccccccccccccccccccccccccccccccc"
	dayTime := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Events: []model.EventRecord{
			{
				EventID:    "evt-batch-1",
				GroupID:    "grp-batch-1",
				Timestamp:  dayTime,
				ProjectID:  "1",
				Level:      "error",
				Service:    "api",
				Title:      "first error",
				TraceID:    traceID,
				RawPayload: json.RawMessage(`{"event_id":"evt-batch-1"}`),
			},
			{
				EventID:    "evt-batch-2",
				GroupID:    "grp-batch-2",
				Timestamp:  dayTime.Add(time.Second),
				ProjectID:  "1",
				Level:      "error",
				Service:    "api",
				Title:      "second error without attachments",
				TraceID:    traceID,
				RawPayload: json.RawMessage(`{"event_id":"evt-batch-2"}`),
			},
			{
				EventID:    "evt-batch-3",
				GroupID:    "grp-batch-3",
				Timestamp:  dayTime.Add(2 * time.Second),
				ProjectID:  "1",
				Level:      "error",
				Service:    "api",
				Title:      "third error with multiple attachments",
				TraceID:    traceID,
				RawPayload: json.RawMessage(`{"event_id":"evt-batch-3"}`),
			},
		},
		Attachments: []model.AttachmentInput{
			{
				EventID:        "evt-batch-1",
				ProjectID:      "1",
				Timestamp:      dayTime,
				Filename:       "first.txt",
				ContentType:    "text/plain",
				AttachmentType: "event.attachment",
				Data:           []byte("one"),
			},
			{
				EventID:        "evt-batch-3",
				ProjectID:      "1",
				Timestamp:      dayTime.Add(2 * time.Second),
				Filename:       "third-a.log",
				ContentType:    "text/plain",
				AttachmentType: "event.attachment",
				Data:           []byte("three-a"),
			},
			{
				EventID:        "evt-batch-3",
				ProjectID:      "1",
				Timestamp:      dayTime.Add(2 * time.Second),
				Filename:       "third-b.dmp",
				ContentType:    "application/octet-stream",
				AttachmentType: "event.minidump",
				Data:           []byte("three-b"),
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	bundle, err := store.GetTrace(ctx, traceID)
	require.NoError(t, err)
	require.Len(t, bundle.Events, 3)

	assert.Equal(t, "evt-batch-1", bundle.Events[0].EventID)
	require.Len(t, bundle.Events[0].Attachments, 1)
	assert.Equal(t, "first.txt", bundle.Events[0].Attachments[0].Filename)

	assert.Equal(t, "evt-batch-2", bundle.Events[1].EventID)
	assert.Empty(t, bundle.Events[1].Attachments)

	assert.Equal(t, "evt-batch-3", bundle.Events[2].EventID)
	require.Len(t, bundle.Events[2].Attachments, 2)
	assert.Equal(t, "third-a.log", bundle.Events[2].Attachments[0].Filename)
	assert.Equal(t, "third-b.dmp", bundle.Events[2].Attachments[1].Filename)

	// Verify chunking when > maxAttachmentBatchEventIDs (500) event IDs are passed.
	manyIDs := make([]string, 0, maxAttachmentBatchEventIDs+5)
	for i := range maxAttachmentBatchEventIDs + 2 {
		manyIDs = append(manyIDs, fmt.Sprintf("missing-evt-%04d", i))
	}
	manyIDs = append(manyIDs, "evt-batch-1", "evt-batch-3")

	err = store.withReadPartitionHandle(dayTime.Format(dayLayout), func(handle *readPartitionHandle) error {
		byEvent, batchErr := loadEventAttachmentsBatch(ctx, handle.db, manyIDs)
		if batchErr != nil {
			return batchErr
		}
		require.Len(t, byEvent["evt-batch-1"], 1)
		require.Len(t, byEvent["evt-batch-3"], 2)
		assert.Empty(t, byEvent["missing-evt-0000"])
		return nil
	})
	require.NoError(t, err)
}

func TestGetTraceWithOptionsLogLimit(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	const traceID = "dddddddddddddddddddddddddddddddd"
	const logOnlyTraceID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	day1 := time.Date(2026, 12, 4, 23, 59, 50, 0, time.UTC)
	day2 := time.Date(2026, 12, 5, 0, 0, 1, 0, time.UTC)

	var day1Logs []model.LogRecord
	for i := range 8 {
		day1Logs = append(day1Logs, model.LogRecord{
			Timestamp: day1.Add(time.Duration(i) * time.Second),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Service:   "api",
			TraceID:   traceID,
			Body:      fmt.Sprintf("log-%02d", i),
		})
	}
	var day2Logs []model.LogRecord
	for i := range 7 {
		day2Logs = append(day2Logs, model.LogRecord{
			Timestamp: day2.Add(time.Duration(i) * time.Second),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Service:   "api",
			TraceID:   traceID,
			Body:      fmt.Sprintf("log-%02d", 8+i),
		})
	}

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Transactions: []model.TransactionRecord{
			{
				EventID:    "tx-limit-1",
				TraceID:    traceID,
				SpanID:     "span-limit-1",
				Timestamp:  day1,
				ProjectID:  "1",
				Name:       "GET /limit",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 5.0,
				Service:    "api",
				RawPayload: json.RawMessage(`{"type":"transaction"}`),
			},
		},
		Logs: append(day1Logs, model.LogRecord{
			Timestamp: day1,
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Service:   "worker",
			TraceID:   logOnlyTraceID,
			Body:      "only-log",
		}),
	}))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs:      day2Logs,
	}))
	require.NoError(t, store.Flush(ctx))

	// Bounded log limit trims across partitions in chronological order and marks LogsTruncated.
	limited, err := store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID:     traceID,
		LogLimit:    5,
		LogLimitSet: true,
	})
	require.NoError(t, err)
	require.Len(t, limited.Transactions, 1)
	require.Len(t, limited.Logs, 5)
	assert.True(t, limited.LogsTruncated)
	for i := range 5 {
		assert.Equal(t, fmt.Sprintf("log-%02d", i), limited.Logs[i].Body)
	}

	// Cross-partition truncation where each partition fits individually (8 <= 10 and 7 <= 10),
	// but merged total (15) exceeds limit (10).
	crossDayLimited, err := store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID:     traceID,
		LogLimit:    10,
		LogLimitSet: true,
	})
	require.NoError(t, err)
	require.Len(t, crossDayLimited.Logs, 10)
	assert.True(t, crossDayLimited.LogsTruncated)
	assert.Equal(t, "log-00", crossDayLimited.Logs[0].Body)
	assert.Equal(t, "log-09", crossDayLimited.Logs[9].Body)

	// Sufficient limit returns all logs with LogsTruncated == false.
	untruncated, err := store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID:     traceID,
		LogLimit:    20,
		LogLimitSet: true,
	})
	require.NoError(t, err)
	require.Len(t, untruncated.Logs, 15)
	assert.False(t, untruncated.LogsTruncated)

	// log_limit=0 omits logs completely while still returning transactions.
	omitted, err := store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID:     traceID,
		LogLimit:    0,
		LogLimitSet: true,
	})
	require.NoError(t, err)
	require.Len(t, omitted.Transactions, 1)
	assert.Empty(t, omitted.Logs)
	assert.False(t, omitted.LogsTruncated)

	// log_limit=0 on a logs-only trace returns ErrNotFound.
	_, err = store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID:     logOnlyTraceID,
		LogLimit:    0,
		LogLimitSet: true,
	})
	require.ErrorIs(t, err, ErrNotFound)

	// Negative log_limit fails closed with ErrInvalidQuery.
	_, err = store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID:     traceID,
		LogLimit:    -1,
		LogLimitSet: true,
	})
	require.ErrorIs(t, err, ErrInvalidQuery)
}

func TestGetTraceWithOptionsArchiveWindowScoping(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	day := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	liveStore, err := Open(
		config.StorageConfig{
			DataDir:       dataDir,
			RetentionDays: 30,
		},
		[]config.ProjectConfig{
			{ID: "1", Slug: "app"},
		},
		fixedClock(day.Add(8*time.Hour)),
	)
	require.NoError(t, err)

	const traceID = "12121212121212121212121212121212"
	require.NoError(t, liveStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Transactions: []model.TransactionRecord{
			{
				EventID:    "tx-archive-1",
				Timestamp:  day,
				ProjectID:  "1",
				TraceID:    traceID,
				SpanID:     "0102030405060708",
				Name:       "GET /archive",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 12,
				Service:    "api",
				RawPayload: json.RawMessage(`{"type":"transaction"}`),
			},
		},
	}))
	require.NoError(t, liveStore.Flush(ctx))
	require.NoError(t, liveStore.Close())

	datedArchivePath := filepath.Join(dataDir, "partitions", "2026-12-05.db")
	datedArchive, err := OpenArchive(datedArchivePath)
	require.NoError(t, err)
	defer func() { _ = datedArchive.Close() }()

	// Window strictly after the dated archive excludes it.
	_, err = datedArchive.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
		From:    time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
	})
	require.ErrorIs(t, err, ErrNotFound)

	// Window strictly before the dated archive excludes it.
	_, err = datedArchive.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
		To:      time.Date(2026, 12, 4, 23, 59, 59, 0, time.UTC),
	})
	require.ErrorIs(t, err, ErrNotFound)

	// Overlapping window returns the trace.
	inWindow, err := datedArchive.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
		From:    time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 12, 5, 23, 59, 59, 0, time.UTC),
	})
	require.NoError(t, err)
	require.Len(t, inWindow.Transactions, 1)

	// Unbounded query returns the trace.
	unbounded, err := datedArchive.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
	})
	require.NoError(t, err)
	require.Len(t, unbounded.Transactions, 1)

	// Undated archive filename preserves fallback scanning even when a window is given.
	undatedArchivePath := filepath.Join(t.TempDir(), "snapshot.db")
	rawBytes, err := os.ReadFile(datedArchivePath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(undatedArchivePath, rawBytes, 0o600))

	undatedArchive, err := OpenArchive(undatedArchivePath)
	require.NoError(t, err)
	defer func() { _ = undatedArchive.Close() }()

	fallback, err := undatedArchive.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
		From:    time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)
	require.Len(t, fallback.Transactions, 1)
}

func TestGetTracePreservesUnboundedLogsBeyondDefaultLimit(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	const (
		traceID  = "34343434343434343434343434343434"
		logCount = 600
	)
	baseTime := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	logs := make([]model.LogRecord, 0, logCount)
	for index := range logCount {
		logs = append(logs, model.LogRecord{
			Timestamp: baseTime.Add(time.Duration(index) * time.Millisecond),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Service:   "api",
			TraceID:   traceID,
			Body:      fmt.Sprintf("diag-log-%03d", index),
		})
	}
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs:      logs,
	}))
	require.NoError(t, store.Flush(ctx))

	// Internal GetTrace returns all 600 logs in chronological order without truncation,
	// preserving diagnostic bundle counts and tail-window log selection.
	fullBundle, err := store.GetTrace(ctx, traceID)
	require.NoError(t, err)
	require.Len(t, fullBundle.Logs, logCount)
	assert.False(t, fullBundle.LogsTruncated)
	assert.Equal(t, "diag-log-000", fullBundle.Logs[0].Body)
	assert.Equal(t, "diag-log-570", fullBundle.Logs[logCount-30].Body)
	assert.Equal(t, "diag-log-599", fullBundle.Logs[logCount-1].Body)

	// GetTraceWithOptions without an explicit limit still applies the default 500-log cap.
	boundedBundle, err := store.GetTraceWithOptions(ctx, model.TraceQuery{
		TraceID: traceID,
	})
	require.NoError(t, err)
	require.Len(t, boundedBundle.Logs, defaultTraceLogLimit)
	assert.True(t, boundedBundle.LogsTruncated)
	assert.Equal(t, "diag-log-000", boundedBundle.Logs[0].Body)
	assert.Equal(t, "diag-log-499", boundedBundle.Logs[defaultTraceLogLimit-1].Body)
}
